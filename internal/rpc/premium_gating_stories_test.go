package rpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appstories "telesrv/internal/app/stories"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type storyGatingFixture struct {
	r     *Router
	clk   movableClock
	users *memory.UserStore
	user  domain.User
	rnd   int64
}

func newStoryGatingFixture(t *testing.T, premium bool) *storyGatingFixture {
	return newStoryGatingFixtureWithLimits(t, premium, domain.PremiumGatingLimits{})
}

func newStoryGatingFixtureWithLimits(t *testing.T, premium bool, limits domain.PremiumGatingLimits) *storyGatingFixture {
	t.Helper()
	ctx := context.Background()
	clk := newMovableClock(time.Unix(1_800_000_000, 0))
	users := memory.NewUserStore()
	u := domain.User{AccessHash: 51, Phone: "15550007201", FirstName: "Author"}
	if premium {
		u.PremiumUntil = int(clk.Now().Add(365 * 24 * time.Hour).Unix())
	}
	user, err := users.Create(ctx, u)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	r := New(Config{PremiumGating: limits}, Deps{
		Users:   appusers.NewService(users),
		Stories: appstories.NewService(memory.NewStoryStore()),
		Files:   &fakeFiles{photos: map[int64]domain.Photo{}},
	}, zaptest.NewLogger(t), clk)
	return &storyGatingFixture{r: r, clk: clk, users: users, user: user}
}

// storyErrIs matches the full error message: tgerr.Is compares only the
// type, which drops the numeric suffix of STORY_SEND_FLOOD_*_<date>.
func storyErrIs(err error, message string) bool {
	var tgErr *tgerr.Error
	return errors.As(err, &tgErr) && tgErr.Message == message
}

func (f *storyGatingFixture) ctx() context.Context {
	return WithUserID(context.Background(), f.user.ID)
}

func (f *storyGatingFixture) send(mutate func(*tg.StoriesSendStoryRequest)) (*tg.StoryItem, error) {
	f.rnd++
	req := &tg.StoriesSendStoryRequest{
		Peer:         &tg.InputPeerSelf{},
		Media:        &tg.InputMediaUploadedPhoto{File: &tg.InputFile{ID: f.rnd, Parts: 1, Name: "story.jpg"}},
		PrivacyRules: []tg.InputPrivacyRuleClass{&tg.InputPrivacyValueAllowAll{}},
		RandomID:     f.rnd,
		Period:       86400,
	}
	if mutate != nil {
		mutate(req)
	}
	updates, err := f.r.onStoriesSendStory(f.ctx(), req)
	if err != nil {
		return nil, err
	}
	for _, u := range updates.(*tg.Updates).Updates {
		if su, ok := u.(*tg.UpdateStory); ok {
			if item, ok := su.Story.(*tg.StoryItem); ok {
				return item, nil
			}
		}
	}
	return nil, fmt.Errorf("no story item in %+v", updates)
}

func (f *storyGatingFixture) canSend(t *testing.T) (int, error) {
	t.Helper()
	res, err := f.r.onStoriesCanSendStory(f.ctx(), &tg.InputPeerSelf{})
	if err != nil {
		return 0, err
	}
	return res.CountRemains, nil
}

func TestStoryActiveLimitWithoutPremium(t *testing.T) {
	f := newStoryGatingFixture(t, false)
	if n, err := f.canSend(t); err != nil || n != 3 {
		t.Fatalf("canSendStory = %d, %v want 3", n, err)
	}
	for i := 0; i < 3; i++ {
		if _, err := f.send(nil); err != nil {
			t.Fatalf("story %d: %v", i, err)
		}
	}
	if _, err := f.canSend(t); !tgerr.Is(err, "STORIES_TOO_MUCH") {
		t.Fatalf("canSendStory at the limit = %v, want STORIES_TOO_MUCH", err)
	}
	if _, err := f.send(nil); !tgerr.Is(err, "STORIES_TOO_MUCH") {
		t.Fatalf("4th active story = %v, want STORIES_TOO_MUCH", err)
	}
	// Expired stories free the slots.
	f.clk.advance(25 * time.Hour)
	if n, err := f.canSend(t); err != nil || n != 3 {
		t.Fatalf("canSendStory after expiry = %d, %v want 3", n, err)
	}
}

func TestStoryWeeklyAndMonthlyLimitsWithoutPremium(t *testing.T) {
	f := newStoryGatingFixture(t, false)
	first := f.clk.Now().Unix()
	for i := 0; i < 7; i++ {
		if _, err := f.send(nil); err != nil {
			t.Fatalf("story %d: %v", i, err)
		}
		f.clk.advance(20 * time.Hour) // keeps at most 2 active
	}
	_, err := f.send(nil)
	want := fmt.Sprintf("STORY_SEND_FLOOD_WEEKLY_%d", first+7*86400)
	if !storyErrIs(err, want) {
		t.Fatalf("8th story in a week = %v, want %s", err, want)
	}
	if _, err := f.canSend(t); !storyErrIs(err, want) {
		t.Fatalf("canSendStory = %v, want %s", err, want)
	}
	// Once the first story leaves the week another one fits.
	*f.clk.now = time.Unix(first+7*86400+1, 0)
	if _, err := f.send(nil); err != nil {
		t.Fatalf("story after the week: %v", err)
	}

	// Monthly: with Telegram's values the weekly limit binds first, so use a
	// small monthly limit to see the monthly window.
	limits := domain.DefaultPremiumGatingLimits()
	limits.StoriesWeeklyDefault = 50
	limits.StoriesMonthlyDefault = 5
	m := newStoryGatingFixtureWithLimits(t, false, limits)
	start := m.clk.Now().Unix()
	for i := 0; i < 5; i++ {
		if _, err := m.send(nil); err != nil {
			t.Fatalf("monthly story %d: %v", i, err)
		}
		m.clk.advance(25 * time.Hour)
	}
	wantMonthly := fmt.Sprintf("STORY_SEND_FLOOD_MONTHLY_%d", start+30*86400)
	if _, err := m.send(nil); !storyErrIs(err, wantMonthly) {
		t.Fatalf("6th story in 30 days = %v, want %s", err, wantMonthly)
	}
}

func TestStoryPremiumOnlyOptions(t *testing.T) {
	f := newStoryGatingFixture(t, false)
	if _, err := f.send(func(r *tg.StoriesSendStoryRequest) { r.SetPeriod(6 * 3600) }); !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("6h story without premium = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
	if _, err := f.send(func(r *tg.StoriesSendStoryRequest) { r.Caption = strings.Repeat("a", 201) }); !tgerr.Is(err, "MEDIA_CAPTION_TOO_LONG") {
		t.Fatalf("201-char caption without premium = %v, want MEDIA_CAPTION_TOO_LONG", err)
	}
	twoReactions := []tg.MediaAreaClass{
		&tg.MediaAreaSuggestedReaction{Coordinates: tg.MediaAreaCoordinates{X: 10, Y: 10, W: 10, H: 10}, Reaction: &tg.ReactionEmoji{Emoticon: "❤"}},
		&tg.MediaAreaSuggestedReaction{Coordinates: tg.MediaAreaCoordinates{X: 50, Y: 50, W: 10, H: 10}, Reaction: &tg.ReactionEmoji{Emoticon: "\U0001f44d"}},
	}
	if _, err := f.send(func(r *tg.StoriesSendStoryRequest) { r.SetMediaAreas(twoReactions) }); !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("2 reaction areas without premium = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
	item, err := f.send(func(r *tg.StoriesSendStoryRequest) {
		r.Caption = "see #tag example.com"
		r.SetEntities([]tg.MessageEntityClass{
			&tg.MessageEntityHashtag{Offset: 4, Length: 4},
			&tg.MessageEntityBold{Offset: 0, Length: 3},
			&tg.MessageEntityTextURL{Offset: 9, Length: 11, URL: "https://example.com"},
		})
	})
	if err != nil {
		t.Fatalf("24h story with caption: %v", err)
	}
	if len(item.Entities) != 1 {
		t.Fatalf("non-premium caption entities = %+v, want only the hashtag", item.Entities)
	}
	if _, ok := item.Entities[0].(*tg.MessageEntityHashtag); !ok {
		t.Fatalf("kept entity = %T, want hashtag", item.Entities[0])
	}

	p := newStoryGatingFixture(t, true)
	if _, err := p.send(func(r *tg.StoriesSendStoryRequest) { r.SetPeriod(48 * 3600) }); err != nil {
		t.Fatalf("48h story with premium: %v", err)
	}
	if _, err := p.send(func(r *tg.StoriesSendStoryRequest) { r.Caption = strings.Repeat("a", 2048) }); err != nil {
		t.Fatalf("2048-char caption with premium: %v", err)
	}
	pitem, err := p.send(func(r *tg.StoriesSendStoryRequest) {
		r.Caption = "bold"
		r.SetMediaAreas(twoReactions)
		r.SetEntities([]tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 4}})
	})
	if err != nil {
		t.Fatalf("premium story with formatting and 2 reactions: %v", err)
	}
	if len(pitem.Entities) != 1 {
		t.Fatalf("premium caption entities = %+v, want the bold entity", pitem.Entities)
	}
	if n, err := p.canSend(t); err != nil || n != 100-3 {
		t.Fatalf("premium canSendStory = %d, %v want 97", n, err)
	}

	// After Premium lapses the limits of a free account apply again; stories
	// already posted stay.
	if _, err := p.users.SetPremiumUntil(context.Background(), p.user.ID, int(p.clk.Now().Add(-time.Minute).Unix())); err != nil {
		t.Fatalf("expire premium: %v", err)
	}
	if _, err := p.send(func(r *tg.StoriesSendStoryRequest) { r.SetPeriod(12 * 3600) }); !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("12h story after expiry = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
	if _, err := p.canSend(t); !tgerr.Is(err, "STORIES_TOO_MUCH") {
		t.Fatalf("canSendStory after expiry with 3 active = %v, want STORIES_TOO_MUCH", err)
	}
}
