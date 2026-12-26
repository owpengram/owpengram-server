package postgres

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"telesrv/internal/app/files"
	"telesrv/internal/domain"
)

// reportHoldMedia makes a document or photo with two file_blobs rows, both
// created a century ago (far older than anything another test leaves behind,
// so the sweeps below can be pointed at exactly these rows).
func reportHoldMedia(t *testing.T, pool *pgxpool.Pool, media *MediaStore, kind domain.MediaKind, id int64) {
	t.Helper()
	ctx := context.Background()
	key := "photo:" + strconv.FormatInt(id, 10)
	variants := []string{key + ":x", key + ":y"}
	if kind == domain.MediaKindDocument {
		key = "doc:" + strconv.FormatInt(id, 10)
		variants = []string{key, key + ":m"}
		if err := media.PutDocument(ctx, domain.Document{ID: id, MimeType: "image/jpeg", Size: 64}); err != nil {
			t.Fatalf("put document %d: %v", id, err)
		}
		if _, err := pool.Exec(ctx, `UPDATE documents SET created_at = now() - interval '100 years', category = 0 WHERE id = $1`, id); err != nil {
			t.Fatalf("backdate document %d: %v", id, err)
		}
	} else {
		if err := media.PutPhoto(ctx, domain.Photo{ID: id, AccessHash: 1, Date: 1}); err != nil {
			t.Fatalf("put photo %d: %v", id, err)
		}
		if _, err := pool.Exec(ctx, `UPDATE photos SET created_at = now() - interval '100 years' WHERE id = $1`, id); err != nil {
			t.Fatalf("backdate photo %d: %v", id, err)
		}
	}
	for _, v := range variants {
		if err := media.PutFileBlob(ctx, postgresTestBlob(v, "report-hold-"+v, 64, "image/jpeg")); err != nil {
			t.Fatalf("put blob %s: %v", v, err)
		}
	}
}

func reportHoldBlobCount(t *testing.T, pool *pgxpool.Pool, kind domain.MediaKind, id int64) int {
	t.Helper()
	prefix := "photo:"
	if kind == domain.MediaKindDocument {
		prefix = "doc:"
	}
	key := prefix + strconv.FormatInt(id, 10)
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM file_blobs WHERE location_key = $1 OR location_key LIKE $1 || ':%'`, key).Scan(&n); err != nil {
		t.Fatalf("count blobs of %s: %v", key, err)
	}
	return n
}

func reportHoldRowExists(t *testing.T, pool *pgxpool.Pool, kind domain.MediaKind, id int64) bool {
	t.Helper()
	table := "photos"
	if kind == domain.MediaKindDocument {
		table = "documents"
	}
	var ok bool
	if err := pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, id).Scan(&ok); err != nil {
		t.Fatalf("load %s %d: %v", kind, id, err)
	}
	return ok
}

// Media a moderation report keeps as evidence survives every storage cleanup
// -- the orphan sweep, "hard" max-age retention, the manual purge and
// eviction -- while unheld media next to it is still swept; a released hold
// protects nothing.
func TestModerationReportHeldMediaSurvivesStorageCleanupPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	media := NewMediaStore(pool)

	// Ids well below the UnixNano-based ids other tests use; lookalikeDoc's
	// decimal id starts with heldDoc's, so a hold on "doc:<heldDoc>" must not
	// be read as a prefix match on it.
	base := time.Now().UnixNano() / 1000
	heldDoc, freeDoc, freeDoc2 := base+1, base+2, base+3
	heldPhoto, freePhoto, freePhoto2 := base+11, base+12, base+13
	lookalikeDoc := heldDoc*10 + 7
	docs := []int64{heldDoc, freeDoc, freeDoc2, lookalikeDoc}
	photos := []int64{heldPhoto, freePhoto, freePhoto2}
	const liveRefKey = "report-hold-test:live"
	var reportID int64
	t.Cleanup(func() {
		bg := context.Background()
		for _, id := range docs {
			_, _ = pool.Exec(bg, `DELETE FROM file_blobs WHERE location_key = $1 OR location_key LIKE $1 || ':%'`, "doc:"+strconv.FormatInt(id, 10))
		}
		for _, id := range photos {
			_, _ = pool.Exec(bg, `DELETE FROM file_blobs WHERE location_key LIKE $1 || ':%'`, "photo:"+strconv.FormatInt(id, 10))
		}
		_, _ = pool.Exec(bg, `DELETE FROM media_references WHERE ref_key = $1`, liveRefKey)
		_, _ = pool.Exec(bg, `DELETE FROM documents WHERE id = ANY($1)`, docs)
		_, _ = pool.Exec(bg, `DELETE FROM photos WHERE id = ANY($1)`, photos)
		if reportID != 0 {
			cleanupModerationReport(t, pool, reportID)
		}
	})
	for _, id := range docs {
		reportHoldMedia(t, pool, media, domain.MediaKindDocument, id)
	}
	for _, id := range photos {
		reportHoldMedia(t, pool, media, domain.MediaKindPhoto, id)
	}
	// freeDoc2/freePhoto2 are still shown by a live message: "hard" retention
	// purges them anyway, a report hold is its only exception.
	if err := addMediaReferencesTx(ctx, pool, &domain.MessageMedia{
		Kind: domain.MessageMediaKindDocument, Document: &domain.Document{ID: freeDoc2},
	}, domain.MediaRefKindMessageBox, liveRefKey); err != nil {
		t.Fatalf("add live document reference: %v", err)
	}
	if err := addMediaReferencesTx(ctx, pool, &domain.MessageMedia{
		Kind: domain.MessageMediaKindPhoto, Photo: &domain.Photo{ID: freePhoto2},
	}, domain.MediaRefKindMessageBox, liveRefKey); err != nil {
		t.Fatalf("add live photo reference: %v", err)
	}

	// The report holds the files of heldDoc and heldPhoto, the way
	// moderation evidence capture writes them.
	reporter := base&0x3fffffff + 9_000
	heldDocKey := "doc:" + strconv.FormatInt(heldDoc, 10)
	heldPhotoKey := "photo:" + strconv.FormatInt(heldPhoto, 10)
	report, err := domain.NewModerationReport(domain.ModerationReportDraft{
		ReporterUserID: reporter, Source: domain.ModerationSourceProfilePhoto,
		Target: domain.Peer{Type: domain.PeerTypeUser, ID: reporter + 1},
		Reason: domain.ModerationReasonFake, Option: "v1/fake",
		Items: []domain.ModerationReportItem{{
			Kind:   domain.ModerationItemProfilePhoto,
			Peer:   domain.Peer{Type: domain.PeerTypeUser, ID: reporter + 1},
			ItemID: reporter + 2, AuthorUserID: reporter + 1,
			EvidenceSchemaVersion: 1,
			Evidence:              []byte(`{"photo_id":2,"owner_id":1}`),
		}},
		MediaHolds: []domain.ModerationMediaHold{
			{ItemIndex: 0, Kind: domain.ModerationMediaDocument, StorageKey: heldDocKey},
			{ItemIndex: 0, Kind: domain.ModerationMediaDocument, StorageKey: heldDocKey + ":m"},
			{ItemIndex: 0, Kind: domain.ModerationMediaPhoto, StorageKey: heldPhotoKey + ":x"},
			{ItemIndex: 0, Kind: domain.ModerationMediaPhoto, StorageKey: heldPhotoKey + ":y"},
		},
		CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("new report: %v", err)
	}
	stored, created, err := NewModerationReportStore(pool).CreateModerationReport(ctx, report)
	if err != nil || !created {
		t.Fatalf("create report: created=%v err=%v", created, err)
	}
	reportID = stored.ID

	held := func(fn, kind string, id int64) bool {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT public.`+fn+`($1, $2)`, kind, id).Scan(&ok); err != nil {
			t.Fatalf("%s(%s, %d): %v", fn, kind, id, err)
		}
		return ok
	}
	for _, fn := range []string{"media_report_hold_exists", "media_holder_exists"} {
		if !held(fn, "document", heldDoc) || !held(fn, "photo", heldPhoto) {
			t.Fatalf("%s: held media not reported as held", fn)
		}
		if held(fn, "document", freeDoc) || held(fn, "photo", freePhoto) || held(fn, "document", lookalikeDoc) ||
			held(fn, "photo", heldDoc) || held(fn, "document", heldPhoto) {
			t.Fatalf("%s: unheld media (or the wrong kind) reported as held", fn)
		}
	}

	// Eviction never picks held media; unheld media of the same age is a
	// candidate.
	candidates, err := media.ListOldestMediaForEviction(ctx, 1000)
	if err != nil {
		t.Fatalf("eviction candidates: %v", err)
	}
	evictable := map[int64]bool{}
	for _, c := range candidates {
		evictable[c.MediaID] = true
	}
	if evictable[heldDoc] || evictable[heldPhoto] {
		t.Fatal("eviction candidates contain held media")
	}
	if !evictable[freeDoc] || !evictable[lookalikeDoc] || !evictable[freePhoto] {
		t.Fatal("eviction candidates miss unheld media")
	}

	// Orphan sweep. A held document is never marked orphaned...
	if orphaned, err := media.OrphanDocumentIfUnreferenced(ctx, heldDoc); err != nil || orphaned {
		t.Fatalf("orphan held document = %v/%v, want false", orphaned, err)
	}
	if orphaned, err := media.OrphanPhotoIfUnreferenced(ctx, heldPhoto); err != nil || orphaned {
		t.Fatalf("orphan held photo = %v/%v, want false", orphaned, err)
	}
	// ...and even one already marked (the message was deleted before the
	// report was filed) is neither listed nor deleted.
	for _, q := range []string{
		`UPDATE documents SET orphaned_at = now() - interval '100 years' WHERE id = ANY($1)`,
		`UPDATE photos SET orphaned_at = now() - interval '100 years' WHERE id = ANY($1)`,
	} {
		if _, err := pool.Exec(ctx, q, []int64{heldDoc, freeDoc, heldPhoto, freePhoto}); err != nil {
			t.Fatalf("mark orphaned: %v", err)
		}
	}
	if _, err := media.DeleteDocumentAndBlobs(ctx, heldDoc); !errors.Is(err, domain.ErrMediaInUse) {
		t.Fatalf("delete held document err = %v, want ErrMediaInUse", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE documents SET orphaned_at = now() - interval '100 years' WHERE id = $1`, heldDoc); err != nil {
		t.Fatalf("re-mark held document: %v", err)
	}

	// The real sweeps, through files.Service. "now" is set back 99 years so
	// their cutoffs reach only the century-old rows of this test.
	svc := files.NewService(media, mustLocalFS(t), 1, files.WithStorageRetentionAges(time.Hour, nil, 0))
	sweepNow := time.Now().AddDate(-99, 0, 0)
	deleted, err := svc.DeleteOrphanedOlderThan(ctx, sweepNow, 1000)
	if err != nil {
		t.Fatalf("orphan sweep: %v", err)
	}
	if deleted < 2 {
		t.Fatalf("orphan sweep deleted %d, want the 2 unheld orphans at least", deleted)
	}
	if reportHoldRowExists(t, pool, domain.MediaKindDocument, freeDoc) || reportHoldRowExists(t, pool, domain.MediaKindPhoto, freePhoto) {
		t.Fatal("orphan sweep kept unheld orphans")
	}
	if !reportHoldRowExists(t, pool, domain.MediaKindDocument, heldDoc) || reportHoldBlobCount(t, pool, domain.MediaKindDocument, heldDoc) != 2 ||
		!reportHoldRowExists(t, pool, domain.MediaKindPhoto, heldPhoto) || reportHoldBlobCount(t, pool, domain.MediaKindPhoto, heldPhoto) != 2 {
		t.Fatal("orphan sweep deleted held media")
	}

	// "Hard" max-age retention purges the bytes of unheld media even while
	// a message shows it, and keeps the held ones.
	if _, err := svc.DeleteBlobBytesForMediaOlderThan(ctx, sweepNow, 1000); err != nil {
		t.Fatalf("hard retention: %v", err)
	}
	if n := reportHoldBlobCount(t, pool, domain.MediaKindDocument, freeDoc2); n != 0 {
		t.Fatalf("hard retention left %d blobs of an unheld document", n)
	}
	if n := reportHoldBlobCount(t, pool, domain.MediaKindPhoto, freePhoto2); n != 0 {
		t.Fatalf("hard retention left %d blobs of an unheld photo", n)
	}
	if reportHoldBlobCount(t, pool, domain.MediaKindDocument, heldDoc) != 2 || reportHoldBlobCount(t, pool, domain.MediaKindPhoto, heldPhoto) != 2 {
		t.Fatal("hard retention purged held media")
	}

	// The manual purge (no cutoff at all) lists nothing held, and a direct
	// purge refuses.
	docIDs, err := media.ListDocumentIDsForHardRetentionOlderThan(ctx, domain.MediaCategoryNone, nil, 1000)
	if err != nil || slices.Contains(docIDs, heldDoc) {
		t.Fatalf("manual purge candidates contain the held document (%v)", err)
	}
	photoIDs, err := media.ListPhotoIDsForHardRetentionOlderThan(ctx, nil, 1000)
	if err != nil || slices.Contains(photoIDs, heldPhoto) {
		t.Fatalf("manual purge candidates contain the held photo (%v)", err)
	}
	if _, err := media.DeleteFileBlobsForDocument(ctx, heldDoc); !errors.Is(err, domain.ErrMediaInUse) {
		t.Fatalf("purge held document blobs err = %v, want ErrMediaInUse", err)
	}
	if _, err := media.DeleteFileBlobsForPhoto(ctx, heldPhoto); !errors.Is(err, domain.ErrMediaInUse) {
		t.Fatalf("purge held photo blobs err = %v, want ErrMediaInUse", err)
	}
	if reportHoldBlobCount(t, pool, domain.MediaKindDocument, heldDoc) != 2 || reportHoldBlobCount(t, pool, domain.MediaKindPhoto, heldPhoto) != 2 {
		t.Fatal("refused purge removed blobs")
	}

	// A released hold protects nothing.
	centuryAgo := sweepNow.Add(-time.Hour)
	before, err := media.CountDocumentsForHardRetention(ctx, domain.MediaCategoryNone, &centuryAgo)
	if err != nil {
		t.Fatalf("count before release: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE moderation_media_holds SET released_at = now() WHERE report_id = $1`, reportID); err != nil {
		t.Fatalf("release holds: %v", err)
	}
	if held("media_report_hold_exists", "document", heldDoc) || held("media_holder_exists", "photo", heldPhoto) {
		t.Fatal("released hold still reported as held")
	}
	after, err := media.CountDocumentsForHardRetention(ctx, domain.MediaCategoryNone, &centuryAgo)
	if err != nil || after != before+1 {
		t.Fatalf("hard retention count %d -> %d after release (%v), want +1", before, after, err)
	}
	blobs, err := media.DeleteFileBlobsForDocument(ctx, heldDoc)
	if err != nil || len(blobs) != 2 {
		t.Fatalf("purge released document = %d blobs, %v; want 2", len(blobs), err)
	}
}

func mustLocalFS(t *testing.T) *files.LocalFS {
	t.Helper()
	fs, err := files.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("local fs: %v", err)
	}
	return fs
}
