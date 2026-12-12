package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

const (
	gatingPaidEmojiID = int64(91001)
	gatingFreeEmojiID = int64(91002)
	gatingFreeEffect  = int64(5001)
	gatingPaidEffect  = int64(5002)
)

type premiumGatingFixture struct {
	r       *Router
	clk     movableClock
	users   *memory.UserStore
	free    domain.User
	premium domain.User
	friend  domain.User
}

func newPremiumGatingFixture(t *testing.T) premiumGatingFixture {
	t.Helper()
	ctx := context.Background()
	clk := newMovableClock(time.Unix(1_800_000_000, 0))
	premiumUntil := int(clk.Now().Add(24 * time.Hour).Unix())
	users := memory.NewUserStore()
	free, _ := users.Create(ctx, domain.User{AccessHash: 41, Phone: "15550007101", FirstName: "Free"})
	premium, _ := users.Create(ctx, domain.User{AccessHash: 42, Phone: "15550007102", FirstName: "Premium", PremiumUntil: premiumUntil})
	friend, _ := users.Create(ctx, domain.User{AccessHash: 43, Phone: "15550007103", FirstName: "Friend"})
	dialogs := memory.NewDialogStore()
	messages := memory.NewMessageStore(dialogs)
	emoji := func(id int64, free bool) domain.Document {
		return domain.Document{ID: id, AccessHash: 1, DCID: 2, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrCustomEmoji, Alt: "\U0001f600", Free: free, StickerSetID: 4242, StickerSetAccessHash: 1},
		}}
	}
	files := &fakeFiles{
		docs:   map[int64]domain.Document{gatingPaidEmojiID: emoji(gatingPaidEmojiID, false), gatingFreeEmojiID: emoji(gatingFreeEmojiID, true)},
		photos: map[int64]domain.Photo{},
		effects: []domain.AvailableEffect{
			{ID: gatingFreeEffect, Emoticon: "\U0001f44d", EffectStickerID: 1},
			{ID: gatingPaidEffect, Emoticon: "\U0001f4a5", EffectStickerID: 2, PremiumRequired: true},
		},
	}
	r := New(Config{DC: 2, IP: "127.0.0.1", Port: 2398}, Deps{
		Users:    appusers.NewService(users),
		Messages: appmessages.NewService(messages, dialogs),
		Files:    files,
		Sessions: &captureSessions{},
	}, zaptest.NewLogger(t), clk)
	return premiumGatingFixture{r: r, clk: clk, users: users, free: free, premium: premium, friend: friend}
}

// gatingEmojiText is "😀 😀 hi": two custom emoji (paid, free) and a bold word.
func gatingEmojiEntities() []tg.MessageEntityClass {
	return []tg.MessageEntityClass{
		&tg.MessageEntityCustomEmoji{Offset: 0, Length: 2, DocumentID: gatingPaidEmojiID},
		&tg.MessageEntityCustomEmoji{Offset: 3, Length: 2, DocumentID: gatingFreeEmojiID},
		&tg.MessageEntityBold{Offset: 6, Length: 2},
	}
}

const gatingEmojiText = "\U0001f600 \U0001f600 hi"

func customEmojiIDs(entities []tg.MessageEntityClass) []int64 {
	out := []int64{}
	for _, e := range entities {
		if ce, ok := e.(*tg.MessageEntityCustomEmoji); ok {
			out = append(out, ce.DocumentID)
		}
	}
	return out
}

func (f premiumGatingFixture) send(t *testing.T, from domain.User, peer tg.InputPeerClass, rnd int64) *tg.Message {
	t.Helper()
	updates, err := f.r.onMessagesSendMessage(WithUserID(context.Background(), from.ID), &tg.MessagesSendMessageRequest{
		Peer: peer, Message: gatingEmojiText, RandomID: rnd, Entities: gatingEmojiEntities(),
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	return newMessageFromUpdates(t, updates)
}

func TestCustomEmojiGateOnSend(t *testing.T) {
	f := newPremiumGatingFixture(t)
	toFriend := &tg.InputPeerUser{UserID: f.friend.ID, AccessHash: f.friend.AccessHash}

	// Without Premium the paid emoji is dropped (not rejected), the free emoji
	// and the other entities stay.
	msg := f.send(t, f.free, toFriend, 1)
	if ids := customEmojiIDs(msg.Entities); len(ids) != 1 || ids[0] != gatingFreeEmojiID {
		t.Fatalf("free sender custom emoji = %v, want only the free one", ids)
	}
	if len(msg.Entities) != 2 || msg.Message != gatingEmojiText {
		t.Fatalf("free sender message = %q %+v, want text kept and the bold entity", msg.Message, msg.Entities)
	}

	// Saved Messages: no restriction.
	self := f.send(t, f.free, &tg.InputPeerSelf{}, 2)
	if ids := customEmojiIDs(self.Entities); len(ids) != 2 {
		t.Fatalf("saved messages custom emoji = %v, want both", ids)
	}

	// Premium: no restriction.
	toFriendFromPremium := f.send(t, f.premium, toFriend, 3)
	if ids := customEmojiIDs(toFriendFromPremium.Entities); len(ids) != 2 {
		t.Fatalf("premium custom emoji = %v, want both", ids)
	}

	// Once Premium lapses the same sender is limited.
	f.clk.advance(48 * time.Hour)
	expired := f.send(t, f.premium, toFriend, 4)
	if ids := customEmojiIDs(expired.Entities); len(ids) != 1 || ids[0] != gatingFreeEmojiID {
		t.Fatalf("expired premium custom emoji = %v, want only the free one", ids)
	}
	// ...and the message sent while premium keeps its emoji.
	got, err := f.r.onMessagesGetMessages(WithUserID(context.Background(), f.premium.ID), []tg.InputMessageClass{&tg.InputMessageID{ID: toFriendFromPremium.ID}})
	if err != nil {
		t.Fatalf("getMessages: %v", err)
	}
	if ids := customEmojiIDs(singleStoredMessage(t, got).Entities); len(ids) != 2 {
		t.Fatalf("stored premium message lost its emoji after expiry: %v", ids)
	}
}

func TestCustomEmojiGateOnEdit(t *testing.T) {
	f := newPremiumGatingFixture(t)
	ctx := WithUserID(context.Background(), f.free.ID)
	toFriend := &tg.InputPeerUser{UserID: f.friend.ID, AccessHash: f.friend.AccessHash}
	updates, err := f.r.onMessagesSendMessage(ctx, &tg.MessagesSendMessageRequest{Peer: toFriend, Message: "plain", RandomID: 11})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	sent := newMessageFromUpdates(t, updates)
	edit := &tg.MessagesEditMessageRequest{Peer: toFriend, ID: sent.ID}
	edit.SetMessage(gatingEmojiText)
	edit.SetEntities(gatingEmojiEntities())
	if _, err := f.r.onMessagesEditMessage(ctx, edit); err != nil {
		t.Fatalf("edit: %v", err)
	}
	got, err := f.r.onMessagesGetMessages(ctx, []tg.InputMessageClass{&tg.InputMessageID{ID: sent.ID}})
	if err != nil {
		t.Fatalf("getMessages: %v", err)
	}
	stored := singleStoredMessage(t, got)
	if ids := customEmojiIDs(stored.Entities); len(ids) != 1 || ids[0] != gatingFreeEmojiID {
		t.Fatalf("edited custom emoji = %v, want only the free one", ids)
	}
	if stored.Message != gatingEmojiText {
		t.Fatalf("edited text = %q", stored.Message)
	}
}

func TestMessageEffectPremiumGate(t *testing.T) {
	f := newPremiumGatingFixture(t)
	toFriend := &tg.InputPeerUser{UserID: f.friend.ID, AccessHash: f.friend.AccessHash}
	send := func(from domain.User, rnd, effect int64) error {
		req := &tg.MessagesSendMessageRequest{Peer: toFriend, Message: "boom", RandomID: rnd}
		req.SetEffect(effect)
		_, err := f.r.onMessagesSendMessage(WithUserID(context.Background(), from.ID), req)
		return err
	}
	if err := send(f.free, 21, gatingFreeEffect); err != nil {
		t.Fatalf("free effect without premium: %v", err)
	}
	if err := send(f.free, 22, gatingPaidEffect); !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("premium effect without premium = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
	if err := send(f.free, 23, 999); !tgerr.Is(err, "EFFECT_ID_INVALID") {
		t.Fatalf("unknown effect = %v, want EFFECT_ID_INVALID", err)
	}
	if err := send(f.premium, 24, gatingPaidEffect); err != nil {
		t.Fatalf("premium effect with premium: %v", err)
	}
	f.clk.advance(48 * time.Hour)
	if err := send(f.premium, 25, gatingPaidEffect); !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("premium effect after expiry = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
}

func TestAccountUpdateColorPremiumGate(t *testing.T) {
	f := newPremiumGatingFixture(t)
	update := func(u domain.User, forProfile bool, color int, bg int64) error {
		c := &tg.PeerColor{}
		c.SetColor(color)
		if bg != 0 {
			c.SetBackgroundEmojiID(bg)
		}
		req := &tg.AccountUpdateColorRequest{}
		req.SetForProfile(forProfile)
		req.SetColor(c)
		_, err := f.r.onAccountUpdateColor(WithUserID(context.Background(), u.ID), req)
		return err
	}
	for _, tc := range []struct {
		name       string
		forProfile bool
		color      int
		bg         int64
	}{
		{"basic name colour", false, 5, 0},
		{"basic colour 0", false, 0, 0},
		{"palette colour", false, 9, 0},
		{"background emoji", false, 2, 123456},
		{"profile colour", true, 1, 0},
	} {
		if err := update(f.free, tc.forProfile, tc.color, tc.bg); !tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED") {
			t.Fatalf("%s without premium = %v, want PREMIUM_ACCOUNT_REQUIRED", tc.name, err)
		}
	}
	// Resetting is always allowed.
	for _, forProfile := range []bool{false, true} {
		if _, err := f.r.onAccountUpdateColor(WithUserID(context.Background(), f.free.ID), &tg.AccountUpdateColorRequest{ForProfile: forProfile}); err != nil {
			t.Fatalf("reset (profile=%v) without premium: %v", forProfile, err)
		}
	}

	if err := update(f.premium, false, 2, 123456); err != nil {
		t.Fatalf("background emoji with premium: %v", err)
	}
	if err := update(f.premium, true, 4, 777); err != nil {
		t.Fatalf("profile colour with premium: %v", err)
	}
	stored, _, _ := f.users.ByID(context.Background(), f.premium.ID)
	out := &tg.User{}
	applyTgUserColorFields(out, stored)
	if _, ok := out.GetProfileColor(); !ok {
		t.Fatalf("premium user profile colour not projected")
	}

	// After expiry the stored colours stay but the premium parts are not shown.
	if _, err := f.users.SetPremiumUntil(context.Background(), f.premium.ID, int(time.Now().Add(-time.Hour).Unix())); err != nil {
		t.Fatalf("expire premium: %v", err)
	}
	reloaded, _, _ := f.users.ByID(context.Background(), f.premium.ID)
	if reloaded.Color.BackgroundEmojiID != 123456 || reloaded.ProfileColor.Empty() {
		t.Fatalf("stored colours rewritten on expiry: %+v / %+v", reloaded.Color, reloaded.ProfileColor)
	}
	out = &tg.User{}
	applyTgUserColorFields(out, reloaded)
	if c, ok := out.GetColor(); ok {
		t.Fatalf("expired premium still shows a name colour: %+v", c)
	}
	if _, ok := out.GetProfileColor(); ok {
		t.Fatalf("expired premium still shows a profile colour")
	}
}
