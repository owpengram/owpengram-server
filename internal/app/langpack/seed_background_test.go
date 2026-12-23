package langpack

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/memory"
)

// blockingSeedStore holds ReconcileSeed until release is closed.
type blockingSeedStore struct {
	store.LangPackStore
	entered chan struct{}
	release chan struct{}
}

func (s *blockingSeedStore) ReconcileSeed(ctx context.Context, seed domain.LangPackSeed) (int, error) {
	close(s.entered)
	select {
	case <-s.release:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return s.LangPackStore.ReconcileSeed(ctx, seed)
}

func writeBackgroundSeedFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "tdesktop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tdesktop_en_v3.strings"), []byte(`"lng_language_name" = "English";`), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return root
}

// The server starts serving while the seed is still running: the call
// returns before the store has finished, and the packs appear once it has.
func TestSeedDirectoryInBackgroundDoesNotBlock(t *testing.T) {
	root := writeBackgroundSeedFixture(t)
	packs := &blockingSeedStore{LangPackStore: memory.NewLangPackStore(), entered: make(chan struct{}), release: make(chan struct{})}
	service := NewService(packs)

	done := service.SeedDirectoryInBackground(context.Background(), root)
	select {
	case <-packs.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("seed never reached the store")
	}
	if _, err := service.ListLanguages(context.Background(), "tdesktop"); !errors.Is(err, domain.ErrLangPackInvalid) {
		t.Fatalf("languages while seeding: err = %v, want ErrLangPackInvalid (nothing stored yet)", err)
	}
	select {
	case result := <-done:
		t.Fatalf("seed finished while the store was held: %+v", result)
	default:
	}

	close(packs.release)
	var result SeedResult
	select {
	case result = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("seed did not finish after the store was released")
	}
	if result.Err != nil || result.Strings != 1 {
		t.Fatalf("seed result = %+v, want 1 string", result)
	}
	pack, err := service.GetLangPack(context.Background(), "tdesktop", "en")
	if err != nil || stringValue(pack.Strings, "lng_language_name") != "English" {
		t.Fatalf("pack after seed = %+v, err %v", pack, err)
	}
}

// Shutdown cancels a running seed; the result says so instead of hanging.
func TestSeedDirectoryInBackgroundStopsOnCancel(t *testing.T) {
	root := writeBackgroundSeedFixture(t)
	packs := &blockingSeedStore{LangPackStore: memory.NewLangPackStore(), entered: make(chan struct{}), release: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := NewService(packs).SeedDirectoryInBackground(ctx, root)
	<-packs.entered
	cancel()
	select {
	case result := <-done:
		if !errors.Is(result.Err, context.Canceled) {
			t.Fatalf("cancelled seed result = %+v, want context.Canceled", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled seed did not return")
	}
}
