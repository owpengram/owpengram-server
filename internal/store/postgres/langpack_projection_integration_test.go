package postgres

import (
	"context"
	"testing"

	applangpack "telesrv/internal/app/langpack"
	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
)

func TestLangPackPremiumLimitsVersionPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := NewLangPackStore(pool)
	cleanup := func() {
		_, _ = pool.Exec(ctx, "DELETE FROM seed_states WHERE key = $1", "langpack:projection:premium-limits")
	}
	cleanup()
	t.Cleanup(cleanup)

	var _ applangpack.ProjectionStateStore = store
	if _, found, err := store.GetLangPackProjectionState(ctx, "premium-limits"); err != nil || found {
		t.Fatalf("empty state = found:%v err:%v", found, err)
	}

	first := applangpack.NewService(store, applangpack.WithPremiumLimits(premiumtext.DefaultLimits()))
	if bump, err := first.SyncPremiumLimitsVersion(ctx); err != nil || bump != 1 {
		t.Fatalf("first sync = %d, %v", bump, err)
	}
	again := applangpack.NewService(store, applangpack.WithPremiumLimits(premiumtext.DefaultLimits()))
	if bump, err := again.SyncPremiumLimitsVersion(ctx); err != nil || bump != 1 {
		t.Fatalf("same limits = %d, %v", bump, err)
	}
	changed := premiumtext.DefaultLimits()
	changed.DialogFilters.Premium = 40
	third := applangpack.NewService(store, applangpack.WithPremiumLimits(changed))
	if bump, err := third.SyncPremiumLimitsVersion(ctx); err != nil || bump != 2 {
		t.Fatalf("changed limits = %d, %v", bump, err)
	}
	raw, found, err := store.GetLangPackProjectionState(ctx, "premium-limits")
	if err != nil || !found || raw == "" {
		t.Fatalf("stored state = %q found:%v err:%v", raw, found, err)
	}

	// A langpack seed run must not drop the counter.
	if err := store.UpsertPack(ctx, domain.LangPack{LangPack: "projtest-" + randomSuffix(t), LangCode: "en", Version: 1,
		Strings: []domain.LangPackString{{Key: "k", Value: "v"}}}); err != nil {
		t.Fatalf("upsert pack: %v", err)
	}
	if after, found, err := store.GetLangPackProjectionState(ctx, "premium-limits"); err != nil || !found || after != raw {
		t.Fatalf("state after upsert = %q found:%v err:%v", after, found, err)
	}
}
