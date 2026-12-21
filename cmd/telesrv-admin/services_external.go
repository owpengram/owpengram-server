package main

// services_external.go: the rows for what the server takes from or serves
// on behalf of someone else -- the on-device speech models and where they
// are downloaded from, the crypto payment provider, and the outside APIs
// behind map tiles, places search, IP geolocation and update checks.
//
// Every check here is read-only and carries no credential: a TCP connect to
// the host, or for NOWPayments its documented key-less GET /v1/status.
// Nothing creates an invoice, signs or moves money, and no token or key
// (Mapbox token, geolocation key in an endpoint template, the NOWPayments
// API key) is sent anywhere or shown -- rows carry host names only.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/config"
	"telesrv/internal/domain"
	"telesrv/internal/maptiles"
	"telesrv/internal/seed/speechmodels"
	"telesrv/internal/updatecheck"
)

// externalAPIEvery is how often an HTTP request goes to someone else's API
// (NOWPayments' status) while the page is open.
const externalAPIEvery = time.Minute

// --- on-device speech models ----------------------------------------------

// speechModelProbes: the models messages.getTranscriptionModels hands out
// (internal/seed/speechmodels, stored by files.Service.SeedSpeechModels) and,
// while the server may download them, the host they come from.
func speechModelProbes(cfg config.Config) []serviceProbe {
	return speechModelProbesFor(cfg, speechmodels.Records)
}

func speechModelProbesFor(cfg config.Config, records []speechmodels.Record) []serviceProbe {
	base := strings.TrimSpace(cfg.SpeechModelsBaseURL)
	source := "GitHub (dkaraush/tinyasr)"
	if base == "" {
		base = speechmodels.DefaultBaseURL
	}
	u, err := url.Parse(base)
	host := ""
	if err == nil && u.Host != "" {
		host = u.Host
		if cfg.SpeechModelsBaseURL != "" {
			source = "mirror " + u.Scheme + "://" + u.Host
		}
	}
	fetch := cfg.SpeechModelsFetch
	haveSource := fetch || strings.TrimSpace(cfg.SpeechModelsDir) != ""
	from := source
	if !fetch {
		from = "TELESRV_SPEECH_MODELS_DIR"
	}
	out := []serviceProbe{{
		ID:     "speech-models",
		Name:   "On-device speech models",
		Detail: "Served to the apps for offline voice transcription",
		check: func(ctx context.Context, deps probeDeps) probeResult {
			return checkSpeechModels(ctx, deps, records, haveSource, fetch, from)
		},
	}}
	if fetch && host != "" {
		addr := hostPortFromURL(u)
		out = append(out, serviceProbe{
			ID:     "speech-models-source",
			Name:   "Speech models source",
			Detail: "Where the server downloads the on-device speech models · " + source,
			Remote: !isLocalHost(u.Hostname()),
			check: func(ctx context.Context, _ probeDeps) probeResult {
				return dialCheck(ctx, addr)
			},
		})
	}
	return out
}

func checkSpeechModels(ctx context.Context, deps probeDeps, records []speechmodels.Record, haveSource, fetch bool, from string) probeResult {
	if deps.SpeechModels == nil || len(records) == 0 {
		return probeResult{Hidden: true}
	}
	ids := make([]int64, 0, len(records))
	for _, r := range records {
		ids = append(ids, r.DocumentID)
	}
	stored, err := deps.SpeechModels(ctx, ids)
	if err != nil {
		return probeResult{Note: "database not answering"}
	}
	ready := 0
	var readyBytes, totalBytes int64
	for _, r := range records {
		totalBytes += r.Size
		if size, ok := stored[r.DocumentID]; ok && size == r.Size {
			ready++
			readyBytes += r.Size
		}
	}
	// Nothing to download from and nothing stored: the server lists no
	// models, so there is no service to show.
	if !haveSource && ready == 0 {
		return probeResult{Hidden: true}
	}
	detail := fmt.Sprintf("Served to the apps for offline voice transcription · %d/%d ready · %s of %s · from %s",
		ready, len(records), formatGB(readyBytes), formatGB(totalBytes), from)
	if ready == len(records) {
		return probeResult{Up: true, Detail: detail}
	}
	note := fmt.Sprintf("%d missing", len(records)-ready)
	if !fetch {
		note += ", downloading is off"
	}
	return probeResult{NotReady: true, Note: note, Detail: detail}
}

func formatGB(n int64) string {
	if n < 1e9 {
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%.2f GB", float64(n)/1e9)
}

// --- crypto payments --------------------------------------------------------

// cryptoPaymentsProbe: the NOWPayments payment provider, while it is enabled
// in Economy > Payments and holds an API key. Its health is the API's own
// documented status call, GET /v1/status, which takes no key; nothing else
// is ever called.
func cryptoPaymentsProbe() serviceProbe {
	return serviceProbe{
		ID:     "crypto-payments",
		Name:   "NOWPayments",
		Detail: "Payment provider · NOWPayments",
		Remote: true,
		Every:  externalAPIEvery,
		check:  checkNOWPayments,
	}
}

func checkNOWPayments(ctx context.Context, deps probeDeps) probeResult {
	if deps.CryptoProvider == nil {
		return probeResult{Hidden: true}
	}
	st, err := deps.CryptoProvider(ctx)
	if err != nil || !domain.CryptoProviderEnabled(st.Provider, domain.CryptoProviderNowPayments) || !st.KeySet {
		return probeResult{Hidden: true}
	}
	return nowPaymentsStatus(ctx, deps, st.Sandbox, nowpayments.ProductionBaseURL, nowpayments.SandboxBaseURL)
}

func nowPaymentsStatus(ctx context.Context, deps probeDeps, sandbox bool, production, sandboxBase string) probeResult {
	base := production
	label := "NOWPayments"
	if sandbox {
		base, label = sandboxBase, "NOWPayments sandbox"
	}
	detail := "Payment provider · " + label
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		detail += " " + u.Host
	}
	code, body, err := httpGet(ctx, deps.HTTP, strings.TrimRight(base, "/")+"/v1/status")
	if err != nil {
		return probeResult{Note: "not answering", Detail: detail}
	}
	if code != 200 {
		return probeResult{Note: fmt.Sprintf("HTTP %d", code), Detail: detail}
	}
	var out struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &out) != nil || !strings.EqualFold(strings.TrimSpace(out.Message), "OK") {
		return probeResult{Note: "status is not OK", Detail: detail}
	}
	return probeResult{Up: true, Detail: detail}
}

// --- outside APIs from the .env -------------------------------------------

func outboundProbes(cfg config.Config) []serviceProbe {
	var out []serviceProbe
	add := func(p serviceProbe, ok bool) {
		if ok {
			out = append(out, p)
		}
	}
	if cfg.MapTilesEnabled {
		upstream := strings.TrimSpace(cfg.MapTileUpstream)
		if upstream == "" {
			upstream = maptiles.DefaultUpstream
		}
		label := "Map tiles for location messages"
		if upstream == maptiles.DefaultUpstream {
			label += " · OpenStreetMap"
		}
		add(hostsProbe("map-tiles", "Map tiles", label, []string{upstream}))
	}
	if strings.TrimSpace(cfg.MapboxToken) != "" {
		add(hostsProbe("mapbox", "Map previews", "Location previews · Mapbox", []string{"https://api.mapbox.com"}))
	}
	if cfg.VenueSearchEnabled {
		add(hostsProbe("places", "Places search", "Nearby places and place search · Photon / Overpass",
			[]string{cfg.VenueSearchPhotonURL, cfg.VenueSearchOverpassURL}))
	}
	if len(cfg.GeoIPEndpoints) > 0 {
		add(hostsProbe("geoip", "IP geolocation", "Country of each session", cfg.GeoIPEndpoints))
	}
	if strings.TrimSpace(cfg.UpdateServiceURL) != "" {
		add(hostsProbe("update-service", "App update service", "Resolves client app updates", []string{cfg.UpdateServiceURL}))
	}
	if cfg.UpdateCheckEnabled {
		add(hostsProbe("release-check", "Release check", "Looks for new server releases · GitHub", []string{updatecheck.DefaultURL}))
	}
	return out
}

// hostsProbe is a row for one or more URLs (or URL templates such as a
// tile or geolocation endpoint): it shows their hosts only -- a template's
// path or query can hold a key -- and is up when every host accepts a TCP
// connection.
func hostsProbe(id, name, detail string, rawURLs []string) (serviceProbe, bool) {
	var addrs, hosts []string
	seen := map[string]bool{}
	remote := false
	for _, raw := range rawURLs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		addr := hostPortFromURL(u)
		if seen[addr] {
			continue
		}
		seen[addr] = true
		addrs = append(addrs, addr)
		hosts = append(hosts, u.Host)
		remote = remote || !isLocalHost(u.Hostname())
	}
	if len(addrs) == 0 {
		return serviceProbe{}, false
	}
	return serviceProbe{
		ID:     id,
		Name:   name,
		Detail: detail + " · " + strings.Join(hosts, ", "),
		Remote: remote,
		check: func(ctx context.Context, _ probeDeps) probeResult {
			var down []string
			for i, addr := range addrs {
				if !dialCheck(ctx, addr).Up {
					down = append(down, hosts[i])
				}
			}
			if len(down) == 0 {
				return probeResult{Up: true}
			}
			if len(addrs) == 1 {
				return probeResult{Note: "not answering"}
			}
			return probeResult{Note: strings.Join(down, ", ") + " not answering"}
		},
	}, true
}

// --- database reads ---------------------------------------------------------

// speechModels reports which speech model documents are stored the way
// files.Service.SpeechModelSeeded checks it: the document and its blob
// ("doc:<id>") both there with the same size.
func (r *readStore) speechModels() func(context.Context, []int64) (map[int64]int64, error) {
	if r == nil || r.pool == nil {
		return nil
	}
	return func(ctx context.Context, ids []int64) (map[int64]int64, error) {
		rows, err := r.pool.Query(ctx, `
SELECT d.id, d.size::bigint
FROM documents d
JOIN file_blobs b ON b.location_key = 'doc:' || d.id::text AND b.size = d.size
WHERE d.id = ANY($1::bigint[])`, ids)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := make(map[int64]int64, len(ids))
		for rows.Next() {
			var id, size int64
			if err := rows.Scan(&id, &size); err != nil {
				return nil, err
			}
			out[id] = size
		}
		return out, rows.Err()
	}
}

// cryptoProvider reads the provider choice from cryptopay_provider_settings
// -- whether a key is stored, never the sealed key itself.
func (r *readStore) cryptoProvider() func(context.Context) (cryptoProviderState, error) {
	if r == nil || r.pool == nil {
		return nil
	}
	return func(ctx context.Context) (cryptoProviderState, error) {
		var st cryptoProviderState
		err := r.pool.QueryRow(ctx, `
SELECT provider, nowpayments_api_key_sealed IS NOT NULL, nowpayments_sandbox
FROM cryptopay_provider_settings WHERE id = 1`).Scan(&st.Provider, &st.KeySet, &st.Sandbox)
		if errors.Is(err, pgx.ErrNoRows) {
			return cryptoProviderState{}, nil
		}
		return st, err
	}
}
