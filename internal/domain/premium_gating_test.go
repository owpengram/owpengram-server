package domain

import "testing"

func TestPremiumGatingLimitsDefaultsAndValidate(t *testing.T) {
	var zero PremiumGatingLimits
	if got := zero.OrDefault(); got != DefaultPremiumGatingLimits() {
		t.Fatalf("zero OrDefault = %+v, want Telegram defaults", got)
	}
	l := DefaultPremiumGatingLimits()
	if err := l.Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	want := map[string][2]int{
		"active":    {l.StoriesActive(false), l.StoriesActive(true)},
		"weekly":    {l.StoriesWeekly(false), l.StoriesWeekly(true)},
		"monthly":   {l.StoriesMonthly(false), l.StoriesMonthly(true)},
		"caption":   {l.StoryCaption(false), l.StoryCaption(true)},
		"reactions": {l.StorySuggestedReactions(false), l.StorySuggestedReactions(true)},
	}
	telegram := map[string][2]int{
		"active": {3, 100}, "weekly": {7, 700}, "monthly": {30, 3000},
		"caption": {200, 2048}, "reactions": {1, 5},
	}
	for k, v := range telegram {
		if want[k] != v {
			t.Fatalf("%s = %v, want %v", k, want[k], v)
		}
	}
	if l.TranscribeTrialWeekly != 2 || l.TranscribeTrialDurationMax != 300 {
		t.Fatalf("transcribe trial = %d/%d, want 2/300", l.TranscribeTrialWeekly, l.TranscribeTrialDurationMax)
	}

	bad := []func(*PremiumGatingLimits){
		func(l *PremiumGatingLimits) { l.StoriesActiveDefault = 0 },
		func(l *PremiumGatingLimits) { l.StoriesWeeklyPremium = l.StoriesWeeklyDefault - 1 },
		func(l *PremiumGatingLimits) { l.StoryCaptionPremium = 5000 },
		func(l *PremiumGatingLimits) { l.TranscribeTrialWeekly = -1 },
		func(l *PremiumGatingLimits) { l.TranscribeTrialDurationMax = 0 },
	}
	for i, mutate := range bad {
		l := DefaultPremiumGatingLimits()
		mutate(&l)
		if err := l.Validate(); err == nil {
			t.Fatalf("case %d: Validate accepted %+v", i, l)
		}
	}
	off := DefaultPremiumGatingLimits()
	off.TranscribeTrialWeekly = 0
	if err := off.Validate(); err != nil {
		t.Fatalf("trial 0 (off) rejected: %v", err)
	}
}

func TestStoryPeriodFree(t *testing.T) {
	for period, free := range map[int]bool{86400: true, 6 * 3600: false, 12 * 3600: false, 48 * 3600: false} {
		if got := StoryPeriodFree(period); got != free {
			t.Fatalf("StoryPeriodFree(%d) = %v, want %v", period, got, free)
		}
	}
}

func TestFreePeerColor(t *testing.T) {
	cases := []struct {
		name       string
		c          PeerColor
		forProfile bool
		free       bool
	}{
		{"reset", PeerColor{}, false, true},
		{"reset profile", PeerColor{}, true, true},
		{"basic 0", PeerColor{HasColor: true, Color: 0}, false, true},
		{"basic 6", PeerColor{HasColor: true, Color: 6}, false, true},
		{"palette 7", PeerColor{HasColor: true, Color: 7}, false, false},
		{"background emoji", PeerColor{HasColor: true, Color: 2, BackgroundEmojiID: 123}, false, false},
		{"emoji only", PeerColor{BackgroundEmojiID: 123}, false, false},
		{"profile colour", PeerColor{HasColor: true, Color: 1}, true, false},
		{"collectible", PeerColor{Collectible: CollectiblePeerColor{ID: 9}}, false, false},
	}
	for _, tc := range cases {
		if got := FreePeerColor(tc.c, tc.forProfile); got != tc.free {
			t.Fatalf("%s: FreePeerColor = %v, want %v", tc.name, got, tc.free)
		}
	}
}

func TestVisiblePeerColorDegradesAfterPremiumExpiry(t *testing.T) {
	const now = 1_800_000_000
	stored := PeerColor{HasColor: true, Color: 3, BackgroundEmojiID: 555}
	profile := PeerColor{HasColor: true, Color: 4, BackgroundEmojiID: 777}
	u := User{ID: UserIDSequenceBase + 10, Color: stored, ProfileColor: profile, PremiumUntil: now + 100}
	if got := u.VisiblePeerColor(now); got != stored {
		t.Fatalf("premium name colour = %+v, want stored %+v", got, stored)
	}
	if got := u.VisibleProfileColor(now); got != profile {
		t.Fatalf("premium profile colour = %+v, want stored", got)
	}

	u.PremiumUntil = now - 1
	if got := u.VisiblePeerColor(now); got != (PeerColor{HasColor: true, Color: 3}) {
		t.Fatalf("expired name colour = %+v, want basic colour without background emoji", got)
	}
	if got := u.VisibleProfileColor(now); !got.Empty() {
		t.Fatalf("expired profile colour = %+v, want default", got)
	}
	if u.Color != stored || u.ProfileColor != profile {
		t.Fatalf("projection rewrote the stored colours")
	}

	u.Color = PeerColor{HasColor: true, Color: 12}
	if got := u.VisiblePeerColor(now); !got.Empty() {
		t.Fatalf("expired palette colour = %+v, want default", got)
	}
	u.Color = PeerColor{Collectible: CollectiblePeerColor{ID: 42}}
	if got := u.VisiblePeerColor(now); !got.Empty() {
		t.Fatalf("expired collectible colour = %+v, want default", got)
	}

	u.PremiumUntil = now + 100
	if got := u.VisiblePeerColor(now); got != u.Color {
		t.Fatalf("renewed premium = %+v, want the stored colour back", got)
	}

	bot := User{ID: UserIDSequenceBase + 11, Bot: true, Color: stored, ProfileColor: profile}
	if bot.VisiblePeerColor(now) != stored || bot.VisibleProfileColor(now) != profile {
		t.Fatalf("bot colours must stay as stored")
	}
}

func TestStripDisallowedCustomEmoji(t *testing.T) {
	entities := []MessageEntity{
		{Type: MessageEntityBold, Offset: 0, Length: 4},
		{Type: MessageEntityCustomEmoji, Offset: 5, Length: 2, DocumentID: 1001},
		{Type: MessageEntityCustomEmoji, Offset: 8, Length: 2, DocumentID: 2002},
		{Type: MessageEntityCustomEmoji, Offset: 11, Length: 2, DocumentID: 3003},
	}
	all := StripDisallowedCustomEmoji(entities, CustomEmojiSendPolicy{Unrestricted: true})
	if len(all) != 4 {
		t.Fatalf("unrestricted kept %d entities, want 4", len(all))
	}
	none := StripDisallowedCustomEmoji(entities, CustomEmojiSendPolicy{})
	if len(none) != 1 || none[0].Type != MessageEntityBold {
		t.Fatalf("restricted = %+v, want only the bold entity", none)
	}
	policy := CustomEmojiSendPolicy{
		FreeDocumentIDs: map[int64]bool{1001: true},
		ChatEmojiSetID:  77,
		DocumentSetIDs:  map[int64]int64{2002: 77, 3003: 88},
	}
	got := StripDisallowedCustomEmoji(entities, policy)
	if len(got) != 3 || got[1].DocumentID != 1001 || got[2].DocumentID != 2002 {
		t.Fatalf("free+group pack = %+v, want bold, 1001 (free) and 2002 (group pack)", got)
	}
	if plain := []MessageEntity{{Type: MessageEntityItalic, Length: 1}}; len(StripDisallowedCustomEmoji(plain, CustomEmojiSendPolicy{})) != 1 {
		t.Fatalf("entities without custom emoji must be kept")
	}
}

func TestTranscribeTrialStateFromUses(t *testing.T) {
	empty := TranscribeTrialStateFromUses(nil, false, 2)
	if !empty.Allowed || empty.Remaining != 2 || empty.UntilDate != 0 {
		t.Fatalf("no uses = %+v", empty)
	}
	one := TranscribeTrialStateFromUses([]int{1000}, false, 2)
	if !one.Allowed || one.Remaining != 1 || one.UntilDate != 1000+TranscribeTrialWindowSeconds {
		t.Fatalf("one use = %+v", one)
	}
	full := TranscribeTrialStateFromUses([]int{2000, 1000}, false, 2)
	if full.Allowed || full.Remaining != 0 || full.UntilDate != 1000+TranscribeTrialWindowSeconds {
		t.Fatalf("exhausted = %+v, want not allowed until the oldest use expires", full)
	}
	again := TranscribeTrialStateFromUses([]int{2000, 1000}, true, 2)
	if !again.Allowed || again.Remaining != 0 {
		t.Fatalf("already counted document = %+v, want allowed for free", again)
	}
	lowered := TranscribeTrialStateFromUses([]int{1, 2, 3}, false, 2)
	if lowered.Remaining != 0 || lowered.Allowed {
		t.Fatalf("limit lowered below uses = %+v", lowered)
	}
}
