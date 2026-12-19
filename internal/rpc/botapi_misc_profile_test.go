package rpc

import (
	"context"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave4-misc test doubles.

type miscSavedMusicAccount struct {
	AccountService
	music map[int64][]domain.Document
}

func (a *miscSavedMusicAccount) ListSavedMusic(_ context.Context, userID int64, offset, limit int) (domain.SavedMusicList, error) {
	docs := a.music[userID]
	out := domain.SavedMusicList{UserID: userID, Count: len(docs)}
	if offset < len(docs) {
		docs = docs[offset:]
		if len(docs) > limit {
			docs = docs[:limit]
		}
		out.Documents = docs
	}
	return out, nil
}

type miscPrivacy struct {
	PrivacyService
	hidden map[domain.PrivacyKey]bool
}

func (p *miscPrivacy) CanSee(_ context.Context, _, _ int64, key domain.PrivacyKey) (bool, error) {
	return !p.hidden[key], nil
}

type miscGifts struct {
	GiftsService
	saved   []domain.SavedStarGift
	uniques map[int64]domain.UniqueStarGift
	catalog map[int64]domain.StarGift
	filters []domain.SavedStarGiftFilter
}

func (g *miscGifts) ListSavedFiltered(_ context.Context, filter domain.SavedStarGiftFilter) (domain.SavedStarGiftPage, error) {
	g.filters = append(g.filters, filter)
	out := domain.SavedStarGiftPage{}
	for _, saved := range g.saved {
		if saved.Owner != filter.Owner || (filter.ExcludeUnsaved && saved.Unsaved) || (filter.ExcludeSaved && !saved.Unsaved) ||
			(filter.ExcludeUnique && saved.UniqueGiftID != 0) {
			continue
		}
		out.Gifts = append(out.Gifts, saved)
	}
	out.Count = len(out.Gifts)
	return out, nil
}

func (g *miscGifts) UniqueByIDs(_ context.Context, ids []int64) (map[int64]domain.UniqueStarGift, error) {
	out := make(map[int64]domain.UniqueStarGift)
	for _, id := range ids {
		if unique, ok := g.uniques[id]; ok {
			out[id] = unique
		}
	}
	return out, nil
}

func (g *miscGifts) GiftRevisionByID(_ context.Context, id int64) (domain.StarGift, bool, error) {
	gift, ok := g.catalog[id]
	return gift, ok, nil
}

func (g *miscGifts) UniqueBySlug(_ context.Context, slug string) (domain.UniqueStarGift, bool, error) {
	for _, unique := range g.uniques {
		if unique.Slug == slug {
			return unique, true, nil
		}
	}
	return domain.UniqueStarGift{}, false, nil
}

// wave4-misc: getUserProfileAudios follows the saved music privacy setting.
func TestBotAPIGetUserProfileAudios(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	user := f.createUser(t, "15550004311")
	account := &miscSavedMusicAccount{music: map[int64][]domain.Document{user.ID: {{ID: 1}, {ID: 2}, {ID: 3}}}}
	privacy := &miscPrivacy{hidden: map[domain.PrivacyKey]bool{}}
	f.router.deps.Account = account
	f.router.deps.Privacy = privacy
	got, err := f.router.BotAPIGetUserProfileAudios(f.ctx, f.bot.ID, user.ID, 1, 1)
	if err != nil || got.TotalCount != 3 || len(got.Audios) != 1 || got.Audios[0].ID != 2 {
		t.Fatalf("audios = %+v %v", got, err)
	}
	privacy.hidden[domain.PrivacyKeySavedMusic] = true
	got, err = f.router.BotAPIGetUserProfileAudios(f.ctx, f.bot.ID, user.ID, 0, 100)
	if err != nil || got.TotalCount != 0 || len(got.Audios) != 0 {
		t.Fatalf("hidden audios = %+v %v", got, err)
	}
	_, err = f.router.BotAPIGetUserProfileAudios(f.ctx, f.bot.ID, 987654321, 0, 100)
	wantBotAPIText(t, "unknown user", err, "USER_NOT_FOUND")
}

// wave4-misc: getUserPersonalChatMessages reads the last posts of the
// channel on the user's profile.
func TestBotAPIGetUserPersonalChatMessages(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	user := f.createUser(t, "15550004312")
	got, err := f.router.BotAPIGetUserPersonalChatMessages(f.ctx, f.bot.ID, user.ID, 5)
	if err != nil || len(got) != 0 {
		t.Fatalf("no personal channel = %v %v", got, err)
	}
	created, err := f.channels.CreateChannel(f.ctx, user.ID, domain.CreateChannelRequest{CreatorUserID: user.ID, Title: "Blog", Broadcast: true, Date: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.channels.UpdateUsername(f.ctx, user.ID, domain.UpdateChannelUsernameRequest{UserID: user.ID, ChannelID: created.Channel.ID, Username: "blog_misc_test"}); err != nil {
		t.Fatalf("username: %v", err)
	}
	for _, text := range []string{"one", "two", "three"} {
		if _, err := f.channels.SendMessage(f.ctx, user.ID, domain.SendChannelMessageRequest{
			UserID: user.ID, ChannelID: created.Channel.ID, Message: text, Date: int(time.Now().Unix()),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.users.UpdatePersonalChannel(f.ctx, user.ID, created.Channel.ID); err != nil {
		t.Fatal(err)
	}
	got, err = f.router.BotAPIGetUserPersonalChatMessages(f.ctx, f.bot.ID, user.ID, 2)
	if err != nil || len(got) != 2 || got[0].Body != "three" || got[1].Body != "two" {
		t.Fatalf("messages = %+v %v", got, err)
	}
	if got[0].Peer != (domain.Peer{Type: domain.PeerTypeChannel, ID: created.Channel.ID}) {
		t.Fatalf("peer = %+v", got[0].Peer)
	}
	_, err = f.router.BotAPIGetUserPersonalChatMessages(f.ctx, f.bot.ID, user.ID, 21)
	wantBotAPIText(t, "limit", err, "LIMIT_INVALID")
}

// wave4-misc: getUserGifts / getChatGifts never show hidden gifts or the
// sender of a private gift to a bot that does not own them.
func TestBotAPIOwnedGifts(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	user := f.createUser(t, "15550004313")
	sender := f.createUser(t, "15550004314")
	userPeer := domain.Peer{Type: domain.PeerTypeUser, ID: user.ID}
	unique := collectibleEmojiTestGift(user.ID)
	unique.Slug = "plushpepe-1"
	gifts := &miscGifts{
		uniques: map[int64]domain.UniqueStarGift{unique.ID: unique},
		catalog: map[int64]domain.StarGift{11: {ID: 1, Stars: 50}},
		saved: []domain.SavedStarGift{
			{ID: 1, Owner: userPeer, FromUserID: sender.ID, GiftID: 1, RevisionID: 11, Date: 100, Message: "hi"},
			{ID: 2, Owner: userPeer, FromUserID: sender.ID, GiftID: 1, RevisionID: 11, Date: 101, Message: "secret", NameHidden: true},
			{ID: 3, Owner: userPeer, FromUserID: sender.ID, GiftID: 1, RevisionID: 11, Date: 102, Unsaved: true},
			{ID: 4, Owner: userPeer, GiftID: 1, RevisionID: 11, Date: 103, UniqueGiftID: unique.ID},
		},
	}
	f.router.deps.Gifts = gifts
	got, err := f.router.BotAPIGetUserGifts(f.ctx, f.bot.ID, user.ID, domain.BotAPIGiftFilter{ExcludeSaved: true})
	if err != nil {
		t.Fatal(err)
	}
	if last := gifts.filters[len(gifts.filters)-1]; !last.ExcludeUnsaved || last.ExcludeSaved {
		t.Fatalf("filter = %+v", last)
	}
	if got.TotalCount != 3 || len(got.Gifts) != 3 {
		t.Fatalf("gifts = %+v", got)
	}
	if got.Gifts[0].FromUserID != sender.ID || got.Gifts[0].Message != "hi" {
		t.Fatalf("public gift = %+v", got.Gifts[0])
	}
	if got.Gifts[1].FromUserID != 0 || got.Gifts[1].Message != "" {
		t.Fatalf("private gift leaked: %+v", got.Gifts[1])
	}
	if got.Gifts[2].Unique == nil || got.Gifts[2].Unique.Slug != unique.Slug {
		t.Fatalf("unique = %+v", got.Gifts[2])
	}
	if len(got.Users) != 1 || got.Users[0].ID != sender.ID {
		t.Fatalf("users = %+v", got.Users)
	}
	if _, ok := got.Catalog[11]; !ok {
		t.Fatal("catalog missing")
	}

	// A chat the bot does not manage: only saved gifts.
	if _, err := f.router.BotAPIGetChatGifts(f.ctx, f.bot.ID, f.chatID(), domain.BotAPIGiftFilter{}); err != nil {
		t.Fatal(err)
	}
	if last := gifts.filters[len(gifts.filters)-1]; !last.ExcludeUnsaved || last.Owner.Type != domain.PeerTypeChannel {
		t.Fatalf("chat filter = %+v", last)
	}
	f.promoteBot(t, allBotAdminRights())
	if _, err := f.router.BotAPIGetChatGifts(f.ctx, f.bot.ID, f.chatID(), domain.BotAPIGiftFilter{}); err != nil {
		t.Fatal(err)
	}
	if last := gifts.filters[len(gifts.filters)-1]; last.ExcludeUnsaved {
		t.Fatalf("admin chat filter = %+v", last)
	}

	byName, err := f.router.BotAPIGetUniqueGift(f.ctx, f.bot.ID, " PlushPepe-1 ")
	if err != nil || byName.ID != unique.ID {
		t.Fatalf("unique by name = %+v %v", byName, err)
	}
	_, err = f.router.BotAPIGetUniqueGift(f.ctx, f.bot.ID, "nothing-1")
	wantBotAPIText(t, "unknown gift", err, "STARGIFT_SLUG_INVALID")
}

// wave4-misc: the share theme catalog is the one MTProto serves.
func TestBotAPIGetChatShareThemeBackdrops(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	got, err := f.router.BotAPIGetChatShareThemeBackdrops(f.ctx, f.bot.ID)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("backdrops = %#v %v", got, err)
	}
}
