package botapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": transport leftovers that follow telegram-bot-api
// (Client.cpp / WebhookActor.cpp):
//
//   - setWebhook with a non-empty url may be called once per second per bot;
//     sooner answers 429 "retry after 1" (next_allowed_set_webhook_time_).
//     deleteWebhook and setWebhook with an empty url are not limited.
//   - getUpdates conflicts (409) are answered at once only if the previous
//     one was more than 3 seconds ago, otherwise after a 3 second delay
//     (fail_query_conflict), so a pair of competing pollers does not spin.
//   - message updates older than 24 hours are not delivered, neither through
//     getUpdates nor through the webhook.
//   - BotCommandScopeChat / ChatAdministrators / ChatMember accept an
//     @username chat_id.
//
// The per-bot timers are in-process, like telegram-bot-api's per-bot Client
// actor; behind several gateway instances each one keeps its own.

var (
	// botAPITransportNow is the clock of the transport timers (tests).
	botAPITransportNow = time.Now
	// botAPIConflictDelay is Telegram's 3 second getUpdates conflict delay.
	botAPIConflictDelay = 3 * time.Second
	// botAPIUpdateMaxAge is how old a message update may be and still be
	// delivered (Telegram: 86400 seconds).
	botAPIUpdateMaxAge = 24 * time.Hour
)

// botAPISetWebhookInterval is the setWebhook spacing (tests may change it).
var botAPISetWebhookInterval = time.Second

type botAPITransportTimers struct {
	mu              sync.Mutex
	nextSetWebhook  map[int64]time.Time
	nextConflictNow map[int64]time.Time
}

// botAPITransportTimersByHandler keeps the timers next to the handler without
// growing the shared handler struct.
var botAPITransportTimersByHandler sync.Map // *handler -> *botAPITransportTimers

func (h *handler) transportTimers() *botAPITransportTimers {
	if timers, ok := botAPITransportTimersByHandler.Load(h); ok {
		return timers.(*botAPITransportTimers)
	}
	timers, _ := botAPITransportTimersByHandler.LoadOrStore(h, &botAPITransportTimers{
		nextSetWebhook:  make(map[int64]time.Time),
		nextConflictNow: make(map[int64]time.Time),
	})
	return timers.(*botAPITransportTimers)
}

// allowSetWebhook reports whether a setWebhook with a non-empty url may run
// now, and books the next slot when it may.
func (h *handler) allowSetWebhook(botID int64) bool {
	if botAPISetWebhookInterval <= 0 {
		return true
	}
	timers := h.transportTimers()
	now := botAPITransportNow()
	timers.mu.Lock()
	defer timers.mu.Unlock()
	if next, ok := timers.nextSetWebhook[botID]; ok && now.Before(next) {
		return false
	}
	timers.nextSetWebhook[botID] = now.Add(botAPISetWebhookInterval)
	if len(timers.nextSetWebhook) > 4096 {
		for id, next := range timers.nextSetWebhook {
			if now.After(next) {
				delete(timers.nextSetWebhook, id)
			}
		}
	}
	return true
}

// writeGetUpdatesConflict answers a getUpdates 409, waiting botAPIConflictDelay
// first when the bot's previous conflict was less than that long ago.
func (h *handler) writeGetUpdatesConflict(ctx context.Context, w http.ResponseWriter, botID int64, text string) {
	timers := h.transportTimers()
	now := botAPITransportNow()
	timers.mu.Lock()
	next, seen := timers.nextConflictNow[botID]
	timers.nextConflictNow[botID] = now.Add(botAPIConflictDelay)
	if len(timers.nextConflictNow) > 4096 {
		for id, at := range timers.nextConflictNow {
			if now.After(at) {
				delete(timers.nextConflictNow, id)
			}
		}
	}
	timers.mu.Unlock()
	if seen && now.Before(next) && botAPIConflictDelay > 0 {
		timer := time.NewTimer(botAPIConflictDelay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return // the client went away
		}
	}
	writeAPIError(w, http.StatusConflict, text)
}

// botAPIUpdateExpired reports whether a message update is too old to be
// delivered: its message (or the edit) is dated more than 24 hours ago.
func botAPIUpdateExpired(event domain.UpdateEvent, now time.Time) bool {
	if event.EphemeralMessage != nil || botAPIUpdateMaxAge <= 0 {
		return false
	}
	date := 0
	switch event.Type {
	case domain.UpdateEventNewMessage:
		date = event.Message.Date
	case domain.UpdateEventEditMessage:
		date = event.Message.EditDate
		if date == 0 {
			date = event.Message.Date
		}
	default:
		return false
	}
	return date > 0 && int64(date) <= now.Add(-botAPIUpdateMaxAge).Unix()
}

// dropExpiredBotAPIUpdates removes the updates botAPIUpdateExpired rejects.
func dropExpiredBotAPIUpdates(events []domain.UpdateEvent, now time.Time) []domain.UpdateEvent {
	kept := events[:0:0]
	for _, event := range events {
		if !botAPIUpdateExpired(event, now) {
			kept = append(kept, event)
		}
	}
	return kept
}

// scopeChatResolver resolves an "@username" chat id; nil accepts numeric ids
// only.
type scopeChatResolver func(raw string) (int64, bool)

func (h *handler) scopeChatResolver(ctx context.Context, botID int64) scopeChatResolver {
	return func(raw string) (int64, bool) {
		return h.resolveChatID(ctx, botID, raw)
	}
}

// scopeChatID parses a command scope chat_id: a number or, with a resolver,
// an @username of a chat the bot can see.
func scopeChatID(raw string, resolve scopeChatResolver) (int64, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "@") {
		if resolve == nil {
			return 0, errors.New("CHAT_ID_INVALID")
		}
		chatID, ok := resolve(raw)
		if !ok {
			return 0, errors.New("CHAT_ID_INVALID")
		}
		return chatID, nil
	}
	chatID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, errors.New("CHAT_ID_INVALID")
	}
	return chatID, nil
}
