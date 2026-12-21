package admin

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"telesrv/internal/app/stickerpack"
)

type fakeStickerPackImporter struct {
	staged   int
	dryRuns  int
	installs []bool
	removes  []bool
}

func (f *fakeStickerPackImporter) ImportStickerPacks(_ context.Context, dryRun bool) ([]stickerpack.Result, error) {
	if dryRun {
		f.dryRuns++
	}
	return []stickerpack.Result{{PackID: "a", Status: stickerpack.StatusUpToDate}, {PackID: "b", Error: "bad"}}, nil
}

func (f *fakeStickerPackImporter) Stage(_ context.Context, _ string, r io.Reader) (stickerpack.Upload, error) {
	raw, _ := io.ReadAll(r)
	if string(raw) != "zip" {
		return stickerpack.Upload{}, errors.New("not a valid .zip archive")
	}
	f.staged++
	return stickerpack.Upload{UploadID: strings.Repeat("a", 32),
		Result: stickerpack.Result{PackID: "owpengram-animals", Name: "Animals", Version: 2, Status: stickerpack.StatusUpgraded, DryRun: true}}, nil
}

func (f *fakeStickerPackImporter) GetUpload(context.Context, string) (stickerpack.Upload, error) {
	return stickerpack.Upload{}, nil
}

func (f *fakeStickerPackImporter) UploadFile(context.Context, string, int64, bool) ([]byte, string, bool, error) {
	return []byte("x"), "video/webm", true, nil
}

func (f *fakeStickerPackImporter) Install(_ context.Context, _ string, dryRun bool) (stickerpack.InstallResult, error) {
	f.installs = append(f.installs, dryRun)
	return stickerpack.InstallResult{Result: stickerpack.Result{PackID: "owpengram-animals", Name: "Animals", Version: 2, Status: stickerpack.StatusUpgraded, DryRun: dryRun}}, nil
}

func (f *fakeStickerPackImporter) Remove(_ context.Context, packID string, dryRun bool) (stickerpack.RemoveResult, error) {
	f.removes = append(f.removes, dryRun)
	if packID == "owpengram-system" {
		return stickerpack.RemoveResult{PackID: packID}, stickerpack.ErrSystemPackRemoval
	}
	return stickerpack.RemoveResult{PackID: packID, Name: "Animals", Removed: 1, Sets: []string{"BasicAnimals"}, DryRun: dryRun}, nil
}

func TestStickerPackCommands(t *testing.T) {
	ctx := context.Background()
	packs := &fakeStickerPackImporter{}
	commands := newMemoryCommandRepo()
	svc := NewService(Dependencies{Commands: commands, StickerPacks: packs, Now: fixedNow})
	meta := func(id string, dry bool) CommandMeta {
		return CommandMeta{CommandID: id, Actor: "ops", Reason: "x", DryRun: dry}
	}

	if _, err := svc.UploadStickerPack(ctx, UploadStickerPackRequest{CommandMeta: CommandMeta{CommandID: "up-0", Actor: "ops"}, Archive: strings.NewReader("zip")}); err == nil || packs.staged != 0 {
		t.Fatalf("upload without a reason err=%v staged=%d", err, packs.staged)
	}
	if _, err := svc.UploadStickerPack(ctx, UploadStickerPackRequest{CommandMeta: meta("up-bad", false), Archive: strings.NewReader("junk")}); err == nil {
		t.Fatal("broken archive accepted")
	}
	if _, ok := commands.items["up-bad"]; ok {
		t.Fatal("a broken archive must not leave an audit entry")
	}
	up, err := svc.UploadStickerPack(ctx, UploadStickerPackRequest{CommandMeta: meta("up-1", false), FileName: "a.zip", Archive: strings.NewReader("zip")})
	if err != nil || !up.DryRun || up.Action != ActionUploadStickerPack || !commands.items["up-1"].DryRun {
		t.Fatalf("upload = %+v err=%v", up, err)
	}

	if _, err := svc.InstallStickerPack(ctx, InstallStickerPackRequest{CommandMeta: meta("in-0", false), UploadID: "../x"}); err == nil {
		t.Fatal("invalid upload id accepted")
	}
	id := strings.Repeat("a", 32)
	dry, err := svc.InstallStickerPack(ctx, InstallStickerPackRequest{CommandMeta: meta("in-dry", true), UploadID: id})
	if err != nil || !dry.DryRun || !strings.Contains(dry.Message, "would be upgraded") {
		t.Fatalf("install dry = %+v err=%v", dry, err)
	}
	done, err := svc.InstallStickerPack(ctx, InstallStickerPackRequest{CommandMeta: meta("in-1", false), UploadID: id})
	if err != nil || done.Message != `sticker pack "Animals" v2 upgraded` || len(packs.installs) != 2 || !packs.installs[0] || packs.installs[1] {
		t.Fatalf("install = %+v err=%v installs=%v", done, err, packs.installs)
	}

	if _, err := svc.RemoveStickerPack(ctx, RemoveStickerPackRequest{CommandMeta: meta("rm-0", false), PackID: "Bad Id"}); err == nil {
		t.Fatal("invalid pack id accepted")
	}
	rmDry, err := svc.RemoveStickerPack(ctx, RemoveStickerPackRequest{CommandMeta: meta("rm-dry", true), PackID: "owpengram-animals"})
	if err != nil || !strings.Contains(rmDry.Message, "BasicAnimals") {
		t.Fatalf("remove dry = %+v err=%v", rmDry, err)
	}
	if _, err := svc.RemoveStickerPack(ctx, RemoveStickerPackRequest{CommandMeta: meta("rm-sys", false), PackID: "owpengram-system"}); !errors.Is(err, stickerpack.ErrSystemPackRemoval) {
		t.Fatalf("remove system err = %v", err)
	}

	res, err := svc.ImportStickerPacks(ctx, ImportStickerPacksRequest{CommandMeta: meta("sp-dry", true)})
	if err != nil || packs.dryRuns != 1 || res.Message != "1 sticker pack(s) checked, 1 failed" {
		t.Fatalf("import dry = %+v err=%v", res, err)
	}

	if _, _, ok, _ := svc.StickerPackUploadFile(ctx, "nope", 1, false); ok {
		t.Fatal("invalid upload id served a file")
	}
	if _, err := svc.StickerPackUpload(ctx, "nope"); !errors.Is(err, stickerpack.ErrUploadNotFound) {
		t.Fatalf("invalid upload id err = %v", err)
	}
}
