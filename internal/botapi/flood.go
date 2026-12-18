package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Flood limits close to Telegram's documented bot limits
// (core.telegram.org/bots/faq, "My bot is hitting limits"): about 30
// messages per second per bot, about one message per second in a private
// chat (short bursts are fine), at most 20 messages per minute in a group or
// channel. Telegram answers a request over the limit with
// 429 "Too Many Requests: retry after N" and parameters.retry_after
// (Query::set_retry_after_error); so do we. Only methods that post a message
// count, as on Telegram.

type floodRule struct {
	perSecond float64
	burst     float64
}

var (
	floodRuleBot     = floodRule{perSecond: 30, burst: 30}
	floodRulePrivate = floodRule{perSecond: 1, burst: 10}
	floodRuleGroup   = floodRule{perSecond: 20.0 / 60.0, burst: 20}
)

const floodSweepInterval = time.Minute

// WithFloodLimits turns the per-bot and per-chat send limits on or off.
// Start enables them.
func WithFloodLimits(enabled bool) Option {
	return func(h *handler) {
		if enabled {
			h.flood = newFloodLimiter()
		} else {
			h.flood = nil
		}
	}
}

type floodKey struct {
	botID int64
	chat  string // "" is the bot-wide bucket
}

type floodBucket struct {
	tokens  float64
	updated time.Time
}

type floodLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	buckets   map[floodKey]*floodBucket
	lastSweep time.Time
}

func newFloodLimiter() *floodLimiter {
	return &floodLimiter{now: time.Now, buckets: make(map[floodKey]*floodBucket)}
}

// floodLimitedMethod reports whether a method posts a message.
func floodLimitedMethod(method string) bool {
	switch method {
	case "sendchataction", "sendgift", "sendmessagedraft", "sendrichmessagedraft":
		return false
	case "forwardmessage", "forwardmessages", "copymessage", "copymessages":
		return true
	}
	return strings.HasPrefix(method, "send")
}

// allow takes one message from the bot-wide and the chat bucket, or reports
// how long to wait. Nothing is taken when either bucket is empty.
func (l *floodLimiter) allow(botID int64, chat string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) > floodSweepInterval {
		l.sweep(now)
	}
	keys := []floodKey{{botID: botID}}
	rules := []floodRule{floodRuleBot}
	if chat != "" {
		keys = append(keys, floodKey{botID: botID, chat: chat})
		if strings.HasPrefix(chat, "-") || strings.HasPrefix(chat, "@") {
			rules = append(rules, floodRuleGroup)
		} else {
			rules = append(rules, floodRulePrivate)
		}
	}
	buckets := make([]*floodBucket, len(keys))
	var wait time.Duration
	for i, key := range keys {
		bucket := l.buckets[key]
		if bucket == nil {
			bucket = &floodBucket{tokens: rules[i].burst, updated: now}
			l.buckets[key] = bucket
		}
		elapsed := now.Sub(bucket.updated).Seconds()
		if elapsed > 0 {
			bucket.tokens = math.Min(rules[i].burst, bucket.tokens+elapsed*rules[i].perSecond)
			bucket.updated = now
		}
		buckets[i] = bucket
		if bucket.tokens < 1 {
			need := time.Duration((1 - bucket.tokens) / rules[i].perSecond * float64(time.Second))
			wait = max(wait, need)
		}
	}
	if wait > 0 {
		return false, wait
	}
	for _, bucket := range buckets {
		bucket.tokens--
	}
	return true, 0
}

// sweep drops buckets that refilled completely; they equal fresh ones.
func (l *floodLimiter) sweep(now time.Time) {
	l.lastSweep = now
	for key, bucket := range l.buckets {
		rule := floodRuleBot
		if key.chat != "" {
			rule = floodRulePrivate
			if strings.HasPrefix(key.chat, "-") || strings.HasPrefix(key.chat, "@") {
				rule = floodRuleGroup
			}
		}
		if bucket.tokens+now.Sub(bucket.updated).Seconds()*rule.perSecond >= rule.burst {
			delete(l.buckets, key)
		}
	}
}

// checkFloodLimit answers 429 and returns false when the bot is over its
// limit. It runs before the handler, so it reads chat_id without consuming
// the request body.
func (h *handler) checkFloodLimit(w http.ResponseWriter, r *http.Request, botID int64, method string) (*http.Request, bool) {
	if h.flood == nil || !floodLimitedMethod(method) {
		return r, true
	}
	r, chat := peekChatID(r)
	ok, wait := h.flood.allow(botID, chat)
	if ok {
		return r, true
	}
	writeAPIRetryAfter(w, int(math.Ceil(wait.Seconds())))
	return r, false
}

// peekChatID reads chat_id from the query string or the body and leaves the
// body readable for the handler: a JSON body is buffered and restored, form
// and multipart bodies are parsed into r.PostForm / r.MultipartForm, which the
// handler's own parse then reuses.
func peekChatID(r *http.Request) (*http.Request, string) {
	if v := strings.TrimSpace(r.URL.Query().Get("chat_id")); v != "" {
		return r, v
	}
	contentType := r.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(contentType, "application/json"):
		if r.Body == nil {
			return r, ""
		}
		buffered, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
		r.Body = readCloser{Reader: io.MultiReader(bytes.NewReader(buffered), r.Body), Closer: r.Body}
		if err != nil {
			return r, ""
		}
		var body map[string]json.RawMessage
		if json.Unmarshal(buffered, &body) != nil {
			return r, ""
		}
		raw := bytes.TrimSpace(body["chat_id"])
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return r, strings.TrimSpace(text)
		}
		return r, string(raw)
	case strings.HasPrefix(contentType, "multipart/form-data"):
		if err := r.ParseMultipartForm(maxBotAPIUploadBytes); err != nil {
			// The body is consumed now; hand the error to the handler's parse.
			return r.WithContext(context.WithValue(r.Context(), multipartParseErrorKey{}, err)), ""
		}
		if values := r.MultipartForm.Value["chat_id"]; len(values) > 0 {
			return r, strings.TrimSpace(values[0])
		}
	default:
		if r.ParseForm() == nil {
			return r, strings.TrimSpace(r.PostForm.Get("chat_id"))
		}
	}
	return r, ""
}

type multipartParseErrorKey struct{}

type readCloser struct {
	io.Reader
	io.Closer
}
