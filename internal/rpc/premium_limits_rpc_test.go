package rpc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func setTestPremiumLimits(t *testing.T, mutate func(*domain.PremiumLimits)) {
	t.Helper()
	limits := domain.DefaultPremiumLimits()
	mutate(&limits)
	domain.SetPremiumLimits(limits)
	t.Cleanup(domain.ResetPremiumLimits)
}

func premiumUntil(active bool) int {
	if active {
		return int(time.Now().Add(time.Hour).Unix())
	}
	return int(time.Now().Add(-time.Hour).Unix()) // expired
}

// --- dialog filters (folders) ---------------------------------------------

func folderUserPeers(from, n int) []domain.DialogFolderPeer {
	out := make([]domain.DialogFolderPeer, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, domain.DialogFolderPeer{Peer: domain.Peer{Type: domain.PeerTypeUser, ID: int64(2000000000 + from + i)}, AccessHash: 1})
	}
	return out
}

func folderInputPeers(from, n int) []tg.InputPeerClass {
	out := make([]tg.InputPeerClass, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, &tg.InputPeerUser{UserID: int64(2000000000 + from + i), AccessHash: 1})
	}
	return out
}

func updateFolderReq(id int, include, exclude []tg.InputPeerClass) *tg.MessagesUpdateDialogFilterRequest {
	req := &tg.MessagesUpdateDialogFilterRequest{ID: id}
	req.SetFilter(&tg.DialogFilter{
		ID:           id,
		Contacts:     true,
		Title:        tg.TextWithEntities{Text: "Folder"},
		IncludePeers: include,
		ExcludePeers: exclude,
	})
	return req
}

func newFolderLimitRouter(t *testing.T, premium int, folders []domain.DialogFolder) (*Router, context.Context) {
	t.Helper()
	ctx := context.Background()
	store := memory.NewUserStore()
	u, err := store.Create(ctx, domain.User{AccessHash: 1, Phone: "15550007701", FirstName: "Folders", PremiumUntil: premium})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	dialogs := &captureDialogs{folderList: domain.DialogFolderList{Folders: folders}}
	r := New(Config{}, Deps{Users: appusers.NewService(store), Dialogs: dialogs}, zaptest.NewLogger(t), clock.System)
	return r, WithUserID(ctx, u.ID)
}

func customFolders(n int) []domain.DialogFolder {
	out := []domain.DialogFolder{{ID: 0}} // the "All chats" entry is never counted
	for i := 0; i < n; i++ {
		out = append(out, domain.DialogFolder{ID: domain.DialogCustomFolderMinID + i, Title: "F", Contacts: true})
	}
	return out
}

// TestDialogFiltersLimitRPC: dialog_filters_limit_* (2 free / 3 Premium
// here) refuses creating one more folder with DIALOG_FILTERS_TOO_MUCH, while
// existing folders stay editable -- also for an account whose Premium
// expired with more folders than the free limit.
func TestDialogFiltersLimitRPC(t *testing.T) {
	setTestPremiumLimits(t, func(l *domain.PremiumLimits) { l.DialogFilters = domain.PremiumLimitPair{Default: 2, Premium: 3} })
	include := folderInputPeers(0, 1)

	r, ctx := newFolderLimitRouter(t, 0, customFolders(1))
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(3, include, nil)); err != nil || !ok {
		t.Fatalf("free 2nd folder = %v, %v", ok, err)
	}
	r, ctx = newFolderLimitRouter(t, 0, customFolders(2))
	if _, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(4, include, nil)); !tgerr.Is(err, "DIALOG_FILTERS_TOO_MUCH") {
		t.Fatalf("free 3rd folder err = %v, want DIALOG_FILTERS_TOO_MUCH", err)
	}
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(3, include, nil)); err != nil || !ok {
		t.Fatalf("free edit existing folder at limit = %v, %v", ok, err)
	}

	r, ctx = newFolderLimitRouter(t, premiumUntil(true), customFolders(2))
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(4, include, nil)); err != nil || !ok {
		t.Fatalf("premium 3rd folder = %v, %v", ok, err)
	}
	r, ctx = newFolderLimitRouter(t, premiumUntil(true), customFolders(3))
	if _, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(5, include, nil)); !tgerr.Is(err, "DIALOG_FILTERS_TOO_MUCH") {
		t.Fatalf("premium 4th folder err = %v, want DIALOG_FILTERS_TOO_MUCH", err)
	}

	r, ctx = newFolderLimitRouter(t, premiumUntil(false), customFolders(3))
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(4, include, nil)); err != nil || !ok {
		t.Fatalf("expired premium edit 3rd folder = %v, %v", ok, err)
	}
	if _, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(5, include, nil)); !tgerr.Is(err, "DIALOG_FILTERS_TOO_MUCH") {
		t.Fatalf("expired premium new folder err = %v, want DIALOG_FILTERS_TOO_MUCH", err)
	}
	// Deleting a folder is always allowed.
	del := &tg.MessagesUpdateDialogFilterRequest{ID: 4}
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, del); err != nil || !ok {
		t.Fatalf("expired premium delete folder = %v, %v", ok, err)
	}
}

// TestDialogFilterChatsLimitRPC: dialog_filters_chats_limit_* (2 free / 3
// Premium here) caps the chats included in -- and excluded from -- one
// folder with FILTER_INCLUDE_TOO_MUCH; a folder already over the limit
// (Premium expired) can be edited as long as it does not grow.
func TestDialogFilterChatsLimitRPC(t *testing.T) {
	setTestPremiumLimits(t, func(l *domain.PremiumLimits) { l.DialogFiltersChats = domain.PremiumLimitPair{Default: 2, Premium: 3} })

	r, ctx := newFolderLimitRouter(t, 0, customFolders(0))
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(0, 2), folderInputPeers(10, 2))); err != nil || !ok {
		t.Fatalf("free at chats limit = %v, %v", ok, err)
	}
	if _, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(0, 3), nil)); !tgerr.Is(err, "FILTER_INCLUDE_TOO_MUCH") {
		t.Fatalf("free 3 included err = %v, want FILTER_INCLUDE_TOO_MUCH", err)
	}
	if _, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(0, 1), folderInputPeers(10, 3))); !tgerr.Is(err, "FILTER_INCLUDE_TOO_MUCH") {
		t.Fatalf("free 3 excluded err = %v, want FILTER_INCLUDE_TOO_MUCH", err)
	}

	r, ctx = newFolderLimitRouter(t, premiumUntil(true), customFolders(0))
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(0, 3), nil)); err != nil || !ok {
		t.Fatalf("premium 3 included = %v, %v", ok, err)
	}
	if _, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(0, 4), nil)); !tgerr.Is(err, "FILTER_INCLUDE_TOO_MUCH") {
		t.Fatalf("premium 4 included err = %v, want FILTER_INCLUDE_TOO_MUCH", err)
	}

	big := customFolders(1)
	big[1].IncludePeers = folderUserPeers(0, 3)
	r, ctx = newFolderLimitRouter(t, premiumUntil(false), big)
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(5, 3), nil)); err != nil || !ok {
		t.Fatalf("expired premium edit same-size folder = %v, %v", ok, err)
	}
	if ok, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(0, 2), nil)); err != nil || !ok {
		t.Fatalf("expired premium shrink folder = %v, %v", ok, err)
	}
	if _, err := r.onMessagesUpdateDialogFilter(ctx, updateFolderReq(2, folderInputPeers(0, 4), nil)); !tgerr.Is(err, "FILTER_INCLUDE_TOO_MUCH") {
		t.Fatalf("expired premium grow folder err = %v, want FILTER_INCLUDE_TOO_MUCH", err)
	}
}

// --- media captions ----------------------------------------------------------

const captionTestDocID = 777

func newCaptionTestRouter(t *testing.T) (*Router, *memory.UserStore, domain.User, domain.User) {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, _ := userStore.Create(ctx, domain.User{AccessHash: 31, Phone: "15550009031", FirstName: "Owner"})
	friend, _ := userStore.Create(ctx, domain.User{AccessHash: 32, Phone: "15550009032", FirstName: "Friend"})
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	files := &fakeFiles{
		docs: map[int64]domain.Document{
			captionTestDocID: {
				ID:         captionTestDocID,
				AccessHash: 7,
				DCID:       2,
				MimeType:   "application/pdf",
				Size:       100,
				Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: "a.pdf"}},
			},
		},
		photos: map[int64]domain.Photo{},
	}
	r := New(Config{DC: 2, IP: "127.0.0.1", Port: 2398}, Deps{
		Users:    appusers.NewService(userStore),
		Messages: appmessages.NewService(messageStore, dialogStore),
		Files:    files,
		Sessions: &captureSessions{},
	}, zaptest.NewLogger(t), clock.System)
	return r, userStore, owner, friend
}

func captionDocMedia() tg.InputMediaClass {
	return &tg.InputMediaDocument{ID: &tg.InputDocument{ID: captionTestDocID, AccessHash: 7}}
}

// TestMediaCaptionLimitRPC: caption_length_limit_* is 1024 without Premium
// and 4096 with it (MEDIA_CAPTION_TOO_LONG), on sendMedia, sendMultiMedia
// and when editing a media caption; plain text messages keep 4096.
func TestMediaCaptionLimitRPC(t *testing.T) {
	ctx := context.Background()
	r, users, owner, friend := newCaptionTestRouter(t)
	peer := &tg.InputPeerUser{UserID: friend.ID, AccessHash: friend.AccessHash}
	ownerCtx := WithUserID(ctx, owner.ID)
	send := func(randomID int64, caption string) (*tg.Message, error) {
		updates, err := r.onMessagesSendMedia(ownerCtx, &tg.MessagesSendMediaRequest{Peer: peer, Media: captionDocMedia(), Message: caption, RandomID: randomID})
		if err != nil {
			return nil, err
		}
		return newMessageFromUpdates(t, updates), nil
	}

	atFree, err := send(7001, strings.Repeat("a", 1024))
	if err != nil {
		t.Fatalf("free caption 1024: %v", err)
	}
	if _, err := send(7002, strings.Repeat("a", 1025)); !tgerr.Is(err, "MEDIA_CAPTION_TOO_LONG") {
		t.Fatalf("free caption 1025 err = %v, want MEDIA_CAPTION_TOO_LONG", err)
	}
	multi := &tg.MessagesSendMultiMediaRequest{Peer: peer, MultiMedia: []tg.InputSingleMedia{
		{Media: captionDocMedia(), RandomID: 7003, Message: "ok"},
		{Media: captionDocMedia(), RandomID: 7004, Message: strings.Repeat("b", 1025)},
	}}
	if _, err := r.onMessagesSendMultiMedia(ownerCtx, multi); !tgerr.Is(err, "MEDIA_CAPTION_TOO_LONG") {
		t.Fatalf("free album caption 1025 err = %v, want MEDIA_CAPTION_TOO_LONG", err)
	}
	editCaption := &tg.MessagesEditMessageRequest{Peer: peer, ID: atFree.ID}
	editCaption.SetMessage(strings.Repeat("c", 1025))
	if _, err := r.onMessagesEditMessage(ownerCtx, editCaption); !tgerr.Is(err, "MEDIA_CAPTION_TOO_LONG") {
		t.Fatalf("free edit caption 1025 err = %v, want MEDIA_CAPTION_TOO_LONG", err)
	}
	// A long plain text message is not a caption.
	text, err := r.onMessagesSendMessage(ownerCtx, &tg.MessagesSendMessageRequest{Peer: peer, Message: "short", RandomID: 7005})
	if err != nil {
		t.Fatalf("send text: %v", err)
	}
	textMsg := newMessageFromUpdates(t, text)
	editText := &tg.MessagesEditMessageRequest{Peer: peer, ID: textMsg.ID}
	editText.SetMessage(strings.Repeat("d", 3000))
	if _, err := r.onMessagesEditMessage(ownerCtx, editText); err != nil {
		t.Fatalf("free edit text to 3000: %v", err)
	}

	if _, err := users.SetPremiumUntil(ctx, owner.ID, premiumUntil(true)); err != nil {
		t.Fatalf("grant premium: %v", err)
	}
	if _, err := send(7006, strings.Repeat("e", 4096)); err != nil {
		t.Fatalf("premium caption 4096: %v", err)
	}
	if _, err := send(7007, strings.Repeat("e", 4097)); !tgerr.Is(err, "MEDIA_CAPTION_TOO_LONG") {
		t.Fatalf("premium caption 4097 err = %v, want MEDIA_CAPTION_TOO_LONG", err)
	}
	editCaption.SetMessage(strings.Repeat("f", 2000))
	if _, err := r.onMessagesEditMessage(ownerCtx, editCaption); err != nil {
		t.Fatalf("premium edit caption 2000: %v", err)
	}

	// Premium expired: the 2000-character caption stays; a new long one is refused.
	if _, err := users.SetPremiumUntil(ctx, owner.ID, premiumUntil(false)); err != nil {
		t.Fatalf("expire premium: %v", err)
	}
	if _, err := send(7008, strings.Repeat("g", 1025)); !tgerr.Is(err, "MEDIA_CAPTION_TOO_LONG") {
		t.Fatalf("expired premium caption 1025 err = %v, want MEDIA_CAPTION_TOO_LONG", err)
	}
}

// TestMediaCaptionLimitConfigured: the limit comes from
// domain.CurrentPremiumLimits (TELESRV_CAPTION_LENGTH_LIMIT_*).
func TestMediaCaptionLimitConfigured(t *testing.T) {
	setTestPremiumLimits(t, func(l *domain.PremiumLimits) { l.CaptionLength = domain.PremiumLimitPair{Default: 10, Premium: 20} })
	r, _, owner, friend := newCaptionTestRouter(t)
	peer := &tg.InputPeerUser{UserID: friend.ID, AccessHash: friend.AccessHash}
	_, err := r.onMessagesSendMedia(WithUserID(context.Background(), owner.ID), &tg.MessagesSendMediaRequest{Peer: peer, Media: captionDocMedia(), Message: strings.Repeat("h", 11), RandomID: 7101})
	if !tgerr.Is(err, "MEDIA_CAPTION_TOO_LONG") {
		t.Fatalf("configured caption 11 err = %v, want MEDIA_CAPTION_TOO_LONG", err)
	}
	if got := domain.BotCaptionLengthLimit(); got != 10 {
		t.Fatalf("BotCaptionLengthLimit = %d, want the free tier 10", got)
	}
}

// --- saved dialogs pins ------------------------------------------------------

type pinnedSavedMessages struct {
	*captureMessages
	pinned []domain.Peer
}

func (s *pinnedSavedMessages) GetPinnedSavedDialogs(_ context.Context, _ int64) (domain.SavedDialogList, error) {
	out := domain.SavedDialogList{}
	for _, p := range s.pinned {
		out.Dialogs = append(out.Dialogs, domain.SavedDialog{Peer: p, Pinned: true})
	}
	return out, nil
}

// TestSavedDialogsPinLimitRPC: saved_dialogs_pinned_limit_* (2 free / 3
// Premium here) refuses pinning one more Saved Messages chat with
// PINNED_TOO_MUCH; re-pinning, unpinning and reordering an existing set
// stay allowed after Premium expires.
func TestSavedDialogsPinLimitRPC(t *testing.T) {
	setTestPremiumLimits(t, func(l *domain.PremiumLimits) { l.SavedDialogsPinned = domain.PremiumLimitPair{Default: 2, Premium: 3} })
	ctx := context.Background()
	store := memory.NewUserStore()
	owner, _ := store.Create(ctx, domain.User{AccessHash: 41, Phone: "15550009041", FirstName: "Owner"})
	var others []domain.User
	for i := 0; i < 4; i++ {
		u, _ := store.Create(ctx, domain.User{AccessHash: int64(42 + i), Phone: "1555000905" + string(rune('0'+i)), FirstName: "P"})
		others = append(others, u)
	}
	userPeer := func(u domain.User) domain.Peer { return domain.Peer{Type: domain.PeerTypeUser, ID: u.ID} }
	dialogPeer := func(u domain.User) tg.InputDialogPeerClass {
		return &tg.InputDialogPeer{Peer: &tg.InputPeerUser{UserID: u.ID, AccessHash: u.AccessHash}}
	}
	messages := &pinnedSavedMessages{captureMessages: &captureMessages{}, pinned: []domain.Peer{userPeer(others[0]), userPeer(others[1])}}
	r := New(Config{}, Deps{Users: appusers.NewService(store), Messages: messages}, zaptest.NewLogger(t), clock.System)
	ownerCtx := WithUserID(ctx, owner.ID)
	pin := func(u domain.User) error {
		req := &tg.MessagesToggleSavedDialogPinRequest{Peer: dialogPeer(u)}
		req.SetPinned(true)
		_, err := r.onMessagesToggleSavedDialogPin(ownerCtx, req)
		return err
	}

	if err := pin(others[2]); !tgerr.Is(err, "PINNED_TOO_MUCH") {
		t.Fatalf("free 3rd pin err = %v, want PINNED_TOO_MUCH", err)
	}
	if err := pin(others[0]); err != nil {
		t.Fatalf("re-pin existing: %v", err)
	}
	if _, err := store.SetPremiumUntil(ctx, owner.ID, premiumUntil(true)); err != nil {
		t.Fatal(err)
	}
	if err := pin(others[2]); err != nil {
		t.Fatalf("premium 3rd pin: %v", err)
	}
	messages.pinned = append(messages.pinned, userPeer(others[2]))
	if err := pin(others[3]); !tgerr.Is(err, "PINNED_TOO_MUCH") {
		t.Fatalf("premium 4th pin err = %v, want PINNED_TOO_MUCH", err)
	}

	if _, err := store.SetPremiumUntil(ctx, owner.ID, premiumUntil(false)); err != nil {
		t.Fatal(err)
	}
	reorder := &tg.MessagesReorderPinnedSavedDialogsRequest{Order: []tg.InputDialogPeerClass{dialogPeer(others[2]), dialogPeer(others[0]), dialogPeer(others[1])}}
	if ok, err := r.onMessagesReorderPinnedSavedDialogs(ownerCtx, reorder); err != nil || !ok {
		t.Fatalf("expired premium reorder 3 pins = %v, %v", ok, err)
	}
	grow := &tg.MessagesReorderPinnedSavedDialogsRequest{Order: []tg.InputDialogPeerClass{dialogPeer(others[3]), dialogPeer(others[2]), dialogPeer(others[0]), dialogPeer(others[1])}}
	if _, err := r.onMessagesReorderPinnedSavedDialogs(ownerCtx, grow); !tgerr.Is(err, "PINNED_TOO_MUCH") {
		t.Fatalf("expired premium grow pins err = %v, want PINNED_TOO_MUCH", err)
	}
	if err := pin(others[3]); !tgerr.Is(err, "PINNED_TOO_MUCH") {
		t.Fatalf("expired premium new pin err = %v, want PINNED_TOO_MUCH", err)
	}
}
