package botapi

import (
	"net/http"
	"sync"
	"time"
)

// wave3-small: close.
//
// telegram-bot-api keeps one client instance per bot, created by the bot's
// first request after the server started. Client::on_cmd refuses "close"
// while that instance is younger than 10 minutes, unless the instance itself
// was created within 10 minutes of the server start (so a bot can always
// close right after a server restart):
//
//	auto retry_after = static_cast<int>(10 * 60 - (td::Time::now() - start_time_));
//	if (retry_after > 0 && start_time_ > parameters_->start_time_ + 10 * 60) {
//	  return query->set_retry_after_error(retry_after);
//	}
//
// This gateway has no per-bot instance to stop, so a successful close changes
// nothing; logOut has no time rule and answers true as before.

const botAPICloseGuardWindow = 10 * time.Minute

// botAPILifecycle remembers when the gateway started and when it first served
// each bot. The zero value is ready: the gateway "starts" at its first use.
type botAPILifecycle struct {
	mu          sync.Mutex
	serverStart time.Time
	botStart    map[int64]time.Time
	// now is the clock; nil means time.Now (tests override it).
	now func() time.Time
}

const botAPILifecycleMaxBots = 1 << 20

func (l *botAPILifecycle) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

// noteServed records the first request of a bot.
func (l *botAPILifecycle) noteServed(botID int64) {
	if botID == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	if l.serverStart.IsZero() {
		l.serverStart = now
	}
	if l.botStart == nil {
		l.botStart = make(map[int64]time.Time)
	}
	if _, ok := l.botStart[botID]; ok {
		return
	}
	if len(l.botStart) >= botAPILifecycleMaxBots {
		// Forgetting every instance only makes close stricter for bots that
		// return later, never looser than Telegram for a fresh instance.
		clear(l.botStart)
	}
	l.botStart[botID] = now
}

// closeRetryAfter returns the seconds close must wait, or 0 when it is allowed.
func (l *botAPILifecycle) closeRetryAfter(botID int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	started, ok := l.botStart[botID]
	if !ok || l.serverStart.IsZero() {
		return 0
	}
	if !started.After(l.serverStart.Add(botAPICloseGuardWindow)) {
		return 0
	}
	remaining := botAPICloseGuardWindow - l.clock().Sub(started)
	if remaining <= 0 {
		return 0
	}
	seconds := int(remaining / time.Second)
	if seconds <= 0 {
		return 0
	}
	return seconds
}

// closeBot implements close.
func (h *handler) closeBot(w http.ResponseWriter, botID int64) {
	if retry := h.lifecycle.closeRetryAfter(botID); retry > 0 {
		writeAPIRetryAfter(w, retry)
		return
	}
	writeAPIOK(w, true)
}
