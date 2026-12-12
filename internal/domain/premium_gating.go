package domain

import "errors"

// Premium gating: features that Telegram reserves for Premium accounts and
// that the server enforces itself, so a modified client cannot unlock them.
// Each limit mirrors a Telegram app config pair (<key>_default/_premium); the
// help service advertises exactly these values (help.getAppConfig) so the
// clients' own premium checks agree with the server.
//
// Expiry is graceful everywhere: nothing already stored is rewritten when a
// subscription lapses. Content keeps working (stories stay up until they
// expire, sent messages keep their custom emoji); only new actions are
// checked, and premium-only appearance is projected as the default.

// PremiumGatingLimits holds the configurable free/premium limits
// (TELESRV_STORIES_*, TELESRV_STORY_*, TELESRV_TRANSCRIBE_TRIAL_*).
type PremiumGatingLimits struct {
	// Active (not yet expired) stories one user may have
	// (story_expiring_limit_* / stories_all_active_limit_*).
	StoriesActiveDefault int
	StoriesActivePremium int
	// Stories one user may post within a rolling 7 / 30 days
	// (stories_sent_weekly_limit_* / stories_sent_monthly_limit_*).
	StoriesWeeklyDefault  int
	StoriesWeeklyPremium  int
	StoriesMonthlyDefault int
	StoriesMonthlyPremium int
	// Story caption length in characters (story_caption_length_limit_*).
	StoryCaptionDefault int
	StoryCaptionPremium int
	// Suggested-reaction areas on one story
	// (stories_suggested_reactions_limit_*).
	StorySuggestedReactionsDefault int
	StorySuggestedReactionsPremium int
	// TranscribeTrialWeekly is how many voice/round messages a non-premium
	// account may transcribe in a rolling week
	// (transcribe_audio_trial_weekly_number); 0 disables the trial.
	TranscribeTrialWeekly int
	// TranscribeTrialDurationMax is the longest voice/round message (seconds)
	// a trial transcription accepts (transcribe_audio_trial_duration_max).
	TranscribeTrialDurationMax int
}

// Telegram's production values for the limits above.
const (
	DefaultStoriesActiveLimit                  = 3
	DefaultStoriesActiveLimitPremium           = 100
	DefaultStoriesWeeklyLimit                  = 7
	DefaultStoriesWeeklyLimitPremium           = 700
	DefaultStoriesMonthlyLimit                 = 30
	DefaultStoriesMonthlyLimitPremium          = 3000
	DefaultStoryCaptionLimit                   = 200
	DefaultStoryCaptionLimitPremium            = 2048
	DefaultStorySuggestedReactionsLimit        = 1
	DefaultStorySuggestedReactionsLimitPremium = 5
	DefaultTranscribeTrialWeekly               = 2
	DefaultTranscribeTrialDurationMaxSeconds   = 300

	// StoryWeeklyWindowSeconds / StoryMonthlyWindowSeconds are the rolling
	// windows of the sent-stories limits.
	StoryWeeklyWindowSeconds  = 7 * 86400
	StoryMonthlyWindowSeconds = 30 * 86400
	// TranscribeTrialWindowSeconds is the rolling transcription trial window.
	TranscribeTrialWindowSeconds = 7 * 86400
)

// DefaultPremiumGatingLimits returns Telegram's values.
func DefaultPremiumGatingLimits() PremiumGatingLimits {
	return PremiumGatingLimits{
		StoriesActiveDefault:           DefaultStoriesActiveLimit,
		StoriesActivePremium:           DefaultStoriesActiveLimitPremium,
		StoriesWeeklyDefault:           DefaultStoriesWeeklyLimit,
		StoriesWeeklyPremium:           DefaultStoriesWeeklyLimitPremium,
		StoriesMonthlyDefault:          DefaultStoriesMonthlyLimit,
		StoriesMonthlyPremium:          DefaultStoriesMonthlyLimitPremium,
		StoryCaptionDefault:            DefaultStoryCaptionLimit,
		StoryCaptionPremium:            DefaultStoryCaptionLimitPremium,
		StorySuggestedReactionsDefault: DefaultStorySuggestedReactionsLimit,
		StorySuggestedReactionsPremium: DefaultStorySuggestedReactionsLimitPremium,
		TranscribeTrialWeekly:          DefaultTranscribeTrialWeekly,
		TranscribeTrialDurationMax:     DefaultTranscribeTrialDurationMaxSeconds,
	}
}

// OrDefault returns l, or Telegram's values when l is the zero value (a
// router or service built without configuration, e.g. in tests).
func (l PremiumGatingLimits) OrDefault() PremiumGatingLimits {
	if l == (PremiumGatingLimits{}) {
		return DefaultPremiumGatingLimits()
	}
	return l
}

// Validate reports the first inconsistent limit; premium tiers must not be
// below the free ones.
func (l PremiumGatingLimits) Validate() error {
	pairs := []struct {
		name      string
		free, pre int
	}{
		{"stories active", l.StoriesActiveDefault, l.StoriesActivePremium},
		{"stories weekly", l.StoriesWeeklyDefault, l.StoriesWeeklyPremium},
		{"stories monthly", l.StoriesMonthlyDefault, l.StoriesMonthlyPremium},
		{"story caption", l.StoryCaptionDefault, l.StoryCaptionPremium},
		{"story suggested reactions", l.StorySuggestedReactionsDefault, l.StorySuggestedReactionsPremium},
	}
	for _, p := range pairs {
		if p.free < 1 || p.pre < p.free {
			return errors.New(p.name + " limit: default must be >= 1 and premium >= default")
		}
	}
	if l.StoryCaptionPremium > MaxMessageTextLength {
		return errors.New("story caption limit: premium must be <= 4096")
	}
	if l.TranscribeTrialWeekly < 0 || l.TranscribeTrialWeekly > 1000 {
		return errors.New("transcribe trial weekly number must be between 0 and 1000")
	}
	if l.TranscribeTrialDurationMax < 1 || l.TranscribeTrialDurationMax > 86400 {
		return errors.New("transcribe trial duration max must be between 1 and 86400 seconds")
	}
	return nil
}

// StoriesActive / StoriesWeekly / ... pick the tier for one account.
func (l PremiumGatingLimits) StoriesActive(premium bool) int {
	return pickTier(premium, l.StoriesActiveDefault, l.StoriesActivePremium)
}

func (l PremiumGatingLimits) StoriesWeekly(premium bool) int {
	return pickTier(premium, l.StoriesWeeklyDefault, l.StoriesWeeklyPremium)
}

func (l PremiumGatingLimits) StoriesMonthly(premium bool) int {
	return pickTier(premium, l.StoriesMonthlyDefault, l.StoriesMonthlyPremium)
}

func (l PremiumGatingLimits) StoryCaption(premium bool) int {
	return pickTier(premium, l.StoryCaptionDefault, l.StoryCaptionPremium)
}

func (l PremiumGatingLimits) StorySuggestedReactions(premium bool) int {
	return pickTier(premium, l.StorySuggestedReactionsDefault, l.StorySuggestedReactionsPremium)
}

func pickTier(premium bool, free, pre int) int {
	if premium {
		return pre
	}
	return free
}

// StoryPeriodFree reports whether a story lifetime (seconds) is available
// without Premium. Telegram: 24h is free; 6h, 12h and 48h are Premium.
func StoryPeriodFree(period int) bool {
	return period == DefaultStoryPeriod
}

// StoryPostingStatsQuery asks for the counters of the sent-stories limits.
type StoryPostingStatsQuery struct {
	Owner Peer
	Now   int
	// WeekLimit / MonthLimit are the limits being checked; the store reports
	// the date of the WeekLimit-th (MonthLimit-th) newest story sent after
	// Now-window, i.e. the story whose expiry from the window frees a slot.
	WeekLimit  int
	MonthLimit int
}

// StoryPostingStats are the counters behind stories.canSendStory.
type StoryPostingStats struct {
	// Active is the owner's not-deleted, not-expired story count.
	Active int
	// WeekBlockingDate / MonthBlockingDate are 0 while the owner is under the
	// limit; otherwise the send date of the story that must leave the rolling
	// window before another one can be sent.
	WeekBlockingDate  int
	MonthBlockingDate int
}

// MaxBasicPeerColorID is the last of Telegram's seven basic name colours
// (ids 0..6: red, orange, violet, green, cyan, blue, pink).
const MaxBasicPeerColorID = 6

// FreePeerColor reports whether a name colour may be used without Premium:
// one of the seven basic colours with no background emoji and no
// collectible, or no colour at all. Profile colours are always Premium.
func FreePeerColor(c PeerColor, forProfile bool) bool {
	if c.Empty() {
		return true
	}
	if forProfile || c.Collectible.ID != 0 || c.BackgroundEmojiID != 0 {
		return false
	}
	return !c.HasColor || (c.Color >= 0 && c.Color <= MaxBasicPeerColorID)
}

// VisiblePeerColor returns the colour others (and the owner) see. Premium
// accounts, bots and system accounts show what is stored; for everybody else
// the premium-only parts are hidden without rewriting the stored value, so a
// renewed subscription brings them back (the same rule as the emoji status).
func (u User) VisiblePeerColor(now int64) PeerColor {
	if u.Bot || IsSystemUserID(u.ID) || u.PremiumActiveAt(now) {
		return u.Color
	}
	c := u.Color
	if c.Collectible.ID != 0 {
		return PeerColor{}
	}
	c.BackgroundEmojiID = 0
	if c.HasColor && (c.Color < 0 || c.Color > MaxBasicPeerColorID) {
		return PeerColor{}
	}
	return c
}

// VisibleProfileColor is VisiblePeerColor for the profile colour, which is
// Premium-only as a whole.
func (u User) VisibleProfileColor(now int64) PeerColor {
	if u.Bot || IsSystemUserID(u.ID) || u.PremiumActiveAt(now) {
		return u.ProfileColor
	}
	return PeerColor{}
}

// CustomEmojiSendPolicy describes which custom emoji a sender may put into
// one message (messageEntityCustomEmoji).
type CustomEmojiSendPolicy struct {
	// Unrestricted: Premium sender, Saved Messages, or a system account.
	Unrestricted bool
	// FreeDocumentIDs are custom emoji whose document is marked free
	// (documentAttributeCustomEmoji.free), usable by everybody.
	FreeDocumentIDs map[int64]bool
	// ChatEmojiSetID is the destination supergroup's emoji pack
	// (channels.setEmojiStickers); its emoji are usable by every member.
	ChatEmojiSetID int64
	// DocumentSetIDs maps custom emoji document id -> sticker set id.
	DocumentSetIDs map[int64]int64
}

// Allows reports whether one custom emoji document may be sent.
func (p CustomEmojiSendPolicy) Allows(documentID int64) bool {
	if p.Unrestricted || p.FreeDocumentIDs[documentID] {
		return true
	}
	return p.ChatEmojiSetID != 0 && p.DocumentSetIDs[documentID] == p.ChatEmojiSetID
}

// HasCustomEmojiEntity reports whether entities carry any custom emoji.
func HasCustomEmojiEntity(entities []MessageEntity) bool {
	for _, e := range entities {
		if e.Type == MessageEntityCustomEmoji {
			return true
		}
	}
	return false
}

// StripDisallowedCustomEmoji drops the custom emoji entities the policy does
// not allow, keeping the text (each custom emoji covers its fallback emoji,
// which then shows as a plain emoji) and every other entity. This is
// Telegram's behaviour: a non-premium message is not rejected, its premium
// emoji simply arrive as ordinary emoji.
func StripDisallowedCustomEmoji(entities []MessageEntity, policy CustomEmojiSendPolicy) []MessageEntity {
	if policy.Unrestricted || !HasCustomEmojiEntity(entities) {
		return entities
	}
	out := make([]MessageEntity, 0, len(entities))
	for _, e := range entities {
		if e.Type == MessageEntityCustomEmoji && !policy.Allows(e.DocumentID) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// TranscribeTrialState is a non-premium account's voice-to-text trial in the
// rolling window (messages.transcribedAudio trial_remains_num /
// trial_remains_until_date, app config transcribe_audio_trial_cooldown_until).
type TranscribeTrialState struct {
	// Allowed: the account may transcribe the document now, either because
	// a trial use is left or because this document is already counted in
	// the window (asking again for the same message is free).
	Allowed bool
	// Remaining trial uses left in the window.
	Remaining int
	// UntilDate is when the oldest use leaves the window and a use comes
	// back; 0 when nothing is used.
	UntilDate int
}

// TranscribeTrialStateFromUses derives the state from the send dates of the
// uses inside the window (any order) and whether documentID is among them.
func TranscribeTrialStateFromUses(useDates []int, documentCounted bool, limit int) TranscribeTrialState {
	state := TranscribeTrialState{Remaining: limit - len(useDates)}
	if state.Remaining < 0 {
		state.Remaining = 0
	}
	oldest := 0
	for _, date := range useDates {
		if oldest == 0 || date < oldest {
			oldest = date
		}
	}
	if oldest != 0 {
		state.UntilDate = oldest + TranscribeTrialWindowSeconds
	}
	state.Allowed = documentCounted || state.Remaining > 0
	return state
}
