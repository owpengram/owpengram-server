package admin

import (
	"context"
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
	calls   int
	dryRuns int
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

func TestImportGifPacksCommand(t *testing.T) {
	ctx := context.Background()
	packs := &fakeGifPackImporter{}
	svc := NewService(Dependencies{Commands: newMemoryCommandRepo(), GifPacks: packs, Now: fixedNow})
	dry, err := svc.ImportGifPacks(ctx, ImportGifPacksRequest{CommandMeta: CommandMeta{CommandID: "gp-dry", Actor: "ops", Reason: "check", DryRun: true}})
	if err != nil || packs.dryRuns != 1 || !strings.Contains(dry.Message, "2 gif pack(s) checked, 1 failed") {
		t.Fatalf("dry run = %+v err=%v dryRuns=%d", dry, err, packs.dryRuns)
	}
	done, err := svc.ImportGifPacks(ctx, ImportGifPacksRequest{CommandMeta: CommandMeta{CommandID: "gp-1", Actor: "ops", Reason: "import"}})
	if err != nil || packs.calls != 2 || packs.dryRuns != 1 || !strings.Contains(done.Message, "imported") {
		t.Fatalf("import = %+v err=%v calls=%d", done, err, packs.calls)
	}
	if _, err := NewService(Dependencies{Commands: newMemoryCommandRepo(), Now: fixedNow}).ImportGifPacks(ctx, ImportGifPacksRequest{}); err == nil {
		t.Fatal("import without an importer must fail")
	}
}
