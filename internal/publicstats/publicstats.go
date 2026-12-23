// Package publicstats serves a handful of rounded, server-wide totals at
// Path for a public website ("3,300 people, 60 online right now"): how many
// people have an account, how many are online, how many messages were sent in
// the last day, since when the server has accounts, and its release.
//
// Only aggregates leave the server, and rounded ones (people and messages to
// the nearest 100, online to the nearest 10), so the numbers cannot be used to
// watch one account come and go. The totals are computed at most once per TTL
// whatever the request rate, so the endpoint cannot be used to load the
// database either.
package publicstats

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// Path is where the stats are served, on the same-port HTTP side next to
// /owpengram/server-info and on the public link Web listener (the https
// address a website can fetch without mixed content).
const Path = "/owpengram/public-stats"

const (
	// DefaultTTL is how long one computation is served, and the max-age
	// browsers and proxies are told to keep it.
	DefaultTTL = 5 * time.Minute
	// failureBackoff is how long a failed computation is not retried: a
	// database that is down is not asked again on every request.
	failureBackoff = 30 * time.Second
	// queryTimeout bounds one computation.
	queryTimeout = 10 * time.Second

	usersStep    = 100
	messagesStep = 100
	onlineStep   = 10
)

// Counts are the exact totals a Source reports; the handler rounds them.
type Counts struct {
	// Users is the people with an account: not deleted, not frozen, no bots,
	// none of the server's own system accounts (777000 and the built-in bots).
	Users int64
	// OnlineNow is how many of them were seen in the last five minutes.
	OnlineNow int64
	// Messages24h is the messages people (not bots, not system accounts) sent
	// in private chats, groups and channels in the last 24 hours, service
	// messages and deleted channel messages excluded.
	Messages24h int64
	// FirstAccount is when the oldest of those accounts was created; zero
	// when there is none.
	FirstAccount time.Time
}

// Source computes the exact totals.
type Source interface {
	PublicCounts(ctx context.Context, now time.Time) (Counts, error)
}

// Response is Path's JSON body.
type Response struct {
	Users       int64 `json:"users"`
	OnlineNow   int64 `json:"online_now"`
	Messages24h int64 `json:"messages_24h"`
	// Since is the UTC day the oldest live account was created
	// ("2026-08-07"). Omitted when the server has no accounts yet.
	Since string `json:"since,omitempty"`
	// Version is the release the server belongs to ("O11").
	Version string `json:"version,omitempty"`
	// UpdatedAt is when these numbers were computed (RFC 3339, UTC).
	UpdatedAt string `json:"updated_at"`
}

// Config configures a Handler.
type Config struct {
	// Enabled is the operator switch (TELESRV_PUBLIC_STATS_ENABLED). Off:
	// the path answers 404.
	Enabled bool
	Source  Source
	// Release is reported as "version"; empty leaves the field out.
	Release string
	// TTL defaults to DefaultTTL.
	TTL    time.Duration
	Now    func() time.Time
	Logger *zap.Logger
}

// Handler serves Path. One Handler is shared by every listener, so they share
// one cache.
type Handler struct {
	enabled bool
	source  Source
	release string
	ttl     time.Duration
	now     func() time.Time
	log     *zap.Logger

	mu       sync.Mutex
	body     []byte
	computed time.Time
	failedAt time.Time
}

func NewHandler(cfg Config) *Handler {
	h := &Handler{
		enabled: cfg.Enabled && cfg.Source != nil,
		source:  cfg.Source,
		release: strings.TrimSpace(cfg.Release),
		ttl:     cfg.TTL,
		now:     cfg.Now,
		log:     cfg.Logger,
	}
	if h.ttl <= 0 {
		h.ttl = DefaultTTL
	}
	if h.now == nil {
		h.now = time.Now
	}
	if h.log == nil {
		h.log = zap.NewNop()
	}
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Any origin may read it: the numbers are public aggregates, the request
	// carries no credentials and answers no differently with them, so a
	// wildcard exposes nothing a plain curl would not. It also lets any
	// self-hosted server's numbers be shown by a page on another origin, not
	// only by owpengram.org.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !h.enabled {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodOptions:
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, ok := h.current(r.Context())
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", strconv.Itoa(int(failureBackoff/time.Second)))
		http.Error(w, "statistics unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(int(h.ttl/time.Second)))
	// Explicit length: same reason as /owpengram/server-info (no chunked
	// encoding for raw-socket readers on the same port).
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

// current returns the cached body, recomputing it when it is older than the
// TTL. Requests that arrive while it is being computed wait for that one
// computation instead of starting their own. When a computation fails the
// last good body keeps being served (its updated_at tells its age); with none
// ok is false.
func (h *Handler) current(ctx context.Context) ([]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if h.body != nil && now.Sub(h.computed) < h.ttl {
		return h.body, true
	}
	if !h.failedAt.IsZero() && now.Sub(h.failedAt) < failureBackoff {
		return h.body, h.body != nil
	}
	// Not tied to the request: a visitor closing the tab must not fail the
	// computation everyone else is waiting for.
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
	defer cancel()
	counts, err := h.source.PublicCounts(qctx, now)
	if err == nil {
		var body []byte
		body, err = json.Marshal(h.response(counts, now))
		if err == nil {
			h.body, h.computed, h.failedAt = body, now, time.Time{}
			return h.body, true
		}
	}
	h.failedAt = now
	h.log.Warn("public stats failed", zap.Error(err))
	return h.body, h.body != nil
}

func (h *Handler) response(c Counts, now time.Time) Response {
	resp := Response{
		Users:       RoundTo(c.Users, usersStep),
		OnlineNow:   RoundTo(c.OnlineNow, onlineStep),
		Messages24h: RoundTo(c.Messages24h, messagesStep),
		Version:     h.release,
		UpdatedAt:   now.UTC().Truncate(time.Second).Format(time.RFC3339),
	}
	if !c.FirstAccount.IsZero() {
		resp.Since = c.FirstAccount.UTC().Format(time.DateOnly)
	}
	return resp
}

// RoundTo rounds n to the nearest multiple of step, halves up; negative n is 0.
func RoundTo(n, step int64) int64 {
	if n <= 0 || step <= 1 {
		return max(n, 0)
	}
	return (n + step/2) / step * step
}
