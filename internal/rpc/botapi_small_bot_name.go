package rpc

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/owpengram/owpengram-td/tg"
)

// wave3-small: a bot's name in the viewer's language (setMyName with a
// language_code). Users whose client language has a dedicated name see it
// on the bot's User object in users.getUsers, users.getFullUser and
// contacts.resolveUsername; everyone else sees the default name.
//
// The lookup is cached per (bot, language) for localizedBotNameTTL so the
// hot paths cost one map read; setMyName and bots.setBotInfo drop the
// bot's entries at once.

const (
	localizedBotNameTTL = time.Minute
	localizedBotNameMax = 100000
)

type localizedBotNameKey struct {
	router *Router
	botID  int64
	lang   string
}

type localizedBotNameEntry struct {
	name  string
	until int64
}

var (
	localizedBotNames      sync.Map // localizedBotNameKey -> localizedBotNameEntry
	localizedBotNamesCount atomic.Int64
)

// localizedBotName is the bot's name for lang, or "" when it has none.
func (r *Router) localizedBotName(ctx context.Context, botID int64, lang string) string {
	key := localizedBotNameKey{router: r, botID: botID, lang: lang}
	now := time.Now().UnixNano()
	if v, ok := localizedBotNames.Load(key); ok {
		if entry := v.(localizedBotNameEntry); entry.until > now {
			return entry.name
		}
	}
	svc, ok := r.botProfileLocalized()
	if !ok {
		return ""
	}
	name := ""
	info, found, err := svc.BotLocalizedInfo(ctx, botID, lang)
	if err != nil {
		return ""
	}
	if found && info.HasName {
		name = info.Name
	}
	if localizedBotNamesCount.Load() >= localizedBotNameMax {
		localizedBotNames.Clear()
		localizedBotNamesCount.Store(0)
	}
	if _, loaded := localizedBotNames.Swap(key, localizedBotNameEntry{name: name, until: now + int64(localizedBotNameTTL)}); !loaded {
		localizedBotNamesCount.Add(1)
	}
	return name
}

// forgetLocalizedBotNames drops the cached names of one bot.
func (r *Router) forgetLocalizedBotNames(botID int64) {
	localizedBotNames.Range(func(k, _ any) bool {
		if key := k.(localizedBotNameKey); key.router == r && key.botID == botID {
			if _, loaded := localizedBotNames.LoadAndDelete(k); loaded {
				localizedBotNamesCount.Add(-1)
			}
		}
		return true
	})
}

// localizeBotUsers replaces the name of bots in users with their name in the
// calling client's language. The User objects are copied, never changed in
// place, as they may be shared with projection caches.
func (r *Router) localizeBotUsers(ctx context.Context, users []tg.UserClass) {
	if len(users) == 0 {
		return
	}
	lang := viewerBotLangCode(ctx)
	if lang == "" {
		return
	}
	viewerID, _ := UserIDFrom(ctx)
	for i, item := range users {
		u, ok := item.(*tg.User)
		if !ok || !u.Bot || u.ID == viewerID || u.Deleted {
			continue
		}
		name := r.localizedBotName(ctx, u.ID, lang)
		if name == "" || (name == u.FirstName && u.LastName == "") {
			continue
		}
		cp := *u
		cp.SetFirstName(name)
		cp.LastName = ""
		users[i] = &cp
	}
}
