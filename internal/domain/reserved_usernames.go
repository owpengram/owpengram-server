package domain

import "strings"

// ReservedUsernameSet is a case-insensitive lookup of usernames self-service
// registration should never be allowed to claim (see config.ReservedUsernames
// -- brand-adjacent/staff-sounding words, or an operator's own real handle).
// Admin-panel-driven username assignment does not consult this at all: an
// operator setting one of these on an account on purpose is not the
// squatting it exists to stop.
type ReservedUsernameSet map[string]bool

// NewReservedUsernameSet builds a set from config.ReservedUsernames. A nil
// or empty input is a valid, empty set (Contains false for everything but
// the cloud files channel's handle) -- nothing else reserved beyond what's
// already taken by another account.
func NewReservedUsernameSet(names []string) ReservedUsernameSet {
	set := make(ReservedUsernameSet, len(names))
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n != "" {
			set[n] = true
		}
	}
	return set
}

// Contains reports whether username (compared case-insensitively, leading
// "@" ignored) is reserved. The cloud files channel's handle is always
// reserved, whatever the configured list says: Telegram Desktop downloads
// from whatever peer it resolves to.
func (s ReservedUsernameSet) Contains(username string) bool {
	if IsCloudFilesChannelUsername(username) {
		return true
	}
	username = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(username), "@")))
	return s[username]
}

// BotOnlyUsername reports whether username ends in "bot" (any case). Such
// names belong to bots only, as on Telegram: accounts and channels may not
// claim them.
func BotOnlyUsername(username string) bool {
	username = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(username), "@")))
	return strings.HasSuffix(username, "bot")
}
