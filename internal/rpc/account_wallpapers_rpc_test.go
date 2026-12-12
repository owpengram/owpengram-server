package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appdialogs "telesrv/internal/app/dialogs"
	appfiles "telesrv/internal/app/files"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	wallpapersapp "telesrv/internal/app/wallpapers"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

var (
	_ WallpaperFilesService = (*appfiles.Service)(nil)
	_ UserWallpaperService  = (*wallpapersapp.Service)(nil)
)

// Fake file ids that make the fake wallpaper pipeline fail like the real one.
const (
	fakeWallpaperBadFileID  = 66601
	fakeWallpaperHugeFileID = 66602
)

// CreateWallpaperDocumentFromUpload is the fake image pipeline: one document
// per file id, image/jpeg with an 'm' thumbnail like the real one.
func (f *fakeFiles) CreateWallpaperDocumentFromUpload(_ context.Context, file domain.UploadedFileRef, mimeType string) (domain.Document, error) {
	switch mimeType {
	case "image/jpeg", "image/png":
	default:
		return domain.Document{}, domain.ErrWallpaperMimeInvalid
	}
	switch file.FileID {
	case fakeWallpaperBadFileID:
		return domain.Document{}, domain.ErrWallpaperFileInvalid
	case fakeWallpaperHugeFileID:
		return domain.Document{}, domain.ErrWallpaperDimensionsInvalid
	}
	doc := domain.Document{
		ID:            700000 + file.FileID,
		AccessHash:    7000 + file.FileID,
		FileReference: []byte{1, 2, 3},
		Date:          1700000000,
		MimeType:      "image/jpeg",
		Size:          123456,
		DCID:          2,
		Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrImageSize, W: 1440, H: 2960},
			{Kind: domain.DocAttrFilename, FileName: "wallpaper.jpg"},
		},
		Thumbs:      []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "m", W: 155, H: 320, Size: 9000}},
		OwnerUserID: file.OwnerUserID,
	}
	if f.docs == nil {
		f.docs = map[int64]domain.Document{}
	}
	f.docs[doc.ID] = doc
	return doc, nil
}

type uploadWallpaperFixture struct {
	privateWallpaperFixture
	carol domain.User // a stranger to the alice/bob chat
}

func newUploadWallpaperFixture(t *testing.T) uploadWallpaperFixture {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	alice, err := userStore.Create(ctx, domain.User{AccessHash: 3201, Phone: "15550004201", FirstName: "Alice",
		PremiumUntil: int(time.Now().Add(365 * 24 * time.Hour).Unix())})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := userStore.Create(ctx, domain.User{AccessHash: 3202, Phone: "15550004202", FirstName: "Bob"})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	carol, err := userStore.Create(ctx, domain.User{AccessHash: 3203, Phone: "15550004203", FirstName: "Carol"})
	if err != nil {
		t.Fatalf("create carol: %v", err)
	}
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	messages := appmessages.NewService(messageStore, dialogStore)
	router := New(Config{}, Deps{
		Users:          appusers.NewService(userStore),
		Dialogs:        appdialogs.NewService(dialogStore),
		Messages:       messages,
		Files:          &fakeFiles{},
		UserWallpapers: wallpapersapp.NewService(memory.NewUserWallpaperStore()),
	}, zaptest.NewLogger(t), clock.System)
	return uploadWallpaperFixture{
		privateWallpaperFixture: privateWallpaperFixture{router: router, messages: messages, alice: alice, bob: bob},
		carol:                   carol,
	}
}

func (f uploadWallpaperFixture) upload(t *testing.T, owner domain.User, fileID int64, forChat bool, settings tg.WallPaperSettings) (*tg.WallPaper, error) {
	t.Helper()
	req := &tg.AccountUploadWallPaperRequest{
		File:     &tg.InputFile{ID: fileID, Parts: 1, Name: "wallpaper.jpg"},
		MimeType: "image/jpeg",
		Settings: settings,
	}
	req.SetForChat(forChat)
	got, err := f.router.onAccountUploadWallPaper(WithUserID(context.Background(), owner.ID), req)
	if err != nil {
		return nil, err
	}
	wp, ok := got.(*tg.WallPaper)
	if !ok {
		t.Fatalf("uploadWallPaper = %T, want *tg.WallPaper", got)
	}
	return wp, nil
}

func (f uploadWallpaperFixture) mustUpload(t *testing.T, owner domain.User, fileID int64, forChat bool, settings tg.WallPaperSettings) *tg.WallPaper {
	t.Helper()
	wp, err := f.upload(t, owner, fileID, forChat, settings)
	if err != nil {
		t.Fatalf("uploadWallPaper file %d: %v", fileID, err)
	}
	return wp
}

func (f uploadWallpaperFixture) wallPapers(t *testing.T, viewer domain.User, hash int64) tg.AccountWallPapersClass {
	t.Helper()
	got, err := f.router.onAccountGetWallPapers(WithUserID(context.Background(), viewer.ID), &tg.AccountGetWallPapersRequest{Hash: hash})
	if err != nil {
		t.Fatalf("getWallPapers: %v", err)
	}
	return got
}

func (f uploadWallpaperFixture) getWallPaper(viewer domain.User, input tg.InputWallPaperClass) (tg.WallPaperClass, error) {
	return f.router.onAccountGetWallPaper(WithUserID(context.Background(), viewer.ID), &tg.AccountGetWallPaperRequest{Wallpaper: input})
}

// userWallpaperIDs lists the wallPaper ids of getWallPapers before the first
// catalog entry.
func userWallpaperIDs(t *testing.T, list tg.AccountWallPapersClass, uploaded map[int64]bool) []int64 {
	t.Helper()
	full, ok := list.(*tg.AccountWallPapers)
	if !ok {
		t.Fatalf("getWallPapers = %T, want account.wallPapers", list)
	}
	var out []int64
	for _, wp := range full.Wallpapers {
		paper, ok := wp.(*tg.WallPaper)
		if !ok || !uploaded[paper.ID] {
			break
		}
		out = append(out, paper.ID)
	}
	return out
}

func wantUploadedDocument(t *testing.T, label string, wp tg.WallPaperClass, want *tg.WallPaper) *tg.Document {
	t.Helper()
	paper, ok := wp.(*tg.WallPaper)
	if !ok {
		t.Fatalf("%s = %T %#v, want wallPaper", label, wp, wp)
	}
	if paper.ID != want.ID || paper.AccessHash != want.AccessHash || paper.Slug != want.Slug {
		t.Fatalf("%s = id %d hash %d slug %q, want %d %d %q", label, paper.ID, paper.AccessHash, paper.Slug, want.ID, want.AccessHash, want.Slug)
	}
	doc, ok := paper.Document.(*tg.Document)
	if !ok || doc.ID != want.Document.(*tg.Document).ID {
		t.Fatalf("%s document = %#v, want the uploaded one", label, paper.Document)
	}
	if len(doc.Thumbs) == 0 {
		t.Fatalf("%s document has no thumbnails", label)
	}
	var b bin.Buffer
	if err := paper.Encode(&b); err != nil {
		t.Fatalf("%s encode: %v", label, err)
	}
	return doc
}

func TestUploadWallPaperSaveInstallAndList(t *testing.T) {
	f := newUploadWallpaperFixture(t)
	ctx := WithUserID(context.Background(), f.alice.ID)
	settings := tg.WallPaperSettings{}
	settings.SetBlur(true)

	baseline := f.wallPapers(t, f.alice, 0).(*tg.AccountWallPapers)

	wp := f.mustUpload(t, f.alice, 501, false, settings)
	if wp.ID == 0 || wp.AccessHash == 0 || len(wp.Slug) != 27 || !wp.Creator {
		t.Fatalf("uploaded wallpaper = %#v, want id/access_hash, 27-char slug, creator", wp)
	}
	doc := wantUploadedDocument(t, "upload result", wp, wp)
	if doc.MimeType != "image/jpeg" {
		t.Fatalf("document mime = %q, want image/jpeg", doc.MimeType)
	}
	thumb, ok := doc.Thumbs[0].(*tg.PhotoSize)
	if !ok || thumb.Type != "m" || thumb.W <= 0 || thumb.H <= 0 {
		t.Fatalf("document thumbs = %#v, want an 'm' photoSize", doc.Thumbs)
	}
	if got, ok := wp.GetSettings(); !ok || !got.Blur {
		t.Fatalf("uploaded settings = %#v ok=%v, want blur", got, ok)
	}

	// Without for_chat it heads the account list; the hash moves.
	list := f.wallPapers(t, f.alice, baseline.Hash)
	full, ok := list.(*tg.AccountWallPapers)
	if !ok || full.Hash == baseline.Hash {
		t.Fatalf("getWallPapers after upload = %T, want a full list with a new hash", list)
	}
	if ids := userWallpaperIDs(t, full, map[int64]bool{wp.ID: true}); len(ids) != 1 || ids[0] != wp.ID {
		t.Fatalf("user wallpapers = %v, want [%d]", ids, wp.ID)
	}
	if len(full.Wallpapers) != len(baseline.Wallpapers)+1 {
		t.Fatalf("list size = %d, want catalog %d + 1", len(full.Wallpapers), len(baseline.Wallpapers))
	}
	if _, ok := f.wallPapers(t, f.alice, full.Hash).(*tg.AccountWallPapersNotModified); !ok {
		t.Fatalf("getWallPapers with current hash should be notModified")
	}
	// Other users' lists are unaffected.
	if got := f.wallPapers(t, f.bob, 0).(*tg.AccountWallPapers); len(got.Wallpapers) != len(baseline.Wallpapers) {
		t.Fatalf("bob list size = %d, want the plain catalog", len(got.Wallpapers))
	}

	// getWallPaper by slug and by id.
	for _, input := range []tg.InputWallPaperClass{
		&tg.InputWallPaperSlug{Slug: wp.Slug},
		&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash},
	} {
		got, err := f.getWallPaper(f.alice, input)
		if err != nil {
			t.Fatalf("getWallPaper %T: %v", input, err)
		}
		wantUploadedDocument(t, "getWallPaper", got, wp)
	}

	// unsave drops it, install brings it back with new settings, a second
	// upload goes on top, reset clears.
	unsave := &tg.AccountSaveWallPaperRequest{Wallpaper: &tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash}, Unsave: true}
	if ok, err := f.router.onAccountSaveWallPaper(ctx, unsave); err != nil || !ok {
		t.Fatalf("unsave = %v %v", ok, err)
	}
	if got := f.wallPapers(t, f.alice, 0); len(userWallpaperIDs(t, got, map[int64]bool{wp.ID: true})) != 0 {
		t.Fatalf("unsaved wallpaper still listed")
	}
	installSettings := tg.WallPaperSettings{}
	installSettings.SetMotion(true)
	install := &tg.AccountInstallWallPaperRequest{Wallpaper: &tg.InputWallPaperSlug{Slug: wp.Slug}, Settings: installSettings}
	if ok, err := f.router.onAccountInstallWallPaper(ctx, install); err != nil || !ok {
		t.Fatalf("install = %v %v", ok, err)
	}
	second := f.mustUpload(t, f.alice, 502, false, tg.WallPaperSettings{})
	uploaded := map[int64]bool{wp.ID: true, second.ID: true}
	got := f.wallPapers(t, f.alice, 0).(*tg.AccountWallPapers)
	if ids := userWallpaperIDs(t, got, uploaded); len(ids) != 2 || ids[0] != second.ID || ids[1] != wp.ID {
		t.Fatalf("user wallpapers = %v, want [%d %d]", ids, second.ID, wp.ID)
	}
	if s, ok := got.Wallpapers[1].(*tg.WallPaper).GetSettings(); !ok || !s.Motion || s.Blur {
		t.Fatalf("installed settings = %#v ok=%v, want motion only", s, ok)
	}
	save := &tg.AccountSaveWallPaperRequest{Wallpaper: &tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash}}
	if ok, err := f.router.onAccountSaveWallPaper(ctx, save); err != nil || !ok {
		t.Fatalf("save = %v %v", ok, err)
	}
	if ids := userWallpaperIDs(t, f.wallPapers(t, f.alice, 0), uploaded); len(ids) != 2 || ids[0] != wp.ID {
		t.Fatalf("after save user wallpapers = %v, want %d first", ids, wp.ID)
	}
	if ok, err := f.router.onAccountResetWallPapers(ctx, &tg.AccountResetWallPapersRequest{}); err != nil || !ok {
		t.Fatalf("reset = %v %v", ok, err)
	}
	if got := f.wallPapers(t, f.alice, 0).(*tg.AccountWallPapers); got.Hash != baseline.Hash || len(got.Wallpapers) != len(baseline.Wallpapers) {
		t.Fatalf("after reset list = %d hash %d, want the plain catalog", len(got.Wallpapers), got.Hash)
	}
	// Reset only empties the list: the wallpaper itself still resolves.
	if _, err := f.getWallPaper(f.alice, &tg.InputWallPaperSlug{Slug: wp.Slug}); err != nil {
		t.Fatalf("getWallPaper after reset: %v", err)
	}
}

func TestUploadWallPaperForChatForBothPeerCanUseIt(t *testing.T) {
	f := newUploadWallpaperFixture(t)
	settings := tg.WallPaperSettings{}
	settings.SetIntensity(40)
	wp := f.mustUpload(t, f.alice, 601, true, settings)

	// for_chat uploads stay out of the uploader's list.
	if got := f.wallPapers(t, f.alice, 0); len(userWallpaperIDs(t, got, map[int64]bool{wp.ID: true})) != 0 {
		t.Fatalf("for_chat upload listed in getWallPapers")
	}

	// Alice (Premium) sets it for both, as tdesktop does after the upload.
	req := &tg.MessagesSetChatWallPaperRequest{}
	req.SetWallpaper(&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash})
	req.SetSettings(settings)
	req.SetForBoth(true)
	updates := f.mustSet(t, f.alice, f.bob, req)
	_, action := privateWallpaperAction(t, updates)
	if !action.ForBoth {
		t.Fatalf("service action for_both = false")
	}
	wantUploadedDocument(t, "service action", action.Wallpaper, wp)
	var b bin.Buffer
	if err := action.Encode(&b); err != nil {
		t.Fatalf("service action encode: %v", err)
	}

	// Bob sees it as his overridden wallpaper and in the incoming message.
	bobWallpaper, overridden := f.fullWallpaper(t, f.bob, f.alice)
	if !overridden {
		t.Fatalf("bob userFull wallpaper not overridden")
	}
	bobDoc := wantUploadedDocument(t, "bob userFull", bobWallpaper, wp)
	if s, ok := bobWallpaper.(*tg.WallPaper).GetSettings(); !ok || s.Intensity != 40 {
		t.Fatalf("bob wallpaper settings = %#v ok=%v, want intensity 40", s, ok)
	}
	if key, ok := fileLocationKey(&tg.InputDocumentFileLocation{ID: bobDoc.ID, AccessHash: bobDoc.AccessHash, ThumbSize: "m"}); !ok || key == "" {
		t.Fatalf("bob cannot address the thumbnail for download")
	}
	bobMessages := wallpaperServiceMessages(f.history(t, f.bob, f.alice))
	if len(bobMessages) != 1 || bobMessages[0].Out {
		t.Fatalf("bob wallpaper service messages = %#v, want one incoming", bobMessages)
	}
	incoming, ok := tgMessage(bobMessages[0]).(*tg.MessageService)
	if !ok {
		t.Fatalf("bob service message is not a MessageService")
	}
	wantUploadedDocument(t, "bob service message", incoming.Action.(*tg.MessageActionSetChatWallPaper).Wallpaper, wp)

	// Bob resolves it by id+access_hash and by slug (not creator).
	for _, input := range []tg.InputWallPaperClass{
		&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash},
		&tg.InputWallPaperSlug{Slug: wp.Slug},
	} {
		got, err := f.getWallPaper(f.bob, input)
		if err != nil {
			t.Fatalf("bob getWallPaper %T: %v", input, err)
		}
		wantUploadedDocument(t, "bob getWallPaper", got, wp)
		if got.(*tg.WallPaper).Creator {
			t.Fatalf("bob sees creator on alice's wallpaper")
		}
	}

	// Bob applies it from the message (id=), then sets it by reference.
	apply := &tg.MessagesSetChatWallPaperRequest{}
	apply.SetID(bobMessages[0].ID)
	updates = f.mustSet(t, f.bob, f.alice, apply)
	_, applied := privateWallpaperAction(t, updates)
	if !applied.Same {
		t.Fatalf("apply via id: action same = false")
	}
	wantUploadedDocument(t, "bob apply", applied.Wallpaper, wp)
	if got, overridden := f.fullWallpaper(t, f.bob, f.alice); overridden {
		t.Fatalf("bob wallpaper still overridden after applying it himself")
	} else {
		wantUploadedDocument(t, "bob userFull after apply", got, wp)
	}
	byRef := &tg.MessagesSetChatWallPaperRequest{}
	byRef.SetWallpaper(&tg.InputWallPaperSlug{Slug: wp.Slug})
	if _, err := f.set(t, f.bob, f.alice, byRef); err != nil {
		t.Fatalf("bob setChatWallPaper by slug: %v", err)
	}
	// And he may keep it in his own list.
	save := &tg.AccountSaveWallPaperRequest{Wallpaper: &tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash}}
	if ok, err := f.router.onAccountSaveWallPaper(WithUserID(context.Background(), f.bob.ID), save); err != nil || !ok {
		t.Fatalf("bob save = %v %v", ok, err)
	}
	if ids := userWallpaperIDs(t, f.wallPapers(t, f.bob, 0), map[int64]bool{wp.ID: true}); len(ids) != 1 {
		t.Fatalf("bob list = %v, want alice's wallpaper", ids)
	}
}

func TestUploadWallPaperNeedsAccessHashOrSlug(t *testing.T) {
	f := newUploadWallpaperFixture(t)
	wp := f.mustUpload(t, f.alice, 701, true, tg.WallPaperSettings{})
	carolCtx := WithUserID(context.Background(), f.carol.ID)

	for _, input := range []tg.InputWallPaperClass{
		&tg.InputWallPaper{ID: wp.ID},
		&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash + 1},
		&tg.InputWallPaperSlug{Slug: wp.Slug + "x"},
	} {
		if _, err := f.getWallPaper(f.carol, input); !tgerr.Is(err, "WALLPAPER_INVALID") {
			t.Fatalf("carol getWallPaper %#v err = %v, want WALLPAPER_INVALID", input, err)
		}
		save := &tg.AccountSaveWallPaperRequest{Wallpaper: input}
		if _, err := f.router.onAccountSaveWallPaper(carolCtx, save); !tgerr.Is(err, "WALLPAPER_INVALID") {
			t.Fatalf("carol saveWallPaper %#v err = %v, want WALLPAPER_INVALID", input, err)
		}
		install := &tg.AccountInstallWallPaperRequest{Wallpaper: input}
		if _, err := f.router.onAccountInstallWallPaper(carolCtx, install); !tgerr.Is(err, "WALLPAPER_INVALID") {
			t.Fatalf("carol installWallPaper %#v err = %v, want WALLPAPER_INVALID", input, err)
		}
		req := &tg.MessagesSetChatWallPaperRequest{}
		req.SetWallpaper(input)
		if _, err := f.set(t, f.carol, f.bob, req); !tgerr.Is(err, "WALLPAPER_INVALID") {
			t.Fatalf("carol setChatWallPaper %#v err = %v, want WALLPAPER_INVALID", input, err)
		}
	}
	got, err := f.router.onAccountGetMultiWallPapers(carolCtx, &tg.AccountGetMultiWallPapersRequest{Wallpapers: []tg.InputWallPaperClass{
		&tg.InputWallPaper{ID: wp.ID, AccessHash: 1},
		&tg.InputWallPaperSlug{Slug: wp.Slug},
	}})
	if err != nil || len(got) != 1 {
		t.Fatalf("carol getMultiWallPapers = %d %v, want only the slug one", len(got), err)
	}
	// Holding the slug (a shared t.me/bg link) is enough, as on Telegram.
	if _, err := f.getWallPaper(f.carol, &tg.InputWallPaperSlug{Slug: wp.Slug}); err != nil {
		t.Fatalf("carol getWallPaper by slug: %v", err)
	}
}

func TestUploadWallPaperRejectsInvalidInput(t *testing.T) {
	f := newUploadWallpaperFixture(t)
	ctx := WithUserID(context.Background(), f.alice.ID)
	cases := []struct {
		name string
		req  *tg.AccountUploadWallPaperRequest
		want string
	}{
		{"gif mime", &tg.AccountUploadWallPaperRequest{File: &tg.InputFile{ID: 801, Parts: 1}, MimeType: "image/gif"}, "WALLPAPER_MIME_INVALID"},
		{"theme mime", &tg.AccountUploadWallPaperRequest{File: &tg.InputFile{ID: 802, Parts: 1}, MimeType: "application/x-tgtheme-android"}, "WALLPAPER_MIME_INVALID"},
		{"no parts", &tg.AccountUploadWallPaperRequest{File: &tg.InputFile{ID: 803}, MimeType: "image/jpeg"}, "WALLPAPER_FILE_INVALID"},
		{"not an image", &tg.AccountUploadWallPaperRequest{File: &tg.InputFile{ID: fakeWallpaperBadFileID, Parts: 1}, MimeType: "image/png"}, "WALLPAPER_FILE_INVALID"},
		{"too large", &tg.AccountUploadWallPaperRequest{File: &tg.InputFile{ID: fakeWallpaperHugeFileID, Parts: 1}, MimeType: "image/jpeg"}, "WALLPAPER_DIMENSIONS_INVALID"},
	}
	for _, tc := range cases {
		if _, err := f.router.onAccountUploadWallPaper(ctx, tc.req); !tgerr.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, want %s", tc.name, err, tc.want)
		}
	}
	if got := f.wallPapers(t, f.alice, 0); len(userWallpaperIDs(t, got, map[int64]bool{})) != 0 {
		t.Fatalf("rejected uploads left something in the list")
	}
}

func TestUploadWallPaperRetryReturnsSameWallpaper(t *testing.T) {
	f := newUploadWallpaperFixture(t)
	first := f.mustUpload(t, f.alice, 901, false, tg.WallPaperSettings{})
	again := f.mustUpload(t, f.alice, 901, false, tg.WallPaperSettings{})
	if first.ID != again.ID || first.Slug != again.Slug {
		t.Fatalf("retried upload = %d/%q, want %d/%q", again.ID, again.Slug, first.ID, first.Slug)
	}
	if ids := userWallpaperIDs(t, f.wallPapers(t, f.alice, 0), map[int64]bool{first.ID: true}); len(ids) != 1 {
		t.Fatalf("retried upload listed %d times", len(ids))
	}
}

func TestUploadWallPaperNotImplementedWithoutStore(t *testing.T) {
	r := New(Config{}, Deps{Files: &fakeFiles{}}, zaptest.NewLogger(t), clock.System)
	req := &tg.AccountUploadWallPaperRequest{File: &tg.InputFile{ID: 1, Parts: 1}, MimeType: "image/jpeg"}
	if _, err := r.onAccountUploadWallPaper(WithUserID(context.Background(), 1000003), req); !tgerr.Is(err, "NOT_IMPLEMENTED") {
		t.Fatalf("err = %v, want NOT_IMPLEMENTED", err)
	}
	// Catalog lookups keep working without the store.
	got, err := r.onAccountGetWallPapers(WithUserID(context.Background(), 1000003), &tg.AccountGetWallPapersRequest{})
	if _, ok := got.(*tg.AccountWallPapers); err != nil || !ok {
		t.Fatalf("getWallPapers without store = %T %v", got, err)
	}
}
