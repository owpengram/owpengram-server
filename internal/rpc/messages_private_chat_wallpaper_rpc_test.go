package rpc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appdialogs "telesrv/internal/app/dialogs"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/seed/appearance"
	"telesrv/internal/store/memory"
)

var _ PrivateChatWallpaperService = (*appmessages.Service)(nil)

type privateWallpaperFixture struct {
	router   *Router
	messages *appmessages.Service
	alice    domain.User // Premium
	bob      domain.User // not Premium
}

func newPrivateWallpaperFixture(t *testing.T) privateWallpaperFixture {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	alice, err := userStore.Create(ctx, domain.User{AccessHash: 3101, Phone: "15550004101", FirstName: "Alice",
		PremiumUntil: int(time.Now().Add(365 * 24 * time.Hour).Unix())})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := userStore.Create(ctx, domain.User{AccessHash: 3102, Phone: "15550004102", FirstName: "Bob"})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	messages := appmessages.NewService(messageStore, dialogStore)
	router := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Dialogs:  appdialogs.NewService(dialogStore),
		Messages: messages,
	}, zaptest.NewLogger(t), clock.System)
	return privateWallpaperFixture{router: router, messages: messages, alice: alice, bob: bob}
}

func (f privateWallpaperFixture) set(t *testing.T, from, to domain.User, req *tg.MessagesSetChatWallPaperRequest) (*tg.Updates, error) {
	t.Helper()
	req.Peer = &tg.InputPeerUser{UserID: to.ID, AccessHash: to.AccessHash}
	got, err := f.router.onMessagesSetChatWallPaper(WithUserID(context.Background(), from.ID), req)
	if err != nil {
		return nil, err
	}
	updates, ok := got.(*tg.Updates)
	if !ok {
		t.Fatalf("setChatWallPaper result = %T, want *tg.Updates", got)
	}
	return updates, nil
}

func (f privateWallpaperFixture) mustSet(t *testing.T, from, to domain.User, req *tg.MessagesSetChatWallPaperRequest) *tg.Updates {
	t.Helper()
	updates, err := f.set(t, from, to, req)
	if err != nil {
		t.Fatalf("setChatWallPaper %d->%d: %v", from.ID, to.ID, err)
	}
	return updates
}

// fullWallpaper returns viewer's userFull(peer).wallpaper projection.
func (f privateWallpaperFixture) fullWallpaper(t *testing.T, viewer, peer domain.User) (tg.WallPaperClass, bool) {
	t.Helper()
	full, err := f.router.onUsersGetFullUser(WithUserID(context.Background(), viewer.ID), &tg.InputUser{UserID: peer.ID, AccessHash: peer.AccessHash})
	if err != nil {
		t.Fatalf("getFullUser %d->%d: %v", viewer.ID, peer.ID, err)
	}
	wp, ok := full.FullUser.GetWallpaper()
	if !ok {
		if full.FullUser.WallpaperOverridden {
			t.Fatalf("userFull %d->%d: wallpaper_overridden without wallpaper", viewer.ID, peer.ID)
		}
		return nil, false
	}
	return wp, full.FullUser.WallpaperOverridden
}

func (f privateWallpaperFixture) history(t *testing.T, owner, peer domain.User) []domain.Message {
	t.Helper()
	list, err := f.messages.GetHistory(context.Background(), owner.ID, domain.MessageFilter{
		HasPeer: true,
		Peer:    domain.Peer{Type: domain.PeerTypeUser, ID: peer.ID},
		Limit:   100,
	})
	if err != nil {
		t.Fatalf("history %d/%d: %v", owner.ID, peer.ID, err)
	}
	return list.Messages
}

func wallpaperServiceMessages(messages []domain.Message) []domain.Message {
	var out []domain.Message
	for _, msg := range messages {
		if msg.Media != nil && msg.Media.ServiceAction != nil && msg.Media.ServiceAction.Kind == domain.MessageServiceActionSetChatWallpaper {
			out = append(out, msg)
		}
	}
	return out
}

func noFileWallpaperReq(id int64, color int) *tg.MessagesSetChatWallPaperRequest {
	req := &tg.MessagesSetChatWallPaperRequest{}
	req.SetWallpaper(&tg.InputWallPaperNoFile{ID: id})
	settings := tg.WallPaperSettings{}
	settings.SetBackgroundColor(color)
	req.SetSettings(settings)
	return req
}

func privateWallpaperAction(t *testing.T, updates *tg.Updates) (*tg.MessageService, *tg.MessageActionSetChatWallPaper) {
	t.Helper()
	for _, update := range updates.Updates {
		newMessage, ok := update.(*tg.UpdateNewMessage)
		if !ok {
			continue
		}
		service, ok := newMessage.Message.(*tg.MessageService)
		if !ok {
			continue
		}
		action, ok := service.Action.(*tg.MessageActionSetChatWallPaper)
		if !ok {
			t.Fatalf("service action = %T, want MessageActionSetChatWallPaper", service.Action)
		}
		return service, action
	}
	t.Fatalf("updates = %#v, want UpdateNewMessage with messageActionSetChatWallPaper", updates.Updates)
	return nil, nil
}

func privateHasNewMessage(updates *tg.Updates) bool {
	for _, update := range updates.Updates {
		if _, ok := update.(*tg.UpdateNewMessage); ok {
			return true
		}
	}
	return false
}

func privatePeerWallpaperUpdate(t *testing.T, updates *tg.Updates, peerUserID int64) *tg.UpdatePeerWallpaper {
	t.Helper()
	for _, update := range updates.Updates {
		u, ok := update.(*tg.UpdatePeerWallpaper)
		if !ok {
			continue
		}
		peer, ok := u.Peer.(*tg.PeerUser)
		if !ok || peer.UserID != peerUserID {
			t.Fatalf("updatePeerWallpaper peer = %#v, want user %d", u.Peer, peerUserID)
		}
		return u
	}
	t.Fatalf("updates = %#v, want updatePeerWallpaper", updates.Updates)
	return nil
}

func wantNoFileWallpaper(t *testing.T, label string, wp tg.WallPaperClass, id int64, color int) {
	t.Helper()
	noFile, ok := wp.(*tg.WallPaperNoFile)
	if !ok || noFile.ID != id {
		t.Fatalf("%s wallpaper = %T %#v, want wallPaperNoFile id %d", label, wp, wp, id)
	}
	settings, ok := noFile.GetSettings()
	if !ok {
		t.Fatalf("%s wallpaper settings missing", label)
	}
	if got, ok := settings.GetBackgroundColor(); !ok || got != color {
		t.Fatalf("%s background color = %#x ok=%v, want %#x", label, got, ok, color)
	}
}

func TestPrivateChatWallpaperForSelfOnlyAndApplyViaID(t *testing.T) {
	f := newPrivateWallpaperFixture(t)
	const w1 = int64(940000000000000001)

	// Alice sets a wallpaper for herself only.
	updates := f.mustSet(t, f.alice, f.bob, noFileWallpaperReq(w1, 0x112233))
	service, action := privateWallpaperAction(t, updates)
	if action.Same || action.ForBoth || !service.Out {
		t.Fatalf("action same=%v for_both=%v out=%v, want plain outgoing set", action.Same, action.ForBoth, service.Out)
	}
	wantNoFileWallpaper(t, "service", action.Wallpaper, w1, 0x112233)
	own := privatePeerWallpaperUpdate(t, updates, f.bob.ID)
	if wp, ok := own.GetWallpaper(); !ok || own.WallpaperOverridden {
		t.Fatalf("caller updatePeerWallpaper = %#v, want own wallpaper, not overridden", own)
	} else {
		wantNoFileWallpaper(t, "caller update", wp, w1, 0x112233)
	}
	if wp, overridden := f.fullWallpaper(t, f.alice, f.bob); wp == nil || overridden {
		t.Fatalf("alice userFull wallpaper = %#v overridden=%v, want set", wp, overridden)
	} else {
		wantNoFileWallpaper(t, "alice userFull", wp, w1, 0x112233)
	}
	if wp, _ := f.fullWallpaper(t, f.bob, f.alice); wp != nil {
		t.Fatalf("bob userFull wallpaper = %#v, want none until he applies it", wp)
	}

	// Bob got the same service message as an incoming invitation.
	bobMessages := wallpaperServiceMessages(f.history(t, f.bob, f.alice))
	if len(bobMessages) != 1 || bobMessages[0].Out {
		t.Fatalf("bob wallpaper service messages = %#v, want one incoming", bobMessages)
	}
	incoming := tgMessage(bobMessages[0])
	incomingService, ok := incoming.(*tg.MessageService)
	if !ok {
		t.Fatalf("bob service message = %T, want MessageService", incoming)
	}
	incomingAction, ok := incomingService.Action.(*tg.MessageActionSetChatWallPaper)
	if !ok || incomingAction.Same || incomingAction.ForBoth {
		t.Fatalf("bob service action = %#v, want plain invitation", incomingService.Action)
	}
	wantNoFileWallpaper(t, "bob invitation", incomingAction.Wallpaper, w1, 0x112233)

	// Bob applies it from the message, customizing the settings.
	apply := &tg.MessagesSetChatWallPaperRequest{}
	apply.SetID(bobMessages[0].ID)
	settings := tg.WallPaperSettings{}
	settings.SetBackgroundColor(0x445566)
	apply.SetSettings(settings)
	updates = f.mustSet(t, f.bob, f.alice, apply)
	_, action = privateWallpaperAction(t, updates)
	if !action.Same || action.ForBoth {
		t.Fatalf("apply action same=%v for_both=%v, want same", action.Same, action.ForBoth)
	}
	wantNoFileWallpaper(t, "apply service", action.Wallpaper, w1, 0x445566)
	if wp, overridden := f.fullWallpaper(t, f.bob, f.alice); wp == nil || overridden {
		t.Fatalf("bob userFull after apply = %#v overridden=%v", wp, overridden)
	} else {
		wantNoFileWallpaper(t, "bob userFull", wp, w1, 0x445566)
	}
	if wp, _ := f.fullWallpaper(t, f.alice, f.bob); wp == nil {
		t.Fatalf("alice userFull lost her wallpaper after bob applied")
	} else {
		wantNoFileWallpaper(t, "alice userFull after apply", wp, w1, 0x112233)
	}
	aliceMessages := wallpaperServiceMessages(f.history(t, f.alice, f.bob))
	if len(aliceMessages) != 2 || aliceMessages[0].Out == aliceMessages[1].Out {
		t.Fatalf("alice wallpaper service messages = %d, want her set + bob's same", len(aliceMessages))
	}

	// Applying the same wallpaper again changes nothing: no new message.
	updates = f.mustSet(t, f.bob, f.alice, apply)
	if privateHasNewMessage(updates) {
		t.Fatalf("re-applying an unchanged wallpaper sent a service message")
	}

	// An id that is not a wallpaper service message of this chat is rejected.
	bad := &tg.MessagesSetChatWallPaperRequest{}
	bad.SetID(999999)
	if _, err := f.set(t, f.bob, f.alice, bad); err == nil || !strings.Contains(err.Error(), "MESSAGE_ID_INVALID") {
		t.Fatalf("apply unknown id err = %v, want MESSAGE_ID_INVALID", err)
	}
}

func TestPrivateChatWallpaperForBothRequiresPremiumAndPeerCanRevert(t *testing.T) {
	f := newPrivateWallpaperFixture(t)
	const (
		bobOwn  = int64(940000000000000011)
		forced  = int64(940000000000000012)
		forced2 = int64(940000000000000013)
	)

	// Not Premium: for_both is refused and nothing is stored.
	req := noFileWallpaperReq(forced, 0x101010)
	req.SetForBoth(true)
	if _, err := f.set(t, f.bob, f.alice, req); err == nil || !strings.Contains(err.Error(), "PREMIUM_ACCOUNT_REQUIRED") {
		t.Fatalf("non-premium for_both err = %v, want PREMIUM_ACCOUNT_REQUIRED", err)
	}
	if wp, _ := f.fullWallpaper(t, f.bob, f.alice); wp != nil {
		t.Fatalf("refused for_both stored %#v", wp)
	}

	// Bob has his own wallpaper first.
	f.mustSet(t, f.bob, f.alice, noFileWallpaperReq(bobOwn, 0x0000aa))
	bobBefore := len(wallpaperServiceMessages(f.history(t, f.bob, f.alice)))

	// Premium Alice forces one on both sides.
	req = noFileWallpaperReq(forced, 0x00aa00)
	req.SetForBoth(true)
	updates := f.mustSet(t, f.alice, f.bob, req)
	_, action := privateWallpaperAction(t, updates)
	if !action.ForBoth || action.Same {
		t.Fatalf("for_both action same=%v for_both=%v", action.Same, action.ForBoth)
	}
	if wp, overridden := f.fullWallpaper(t, f.alice, f.bob); wp == nil || overridden {
		t.Fatalf("alice userFull = %#v overridden=%v, want own (not overridden)", wp, overridden)
	} else {
		wantNoFileWallpaper(t, "alice", wp, forced, 0x00aa00)
	}
	if wp, overridden := f.fullWallpaper(t, f.bob, f.alice); wp == nil || !overridden {
		t.Fatalf("bob userFull = %#v overridden=%v, want forced + overridden", wp, overridden)
	} else {
		wantNoFileWallpaper(t, "bob", wp, forced, 0x00aa00)
	}
	bobMessages := wallpaperServiceMessages(f.history(t, f.bob, f.alice))
	if len(bobMessages) != bobBefore+1 {
		t.Fatalf("bob wallpaper messages = %d, want %d", len(bobMessages), bobBefore+1)
	}
	last := bobMessages[0]
	for _, msg := range bobMessages {
		if msg.ID > last.ID {
			last = msg
		}
	}
	if last.Out || !last.Media.ServiceAction.ChatWallpaper.ForBoth {
		t.Fatalf("bob last wallpaper message = %#v, want incoming for_both", last.Media.ServiceAction.ChatWallpaper)
	}

	// A second for_both keeps bob's original wallpaper as the revert target.
	req = noFileWallpaperReq(forced2, 0x00bb00)
	req.SetForBoth(true)
	f.mustSet(t, f.alice, f.bob, req)
	if wp, overridden := f.fullWallpaper(t, f.bob, f.alice); wp == nil || !overridden {
		t.Fatalf("bob userFull after 2nd for_both = %#v overridden=%v", wp, overridden)
	} else {
		wantNoFileWallpaper(t, "bob 2nd", wp, forced2, 0x00bb00)
	}

	// Bob reverts: his own wallpaper comes back, Alice keeps hers, no message.
	revert := &tg.MessagesSetChatWallPaperRequest{}
	revert.SetRevert(true)
	bobBefore = len(wallpaperServiceMessages(f.history(t, f.bob, f.alice)))
	updates = f.mustSet(t, f.bob, f.alice, revert)
	if privateHasNewMessage(updates) {
		t.Fatalf("revert sent a service message")
	}
	own := privatePeerWallpaperUpdate(t, updates, f.alice.ID)
	if wp, ok := own.GetWallpaper(); !ok || own.WallpaperOverridden {
		t.Fatalf("revert updatePeerWallpaper = %#v, want own restored wallpaper", own)
	} else {
		wantNoFileWallpaper(t, "revert update", wp, bobOwn, 0x0000aa)
	}
	if wp, overridden := f.fullWallpaper(t, f.bob, f.alice); wp == nil || overridden {
		t.Fatalf("bob userFull after revert = %#v overridden=%v", wp, overridden)
	} else {
		wantNoFileWallpaper(t, "bob reverted", wp, bobOwn, 0x0000aa)
	}
	if wp, _ := f.fullWallpaper(t, f.alice, f.bob); wp == nil {
		t.Fatalf("alice lost her wallpaper on bob's revert")
	} else {
		wantNoFileWallpaper(t, "alice after revert", wp, forced2, 0x00bb00)
	}
	if got := len(wallpaperServiceMessages(f.history(t, f.bob, f.alice))); got != bobBefore {
		t.Fatalf("bob wallpaper messages after revert = %d, want %d", got, bobBefore)
	}

	// Reverting again (nothing overridden) changes nothing.
	updates = f.mustSet(t, f.bob, f.alice, revert)
	if wp, ok := privatePeerWallpaperUpdate(t, updates, f.alice.ID).GetWallpaper(); !ok {
		t.Fatalf("second revert reported no wallpaper")
	} else {
		wantNoFileWallpaper(t, "second revert", wp, bobOwn, 0x0000aa)
	}
}

func TestPrivateChatWallpaperForBothOverPeerWithoutWallpaperRevertsToNone(t *testing.T) {
	f := newPrivateWallpaperFixture(t)
	req := noFileWallpaperReq(940000000000000021, 0x123456)
	req.SetForBoth(true)
	f.mustSet(t, f.alice, f.bob, req)
	if wp, overridden := f.fullWallpaper(t, f.bob, f.alice); wp == nil || !overridden {
		t.Fatalf("bob userFull = %#v overridden=%v, want forced", wp, overridden)
	}
	revert := &tg.MessagesSetChatWallPaperRequest{}
	revert.SetRevert(true)
	updates := f.mustSet(t, f.bob, f.alice, revert)
	if _, ok := privatePeerWallpaperUpdate(t, updates, f.alice.ID).GetWallpaper(); ok {
		t.Fatalf("revert to nothing still reports a wallpaper")
	}
	if wp, _ := f.fullWallpaper(t, f.bob, f.alice); wp != nil {
		t.Fatalf("bob userFull after revert = %#v, want none", wp)
	}
}

func TestPrivateChatWallpaperRemoveOnlyClearsCaller(t *testing.T) {
	f := newPrivateWallpaperFixture(t)
	const w = int64(940000000000000031)
	req := noFileWallpaperReq(w, 0x654321)
	req.SetForBoth(true)
	f.mustSet(t, f.alice, f.bob, req)
	aliceBefore := len(wallpaperServiceMessages(f.history(t, f.alice, f.bob)))

	updates := f.mustSet(t, f.alice, f.bob, &tg.MessagesSetChatWallPaperRequest{})
	if privateHasNewMessage(updates) {
		t.Fatalf("remove sent a service message")
	}
	if _, ok := privatePeerWallpaperUpdate(t, updates, f.bob.ID).GetWallpaper(); ok {
		t.Fatalf("remove updatePeerWallpaper still carries a wallpaper")
	}
	if wp, _ := f.fullWallpaper(t, f.alice, f.bob); wp != nil {
		t.Fatalf("alice userFull after remove = %#v, want none", wp)
	}
	if wp, overridden := f.fullWallpaper(t, f.bob, f.alice); wp == nil || !overridden {
		t.Fatalf("bob userFull after alice removed = %#v overridden=%v, want untouched", wp, overridden)
	}
	if got := len(wallpaperServiceMessages(f.history(t, f.alice, f.bob))); got != aliceBefore {
		t.Fatalf("alice wallpaper messages after remove = %d, want %d", got, aliceBefore)
	}

	// Bob replacing the forced wallpaper with his own drops the override.
	f.mustSet(t, f.bob, f.alice, noFileWallpaperReq(940000000000000032, 0x111111))
	if wp, overridden := f.fullWallpaper(t, f.bob, f.alice); wp == nil || overridden {
		t.Fatalf("bob userFull after own set = %#v overridden=%v, want own", wp, overridden)
	}
}

func TestPrivateChatWallpaperCatalogSlugAndInvalid(t *testing.T) {
	f := newPrivateWallpaperFixture(t)
	var slug string
	for _, wp := range appearance.Default().Wallpapers {
		if wp.Slug != "" && wp.Document.ID != 0 {
			slug = wp.Slug
			break
		}
	}
	if slug == "" {
		t.Skip("appearance catalog has no file wallpaper")
	}
	req := &tg.MessagesSetChatWallPaperRequest{}
	req.SetWallpaper(&tg.InputWallPaperSlug{Slug: slug})
	updates := f.mustSet(t, f.alice, f.bob, req)
	_, action := privateWallpaperAction(t, updates)
	if file, ok := action.Wallpaper.(*tg.WallPaper); !ok || file.Slug != slug {
		t.Fatalf("slug service wallpaper = %T %#v, want catalog wallPaper", action.Wallpaper, action.Wallpaper)
	}
	if wp, _ := f.fullWallpaper(t, f.alice, f.bob); wp == nil {
		t.Fatalf("alice userFull missing catalog wallpaper")
	} else if file, ok := wp.(*tg.WallPaper); !ok || file.Slug != slug {
		t.Fatalf("alice userFull wallpaper = %T, want catalog wallPaper", wp)
	}

	bad := &tg.MessagesSetChatWallPaperRequest{}
	bad.SetWallpaper(&tg.InputWallPaperSlug{Slug: "definitely-not-a-wallpaper"})
	if _, err := f.set(t, f.alice, f.bob, bad); err == nil || !strings.Contains(err.Error(), "WALLPAPER_INVALID") {
		t.Fatalf("unknown slug err = %v, want WALLPAPER_INVALID", err)
	}
}

func TestPrivateChatWallpaperServiceActionEncodes(t *testing.T) {
	for _, action := range []*domain.MessageChatWallpaperAction{
		nil,
		{Wallpaper: domain.Wallpaper{ID: 7, NoFile: true}, Same: true},
		{Wallpaper: domain.Wallpaper{ID: 8, NoFile: true, Settings: domain.WallpaperSettings{HasBackgroundColor: true, BackgroundColor: 1}}, ForBoth: true},
	} {
		msg := tgMessage(domain.Message{
			ID:          1,
			OwnerUserID: 1000000001,
			Peer:        domain.Peer{Type: domain.PeerTypeUser, ID: 1000000002},
			From:        domain.Peer{Type: domain.PeerTypeUser, ID: 1000000001},
			Date:        1700000000,
			Out:         true,
			Media: &domain.MessageMedia{Kind: domain.MessageMediaKindService, ServiceAction: &domain.MessageServiceAction{
				Kind: domain.MessageServiceActionSetChatWallpaper, ChatWallpaper: action,
			}},
		})
		var buf bin.Buffer
		if err := msg.Encode(&buf); err != nil {
			t.Fatalf("encode service message with %#v: %v", action, err)
		}
	}
}
