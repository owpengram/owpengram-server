package admin

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"telesrv/internal/app/gifpack"
	"telesrv/internal/domain"
)

type fakeGifCatalogService struct {
	entries     []domain.GifCatalogEntry
	listCalls   int
	uploadCalls int
	createCalls int
}

func (s *fakeGifCatalogService) ValidateGifUpload(_ string, data []byte) (string, bool) {
	return "image/gif", strings.HasPrefix(string(data), "GIF89a")
}
func (s *fakeGifCatalogService) AdminUploadGifMaterial(context.Context, string, []byte) (domain.Document, error) {
	s.uploadCalls++
	return domain.Document{ID: 91}, nil
}
func (s *fakeGifCatalogService) AdminCreateGifCatalogEntry(context.Context, string, int64) (domain.GifCatalogEntry, error) {
	s.createCalls++
	entry := domain.GifCatalogEntry{ID: 92, DocumentID: 91, Title: "Wave", Enabled: true}
	s.entries = append(s.entries, entry)
	return entry, nil
}
func (s *fakeGifCatalogService) AdminListGifCatalog(context.Context) ([]domain.GifCatalogEntry, error) {
	s.listCalls++
	return append([]domain.GifCatalogEntry(nil), s.entries...), nil
}
func (*fakeGifCatalogService) AdminSetGifCatalogEnabled(context.Context, int64, bool) (bool, error) {
	return true, nil
}
func (*fakeGifCatalogService) AdminSetGifCatalogSortOrder(context.Context, int64, int) (bool, error) {
	return true, nil
}
func (*fakeGifCatalogService) AdminSetGifCatalogCategory(context.Context, int64, string) (bool, error) {
	return true, nil
}
func (*fakeGifCatalogService) AdminDeleteGifCatalogEntry(context.Context, int64) (bool, error) {
	return true, nil
}
func (*fakeGifCatalogService) GetFile(context.Context, domain.FileDownloadRequest) (domain.FileChunk, bool, error) {
	return domain.FileChunk{}, false, nil
}

func TestCreateGifCatalogEntryReplayAndContentFingerprint(t *testing.T) {
	ctx := context.Background()
	repo := newMemoryCommandRepo()
	gifs := &fakeGifCatalogService{}
	svc := NewService(Dependencies{Commands: repo, GifCatalog: gifs, Now: fixedNow})
	req := CreateGifCatalogEntryRequest{
		CommandMeta: CommandMeta{CommandID: "gif-create-1", Actor: "ops", Reason: "catalog"},
		Title:       "Wave",
		FileName:    "wave.gif",
		Data:        []byte("GIF89a-one"),
	}
	first, err := svc.CreateGifCatalogEntry(ctx, req)
	if err != nil || first.Status != string(domain.AdminCommandCompleted) {
		t.Fatalf("first create = %+v err=%v", first, err)
	}
	if gifs.listCalls != 1 || gifs.uploadCalls != 1 || gifs.createCalls != 1 {
		t.Fatalf("first calls list/upload/create=%d/%d/%d", gifs.listCalls, gifs.uploadCalls, gifs.createCalls)
	}

	// Even when the catalog has become full, the same completed command must be
	// replayed before capacity preflight and must not upload another blob.
	gifs.entries = make([]domain.GifCatalogEntry, domain.MaxGifCatalogSize)
	replay, err := svc.CreateGifCatalogEntry(ctx, req)
	if err != nil || !replay.AlreadyExecuted {
		t.Fatalf("replay = %+v err=%v", replay, err)
	}
	if gifs.listCalls != 1 || gifs.uploadCalls != 1 || gifs.createCalls != 1 {
		t.Fatalf("replay calls list/upload/create=%d/%d/%d", gifs.listCalls, gifs.uploadCalls, gifs.createCalls)
	}

	conflict := req
	conflict.Data = []byte("GIF89a-two")
	if _, err := svc.CreateGifCatalogEntry(ctx, conflict); err == nil || err.Error() != "COMMAND_ID_CONFLICT" {
		t.Fatalf("different content with same command id err=%v", err)
	}
	if gifs.listCalls != 1 || gifs.uploadCalls != 1 || gifs.createCalls != 1 {
		t.Fatalf("conflict mutated list/upload/create=%d/%d/%d", gifs.listCalls, gifs.uploadCalls, gifs.createCalls)
	}
}

type fakeGifPackImporter struct {
	calls    int
	dryRuns  int
	staged   int
	installs []bool
	removes  []bool
}

func (f *fakeGifPackImporter) ImportGifPacks(_ context.Context, dryRun bool) ([]gifpack.Result, error) {
	f.calls++
	if dryRun {
		f.dryRuns++
	}
	return []gifpack.Result{
		{PackID: "reactions", Version: 2, Status: gifpack.StatusUpgraded, DryRun: dryRun},
		{PackID: "broken", Version: 1, Error: "bad sha256"},
	}, nil
}

func (f *fakeGifPackImporter) Stage(_ context.Context, fileName string, archive io.Reader) (gifpack.Upload, error) {
	f.staged++
	data, _ := io.ReadAll(archive)
	if string(data) != "zip" {
		return gifpack.Upload{}, errors.New("not a valid zip file")
	}
	return gifpack.Upload{UploadID: strings.Repeat("a", 32), FileName: fileName, Bytes: int64(len(data)),
		Result: gifpack.Result{PackID: "reactions", Name: "Reactions", Version: 2, Status: gifpack.StatusUpgraded, DryRun: true}}, nil
}

func (f *fakeGifPackImporter) GetUpload(context.Context, string) (gifpack.Upload, error) {
	return gifpack.Upload{}, nil
}

func (f *fakeGifPackImporter) UploadGif(context.Context, string, string) ([]byte, bool, error) {
	return nil, false, nil
}

func (f *fakeGifPackImporter) Install(_ context.Context, id string, dryRun bool) (gifpack.InstallResult, error) {
	f.installs = append(f.installs, dryRun)
	return gifpack.InstallResult{Result: gifpack.Result{PackID: "reactions", Name: "Reactions", Version: 2, Status: gifpack.StatusUpgraded, DryRun: dryRun}, File: "reactions-v2.zip"}, nil
}

func (f *fakeGifPackImporter) Remove(_ context.Context, packID string, dryRun bool) (gifpack.RemoveResult, error) {
	f.removes = append(f.removes, dryRun)
	return gifpack.RemoveResult{PackID: packID, Name: "Reactions", Removed: 3, DryRun: dryRun}, nil
}

// An upload is always a dry run and needs a reason before the archive is
// read; a broken archive leaves no audit entry; install and remove pass the
// dry-run flag through.
func TestGifPackUploadInstallRemoveCommands(t *testing.T) {
	ctx := context.Background()
	packs := &fakeGifPackImporter{}
	commands := newMemoryCommandRepo()
	svc := NewService(Dependencies{Commands: commands, GifPacks: packs, Now: fixedNow})

	if _, err := svc.UploadGifPack(ctx, UploadGifPackRequest{CommandMeta: CommandMeta{CommandID: "up-0", Actor: "ops"}, Archive: strings.NewReader("zip")}); err == nil || packs.staged != 0 {
		t.Fatalf("upload without a reason err=%v staged=%d", err, packs.staged)
	}
	if _, err := svc.UploadGifPack(ctx, UploadGifPackRequest{CommandMeta: CommandMeta{CommandID: "up-bad", Actor: "ops", Reason: "x"}, Archive: strings.NewReader("junk")}); err == nil {
		t.Fatal("broken archive accepted")
	}
	if _, ok := commands.items["up-bad"]; ok {
		t.Fatal("a broken archive must not leave an audit entry")
	}
	up, err := svc.UploadGifPack(ctx, UploadGifPackRequest{CommandMeta: CommandMeta{CommandID: "up-1", Actor: "ops", Reason: "new pack"}, FileName: "r.zip", Archive: strings.NewReader("zip")})
	if err != nil || !up.DryRun || up.Action != ActionUploadGifPack || !commands.items["up-1"].DryRun {
		t.Fatalf("upload = %+v err=%v", up, err)
	}
	if got, ok := up.Details["upload"].(gifpack.Upload); !ok || got.Result.Status != gifpack.StatusUpgraded {
		t.Fatalf("upload details = %+v", up.Details)
	}

	if _, err := svc.InstallGifPack(ctx, InstallGifPackRequest{CommandMeta: CommandMeta{CommandID: "in-0", Actor: "ops", Reason: "x"}, UploadID: "../etc"}); err == nil {
		t.Fatal("invalid upload id accepted")
	}
	id := strings.Repeat("a", 32)
	dry, err := svc.InstallGifPack(ctx, InstallGifPackRequest{CommandMeta: CommandMeta{CommandID: "in-dry", Actor: "ops", Reason: "x", DryRun: true}, UploadID: id})
	if err != nil || !dry.DryRun || !strings.Contains(dry.Message, "would be upgraded") {
		t.Fatalf("install dry = %+v err=%v", dry, err)
	}
	done, err := svc.InstallGifPack(ctx, InstallGifPackRequest{CommandMeta: CommandMeta{CommandID: "in-1", Actor: "ops", Reason: "x"}, UploadID: id})
	if err != nil || done.DryRun || done.Message != `gif pack "Reactions" v2 upgraded` {
		t.Fatalf("install = %+v err=%v", done, err)
	}
	if len(packs.installs) != 2 || !packs.installs[0] || packs.installs[1] {
		t.Fatalf("installs = %v", packs.installs)
	}

	if _, err := svc.RemoveGifPack(ctx, RemoveGifPackRequest{CommandMeta: CommandMeta{CommandID: "rm-0", Actor: "ops", Reason: "x"}, PackID: "Bad Id"}); err == nil {
		t.Fatal("invalid pack id accepted")
	}
	rm, err := svc.RemoveGifPack(ctx, RemoveGifPackRequest{CommandMeta: CommandMeta{CommandID: "rm-1", Actor: "ops", Reason: "x"}, PackID: "reactions"})
	if err != nil || !strings.Contains(rm.Message, "3 GIF(s) left the catalog") || len(packs.removes) != 1 || packs.removes[0] {
		t.Fatalf("remove = %+v err=%v", rm, err)
	}
}

func TestImportGifPacksCommand(t *testing.T) {
	ctx := context.Background()
	packs := &fakeGifPackImporter{}
	svc := NewService(Dependencies{Commands: newMemoryCommandRepo(), GifPacks: packs, Now: fixedNow})
	dry, err := svc.ImportGifPacks(ctx, ImportGifPacksRequest{CommandMeta: CommandMeta{CommandID: "gp-dry", Actor: "ops", Reason: "check", DryRun: true}})
	if err != nil || packs.dryRuns != 1 || dry.Message != "1 gif pack(s) checked, 1 failed" {
		t.Fatalf("dry run = %+v err=%v dryRuns=%d", dry, err, packs.dryRuns)
	}
	done, err := svc.ImportGifPacks(ctx, ImportGifPacksRequest{CommandMeta: CommandMeta{CommandID: "gp-1", Actor: "ops", Reason: "import"}})
	if err != nil || packs.calls != 2 || packs.dryRuns != 1 || done.Message != "1 gif pack(s) imported, 1 failed" {
		t.Fatalf("import = %+v err=%v calls=%d", done, err, packs.calls)
	}
	if _, err := NewService(Dependencies{Commands: newMemoryCommandRepo(), Now: fixedNow}).ImportGifPacks(ctx, ImportGifPacksRequest{}); err == nil {
		t.Fatal("import without an importer must fail")
	}
}
