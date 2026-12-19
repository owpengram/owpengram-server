package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appaccount "telesrv/internal/app/account"
	appbots "telesrv/internal/app/bots"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// fakeStickerEditorFiles adds the sticker set editor surface to fakeFiles:
// it records what the router asks for and applies the same ownership rule
// as app/files (a bot edits the sets it created, a user their own sets).
type fakeStickerEditorFiles struct {
	*fakeFiles
	calls    []string
	editor   domain.StickerSetEditor
	prepared []domain.StickerFileInput
	item     domain.StickerSetItemInput
	change   domain.StickerChange
	thumb    domain.StickerSetThumbInput
	created  domain.CreateStickerSetRequest
	position int
	err      error
	nextDoc  int64
}

func newFakeStickerEditorFiles() *fakeStickerEditorFiles {
	return &fakeStickerEditorFiles{
		fakeFiles: &fakeFiles{docs: map[int64]domain.Document{}, sets: map[domain.StickerSetKind][]domain.StickerSet{}},
		nextDoc:   5000,
	}
}

func (f *fakeStickerEditorFiles) PrepareStickerFile(_ context.Context, in domain.StickerFileInput) (domain.Document, error) {
	f.prepared = append(f.prepared, in)
	if string(in.Data) == "emoji" && in.StickerType != domain.StickerTypeCustomEmoji {
		return domain.Document{}, domain.ErrStickerPNGDimensions
	}
	if string(in.Data) == "long" {
		return domain.Document{}, domain.ErrStickerVideoLong
	}
	f.nextDoc++
	doc := domain.Document{ID: f.nextDoc, AccessHash: f.nextDoc * 10, MimeType: "image/webp", Size: 100,
		Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrImageSize, W: 512, H: 512}, {Kind: domain.DocAttrSticker}}}
	f.docs[doc.ID] = doc
	return doc, nil
}

func (f *fakeStickerEditorFiles) CreateStickerSet(ctx context.Context, req domain.CreateStickerSetRequest) (domain.StickerSet, []domain.Document, error) {
	f.created = req
	set, docs, err := f.fakeFiles.CreateStickerSet(ctx, req)
	if err != nil {
		return set, docs, err
	}
	set.CreatorBotID = req.CreatorBotID
	sets := f.sets[set.Kind]
	sets[len(sets)-1] = set
	return set, docs, nil
}

func (f *fakeStickerEditorFiles) editable(ref domain.StickerSetRef, editor domain.StickerSetEditor) (domain.StickerSet, error) {
	set, _, found, _ := f.ResolveStickerSet(context.Background(), ref)
	if !found {
		return domain.StickerSet{}, domain.ErrStickerSetInvalid
	}
	switch {
	case editor.BotID != 0 && (set.CreatorBotID != editor.BotID || (editor.UserID != 0 && editor.UserID != set.CreatorUserID)):
		return domain.StickerSet{}, domain.ErrStickerSetNotOwned
	case editor.BotID == 0 && set.CreatorUserID != editor.UserID:
		return domain.StickerSet{}, domain.ErrStickerSetNotOwned
	}
	return set, nil
}

func (f *fakeStickerEditorFiles) setOfDoc(docID int64) domain.StickerSetRef {
	for _, sets := range f.sets {
		for _, set := range sets {
			for _, id := range set.DocumentIDs {
				if id == docID {
					return domain.StickerSetRef{Kind: domain.StickerSetRefByID, ID: set.ID}
				}
			}
		}
	}
	return domain.StickerSetRef{Kind: domain.StickerSetRefByID, ID: -1}
}

func (f *fakeStickerEditorFiles) do(call string, editor domain.StickerSetEditor, ref domain.StickerSetRef) (domain.StickerSet, []domain.Document, error) {
	f.calls = append(f.calls, call)
	f.editor = editor
	if f.err != nil {
		return domain.StickerSet{}, nil, f.err
	}
	set, err := f.editable(ref, editor)
	return set, nil, err
}

func (f *fakeStickerEditorFiles) AddStickerToSetAs(_ context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, item domain.StickerSetItemInput) (domain.StickerSet, []domain.Document, error) {
	f.item = item
	return f.do("add", editor, ref)
}

func (f *fakeStickerEditorFiles) RemoveStickerFromSetAs(_ context.Context, editor domain.StickerSetEditor, docID, _ int64) (domain.StickerSet, []domain.Document, error) {
	return f.do("remove", editor, f.setOfDoc(docID))
}

func (f *fakeStickerEditorFiles) ChangeStickerPositionAs(_ context.Context, editor domain.StickerSetEditor, docID, _ int64, position int) (domain.StickerSet, []domain.Document, error) {
	f.position = position
	return f.do("position", editor, f.setOfDoc(docID))
}

func (f *fakeStickerEditorFiles) RenameStickerSetAs(_ context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, _ string) (domain.StickerSet, []domain.Document, error) {
	return f.do("rename", editor, ref)
}

func (f *fakeStickerEditorFiles) DeleteStickerSetAs(_ context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef) (domain.StickerSet, error) {
	set, _, err := f.do("delete", editor, ref)
	return set, err
}

func (f *fakeStickerEditorFiles) ReplaceStickerAs(_ context.Context, editor domain.StickerSetEditor, docID, _ int64, item domain.StickerSetItemInput) (domain.StickerSet, []domain.Document, error) {
	f.item = item
	return f.do("replace", editor, f.setOfDoc(docID))
}

func (f *fakeStickerEditorFiles) ChangeStickerAs(_ context.Context, editor domain.StickerSetEditor, docID, _ int64, change domain.StickerChange) (domain.StickerSet, []domain.Document, error) {
	f.change = change
	return f.do("change", editor, f.setOfDoc(docID))
}

func (f *fakeStickerEditorFiles) SetStickerSetThumbAs(_ context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, in domain.StickerSetThumbInput) (domain.StickerSet, []domain.Document, error) {
	f.thumb = in
	return f.do("thumb", editor, ref)
}

type botStickerFixture struct {
	ctx      context.Context
	router   *Router
	files    *fakeStickerEditorFiles
	store    *memory.PasswordStore
	sessions *captureSessions
	owner    domain.User
	stranger domain.User
	bot      domain.User
	otherBot domain.User
}

func newBotStickerFixture(t *testing.T) botStickerFixture {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 1001, Phone: "15550009101", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := userStore.Create(ctx, domain.User{AccessHash: 1002, Phone: "15550009102", FirstName: "Stranger"})
	if err != nil {
		t.Fatal(err)
	}
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	botStore := memory.NewBotStore(userStore)
	bot, _, err := botStore.CreateBotAccount(ctx, domain.User{AccessHash: 2001, FirstName: "Sticker", Username: "StickerMakerBot"}, domain.BotProfile{OwnerUserID: owner.ID, TokenSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	otherBot, _, err := botStore.CreateBotAccount(ctx, domain.User{AccessHash: 2002, FirstName: "Other", Username: "OtherBot"}, domain.BotProfile{OwnerUserID: owner.ID, TokenSecret: "secret2"})
	if err != nil {
		t.Fatal(err)
	}
	files := newFakeStickerEditorFiles()
	store := memory.NewPasswordStore()
	sessions := &captureSessions{}
	router := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Messages: appmessages.NewService(messageStore, dialogStore),
		Bots:     appbots.NewService(userStore, botStore, messageStore),
		Account:  appaccount.NewService(store, appaccount.WithUserStickerSets(store)),
		Files:    files,
		Sessions: sessions,
	}, zaptest.NewLogger(t), clock.System)
	return botStickerFixture{ctx: ctx, router: router, files: files, store: store, sessions: sessions,
		owner: owner, stranger: stranger, bot: bot, otherBot: otherBot}
}

func (f botStickerFixture) sticker(data string) domain.BotAPIInputSticker {
	return domain.BotAPIInputSticker{File: domain.BotAPIFileInput{Bytes: []byte(data), FileName: "s.png"}, Format: domain.StickerFormatStatic, Emojis: []string{"😀"}}
}

func (f botStickerFixture) createSet(t *testing.T) domain.StickerSet {
	t.Helper()
	err := f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, domain.BotAPINewStickerSet{
		UserID: f.owner.ID, Name: "cats_by_stickermakerbot", Title: "Cats",
		Stickers: []domain.BotAPIInputSticker{f.sticker("a"), f.sticker("b")},
	})
	if err != nil {
		t.Fatalf("createNewStickerSet: %v", err)
	}
	set, _, found, _ := f.files.ResolveStickerSet(f.ctx, domain.StickerSetRef{Kind: domain.StickerSetRefByShortName, ShortName: "cats_by_stickermakerbot"})
	if !found {
		t.Fatal("set not stored")
	}
	return set
}

func TestBotAPICreateNewStickerSetRules(t *testing.T) {
	f := newBotStickerFixture(t)
	in := domain.BotAPINewStickerSet{UserID: f.owner.ID, Name: "cats_by_stickermakerbot", Title: "Cats", Stickers: []domain.BotAPIInputSticker{f.sticker("a")}}

	// The owner must have started the bot.
	wantBotAPIErr(t, "not started", f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, in), "USER_NOT_FOUND")
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)

	bad := in
	bad.UserID = f.otherBot.ID
	wantBotAPIErr(t, "bot owner", f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, bad), "USER_ID_INVALID")
	bad = in
	bad.UserID = 999999999
	wantBotAPIErr(t, "unknown owner", f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, bad), "USER_NOT_FOUND")
	bad = in
	bad.Name = "cats_by_otherbot"
	wantBotAPIErr(t, "suffix", f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, bad), "PACK_SHORT_NAME_INVALID")
	bad = in
	bad.StickerType = "animated"
	wantBotAPIErr(t, "type", f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, bad), "Unsupported sticker type")
	bad = in
	bad.Stickers = []domain.BotAPIInputSticker{f.sticker("long")}
	wantBotAPIErr(t, "file check", f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, bad), "STICKER_VIDEO_LONG")
	bad = in
	bad.Stickers = []domain.BotAPIInputSticker{{File: domain.BotAPIFileInput{RemoteURL: "https://example.invalid/a.tgs"}, Format: domain.StickerFormatAnimated, Emojis: []string{"😀"}}}
	wantBotAPIErr(t, "animated by URL", f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, bad), "FILE_ID_INVALID")
	if len(f.files.sets[domain.StickerSetKindStickers]) != 0 {
		t.Fatal("a rejected call stored a set")
	}

	in.StickerType = domain.StickerTypeCustomEmoji
	in.NeedsRepainting = true
	in.Stickers = []domain.BotAPIInputSticker{f.sticker("emoji")}
	in.Name = "Emo_by_StickerMakerBot"
	if err := f.router.BotAPICreateNewStickerSet(f.ctx, f.bot.ID, in); err != nil {
		t.Fatalf("create emoji set: %v", err)
	}
	req := f.files.created
	if req.CreatorUserID != f.owner.ID || req.CreatorBotID != f.bot.ID || req.BotUsername != "StickerMakerBot" ||
		req.Kind != domain.StickerSetKindEmoji || !req.TextColor || len(req.Items) != 1 || req.Items[0].Emojis[0] != "😀" {
		t.Fatalf("create request = %+v", req)
	}
	last := f.files.prepared[len(f.files.prepared)-1]
	if last.StickerType != domain.StickerTypeCustomEmoji || last.Format != domain.StickerFormatStatic {
		t.Fatalf("file check = %+v", last)
	}
	sets := f.files.sets[domain.StickerSetKindEmoji]
	if got := installedStickerSetIDs(t, f.store, f.ctx, f.owner.ID, domain.StickerSetKindEmoji, nil); len(got) != 1 || got[0] != sets[0].ID {
		t.Fatalf("installed for owner = %v", got)
	}
	assertStickerSetsUpdate(t, f.sessions.lastUserPush(), domain.StickerSetKindEmoji, nil)
	if pushed := f.sessions.pushUserIDs; len(pushed) == 0 || pushed[len(pushed)-1] != f.owner.ID {
		t.Fatalf("pushes = %v, want owner", pushed)
	}
}

func TestBotAPIStickerSetEditsAsCreatorBot(t *testing.T) {
	f := newBotStickerFixture(t)
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	set := f.createSet(t)
	firstKey := "doc:" + itoa64(set.DocumentIDs[0])

	if err := f.router.BotAPIAddStickerToSet(f.ctx, f.bot.ID, f.owner.ID, set.ShortName, f.sticker("c")); err != nil {
		t.Fatalf("add: %v", err)
	}
	if f.files.editor != (domain.StickerSetEditor{BotID: f.bot.ID, UserID: f.owner.ID}) || f.files.item.Emojis[0] != "😀" {
		t.Fatalf("add editor=%+v item=%+v", f.files.editor, f.files.item)
	}
	f.sessions.clearMessages()
	if err := f.router.BotAPISetStickerPositionInSet(f.ctx, f.bot.ID, firstKey, 1); err != nil || f.files.position != 1 {
		t.Fatalf("position: %v", err)
	}
	assertStickerSetsUpdate(t, f.sessions.lastUserPush(), domain.StickerSetKindStickers, nil)
	if err := f.router.BotAPIChangeSticker(f.ctx, f.bot.ID, firstKey, domain.StickerChange{SetKeywords: true, Keywords: "a,b"}); err != nil || f.files.change.Keywords != "a,b" {
		t.Fatalf("change: %v", err)
	}
	if err := f.router.BotAPIReplaceStickerInSet(f.ctx, f.bot.ID, f.owner.ID, set.ShortName, firstKey, f.sticker("d")); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := f.router.BotAPISetStickerSetTitle(f.ctx, f.bot.ID, set.ShortName, "Dogs"); err != nil {
		t.Fatalf("title: %v", err)
	}
	thumb := domain.BotAPIFileInput{Bytes: []byte("t")}
	if err := f.router.BotAPISetStickerSetThumbnail(f.ctx, f.bot.ID, f.owner.ID, set.ShortName, &thumb, domain.StickerFormatStatic); err != nil {
		t.Fatalf("thumb: %v", err)
	}
	if last := f.files.prepared[len(f.files.prepared)-1]; !last.Thumbnail || f.files.thumb.DocumentID == 0 {
		t.Fatalf("thumb prepared=%+v in=%+v", last, f.files.thumb)
	}
	if err := f.router.BotAPISetStickerSetThumbnail(f.ctx, f.bot.ID, f.owner.ID, set.ShortName, nil, ""); err != nil || f.files.thumb != (domain.StickerSetThumbInput{}) {
		t.Fatalf("drop thumb: %v %+v", err, f.files.thumb)
	}
	wantBotAPIErr(t, "emoji thumb on stickers", f.router.BotAPISetCustomEmojiStickerSetThumbnail(f.ctx, f.bot.ID, set.ShortName, 1), "STICKERSET_INVALID")
	if err := f.router.BotAPIDeleteStickerFromSet(f.ctx, f.bot.ID, firstKey); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Another bot, or the right bot naming another owner, gets Telegram's error.
	wantBotAPIErr(t, "other bot add", f.router.BotAPIAddStickerToSet(f.ctx, f.otherBot.ID, f.owner.ID, set.ShortName, f.sticker("e")), "USER_NOT_FOUND")
	botAPITestStartBot(t, f.router, f.owner.ID, f.otherBot.ID)
	wantBotAPIErr(t, "other bot add", f.router.BotAPIAddStickerToSet(f.ctx, f.otherBot.ID, f.owner.ID, set.ShortName, f.sticker("e")), "STICKERSET_INVALID")
	wantBotAPIErr(t, "other bot title", f.router.BotAPISetStickerSetTitle(f.ctx, f.otherBot.ID, set.ShortName, "x"), "STICKERSET_INVALID")
	wantBotAPIErr(t, "other bot move", f.router.BotAPISetStickerPositionInSet(f.ctx, f.otherBot.ID, "doc:"+itoa64(set.DocumentIDs[1]), 0), "STICKERSET_INVALID")
	wantBotAPIErr(t, "other bot delete", f.router.BotAPIDeleteStickerSet(f.ctx, f.otherBot.ID, set.ShortName), "STICKERSET_INVALID")
	botAPITestStartBot(t, f.router, f.stranger.ID, f.bot.ID)
	wantBotAPIErr(t, "wrong owner", f.router.BotAPIAddStickerToSet(f.ctx, f.bot.ID, f.stranger.ID, set.ShortName, f.sticker("e")), "STICKERSET_INVALID")
	wantBotAPIErr(t, "not a sticker", f.router.BotAPIDeleteStickerFromSet(f.ctx, f.bot.ID, "doc:424242"), "STICKER_INVALID")

	f.files.err = domain.ErrStickerSetPositionInvalid
	wantBotAPIErr(t, "position", f.router.BotAPISetStickerPositionInSet(f.ctx, f.bot.ID, "doc:"+itoa64(set.DocumentIDs[1]), 99), "STICKER_POSITION_INVALID")
	f.files.err = nil

	if err := f.router.BotAPIDeleteStickerSet(f.ctx, f.bot.ID, set.ShortName); err != nil || f.files.calls[len(f.files.calls)-1] != "delete" {
		t.Fatalf("delete set: %v", err)
	}
}

func TestBotAPIUploadStickerFileFallsBackToCustomEmoji(t *testing.T) {
	f := newBotStickerFixture(t)
	file := domain.BotAPIFileInput{Bytes: []byte("emoji")}
	_, err := f.router.BotAPIUploadStickerFile(f.ctx, f.bot.ID, f.owner.ID, file, domain.StickerFormatStatic)
	wantBotAPIErr(t, "not started", err, "USER_NOT_FOUND")
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	doc, err := f.router.BotAPIUploadStickerFile(f.ctx, f.bot.ID, f.owner.ID, file, domain.StickerFormatStatic)
	if err != nil || doc.ID == 0 {
		t.Fatalf("upload: %+v %v", doc, err)
	}
	if n := len(f.files.prepared); n != 2 || f.files.prepared[1].StickerType != domain.StickerTypeCustomEmoji {
		t.Fatalf("checks = %+v", f.files.prepared)
	}
	_, err = f.router.BotAPIUploadStickerFile(f.ctx, f.bot.ID, f.owner.ID, domain.BotAPIFileInput{Bytes: []byte("long")}, domain.StickerFormatVideo)
	wantBotAPIErr(t, "bad file", err, "STICKER_VIDEO_LONG")
}

func TestStickersEditorRPCs(t *testing.T) {
	f := newBotStickerFixture(t)
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	set := f.createSet(t)
	docID := set.DocumentIDs[0]
	doc := f.files.docs[docID]
	userCtx := WithUserID(f.ctx, f.owner.ID)

	// The owner edits a bot-made set from their client.
	_, err := f.router.onStickersChangeSticker(userCtx, &tg.StickersChangeStickerRequest{
		Sticker: &tg.InputDocument{ID: docID, AccessHash: doc.AccessHash}, Emoji: "😺😸", Flags: 1,
	})
	if err != nil || f.files.editor != (domain.StickerSetEditor{UserID: f.owner.ID}) || !f.files.change.SetEmojis || len(f.files.change.Emojis) != 2 || f.files.change.SetKeywords {
		t.Fatalf("changeSticker: %v editor=%+v change=%+v", err, f.files.change, f.files.editor)
	}
	req := &tg.StickersChangeStickerRequest{Sticker: &tg.InputDocument{ID: docID, AccessHash: doc.AccessHash}}
	req.SetMaskCoords(tg.MaskCoords{N: 2, X: 1, Y: 2, Zoom: 3})
	req.SetKeywords("k")
	if _, err := f.router.onStickersChangeSticker(userCtx, req); err != nil || f.files.change.MaskCoords == nil || f.files.change.MaskCoords.N != 2 || f.files.change.Keywords != "k" {
		t.Fatalf("changeSticker mask: %v %+v", err, f.files.change)
	}
	f.files.err = domain.ErrStickerMaskCoordsNotSupported
	if _, err := f.router.onStickersChangeSticker(userCtx, req); !tgerr.Is(err, "STICKER_MASK_COORDS_NOT_SUPPORTED") {
		t.Fatalf("mask on stickers err = %v", err)
	}
	f.files.err = nil
	bad := &tg.StickersChangeStickerRequest{Sticker: &tg.InputDocument{ID: docID, AccessHash: doc.AccessHash}}
	bad.SetEmoji("abc")
	if _, err := f.router.onStickersChangeSticker(userCtx, bad); !tgerr.Is(err, "STICKER_EMOJI_INVALID") {
		t.Fatalf("bad emoji err = %v", err)
	}

	newSticker := tg.InputStickerSetItem{Document: &tg.InputDocument{ID: 77, AccessHash: 7}, Emoji: "🙂"}
	newSticker.SetMaskCoords(tg.MaskCoords{N: 1, Zoom: 1})
	if _, err := f.router.onStickersReplaceSticker(userCtx, &tg.StickersReplaceStickerRequest{
		Sticker: &tg.InputDocument{ID: docID, AccessHash: doc.AccessHash}, NewSticker: newSticker,
	}); err != nil || f.files.item.DocumentID != 77 || f.files.item.MaskCoords == nil || f.files.item.MaskCoords.N != 1 {
		t.Fatalf("replaceSticker: %v %+v", err, f.files.item)
	}

	thumbReq := &tg.StickersSetStickerSetThumbRequest{Stickerset: &tg.InputStickerSetShortName{ShortName: set.ShortName}}
	thumbReq.SetThumb(&tg.InputDocument{ID: 88, AccessHash: 8})
	if _, err := f.router.onStickersSetStickerSetThumb(userCtx, thumbReq); err != nil || f.files.thumb.DocumentID != 88 {
		t.Fatalf("setStickerSetThumb: %v %+v", err, f.files.thumb)
	}
	thumbReq = &tg.StickersSetStickerSetThumbRequest{Stickerset: &tg.InputStickerSetShortName{ShortName: set.ShortName}}
	thumbReq.SetThumbDocumentID(99)
	if _, err := f.router.onStickersSetStickerSetThumb(userCtx, thumbReq); err != nil || f.files.thumb != (domain.StickerSetThumbInput{CustomEmojiID: 99}) {
		t.Fatalf("setStickerSetThumb emoji: %v %+v", err, f.files.thumb)
	}

	// Somebody else cannot.
	strangerCtx := WithUserID(f.ctx, f.stranger.ID)
	if _, err := f.router.onStickersSetStickerSetThumb(strangerCtx, thumbReq); !tgerr.Is(err, "STICKERSET_INVALID") {
		t.Fatalf("stranger err = %v", err)
	}

	// The bot itself can use stickers.* over MTProto on its own set.
	botCtx := WithUserID(f.ctx, f.bot.ID)
	if _, err := f.router.onStickersRenameStickerSet(botCtx, &tg.StickersRenameStickerSetRequest{
		Stickerset: &tg.InputStickerSetShortName{ShortName: set.ShortName}, Title: "Bot title",
	}); err != nil || f.files.editor != (domain.StickerSetEditor{BotID: f.bot.ID}) {
		t.Fatalf("bot rename: %v editor=%+v", err, f.files.editor)
	}
}

func TestStickersCreateStickerSetByBotOverMTProto(t *testing.T) {
	f := newBotStickerFixture(t)
	botCtx := WithUserID(f.ctx, f.bot.ID)
	doc, _ := f.files.PrepareStickerFile(f.ctx, domain.StickerFileInput{Data: []byte("x")})
	req := &tg.StickersCreateStickerSetRequest{
		UserID: &tg.InputUser{UserID: f.owner.ID, AccessHash: f.owner.AccessHash}, Title: "Bot set", ShortName: "mt_by_stickermakerbot",
		Stickers: []tg.InputStickerSetItem{{Document: &tg.InputDocument{ID: doc.ID, AccessHash: doc.AccessHash}, Emoji: "🙂"}},
	}
	if _, err := f.router.onStickersCreateStickerSet(botCtx, req); !tgerr.Is(err, "PEER_ID_INVALID") {
		t.Fatalf("owner did not start the bot: err = %v", err)
	}
	botAPITestStartBot(t, f.router, f.owner.ID, f.bot.ID)
	self := *req
	self.UserID = &tg.InputUserSelf{}
	if _, err := f.router.onStickersCreateStickerSet(botCtx, &self); !tgerr.Is(err, "USER_ID_INVALID") {
		t.Fatalf("self owner err = %v", err)
	}
	if _, err := f.router.onStickersCreateStickerSet(botCtx, req); err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := f.files.created; got.CreatorUserID != f.owner.ID || got.CreatorBotID != f.bot.ID || got.BotUsername != "StickerMakerBot" {
		t.Fatalf("create request = %+v", got)
	}
}

func TestStickerSetThumbDownloadAndConversion(t *testing.T) {
	files := newFakeStickerEditorFiles()
	files.sets[domain.StickerSetKindStickers] = []domain.StickerSet{
		{ID: 1, AccessHash: 11, ShortName: "with_thumb", ThumbFileDocumentID: 501, ThumbVersion: 3, ThumbDCID: 2,
			Thumbs: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "s", W: 100, H: 100, Size: 300}}},
		{ID: 2, AccessHash: 22, ShortName: "plain", ThumbDocumentID: 9,
			Thumbs: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "m", W: 128, H: 128}}},
	}
	r := &Router{deps: Deps{Files: files}}
	ctx := context.Background()
	key, ok, err := r.stickerSetThumbLocationKey(ctx, &tg.InputStickerSetThumb{Stickerset: &tg.InputStickerSetID{ID: 1, AccessHash: 11}, ThumbVersion: 3})
	if err != nil || !ok || key != "doc:501" {
		t.Fatalf("thumb key = %q %v %v", key, ok, err)
	}
	if _, ok, _ := r.stickerSetThumbLocationKey(ctx, &tg.InputStickerSetThumb{Stickerset: &tg.InputStickerSetID{ID: 1, AccessHash: 99}}); ok {
		t.Fatal("wrong access hash served")
	}
	if _, ok, _ := r.stickerSetThumbLocationKey(ctx, &tg.InputStickerSetThumb{Stickerset: &tg.InputStickerSetShortName{ShortName: "plain"}}); ok {
		t.Fatal("set without a thumbnail file served")
	}

	withThumb := tgStickerSet(files.sets[domain.StickerSetKindStickers][0])
	if len(withThumb.Thumbs) != 1 || withThumb.ThumbVersion != 3 {
		t.Fatalf("thumbs = %+v version=%d", withThumb.Thumbs, withThumb.ThumbVersion)
	}
	if size, ok := withThumb.Thumbs[0].(*tg.PhotoSize); !ok || size.Type != "s" || size.W != 100 {
		t.Fatalf("thumb = %#v", withThumb.Thumbs[0])
	}
	if plain := tgStickerSet(files.sets[domain.StickerSetKindStickers][1]); len(plain.Thumbs) != 0 {
		t.Fatalf("plain thumbs = %+v", plain.Thumbs)
	}

	attrs := tgDocumentAttributes("image/webp", []domain.DocumentAttribute{{
		Kind: domain.DocAttrSticker, Mask: true, Alt: "😎", MaskCoords: &domain.MaskCoords{N: 1, X: 0.5, Y: 1, Zoom: 2},
	}})
	var sticker *tg.DocumentAttributeSticker
	for _, a := range attrs {
		if s, ok := a.(*tg.DocumentAttributeSticker); ok {
			sticker = s
		}
	}
	if coords, ok := sticker.GetMaskCoords(); sticker == nil || !ok || coords.N != 1 || coords.Zoom != 2 {
		t.Fatalf("sticker attr = %+v", sticker)
	}
}
