package rpc

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"telesrv/internal/domain"
)

// wave2-updates: User.language_code. The language a user's client sends in
// initConnection (lang_code, falling back to system_lang_code) is kept per
// user and shown on the User objects a bot receives.

type botAPILanguageStore interface {
	SetBotAPIUserLanguageCode(ctx context.Context, userID int64, langCode string) error
	BotAPIUserLanguageCodes(ctx context.Context, userIDs []int64) (map[int64]string, error)
}

// botAPILanguageSeen remembers the last code written per (router, user), so
// the per-request hook writes only on a change. Reads are lock-free; it is
// dropped when it grows past botAPILanguageSeenMax.
var (
	botAPILanguageSeen      sync.Map // botAPILanguageSeenKey -> string
	botAPILanguageSeenCount atomic.Int64
)

type botAPILanguageSeenKey struct {
	router *Router
	userID int64
}

const botAPILanguageSeenMax = 200000

// normalizeBotAPILanguageCode turns a client language into an IETF tag as
// Telegram shows it ("en", "pt-br"); anything malformed is dropped.
func normalizeBotAPILanguageCode(raw string) string {
	code := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "_", "-"))
	if code == "" || len(code) > 35 {
		return ""
	}
	for _, c := range code {
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
			return ""
		}
	}
	if code[0] == '-' || code[len(code)-1] == '-' {
		return ""
	}
	return code
}

func (r *Router) botAPILanguageStore() botAPILanguageStore {
	if r == nil || r.deps.BotAPIUpdates == nil {
		return nil
	}
	store, _ := r.deps.BotAPIUpdates.(botAPILanguageStore)
	return store
}

// rememberBotAPILanguageCode records the calling client's language for the
// user when it changed since the last write.
func (r *Router) rememberBotAPILanguageCode(ctx context.Context, userID int64) {
	store := r.botAPILanguageStore()
	if store == nil || userID == 0 {
		return
	}
	info, ok := ClientInfoFrom(ctx)
	if !ok {
		return
	}
	code := normalizeBotAPILanguageCode(info.LangCode)
	if code == "" {
		code = normalizeBotAPILanguageCode(info.SystemLangCode)
	}
	if code == "" {
		return
	}
	key := botAPILanguageSeenKey{router: r, userID: userID}
	if last, ok := botAPILanguageSeen.Load(key); ok && last == code {
		return
	}
	if botAPILanguageSeenCount.Load() >= botAPILanguageSeenMax {
		botAPILanguageSeen.Clear()
		botAPILanguageSeenCount.Store(0)
	}
	if _, loaded := botAPILanguageSeen.Swap(key, code); !loaded {
		botAPILanguageSeenCount.Add(1)
	}
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		if err := store.SetBotAPIUserLanguageCode(jobCtx, userID, code); err != nil {
			botAPILanguageSeen.CompareAndDelete(key, code)
		}
	})
}

// botAPIAttachLanguageCodes fills User.language_code on the users of
// events about to be shown to a bot.
func (r *Router) botAPIAttachLanguageCodes(ctx context.Context, events []domain.UpdateEvent) {
	store := r.botAPILanguageStore()
	if store == nil || len(events) == 0 {
		return
	}
	ids := make([]int64, 0, len(events))
	seen := make(map[int64]struct{}, len(events))
	for _, event := range events {
		for _, u := range event.Users {
			if _, dup := seen[u.ID]; dup || u.Bot || u.ID == 0 {
				continue
			}
			seen[u.ID] = struct{}{}
			ids = append(ids, u.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	codes, err := store.BotAPIUserLanguageCodes(ctx, ids)
	if err != nil || len(codes) == 0 {
		return
	}
	for i := range events {
		if len(events[i].Users) == 0 {
			continue
		}
		// Users may be shared with other events or caches: copy before writing.
		users := append([]domain.User(nil), events[i].Users...)
		for j := range users {
			if !users[j].Bot {
				users[j].BotAPILanguageCode = codes[users[j].ID]
			}
		}
		events[i].Users = users
	}
}
