package postgres

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	applangpack "telesrv/internal/app/langpack"
	"telesrv/internal/branding"
	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
)

// TestLangPackSeedFillVersionsPostgres: on Postgres, the first pipeline
// seed lifts versions above the old per-request projection epoch, a restart
// writes nothing, and a server rename re-seeds once with one bump.
func TestLangPackSeedFillVersionsPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	pack := "filltest-" + randomSuffix(t)
	store := NewLangPackStore(pool)
	catalog := pack + "-seed" // the seed directory's base name
	cleanup := func() {
		_, _ = pool.Exec(ctx, "DELETE FROM lang_pack_strings WHERE lang_pack = $1", pack)
		_, _ = pool.Exec(ctx, "DELETE FROM lang_packs WHERE lang_pack = $1", pack)
		_, _ = pool.Exec(ctx, "DELETE FROM seed_states WHERE key LIKE $1 OR key = $2 OR key = $3 OR key = $4",
			"langpack:v1:entry:"+pack+":%", "langpack:v1:catalog:"+catalog, "langpack:v2:catalog:"+catalog, "langpack:projection:premium-limits")
	}
	cleanup()
	t.Cleanup(cleanup)

	var _ applangpack.ProjectionStateStore = store
	// The previous release: raw text at the file version, epoch 2 added
	// when serving, catalog entry without seed_version.
	if _, err := store.ReconcileSeed(ctx, domain.LangPackSeed{
		Catalog: catalog,
		Scopes:  []string{pack},
		Packs: []domain.LangPackSeedEntry{{
			Pack:          domain.LangPack{LangPack: pack, LangCode: "en", Version: 100, Strings: []domain.LangPackString{{Key: "welcome", Value: "Welcome to Telegram"}}},
			SourceHash:    "legacy",
			ContentHash:   "legacy",
			StringsCount:  1,
			ContentLoaded: true,
		}},
	}); err != nil {
		t.Fatalf("legacy seed: %v", err)
	}
	if err := store.PutLangPackProjectionState(ctx, "premium-limits", `{"fingerprint":"premium-limits-v2:x","epoch":2}`); err != nil {
		t.Fatal(err)
	}

	raw, seedDir := t.TempDir(), filepath.Join(t.TempDir(), catalog)
	file := filepath.Join(raw, pack, pack+"_en_v100.strings")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(fmt.Sprintf("%s = %s;\n", strconv.Quote("welcome"), strconv.Quote("Welcome to Telegram, see https://telegram.org/faq"))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := applangpack.ProcessSeedDirectory(raw, seedDir); err != nil {
		t.Fatal(err)
	}
	seed := func(cfg branding.Config) *applangpack.Service {
		t.Helper()
		svc := applangpack.NewService(store,
			applangpack.WithBranding(cfg),
			applangpack.WithPublicBaseURL("https://owpengram.org"),
			// telegram.org links follow the website (TELESRV_PUBLIC_SITE_URL),
			// not the public link root, since 6ce078335.
			applangpack.WithPublicSiteURL("https://owpengram.org"),
			applangpack.WithPremiumLimits(premiumtext.DefaultLimits()),
		)
		if _, err := svc.SeedDirectory(ctx, seedDir); err != nil {
			t.Fatalf("seed: %v", err)
		}
		return svc
	}
	expect := func(svc *applangpack.Service, version int, text string) {
		t.Helper()
		got, err := svc.GetLangPack(ctx, pack, "en")
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != version || len(got.Strings) != 1 || got.Strings[0].Value != text {
			t.Fatalf("pack = v%d %+v, want v%d %q", got.Version, got.Strings, version, text)
		}
	}

	svc := seed(branding.DefaultConfig())
	expect(svc, 103, "Welcome to OwpenGram, see https://owpengram.org/faq")
	if diff, err := svc.GetDifference(ctx, pack, "en", 102); err != nil || len(diff.Strings) != 1 {
		t.Fatalf("client on the old projection = %+v, %v", diff, err)
	}
	expect(seed(branding.DefaultConfig()), 103, "Welcome to OwpenGram, see https://owpengram.org/faq")

	renamed := branding.DefaultConfig()
	renamed.ProductName = "Acme Chat"
	expect(seed(renamed), 104, "Welcome to Acme Chat, see https://owpengram.org/faq")
	expect(seed(renamed), 104, "Welcome to Acme Chat, see https://owpengram.org/faq")
	if version, found, err := store.GetLangPackVersion(ctx, pack, "en"); err != nil || !found || version != 104 {
		t.Fatalf("stored version = %d found:%v err:%v", version, found, err)
	}
}
