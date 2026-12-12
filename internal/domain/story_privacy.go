package domain

// Telegram story stealth mode periods, mirrored by the app config keys
// stories_stealth_past_period / stories_stealth_future_period /
// stories_stealth_cooldown_period.
const (
	// StoryStealthPastPeriod: views recorded this many seconds before
	// activation are erased.
	StoryStealthPastPeriod = 5 * 60
	// StoryStealthFuturePeriod: views are not recorded for this many seconds
	// after activation.
	StoryStealthFuturePeriod = 25 * 60
	// StoryStealthCooldownPeriod: stealth mode can't be activated again before
	// this many seconds pass (Telegram default 10800).
	StoryStealthCooldownPeriod = 3 * 60 * 60
)

// StoryViewersListGracePeriod is Telegram's story_viewers_expire_period: how
// long after a story expires its full viewers list stays available to a
// non-Premium author. After that only viewers who reacted are listed, while
// views_count is kept; Premium authors keep the full list.
const StoryViewersListGracePeriod = 24 * 60 * 60

// StoryStealthMode is the persisted per-user stealth state. Zero fields mean
// "not set".
type StoryStealthMode struct {
	ActiveUntil   int
	CooldownUntil int
}

// At drops timers that already ran out at now, giving the shape sent in
// storiesStealthMode.
func (m StoryStealthMode) At(now int) StoryStealthMode {
	if m.ActiveUntil <= now {
		m.ActiveUntil = 0
	}
	if m.CooldownUntil <= now {
		m.CooldownUntil = 0
	}
	return m
}

// Active reports whether views must not be recorded at now.
func (m StoryStealthMode) Active(now int) bool {
	return m.ActiveUntil > now
}

// CoolingDown reports whether a new activation must be refused at now.
func (m StoryStealthMode) CoolingDown(now int) bool {
	return m.CooldownUntil > now
}

// StoryStealthActivation is the result of stories.activateStealthMode.
type StoryStealthActivation struct {
	Mode StoryStealthMode
	// Activated is false when the call was refused by the cooldown; Mode is
	// then the unchanged current state.
	Activated bool
	// AffectedOwners are story owners whose recorded views were erased by
	// the "past" part.
	AffectedOwners []Peer
}

// StoryViewersListExpired reports whether a non-Premium author may no longer
// see the full viewers list of story at now.
func StoryViewersListExpired(story Story, now int) bool {
	if story.Owner.Type != PeerTypeUser || story.ExpireDate <= 0 {
		return false
	}
	return now > story.ExpireDate+StoryViewersListGracePeriod
}

// Story feed rank bits, highest first. They follow the order Telegram clients
// use for the story source list (tdesktop Data::Stories::sort): own stories,
// then peers with unread stories, then Premium users (and the service
// notifications account), each group newest first.
const (
	storyFeedRankPremium = 1
	storyFeedRankUnread  = 2
	storyFeedRankSelf    = 4
)

// StoryFeedRank returns the sort group of one story source in
// stories.getAllStories. Higher ranks come first.
func StoryFeedRank(viewerUserID int64, owner Peer, unread, premium bool) int {
	rank := 0
	if owner.Type == PeerTypeUser && owner.ID == viewerUserID {
		rank |= storyFeedRankSelf
	}
	if unread {
		rank |= storyFeedRankUnread
	}
	if owner.Type == PeerTypeUser && (premium || owner.ID == OfficialSystemUserID) {
		rank |= storyFeedRankPremium
	}
	return rank
}

// StoryFeedRankMax bounds a decoded cursor rank.
const StoryFeedRankMax = storyFeedRankSelf | storyFeedRankUnread | storyFeedRankPremium

// PeerStoriesUnread reports whether peer has an active story newer than its
// read boundary.
func PeerStoriesUnread(peer PeerStories) bool {
	for _, story := range peer.Stories {
		if story.ID > peer.MaxReadID {
			return true
		}
	}
	return false
}
