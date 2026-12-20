package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"telesrv/internal/config"
	"telesrv/internal/seed/speechmodels"
)

func baseServicesConfig() config.Config {
	return config.Config{
		PostgresMode:              config.PostgresModeEmbedded,
		EmbeddedPostgresDataDir:   "data/postgres",
		EmbeddedPostgresPort:      15433,
		AIEnabled:                 true,
		TranslationEnabled:        true,
		AIProviders:               []config.AIProviderConfig{{Name: "local", Kind: "local"}},
		EmailCodeDeliveryProvider: "smtp",
		SMTPPort:                  587,
		SMTPTLSMode:               "starttls",
		BlobBackendKind:           "localfs",
	}
}

func probeIDs(probes []serviceProbe) []string {
	ids := make([]string, 0, len(probes))
	for _, p := range probes {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestBuildServiceProbesShowsOnlyConfiguredServices(t *testing.T) {
	cfg := baseServicesConfig()
	if got := strings.Join(probeIDs(buildServiceProbes(cfg, t.TempDir())), ","); got != "database,speech-models,crypto-payments" {
		t.Fatalf("defaults: rows = %q, want only database (built-in AI, no ASR, no email, local disk, no Bot API)", got)
	}

	cfg.AIProviders = []config.AIProviderConfig{
		{Name: "llm", Kind: "openai_chat", BaseURL: "http://127.0.0.1:8179/v1", Model: "owpengram-llm"},
		// No key and not self-hosted: the server skips it, so does the card.
		{Name: "openai", Kind: "openai_responses"},
	}
	cfg.TranslationProviders = []string{"llm"}
	cfg.ASRURL = "http://127.0.0.1:8178"
	cfg.LoginEmailEnable = true
	cfg.SMTPHost = "mail.example.org"
	cfg.BlobBackendKind = "s3"
	cfg.S3Endpoint = "127.0.0.1:9000"
	cfg.S3Bucket = "media"
	cfg.BotAPIAddr = ":8081"
	probes := buildServiceProbes(cfg, t.TempDir())
	if got, want := strings.Join(probeIDs(probes), ","), "database,ai:llm,transcription,mail,object-storage,bot-api,speech-models,crypto-payments"; got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	for _, p := range probes {
		if p.ID == "ai:llm" && (p.Name != "AI model server" || p.Detail != "AI tools, translation · owpengram-llm" || p.Remote) {
			t.Fatalf("ai row = %+v", p)
		}
		if p.ID == "mail" && (!p.Remote || p.Detail != "Login codes by email · SMTP mail.example.org:587") {
			t.Fatalf("mail row = %+v", p)
		}
	}

	// AI tools and translation both off: the model server has no row.
	cfg.AIEnabled, cfg.TranslationEnabled = false, false
	for _, id := range probeIDs(buildServiceProbes(cfg, t.TempDir())) {
		if strings.HasPrefix(id, "ai:") {
			t.Fatalf("AI row %q shown with AI and translation disabled", id)
		}
	}

	// Translation only, and the provider not among its providers: no row.
	cfg.TranslationEnabled = true
	cfg.TranslationProviders = []string{"other"}
	for _, id := range probeIDs(buildServiceProbes(cfg, t.TempDir())) {
		if strings.HasPrefix(id, "ai:") {
			t.Fatalf("AI row %q shown though translation does not use it", id)
		}
	}
}

func TestBuildServiceProbesWebhookAndRemoteProvider(t *testing.T) {
	cfg := baseServicesConfig()
	cfg.AIProviders = []config.AIProviderConfig{{Name: "gemini", Kind: "gemini", APIKey: "gm-secret-key"}}
	cfg.PhoneCodeDeliveryProvider = "webhook"
	cfg.OTPWebhookURL = "https://hooks.example.com/otp?token=hook-secret"
	probes := buildServiceProbes(cfg, t.TempDir())
	if got, want := strings.Join(probeIDs(probes), ","), "database,ai:gemini,otp-webhook,speech-models,crypto-payments"; got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	for _, p := range probes {
		switch p.ID {
		case "ai:gemini":
			if p.Name != "AI provider" || !p.Remote || p.Detail != "AI tools, translation · gemini-2.5-flash · Gemini" {
				t.Fatalf("remote AI row = %+v", p)
			}
		case "otp-webhook":
			if p.Detail != "Phone login codes · https://hooks.example.com" || !p.Remote {
				t.Fatalf("webhook row = %+v", p)
			}
		}
	}
}

func TestServiceRowsNeverCarrySecrets(t *testing.T) {
	cfg := baseServicesConfig()
	cfg.PostgresMode = config.PostgresModeExternal
	cfg.PostgresDSN = "postgres://telesrv:db-secret-pw@db.internal.example:6543/telesrv_main?sslmode=disable"
	cfg.AIProviders = []config.AIProviderConfig{{Name: "openai", Kind: "openai_responses", APIKey: "sk-secret-key"}}
	cfg.LoginEmailEnable = true
	cfg.SMTPHost = "127.0.0.1"
	cfg.SMTPUsername = "mailer-user"
	cfg.SMTPPassword = "smtp-secret-pw"
	cfg.EmailSignupEnable = true
	cfg.BlobBackendKind = "s3"
	cfg.S3Endpoint = "s3.example.com"
	cfg.S3AccessKeyID = "s3-access-id"
	cfg.S3SecretAccessKey = "s3-secret-key"
	cfg.MapboxToken = "pk.mapbox-secret"
	cfg.MapTilesEnabled = true
	cfg.MapTileUpstream = "https://tiles.example.net/{z}/{x}/{y}.png?key=tile-secret"
	cfg.GeoIPEndpoints = []string{"https://api.ipapi.is/?q={ip}&key=geo-secret"}
	cfg.SpeechModelsFetch = true
	cfg.SpeechModelsBaseURL = "https://mirror.example.net/tinyasr?token=mirror-secret"
	probes := buildServiceProbes(cfg, t.TempDir())
	// Only the static text can carry configuration into the response (check
	// notes are fixed strings), so that is what must not leak.
	rows := make([]serviceStatus, 0, len(probes))
	for _, p := range probes {
		rows = append(rows, serviceStatus{ID: p.ID, Name: p.Name, Detail: p.Detail, Remote: p.Remote})
	}
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"db-secret-pw", "sk-secret-key", "smtp-secret-pw", "mailer-user", "s3-access-id", "s3-secret-key", "telesrv_main", "pk.mapbox-secret", "tile-secret", "geo-secret", "mirror-secret"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("status response leaks %q: %s", secret, data)
		}
	}
	if !strings.Contains(string(data), "External PostgreSQL · db.internal.example:6543") {
		t.Fatalf("database row should show host:port, got %s", data)
	}
}

func TestDatabaseProbeEmbeddedReportsPostmasterPID(t *testing.T) {
	root := t.TempDir()
	cfg := baseServicesConfig()
	if err := os.MkdirAll(filepath.Join(root, "data", "postgres", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", "postgres", "data", "postmaster.pid"), []byte("4242\n/data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := databaseProbe(cfg, root)
	if p.Detail != "Built-in PostgreSQL · 127.0.0.1:15433" {
		t.Fatalf("detail = %q", p.Detail)
	}
	up := p.check(context.Background(), probeDeps{Ping: func(context.Context) error { return nil }})
	if !up.Up || up.PID != 4242 {
		t.Fatalf("up = %+v, want up with pid 4242", up)
	}
	down := p.check(context.Background(), probeDeps{Ping: func(context.Context) error { return errors.New("refused") }})
	if down.Up || down.Note != "not answering" || down.PID != 0 {
		t.Fatalf("down = %+v", down)
	}
}

func TestModelServerCheck(t *testing.T) {
	var health atomic.Int32
	health.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(int(health.Load()))
		case "/props":
			_, _ = w.Write([]byte(`{"model_path":"/home/u/owpengram-llm/models/gemma-4-E4B-it-Q4_K_M.gguf","chat_template":"..."}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	deps := probeDeps{Home: t.TempDir(), Getenv: func(string) string { return "" }}
	base := srv.URL + "/v1"

	r := checkModelServer(context.Background(), deps, base, "AI tools", "owpengram-llm", "127.0.0.1")
	if !r.Up || r.Detail != "AI tools · gemma-4-E4B-it-Q4_K_M · llama.cpp" {
		t.Fatalf("llama-server ready: %+v", r)
	}

	health.Store(http.StatusServiceUnavailable)
	if r := checkModelServer(context.Background(), deps, base, "AI tools", "owpengram-llm", "127.0.0.1"); r.Up || r.Note != "loading the model" {
		t.Fatalf("llama-server loading: %+v", r)
	}

	// No /health (Ollama, vLLM): /v1/models answering is enough.
	health.Store(http.StatusNotFound)
	if r := checkModelServer(context.Background(), deps, base, "AI tools", "qwen", "127.0.0.1"); !r.Up || r.Detail != "AI tools · qwen" {
		t.Fatalf("generic server: %+v", r)
	}

	srv.Close()
	if r := checkModelServer(context.Background(), deps, base, "AI tools", "qwen", "127.0.0.1"); r.Up || r.Note != "not answering" {
		t.Fatalf("stopped server: %+v", r)
	}
}

func TestWhisperServerCheck(t *testing.T) {
	var hasHealth atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/health" && hasHealth.Load():
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case r.URL.Path == "/":
			_, _ = w.Write([]byte("<html>whisper.cpp server</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if r := checkWhisperServer(context.Background(), nil, srv.URL); !r.Up {
		t.Fatalf("old whisper-server without /health: %+v", r)
	}
	hasHealth.Store(true)
	if r := checkWhisperServer(context.Background(), nil, srv.URL); !r.Up {
		t.Fatalf("whisper-server with /health: %+v", r)
	}
	srv.Close()
	if r := checkWhisperServer(context.Background(), nil, srv.URL); r.Up {
		t.Fatalf("stopped whisper-server reported up: %+v", r)
	}
}

func TestTranscriptionProbeReadsModelAndPM2PID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "owpengram-whisper"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "owpengram-whisper", "whisper.env"), []byte("WHISPER_BIN=/x/whisper-server\nWHISPER_MODEL_PATH=/home/u/owpengram-whisper/models/ggml-small.bin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".pm2", "pids"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, pid := range map[string]string{"owpengram-whisper-4.pid": "777\n", "owpengram-whisper-extra-5.pid": "888"} {
		if err := os.WriteFile(filepath.Join(home, ".pm2", "pids", name), []byte(pid), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := baseServicesConfig()
	cfg.ASRURL = srv.URL + "/"
	p, ok := transcriptionProbe(cfg)
	if !ok {
		t.Fatal("no transcription row with TELESRV_ASR_URL set")
	}
	r := p.check(context.Background(), probeDeps{Home: home, Getenv: func(string) string { return "" }})
	if !r.Up || r.PID != 777 || r.Detail != "Voice message transcription · whisper.cpp · ggml-small" {
		t.Fatalf("transcription = %+v", r)
	}
}

func TestSMTPCheck(t *testing.T) {
	serve := func(greeting string) (string, func()) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = conn.Write([]byte(greeting))
			buf := make([]byte, 16)
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			_, _ = conn.Read(buf)
		}()
		return ln.Addr().String(), func() { ln.Close(); wg.Wait() }
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	addr, stop := serve("220 mail.example.org ESMTP\r\n")
	if r := smtpCheck(ctx, addr, "127.0.0.1", "starttls"); !r.Up {
		t.Fatalf("greeting 220: %+v", r)
	}
	stop()

	addr, stop = serve("554 go away\r\n")
	if r := smtpCheck(ctx, addr, "127.0.0.1", "starttls"); r.Up || r.Note != "refuses connections" {
		t.Fatalf("greeting 554: %+v", r)
	}
	stop()

	if r := smtpCheck(ctx, addr, "127.0.0.1", "starttls"); r.Up || r.Note != "not answering" {
		t.Fatalf("closed port: %+v", r)
	}
}

func TestServiceMonitorCachesAndRefreshesInBackground(t *testing.T) {
	var calls atomic.Int32
	var up atomic.Bool
	up.Store(true)
	probe := serviceProbe{ID: "x", Name: "X", Detail: "x", check: func(context.Context, probeDeps) probeResult {
		calls.Add(1)
		return probeResult{Up: up.Load()}
	}}
	hidden := serviceProbe{ID: "h", Name: "H", check: func(context.Context, probeDeps) probeResult { return probeResult{Hidden: true} }}
	mon := newServiceMonitor([]serviceProbe{probe, hidden}, probeDeps{})
	var nowMu sync.Mutex
	now := time.Unix(1_000_000, 0)
	mon.now = func() time.Time { nowMu.Lock(); defer nowMu.Unlock(); return now }

	if got := mon.Statuses(); len(got) != 1 || !got[0].Up || got[0].State != serviceRunning || calls.Load() != 1 {
		t.Fatalf("first call: %+v, calls %d", got, calls.Load())
	}
	mon.Statuses()
	if calls.Load() != 1 {
		t.Fatalf("a fresh round was probed again: calls %d", calls.Load())
	}

	up.Store(false)
	nowMu.Lock()
	now = now.Add(serviceStatusTTL)
	nowMu.Unlock()
	// Stale: answered from the cache at once, next round in the background.
	if got := mon.Statuses(); !got[0].Up {
		t.Fatalf("stale call should still return the cached round, got %+v", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := mon.Statuses()
		if !got[0].Up {
			if got[0].Note != "not answering" || got[0].State != serviceDown {
				t.Fatalf("down row without a note: %+v", got[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background round never replaced the cached result")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
}

func TestServiceMonitorNilAndEmpty(t *testing.T) {
	var nilMon *serviceMonitor
	if got := nilMon.Statuses(); got == nil || len(got) != 0 {
		t.Fatalf("nil monitor = %#v, want empty list", got)
	}
	if got := newServiceMonitor(nil, probeDeps{}).Statuses(); got == nil || len(got) != 0 {
		t.Fatalf("empty monitor = %#v, want empty list", got)
	}
}

func TestSpeechModelsRow(t *testing.T) {
	records := []speechmodels.Record{
		{FileName: "a.tzf.gz", DocumentID: 1, Size: 600_000_000},
		{FileName: "b.tzf.gz", DocumentID: 2, Size: 800_000_000},
	}
	cfg := baseServicesConfig()
	cfg.SpeechModelsFetch = true
	probes := speechModelProbesFor(cfg, records)
	if got := strings.Join(probeIDs(probes), ","); got != "speech-models,speech-models-source" {
		t.Fatalf("rows = %q", got)
	}
	if src := probes[1]; !src.Remote || src.Detail != "Where the server downloads the on-device speech models · GitHub (dkaraush/tinyasr)" {
		t.Fatalf("source row = %+v", src)
	}
	stored := map[int64]int64{1: 600_000_000}
	deps := probeDeps{SpeechModels: func(_ context.Context, ids []int64) (map[int64]int64, error) {
		if len(ids) != 2 {
			t.Fatalf("ids = %v", ids)
		}
		return stored, nil
	}}
	r := probes[0].check(context.Background(), deps)
	if r.Up || !r.NotReady || r.Note != "1 missing" ||
		r.Detail != "Served to the apps for offline voice transcription · 1/2 ready · 600 MB of 1.40 GB · from GitHub (dkaraush/tinyasr)" {
		t.Fatalf("partial = %+v", r)
	}
	stored[2] = 800_000_000
	if r := probes[0].check(context.Background(), deps); !r.Up || !strings.Contains(r.Detail, "2/2 ready · 1.40 GB of 1.40 GB") {
		t.Fatalf("complete = %+v", r)
	}
	stored[2] = 5 // a different size is not the pinned file
	if r := probes[0].check(context.Background(), deps); r.Up {
		t.Fatalf("wrong-size blob counted as ready: %+v", r)
	}

	// No download, no directory, nothing stored: the server serves no
	// models, so there is no row; once something is stored there is.
	cfg.SpeechModelsFetch = false
	probes = speechModelProbesFor(cfg, records)
	if len(probes) != 1 {
		t.Fatalf("source row shown with downloading off: %v", probeIDs(probes))
	}
	empty := probeDeps{SpeechModels: func(context.Context, []int64) (map[int64]int64, error) { return nil, nil }}
	if r := probes[0].check(context.Background(), empty); !r.Hidden {
		t.Fatalf("no models and no source: %+v", r)
	}
	if r := probes[0].check(context.Background(), deps); r.Hidden || r.Note != "1 missing, downloading is off" {
		t.Fatalf("stored models with downloading off: %+v", r)
	}

	cfg.SpeechModelsFetch = true
	cfg.SpeechModelsBaseURL = "https://mirror.example.net/models"
	if p := speechModelProbesFor(cfg, records)[1]; p.Detail != "Where the server downloads the on-device speech models · mirror https://mirror.example.net" {
		t.Fatalf("mirror row = %+v", p)
	}
}

func TestNOWPaymentsRow(t *testing.T) {
	var sawKey atomic.Bool
	var status atomic.Value
	status.Store(`{"message":"OK"}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "" {
			sawKey.Store(true)
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v1/status" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(status.Load().(string)))
	}))
	defer srv.Close()

	if r := nowPaymentsStatus(context.Background(), probeDeps{}, false, srv.URL, "unused"); !r.Up {
		t.Fatalf("status OK: %+v", r)
	}
	status.Store(`{"message":"maintenance"}`)
	if r := nowPaymentsStatus(context.Background(), probeDeps{}, true, "unused", srv.URL); r.Up || r.Note != "status is not OK" || !strings.Contains(r.Detail, "NOWPayments sandbox") {
		t.Fatalf("status not OK: %+v", r)
	}
	if sawKey.Load() {
		t.Fatal("the status check sent an API key")
	}

	// Hidden unless NOWPayments is the chosen provider and has a key.
	for _, st := range []cryptoProviderState{{}, {Provider: "nowpayments"}, {Provider: "other", KeySet: true}} {
		deps := probeDeps{CryptoProvider: func(context.Context) (cryptoProviderState, error) { return st, nil }}
		if r := checkNOWPayments(context.Background(), deps); !r.Hidden {
			t.Fatalf("provider %+v: row shown: %+v", st, r)
		}
	}
	failing := probeDeps{CryptoProvider: func(context.Context) (cryptoProviderState, error) {
		return cryptoProviderState{}, errors.New("no table")
	}}
	if r := checkNOWPayments(context.Background(), failing); !r.Hidden {
		t.Fatalf("unreadable settings: row shown: %+v", r)
	}
}

func TestOutboundProbes(t *testing.T) {
	cfg := baseServicesConfig()
	cfg.MapTilesEnabled = true
	cfg.VenueSearchEnabled = true
	cfg.VenueSearchPhotonURL = "https://photon.komoot.io"
	cfg.UpdateCheckEnabled = true
	probes := outboundProbes(cfg)
	want := map[string]string{
		"map-tiles":     "Map tiles for location messages · OpenStreetMap · tile.openstreetmap.org",
		"places":        "Nearby places and place search · Photon / Overpass · photon.komoot.io",
		"release-check": "Looks for new server releases · GitHub · api.github.com",
	}
	if len(probes) != len(want) {
		t.Fatalf("rows = %v", probeIDs(probes))
	}
	for _, p := range probes {
		if want[p.ID] != p.Detail || !p.Remote {
			t.Fatalf("row %s = %+v", p.ID, p)
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	up := "http://" + ln.Addr().String() + "/{ip}"
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	down := "http://" + closedLn.Addr().String() + "/?q={ip}"
	closedLn.Close()
	defer ln.Close()
	p, ok := hostsProbe("geoip", "IP geolocation", "Country of each session", []string{up, down, up})
	if !ok || p.Remote {
		t.Fatalf("geoip row = %+v, %v", p, ok)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if r := p.check(ctx, probeDeps{}); r.Up || r.Note != closedLn.Addr().String()+" not answering" {
		t.Fatalf("one host down: %+v", r)
	}
	if _, ok := hostsProbe("x", "X", "x", []string{"", "not a url"}); ok {
		t.Fatal("row built without a usable URL")
	}
}

func TestServiceMonitorKeepsSlowExternalChecks(t *testing.T) {
	var calls atomic.Int32
	probe := serviceProbe{ID: "api", Name: "API", Remote: true, Every: time.Minute, check: func(context.Context, probeDeps) probeResult {
		calls.Add(1)
		return probeResult{Up: true}
	}}
	mon := newServiceMonitor([]serviceProbe{probe}, probeDeps{})
	now := time.Unix(2_000_000, 0)
	mon.now = func() time.Time { return now }
	if got := mon.round(); got[0].State != serviceReachable {
		t.Fatalf("remote up row state = %q", got[0].State)
	}
	now = now.Add(30 * time.Second)
	mon.round()
	if calls.Load() != 1 {
		t.Fatalf("API asked again within Every: %d calls", calls.Load())
	}
	now = now.Add(31 * time.Second)
	mon.round()
	if calls.Load() != 2 {
		t.Fatalf("API not asked again after Every: %d calls", calls.Load())
	}
}
