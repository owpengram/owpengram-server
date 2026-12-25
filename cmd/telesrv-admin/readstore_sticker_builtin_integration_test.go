package main

import (
	"context"
	"strconv"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/seed/freeze"
)

// The admin panel lists, counts and finds only the operator's own sticker
// sets and packs: never a system set, a set of a system pack or the bundled
// frozen-account mark set, and never the system pack itself. Hand-written SQL,
// so it is proven against the real schema. Gated on TELESRV_TEST_POSTGRES_DSN
// like the rest of the package (verificationReadStore migrates the database).
func TestAdminStickerListsHideBuiltInContent(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	unique := time.Now().UTC().UnixNano() & 0x7fffffff
	suffix := strconv.FormatInt(unique, 10)
	base := 8_100_000_000_000 + unique%1_000_000_000*10

	ownPack := "fixture-own-" + suffix
	otherSystemPack := "fixture-sys-" + suffix
	ownSet, ownPackSet := base+1, base+2
	systemSet, systemPackSet, otherSystemPackSet := base+3, base+4, base+5
	ownStickers := base + 6

	insertSet := func(id int64, kind, packID, systemKey string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
INSERT INTO sticker_sets (id, access_hash, short_name, title, count, set_kind, emojis, document_ids, pack_id, system_key)
VALUES ($1, $1, $2, $2, 1, $3, $4, $5::jsonb, $6, $7)`,
			id, "fx"+strconv.FormatInt(id, 10), kind, kind == "emoji", "["+strconv.FormatInt(id+100, 10)+"]", packID, systemKey); err != nil {
			t.Fatalf("insert set %d: %v", id, err)
		}
	}
	insertPack := func(packID, kind string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
INSERT INTO sticker_packs (pack_id, kind, name, version) VALUES ($1, $2, $1, 1)`, packID, kind); err != nil {
			t.Fatalf("insert pack %s: %v", packID, err)
		}
	}
	insertPack(ownPack, "emoji")
	insertPack(otherSystemPack, "system")
	insertSet(ownSet, "emoji", "", "")
	insertSet(ownStickers, "stickers", "", "")
	insertSet(ownPackSet, "emoji", ownPack, "")
	insertSet(systemSet, "system", "", "dice:fixture"+suffix)
	insertSet(systemPackSet, "stickers", domain.SystemStickerPackID, "")
	insertSet(otherSystemPackSet, "emoji", otherSystemPack, "")
	// The frozen-account mark set may already be there (a seeded database):
	// leave such a row alone and only remove one this test added.
	tag, err := pool.Exec(ctx, `
INSERT INTO sticker_sets (id, access_hash, short_name, title, count, set_kind, emojis, document_ids)
VALUES ($1, $2, 'freeze', 'Freeze', 1, 'emoji', true, '[1]'::jsonb) ON CONFLICT (id) DO NOTHING`, freeze.SetID, freeze.SetAccessHash)
	if err != nil {
		t.Fatalf("insert freeze set: %v", err)
	}
	addedFreeze := tag.RowsAffected() == 1
	t.Cleanup(func() {
		ids := []int64{ownSet, ownStickers, ownPackSet, systemSet, systemPackSet, otherSystemPackSet}
		if addedFreeze {
			ids = append(ids, freeze.SetID)
		}
		_, _ = pool.Exec(context.Background(), `DELETE FROM sticker_sets WHERE id = ANY($1::bigint[])`, ids)
		_, _ = pool.Exec(context.Background(), `DELETE FROM sticker_packs WHERE pack_id = ANY($1::text[])`, []string{ownPack, otherSystemPack})
	})

	hidden := map[int64]string{
		systemSet: "system set", systemPackSet: "system pack set", otherSystemPackSet: "set of a system-kind pack", freeze.SetID: "freeze set",
	}
	for _, kind := range []string{"", "stickers", "emoji", "masks", "system"} {
		rows, err := store.ListStickerSets(ctx, kind)
		if err != nil {
			t.Fatalf("list sets %q: %v", kind, err)
		}
		seen := map[int64]bool{}
		for _, row := range rows {
			seen[row.ID] = true
			if what, ok := hidden[row.ID]; ok {
				t.Errorf("kind %q lists the %s %d", kind, what, row.ID)
			}
			if row.Kind == "system" {
				t.Errorf("kind %q lists a system set %d", kind, row.ID)
			}
		}
		wantOwn := map[string][]int64{"": {ownSet, ownStickers, ownPackSet}, "stickers": {ownStickers}, "emoji": {ownSet, ownPackSet}}[kind]
		for _, id := range wantOwn {
			if !seen[id] {
				t.Errorf("kind %q does not list the operator's set %d", kind, id)
			}
		}
	}

	for _, kind := range []string{"", "stickers", "emoji", "system"} {
		packs, err := store.ListStickerPacks(ctx, kind)
		if err != nil {
			t.Fatalf("list packs %q: %v", kind, err)
		}
		sawOwn := false
		for _, p := range packs {
			if p.Kind == "system" || p.PackID == domain.SystemStickerPackID || p.PackID == otherSystemPack {
				t.Errorf("kind %q lists the system pack %s", kind, p.PackID)
			}
			sawOwn = sawOwn || p.PackID == ownPack
		}
		if wantOwn := kind == "" || kind == "emoji"; sawOwn != wantOwn {
			t.Errorf("kind %q lists the operator's pack: %v, want %v", kind, sawOwn, wantOwn)
		}
	}

	for id, what := range hidden {
		docs, err := store.StickerSetDocumentIDs(ctx, id)
		if err != nil || docs != nil {
			t.Errorf("documents of the %s = %v err=%v, want none", what, docs, err)
		}
	}
	if docs, err := store.StickerSetDocumentIDs(ctx, ownSet); err != nil || len(docs) != 1 {
		t.Errorf("documents of the operator's set = %v err=%v", docs, err)
	}

	counts, err := store.DashboardCounts(ctx)
	if err != nil {
		t.Fatalf("dashboard counts: %v", err)
	}
	emoji, err := store.ListStickerSets(ctx, "emoji")
	if err != nil {
		t.Fatal(err)
	}
	stickers := 0
	all, err := store.ListStickerSets(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range all {
		if row.Kind == "stickers" {
			stickers++
		}
	}
	if counts.EmojiSets != int64(len(emoji)) || counts.StickerSets != int64(stickers) {
		t.Errorf("overview counts stickers=%d emoji=%d, want the listed %d and %d", counts.StickerSets, counts.EmojiSets, stickers, len(emoji))
	}
}
