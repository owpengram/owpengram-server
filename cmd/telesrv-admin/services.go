package main

// services.go adds the rows below Server / Admin panel / Supervisor on the
// Server Settings "Processes" card: everything else this server runs or
// depends on -- the database, a self-hosted AI model server, the voice
// transcription server, outgoing mail, object storage, the Bot API gateway.
// A service appears only when the .env enables and configures it; a disabled
// feature has no row at all.
//
// Each row is a quick, bounded check made from this admin process (an HTTP
// health request, a TCP or SMTP greeting, a database ping), run for all rows
// at once under one short deadline and cached, so the page's 4-second poll
// never waits on a slow service and never hammers one. Nothing here sends a
// credential anywhere or puts one in the response: the probes keep only
// hosts, ports and model names.

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"telesrv/internal/config"
)

const (
	// serviceStatusTTL is how long one round of checks is shown before the
	// next request starts a new round in the background.
	serviceStatusTTL = 10 * time.Second
	// serviceCheckTimeout bounds one whole round: every check runs in
	// parallel under this deadline.
	serviceCheckTimeout = 1500 * time.Millisecond
	// serviceBodyLimit caps what a health check reads from a response;
	// llama-server's /props carries the chat template, a few KB.
	serviceBodyLimit = 256 << 10
)

// Values of serviceStatus.State.
const (
	serviceRunning   = "running"   // ours, answers
	serviceReachable = "reachable" // someone else's, answers
	serviceDown      = "down"
	// serviceNotReady: the service is there but cannot do its job yet
	// (speech models still missing).
	serviceNotReady = "not_ready"
)

// serviceStatus is one row of the card.
type serviceStatus struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	Up     bool   `json:"up"`
	// State is serviceRunning, serviceReachable, serviceDown or
	// serviceNotReady; Up is true for the first two.
	State string `json:"state"`
	// Remote marks a third-party service (another host, someone else's
	// API): the panel can only say it answers ("Reachable"). The UI lists
	// these under "External services".
	Remote bool   `json:"remote"`
	PID    int    `json:"pid,omitempty"`
	Note   string `json:"note,omitempty"`
}

// probeDeps is what checks need from the running panel.
type probeDeps struct {
	Ping func(context.Context) error
	HTTP *http.Client
	// Home is where pm2's pid files and the deploy/ installers' settings
	// files are looked up ("" = os.UserHomeDir).
	Home string
	// Getenv reads PM2_HOME / WHISPER_HOME (nil = os.Getenv).
	Getenv func(string) string
	// SpeechModels returns, of the given system document ids, the stored
	// ones with their size (document and blob both stored, same size).
	SpeechModels func(ctx context.Context, ids []int64) (map[int64]int64, error)
	// CryptoProvider reads the crypto payment provider settings the admin
	// panel saved: the chosen provider, whether an API key is stored (never
	// the key) and the sandbox switch.
	CryptoProvider func(ctx context.Context) (cryptoProviderState, error)
}

type cryptoProviderState struct {
	Provider string
	KeySet   bool
	Sandbox  bool
}

func (d probeDeps) home() string {
	if d.Home != "" {
		return d.Home
	}
	h, _ := os.UserHomeDir()
	return h
}

func (d probeDeps) getenv(key string) string {
	if d.Getenv != nil {
		return d.Getenv(key)
	}
	return os.Getenv(key)
}

type probeResult struct {
	Up   bool
	Note string
	PID  int
	// NotReady: down because it is not done yet rather than broken.
	NotReady bool
	// Hidden drops the row: what the database says turns the service off
	// (crypto payments with no provider chosen, no speech models at all).
	Hidden bool
	// Detail, when set, replaces the probe's static detail -- e.g. once the
	// model server has said which model it serves.
	Detail string
}

type serviceProbe struct {
	ID     string
	Name   string
	Detail string
	Remote bool
	// Every, when set, keeps a result this long across rounds -- for HTTP
	// requests to someone else's API, which should not be asked every
	// round.
	Every time.Duration
	check func(context.Context, probeDeps) probeResult
}

// --- which services this server has ---------------------------------------

// buildServiceProbes turns the loaded configuration into the list of rows.
// The closures keep hosts, ports and names only, never a password, key or
// full DSN.
func buildServiceProbes(cfg config.Config, repoRoot string) []serviceProbe {
	out := []serviceProbe{databaseProbe(cfg, repoRoot)}
	out = append(out, aiProbes(cfg)...)
	if p, ok := transcriptionProbe(cfg); ok {
		out = append(out, p)
	}
	out = append(out, deliveryProbes(cfg)...)
	if p, ok := objectStorageProbe(cfg); ok {
		out = append(out, p)
	}
	if p, ok := botAPIProbe(cfg); ok {
		out = append(out, p)
	}
	out = append(out, speechModelProbes(cfg)...)
	out = append(out, cryptoPaymentsProbe())
	out = append(out, outboundProbes(cfg)...)
	return out
}

func databaseProbe(cfg config.Config, repoRoot string) serviceProbe {
	if cfg.PostgresMode == config.PostgresModeEmbedded {
		dir := cfg.EmbeddedPostgresDataDir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(repoRoot, dir)
		}
		pidFile := filepath.Join(dir, "data", "postmaster.pid")
		return serviceProbe{
			ID:     "database",
			Name:   "Database",
			Detail: fmt.Sprintf("Built-in PostgreSQL · 127.0.0.1:%d", cfg.EmbeddedPostgresPort),
			check: func(ctx context.Context, deps probeDeps) probeResult {
				r := pingDatabase(ctx, deps)
				if r.Up {
					r.PID = readPostmasterPID(pidFile)
				}
				return r
			},
		}
	}
	detail := "External PostgreSQL"
	remote := false
	if host, port, ok := postgresAddress(cfg.PostgresDSN); ok {
		detail += " · " + net.JoinHostPort(host, port)
		remote = !strings.HasPrefix(host, "/") && !isLocalHost(host)
	}
	return serviceProbe{ID: "database", Name: "Database", Detail: detail, Remote: remote, check: pingDatabase}
}

// postgresAddress is the DSN's host and port, without user, password or
// database name.
func postgresAddress(dsn string) (string, string, bool) {
	pc, err := pgconn.ParseConfig(dsn)
	if err != nil || pc.Host == "" {
		return "", "", false
	}
	return pc.Host, strconv.Itoa(int(pc.Port)), true
}

func pingDatabase(ctx context.Context, deps probeDeps) probeResult {
	if deps.Ping == nil {
		return probeResult{Note: "not connected"}
	}
	if err := deps.Ping(ctx); err != nil {
		return probeResult{Note: "not answering"}
	}
	return probeResult{Up: true}
}

// readPostmasterPID reads the PID PostgreSQL writes on the first line of
// postmaster.pid; 0 when unknown.
func readPostmasterPID(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(data), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// aiProbes: one row per remote AI provider the server actually uses, the
// same selection cmd/telesrv makes -- the built-in "local" provider is no
// separate service, a provider with no key that is not self-hosted is
// skipped by the server too, and a provider counts only while AI tools or
// translation (with its TELESRV_TRANSLATION_PROVIDERS filter) use it.
func aiProbes(cfg config.Config) []serviceProbe {
	selected := map[string]bool{}
	for _, name := range cfg.TranslationProviders {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			selected[name] = true
		}
	}
	var out []serviceProbe
	for _, pc := range cfg.AIProviders {
		vendor, defaultBase, defaultModel, ok := aiProviderKind(pc.Kind)
		if !ok {
			continue
		}
		selfHosted := (pc.Kind == "openai_chat" || pc.Kind == "openai_responses") && strings.TrimSpace(pc.BaseURL) != ""
		if strings.TrimSpace(pc.APIKey) == "" && !selfHosted {
			continue
		}
		var uses []string
		if cfg.AIEnabled {
			uses = append(uses, "AI tools")
		}
		if cfg.TranslationEnabled && (len(selected) == 0 || selected[strings.ToLower(pc.Name)]) {
			uses = append(uses, "translation")
		}
		if len(uses) == 0 {
			continue
		}
		base := strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/")
		if base == "" {
			base = defaultBase
		}
		model := strings.TrimSpace(pc.Model)
		if model == "" {
			model = defaultModel
		}
		usesText := strings.Join(uses, ", ")
		usesText = strings.ToUpper(usesText[:1]) + usesText[1:]
		id := "ai:" + pc.Name
		u, err := url.Parse(base)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			out = append(out, serviceProbe{
				ID: id, Name: "AI", Detail: usesText,
				check: func(context.Context, probeDeps) probeResult {
					return probeResult{Note: "invalid base URL"}
				},
			})
			continue
		}
		if isLocalHost(u.Hostname()) {
			out = append(out, serviceProbe{
				ID:     id,
				Name:   "AI model server",
				Detail: usesText + " · " + model,
				check: func(ctx context.Context, deps probeDeps) probeResult {
					return checkModelServer(ctx, deps, base, usesText, model, u.Hostname())
				},
			})
			continue
		}
		if pc.BaseURL != "" {
			vendor = u.Hostname()
		}
		addr := hostPortFromURL(u)
		out = append(out, serviceProbe{
			ID:     id,
			Name:   "AI provider",
			Detail: usesText + " · " + model + " · " + vendor,
			Remote: true,
			check: func(ctx context.Context, _ probeDeps) probeResult {
				return dialCheck(ctx, addr)
			},
		})
	}
	if len(out) > 1 {
		for i := range out {
			out[i].Name += " (" + strings.TrimPrefix(out[i].ID, "ai:") + ")"
		}
	}
	return out
}

// aiProviderKind mirrors internal/app/ai's kinds and defaults.
func aiProviderKind(kind string) (vendor, defaultBase, defaultModel string, ok bool) {
	switch kind {
	case "openai_responses", "openai_chat":
		return "OpenAI", "https://api.openai.com/v1", "gpt-4.1-mini", true
	case "gemini":
		return "Gemini", "https://generativelanguage.googleapis.com/v1beta", "gemini-2.5-flash", true
	case "anthropic":
		return "Anthropic", "https://api.anthropic.com/v1", "claude-3-5-haiku-latest", true
	}
	return "", "", "", false
}

// checkModelServer checks a self-hosted OpenAI-compatible server.
// llama-server answers /health (200 ready, 503 still loading the model) and
// tells its model file in /props; anything else (Ollama, vLLM) is up when
// {base}/models answers.
func checkModelServer(ctx context.Context, deps probeDeps, base, uses, model, host string) probeResult {
	root := strings.TrimSuffix(base, "/v1")
	code, _, err := httpGet(ctx, deps.HTTP, root+"/health")
	if err != nil {
		return probeResult{Note: "not answering"}
	}
	engine := ""
	switch {
	case code == http.StatusServiceUnavailable:
		return probeResult{Note: "loading the model"}
	case code/100 == 2:
		if name := llamaModelName(ctx, deps.HTTP, root); name != "" {
			model, engine = name, "llama.cpp"
		}
	default:
		code, _, err = httpGet(ctx, deps.HTTP, base+"/models")
		if err != nil {
			return probeResult{Note: "not answering"}
		}
		if code/100 != 2 {
			return probeResult{Note: fmt.Sprintf("HTTP %d", code)}
		}
	}
	detail := uses + " · " + model
	if engine != "" {
		detail += " · " + engine
	}
	r := probeResult{Up: true, Detail: detail}
	if isLoopbackHost(host) {
		r.PID = pm2PID(deps, "owpengram-llm")
	}
	return r
}

// llamaModelName is the served model file's name from llama-server's
// /props ("gemma-4-E4B-it-Q4_K_M" for .../gemma-4-E4B-it-Q4_K_M.gguf).
func llamaModelName(ctx context.Context, client *http.Client, root string) string {
	code, body, err := httpGet(ctx, client, root+"/props")
	if err != nil || code/100 != 2 {
		return ""
	}
	var props struct {
		ModelPath string `json:"model_path"`
	}
	if json.Unmarshal(body, &props) != nil {
		return ""
	}
	return modelFileName(props.ModelPath, ".gguf")
}

func modelFileName(path, ext string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	// Either separator: the model server may not share this OS.
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	return strings.TrimSuffix(path, ext)
}

// transcriptionProbe: whisper.cpp's whisper-server behind TELESRV_ASR_URL.
func transcriptionProbe(cfg config.Config) (serviceProbe, bool) {
	base := strings.TrimRight(strings.TrimSpace(cfg.ASRURL), "/")
	if base == "" {
		return serviceProbe{}, false
	}
	const detail = "Voice message transcription · whisper.cpp"
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return serviceProbe{ID: "transcription", Name: "Voice transcription", Detail: detail,
			check: func(context.Context, probeDeps) probeResult { return probeResult{Note: "invalid URL"} }}, true
	}
	host := u.Hostname()
	return serviceProbe{
		ID:     "transcription",
		Name:   "Voice transcription",
		Detail: detail,
		Remote: !isLocalHost(host),
		check: func(ctx context.Context, deps probeDeps) probeResult {
			r := checkWhisperServer(ctx, deps.HTTP, base)
			if r.Up && isLoopbackHost(host) {
				if model := whisperModelName(deps); model != "" {
					r.Detail = detail + " · " + model
				}
				r.PID = pm2PID(deps, "owpengram-whisper")
			}
			return r
		},
	}, true
}

// checkWhisperServer: newer whisper-server builds answer /health (200 ready,
// 503 loading); older ones only serve their page at /, which is enough to
// know the process is listening.
func checkWhisperServer(ctx context.Context, client *http.Client, base string) probeResult {
	code, _, err := httpGet(ctx, client, base+"/health")
	if err != nil {
		return probeResult{Note: "not answering"}
	}
	switch {
	case code/100 == 2:
		return probeResult{Up: true}
	case code == http.StatusServiceUnavailable:
		return probeResult{Note: "loading the model"}
	case code >= 500:
		return probeResult{Note: fmt.Sprintf("HTTP %d", code)}
	}
	code, _, err = httpGet(ctx, client, base+"/")
	if err != nil {
		return probeResult{Note: "not answering"}
	}
	if code >= 500 {
		return probeResult{Note: fmt.Sprintf("HTTP %d", code)}
	}
	return probeResult{Up: true}
}

// whisperModelName reads WHISPER_MODEL_PATH from the whisper.env that
// deploy/whisper/install.sh writes ("ggml-small" for .../ggml-small.bin).
func whisperModelName(deps probeDeps) string {
	dir := deps.getenv("WHISPER_HOME")
	if dir == "" {
		home := deps.home()
		if home == "" {
			return ""
		}
		dir = filepath.Join(home, "owpengram-whisper")
	}
	data, err := os.ReadFile(filepath.Join(dir, "whisper.env"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "WHISPER_MODEL_PATH="); ok {
			return modelFileName(strings.Trim(strings.TrimSpace(v), `"'`), ".bin")
		}
	}
	return ""
}

// pm2PID is the PID pm2 recorded for a process started under name (the
// deploy/llm and deploy/whisper installers name theirs owpengram-llm and
// owpengram-whisper); 0 when pm2 does not run it.
func pm2PID(deps probeDeps, name string) int {
	dir := deps.getenv("PM2_HOME")
	if dir == "" {
		home := deps.home()
		if home == "" {
			return 0
		}
		dir = filepath.Join(home, ".pm2")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "pids", name+"-*.pid"))
	type pidFile struct {
		pid int
		mod time.Time
	}
	var files []pidFile
	for _, m := range matches {
		// "owpengram-llm-3.pid" but not "owpengram-llm-extra-3.pid".
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), name+"-"), ".pid")
		if _, err := strconv.Atoi(id); err != nil {
			continue
		}
		info, err := os.Stat(m)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
			files = append(files, pidFile{pid, info.ModTime()})
		}
	}
	if len(files) == 0 {
		return 0
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	return files[0].pid
}

// deliveryProbes: where login codes go out -- SMTP for email codes, or the
// OTP webhook for phone and/or email codes -- only while a code flow that
// uses it is on, exactly as cmd/telesrv wires the senders.
func deliveryProbes(cfg config.Config) []serviceProbe {
	var out []serviceProbe
	emailOn := cfg.LoginEmailEnable || cfg.EmailSignupEnable
	if emailOn && cfg.EmailCodeDeliveryProvider != "webhook" {
		host := strings.TrimSpace(cfg.SMTPHost)
		if host == "" {
			out = append(out, serviceProbe{ID: "mail", Name: "Email", Detail: "Login codes by email · SMTP",
				check: func(context.Context, probeDeps) probeResult {
					return probeResult{Note: "TELESRV_SMTP_HOST is not set"}
				}})
		} else {
			addr := net.JoinHostPort(host, strconv.Itoa(cfg.SMTPPort))
			mode := cfg.SMTPTLSMode
			out = append(out, serviceProbe{
				ID:     "mail",
				Name:   "Email",
				Detail: "Login codes by email · SMTP " + addr,
				Remote: !isLocalHost(host),
				check: func(ctx context.Context, _ probeDeps) probeResult {
					return smtpCheck(ctx, addr, host, mode)
				},
			})
		}
	}
	phoneWebhook := cfg.PhoneCodeDeliveryProvider == "webhook"
	emailWebhook := emailOn && cfg.EmailCodeDeliveryProvider == "webhook"
	if phoneWebhook || emailWebhook {
		what := "Phone login codes"
		switch {
		case phoneWebhook && emailWebhook:
			what = "Phone and email login codes"
		case emailWebhook:
			what = "Email login codes"
		}
		u, err := url.Parse(strings.TrimSpace(cfg.OTPWebhookURL))
		if err != nil || u.Host == "" {
			out = append(out, serviceProbe{ID: "otp-webhook", Name: "Login code webhook", Detail: what,
				check: func(context.Context, probeDeps) probeResult {
					return probeResult{Note: "TELESRV_OTP_WEBHOOK_URL is not set"}
				}})
		} else {
			// Scheme and host only: a webhook URL's path or query can carry
			// a token.
			addr := hostPortFromURL(u)
			out = append(out, serviceProbe{
				ID:     "otp-webhook",
				Name:   "Login code webhook",
				Detail: what + " · " + u.Scheme + "://" + u.Host,
				Remote: !isLocalHost(u.Hostname()),
				check: func(ctx context.Context, _ probeDeps) probeResult {
					return dialCheck(ctx, addr)
				},
			})
		}
	}
	return out
}

// smtpCheck connects the way internal/otpdelivery/smtp does (implicit TLS
// for "tls") and waits for the 220 greeting, then says QUIT. No login.
func smtpCheck(ctx context.Context, addr, host, mode string) probeResult {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return probeResult{Note: "not answering"}
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if strings.EqualFold(strings.TrimSpace(mode), "tls") {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return probeResult{Note: "TLS handshake failed"}
		}
		conn = tlsConn
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return probeResult{Note: "no greeting"}
	}
	if !strings.HasPrefix(line, "220") {
		return probeResult{Note: "refuses connections"}
	}
	_, _ = conn.Write([]byte("QUIT\r\n"))
	return probeResult{Up: true}
}

// objectStorageProbe: the S3-compatible media backend, when chosen.
func objectStorageProbe(cfg config.Config) (serviceProbe, bool) {
	if !strings.EqualFold(strings.TrimSpace(cfg.BlobBackendKind), "s3") {
		return serviceProbe{}, false
	}
	endpoint := strings.TrimSpace(cfg.S3Endpoint)
	addr := endpoint
	if _, _, err := net.SplitHostPort(endpoint); err != nil {
		port := "80"
		if cfg.S3UseSSL {
			port = "443"
		}
		addr = net.JoinHostPort(endpoint, port)
	}
	host, _, _ := net.SplitHostPort(addr)
	return serviceProbe{
		ID:     "object-storage",
		Name:   "Object storage",
		Detail: "Media files · S3 " + endpoint + " · bucket " + cfg.S3Bucket,
		Remote: !isLocalHost(host),
		check: func(ctx context.Context, _ probeDeps) probeResult {
			if endpoint == "" {
				return probeResult{Note: "TELESRV_S3_ENDPOINT is not set"}
			}
			return dialCheck(ctx, addr)
		},
	}, true
}

// botAPIProbe: the HTTP Bot API gateway owpengram-server opens on
// TELESRV_BOT_API_ADDR.
func botAPIProbe(cfg config.Config) (serviceProbe, bool) {
	listen := strings.TrimSpace(cfg.BotAPIAddr)
	if listen == "" {
		return serviceProbe{}, false
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return serviceProbe{ID: "bot-api", Name: "Bot API", Detail: "HTTP API for bots",
			check: func(context.Context, probeDeps) probeResult { return probeResult{Note: "invalid address"} }}, true
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, port)
	shown := listen
	if public := strings.TrimSpace(cfg.BotAPIPublicURL); public != "" {
		if u, err := url.Parse(public); err == nil && u.Host != "" {
			shown = u.Scheme + "://" + u.Host
		}
	}
	return serviceProbe{
		ID:     "bot-api",
		Name:   "Bot API",
		Detail: "HTTP API for bots · " + shown,
		check: func(ctx context.Context, _ probeDeps) probeResult {
			return dialCheck(ctx, addr)
		},
	}, true
}

// --- check helpers --------------------------------------------------------

func dialCheck(ctx context.Context, addr string) probeResult {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return probeResult{Note: "not answering"}
	}
	_ = conn.Close()
	return probeResult{Up: true}
}

func httpGet(ctx context.Context, client *http.Client, rawURL string) (int, []byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, serviceBodyLimit))
	if err != nil {
		return resp.StatusCode, nil, nil
	}
	return resp.StatusCode, body, nil
}

func hostPortFromURL(u *url.URL) string {
	if u.Port() != "" {
		return u.Host
	}
	port := "80"
	if u.Scheme == "https" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// isLocalHost: this machine or the private network, i.e. a service the
// operator runs rather than an outside provider.
func isLocalHost(host string) bool {
	if isLoopbackHost(host) {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// --- the cached monitor ---------------------------------------------------

// serviceMonitor runs the probes and keeps the last round. The first request
// waits for one round (at most serviceCheckTimeout); after that a request
// always answers from the cache at once and, when the round is older than
// serviceStatusTTL, starts the next one in the background.
type serviceMonitor struct {
	probes []serviceProbe
	deps   probeDeps
	now    func() time.Time

	mu         sync.Mutex
	results    []serviceStatus
	checkedAt  time.Time
	refreshing bool
	// kept holds results of probes with Every set, by probe id.
	kept map[string]keptResult
	// firstRound serializes the blocking first round, so concurrent first
	// requests share it instead of each probing.
	firstRound sync.Mutex
}

type keptResult struct {
	result probeResult
	at     time.Time
}

func newServiceMonitor(probes []serviceProbe, deps probeDeps) *serviceMonitor {
	if deps.HTTP == nil {
		deps.HTTP = &http.Client{
			Timeout: serviceCheckTimeout,
			// Never follow a redirect off to somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     &http.Transport{Proxy: nil, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second},
		}
	}
	return &serviceMonitor{probes: probes, deps: deps, now: time.Now, kept: map[string]keptResult{}}
}

func (m *serviceMonitor) Statuses() []serviceStatus {
	if m == nil || len(m.probes) == 0 {
		return []serviceStatus{}
	}
	m.mu.Lock()
	results := m.results
	if results != nil && !m.refreshing && m.now().Sub(m.checkedAt) >= serviceStatusTTL {
		m.refreshing = true
		go m.round()
	}
	m.mu.Unlock()
	if results != nil {
		return results
	}
	m.firstRound.Lock()
	defer m.firstRound.Unlock()
	m.mu.Lock()
	results = m.results
	m.mu.Unlock()
	if results != nil {
		return results
	}
	return m.round()
}

func (m *serviceMonitor) round() []serviceStatus {
	ctx, cancel := context.WithTimeout(context.Background(), serviceCheckTimeout)
	defer cancel()
	start := m.now()
	m.mu.Lock()
	kept := make(map[string]keptResult, len(m.kept))
	for id, k := range m.kept {
		kept[id] = k
	}
	m.mu.Unlock()

	results := make([]probeResult, len(m.probes))
	fresh := make([]bool, len(m.probes))
	var wg sync.WaitGroup
	for i, p := range m.probes {
		if k, ok := kept[p.ID]; ok && p.Every > 0 && start.Sub(k.at) < p.Every {
			results[i] = k.result
			continue
		}
		fresh[i] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = p.check(ctx, m.deps)
		}()
	}
	wg.Wait()

	out := make([]serviceStatus, 0, len(m.probes))
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, p := range m.probes {
		r := results[i]
		if fresh[i] && p.Every > 0 {
			m.kept[p.ID] = keptResult{result: r, at: start}
		}
		if r.Hidden {
			continue
		}
		row := serviceStatus{ID: p.ID, Name: p.Name, Detail: p.Detail, Up: r.Up, Remote: p.Remote, PID: r.PID, Note: r.Note}
		if r.Detail != "" {
			row.Detail = r.Detail
		}
		switch {
		case r.Up && p.Remote:
			row.State = serviceReachable
		case r.Up:
			row.State = serviceRunning
		case r.NotReady:
			row.State = serviceNotReady
		default:
			row.State = serviceDown
		}
		if !r.Up && row.Note == "" {
			row.Note = "not answering"
		}
		out = append(out, row)
	}
	m.results = out
	m.checkedAt = m.now()
	m.refreshing = false
	return out
}

// ping is the database check for the Processes card; nil without a pool.
func (r *readStore) ping() func(context.Context) error {
	if r == nil || r.pool == nil {
		return nil
	}
	return r.pool.Ping
}
