package botapi

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// RequestStatsStore persists the gateway's per-day request counters.
type RequestStatsStore interface {
	AddBotAPIRequestStats(ctx context.Context, stats []domain.BotAPIRequestStat) error
	PruneBotAPIRequestStats(ctx context.Context, cutoff time.Time) error
}

// WithRequestStats counts every Bot API response by bot, method, HTTP status
// and error marker, and flushes the counts to store once a minute. A nil
// store disables counting.
func WithRequestStats(store RequestStatsStore) Option {
	return func(h *handler) {
		if store == nil {
			h.stats = nil
			return
		}
		h.stats = newRequestStats(store)
	}
}

const (
	requestStatsFlushInterval = time.Minute
	requestStatsPruneInterval = 24 * time.Hour
	// requestStatsMaxKeys bounds memory between flushes; bots can send
	// arbitrary method names, so the key space is not closed.
	requestStatsMaxKeys    = 20000
	requestStatsMaxNameLen = 64
	requestStatsOverflow   = "(other)"
)

var (
	requestStatsMethodPattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	requestStatsDigits        = regexp.MustCompile(`[0-9]+`)
)

type requestStatKey struct {
	day    string
	botID  int64
	method string
	status int
	marker string
}

type requestStatValue struct {
	count  int64
	lastAt time.Time
}

type requestStats struct {
	store RequestStatsStore
	now   func() time.Time

	mu     sync.Mutex
	counts map[requestStatKey]*requestStatValue
}

func newRequestStats(store RequestStatsStore) *requestStats {
	return &requestStats{store: store, now: time.Now, counts: make(map[requestStatKey]*requestStatValue)}
}

func normalizeStatMethod(method string) string {
	method = strings.ToLower(strings.TrimSpace(method))
	if method == "" {
		return "(none)"
	}
	if !requestStatsMethodPattern.MatchString(method) {
		return "(invalid)"
	}
	return method
}

// normalizeStatMarker keeps error markers low-cardinality: numbers inside
// them (RETRY_AFTER_7, MIGRATE_TO_-100…) become N.
func normalizeStatMarker(marker string) string {
	marker = strings.TrimSpace(marker)
	if marker == "" {
		return ""
	}
	marker = requestStatsDigits.ReplaceAllString(marker, "N")
	if len(marker) > requestStatsMaxNameLen {
		marker = marker[:requestStatsMaxNameLen]
		for !isValidUTF8Prefix(marker) {
			marker = marker[:len(marker)-1]
		}
	}
	return marker
}

func isValidUTF8Prefix(s string) bool {
	return strings.ToValidUTF8(s, "\uFFFD") == s
}

func (s *requestStats) record(botID int64, method string, status int, marker string) {
	if s == nil {
		return
	}
	now := s.now().UTC()
	key := requestStatKey{
		day:    now.Format("2006-01-02"),
		botID:  botID,
		method: normalizeStatMethod(method),
		status: status,
		marker: normalizeStatMarker(marker),
	}
	if status < 400 {
		key.marker = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.counts[key]
	if !ok {
		if len(s.counts) >= requestStatsMaxKeys {
			key.method, key.marker = requestStatsOverflow, ""
			v, ok = s.counts[key]
		}
		if !ok {
			v = &requestStatValue{}
			s.counts[key] = v
		}
	}
	v.count++
	v.lastAt = now
}

func (s *requestStats) take() map[requestStatKey]*requestStatValue {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.counts
	s.counts = make(map[requestStatKey]*requestStatValue, len(out))
	return out
}

// restore puts counts back after a failed flush, without growing past the cap.
func (s *requestStats) restore(batch map[requestStatKey]*requestStatValue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, val := range batch {
		if cur, ok := s.counts[key]; ok {
			cur.count += val.count
			if val.lastAt.After(cur.lastAt) {
				cur.lastAt = val.lastAt
			}
			continue
		}
		if len(s.counts) >= requestStatsMaxKeys {
			continue
		}
		s.counts[key] = val
	}
}

func (s *requestStats) flush(ctx context.Context) error {
	batch := s.take()
	if len(batch) == 0 {
		return nil
	}
	stats := make([]domain.BotAPIRequestStat, 0, len(batch))
	for key, val := range batch {
		day, err := time.Parse("2006-01-02", key.day)
		if err != nil {
			continue
		}
		stats = append(stats, domain.BotAPIRequestStat{
			Day: day, BotUserID: key.botID, Method: key.method, Status: key.status,
			Error: key.marker, Count: val.count, LastAt: val.lastAt,
		})
	}
	if err := s.store.AddBotAPIRequestStats(ctx, stats); err != nil {
		s.restore(batch)
		return err
	}
	return nil
}

func (s *requestStats) run(ctx context.Context, logger *zap.Logger) {
	if s == nil {
		return
	}
	ticker := time.NewTicker(requestStatsFlushInterval)
	defer ticker.Stop()
	var lastPrune time.Time
	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := s.flush(flushCtx); err != nil {
				logger.Warn("Bot API request stats final flush failed", zap.Error(err))
			}
			cancel()
			return
		case <-ticker.C:
			if err := s.flush(ctx); err != nil && ctx.Err() == nil {
				logger.Warn("Bot API request stats flush failed", zap.Error(err))
			}
			if now := s.now(); now.Sub(lastPrune) >= requestStatsPruneInterval {
				lastPrune = now
				if err := s.store.PruneBotAPIRequestStats(ctx, now.Add(-domain.BotAPIRequestStatsRetention)); err != nil && ctx.Err() == nil {
					logger.Warn("Bot API request stats prune failed", zap.Error(err))
				}
			}
		}
	}
}

// statsWriter remembers the status and error marker of one response.
type statsWriter struct {
	http.ResponseWriter
	status int
	marker string
}

func (w *statsWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statsWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statsWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statsWriter) finalStatus() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// noteAPIErrorMarker tells the stats writer under w which error marker the
// handler answered with.
func noteAPIErrorMarker(w http.ResponseWriter, marker string) {
	for w != nil {
		switch t := w.(type) {
		case *statsWriter:
			if t.marker == "" {
				t.marker = marker
			}
			return
		case *apiMethodWriter:
			w = t.ResponseWriter
		default:
			return
		}
	}
}
