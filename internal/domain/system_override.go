package domain

import (
	"strings"
	"sync"
)

// systemBotOverride is the operator-edited (database-backed) part of a built-in
// bot's identity. The compiled literals in system.go are only seeds: many hot
// paths synthesise built-in accounts through SystemUserByID without touching the
// database, so without this overlay an admin-console edit would show up in some
// responses and the seeded value in others.
type systemBotOverride struct {
	hasProfile     bool
	firstName      string
	username       string
	about          string
	botInfoVersion int

	hasPhoto      bool
	photoID       int64
	photoDCID     int
	photoStripped []byte
}

var (
	systemBotOverridesMu sync.RWMutex
	systemBotOverrides   = map[int64]systemBotOverride{}
)

// IsSystemBotID reports whether id is a built-in *bot*. The official service
// account (777000) is a system user but not a bot: its name and avatar belong to
// Server Settings -> Server identity.
func IsSystemBotID(id int64) bool {
	u, ok := systemUserSeed(id)
	return ok && u.Bot
}

// SetSystemBotProfile records the stored name/username/about of a built-in bot.
// It is called at startup and after every admin edit; other ids are ignored.
func SetSystemBotProfile(u User) {
	if !IsSystemBotID(u.ID) {
		return
	}
	systemBotOverridesMu.Lock()
	defer systemBotOverridesMu.Unlock()
	o := systemBotOverrides[u.ID]
	o.hasProfile = true
	o.firstName = u.FirstName
	o.username = u.Username
	o.about = u.About
	o.botInfoVersion = u.BotInfoVersion
	systemBotOverrides[u.ID] = o
}

// SetSystemBotPhoto records the current, operator-uploaded avatar of a built-in
// bot. Other ids are ignored.
func SetSystemBotPhoto(botUserID int64, photo Photo) {
	if photo.ID == 0 || !IsSystemBotID(botUserID) {
		return
	}
	systemBotOverridesMu.Lock()
	defer systemBotOverridesMu.Unlock()
	o := systemBotOverrides[botUserID]
	o.hasPhoto = true
	o.photoID = photo.ID
	o.photoDCID = photo.DCID
	o.photoStripped = append([]byte(nil), StrippedFromSizes(photo.Sizes)...)
	systemBotOverrides[botUserID] = o
}

func applySystemBotOverride(u User) User {
	systemBotOverridesMu.RLock()
	o, ok := systemBotOverrides[u.ID]
	systemBotOverridesMu.RUnlock()
	if !ok {
		return u
	}
	if o.hasProfile {
		u.FirstName = o.firstName
		u.Username = o.username
		u.About = o.about
		if o.botInfoVersion > u.BotInfoVersion {
			u.BotInfoVersion = o.botInfoVersion
		}
	}
	if o.hasPhoto {
		u.PhotoID = o.photoID
		u.PhotoDCID = o.photoDCID
		u.PhotoStripped = o.photoStripped
	}
	return u
}

// IsSeededSystemBotText reports whether text is the about/description a built-in
// bot was seeded with, under any product name. Startup uses it to re-brand seeded
// text while leaving text an operator wrote (or cleared) alone.
func IsSeededSystemBotText(botUserID int64, text string) bool {
	switch botUserID {
	case ChatBotUserID:
		return strings.HasPrefix(text, "Chat with the configured ") && strings.HasSuffix(text, " AI provider.")
	case StickersBotUserID:
		return strings.HasPrefix(text, "Create custom sticker and emoji packs for ")
	case PremiumBotUserID:
		return strings.HasPrefix(text, "Buy ") &&
			(strings.Contains(text, "Premium for yourself or as a gift. All prices are in ") ||
				strings.Contains(text, "Premium for yourself or gift it to someone else with "))
	}
	return false
}
