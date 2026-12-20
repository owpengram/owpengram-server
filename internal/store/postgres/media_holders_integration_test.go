package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"telesrv/internal/domain"
)

func photoOrphaned(t *testing.T, pool *pgxpool.Pool, id int64) bool {
	t.Helper()
	var orphaned bool
	if err := pool.QueryRow(context.Background(), `SELECT orphaned_at IS NOT NULL FROM photos WHERE id = $1`, id).Scan(&orphaned); err != nil {
		t.Fatalf("load photo %d: %v", id, err)
	}
	return orphaned
}

func forceOrphaned(t *testing.T, pool *pgxpool.Pool, table string, id int64) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE `+table+` SET orphaned_at = now() - interval '2 hours' WHERE id = $1`, id); err != nil {
		t.Fatalf("force orphaned %s %d: %v", table, id, err)
	}
}

// Prod 2026-12-20: a channel's current photo was not a media reference; once
// the last message embedding it (a link preview of the channel) was deleted,
// the photo was marked orphaned and the sweep deleted it. Now the channel
// photo is a reference, the "photo changed" service message is one too, and
// even with every reference gone the photo is held by channels.photo_id.
func TestChannelPhotoIsNeverOrphanedOrDeletedPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	owner := createTestUser(t, ctx, NewUserStore(pool), "+1886"+suffix+"81", "PhotoOwner", "")
	media := NewMediaStore(pool)
	channels := NewChannelStore(pool)
	first, second := time.Now().UnixNano()|1, time.Now().UnixNano()|3
	var channelID int64
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM media_references WHERE media_kind = 'photo' AND media_id = ANY($1)`, []int64{first, second})
		_, _ = pool.Exec(bg, `DELETE FROM photos WHERE id = ANY($1)`, []int64{first, second})
		if channelID != 0 {
			_, _ = pool.Exec(bg, `DELETE FROM channels WHERE id = $1`, channelID)
		}
		_, _ = pool.Exec(bg, `DELETE FROM users WHERE id = $1`, owner.ID)
	})
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Photo " + suffix, Broadcast: true, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelID = created.Channel.ID
	for _, id := range []int64{first, second} {
		if err := media.PutPhoto(ctx, domain.Photo{ID: id, Date: 1}); err != nil {
			t.Fatalf("put photo: %v", err)
		}
	}
	if _, err := channels.SetChannelPhoto(ctx, owner.ID, channelID, &domain.Photo{ID: first}, 0); err != nil {
		t.Fatalf("set channel photo: %v", err)
	}

	// A link preview of the channel embeds its photo; deleting that message
	// must not orphan the photo.
	previewKey := channelMessageRefKey(channelID, 99999)
	mustAddRef(t, pool, &domain.MessageMedia{WebPage: &domain.MessageWebPage{Photo: &domain.Photo{ID: first}}}, domain.MediaRefKindChannelMessage, previewKey)
	mustRemoveRefsByKey(t, pool, domain.MediaRefKindChannelMessage, previewKey)
	if photoOrphaned(t, pool, first) {
		t.Fatal("current channel photo orphaned after a link preview of it was deleted")
	}

	// Legacy state: no reference at all, only channels.photo_id. Marking must
	// refuse, the sweep must not list it, and a forced delete must refuse
	// and clear the stale mark.
	if _, err := pool.Exec(ctx, `DELETE FROM media_references WHERE media_kind = 'photo' AND media_id = $1`, first); err != nil {
		t.Fatalf("drop refs: %v", err)
	}
	if orphaned, err := media.OrphanPhotoIfUnreferenced(ctx, first); err != nil || orphaned {
		t.Fatalf("orphan held channel photo = %v/%v, want false", orphaned, err)
	}
	forceOrphaned(t, pool, "photos", first)
	ids, err := media.ListOrphanedPhotoIDsOlderThan(ctx, time.Now(), 1000)
	if err != nil || slices.Contains(ids, first) {
		t.Fatalf("sweep candidates contain the held channel photo (%v)", err)
	}
	if _, err := media.DeletePhotoAndBlobs(ctx, first); !errors.Is(err, domain.ErrMediaInUse) {
		t.Fatalf("delete held channel photo err = %v, want ErrMediaInUse", err)
	}
	if _, ok, err := media.GetPhoto(ctx, first); err != nil || !ok {
		t.Fatalf("held channel photo gone: ok=%v err=%v", ok, err)
	}
	if photoOrphaned(t, pool, first) {
		t.Fatal("refused delete left the stale orphan mark")
	}

	// Changing the photo: the old one stays referenced by the "photo
	// changed" service message that showed it; the new one is the channel's.
	if _, err := channels.SetChannelPhoto(ctx, owner.ID, channelID, &domain.Photo{ID: second}, 0); err != nil {
		t.Fatalf("change channel photo: %v", err)
	}
	var channelRefs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_references WHERE ref_kind = 'channel_photo' AND ref_key = $1 AND media_id = $2`,
		channelPhotoRefKey(channelID), second).Scan(&channelRefs); err != nil || channelRefs != 1 {
		t.Fatalf("channel_photo ref for the new photo = %d/%v, want 1", channelRefs, err)
	}
	var serviceRefs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_references WHERE ref_kind = 'channel_message' AND media_id = $1`, second).Scan(&serviceRefs); err != nil || serviceRefs != 1 {
		t.Fatalf("service message ref for the new photo = %d/%v, want 1", serviceRefs, err)
	}
	if photoOrphaned(t, pool, second) {
		t.Fatal("new channel photo orphaned")
	}
}

// Media held outside messages (here an emoji status) is never orphaned or
// deleted; once nothing holds it any more it is collectable as before.
func TestHeldDocumentIsKeptUntilReleasedPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	media := NewMediaStore(pool)
	userID := createRevokeTestUser(t, ctx, pool, "held-doc")
	docID := time.Now().UnixNano() | 5
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `UPDATE users SET emoji_status_document_id = 0 WHERE id = $1`, userID)
		_, _ = pool.Exec(bg, `DELETE FROM documents WHERE id = $1`, docID)
	})
	if err := media.PutDocument(ctx, domain.Document{ID: docID, MimeType: "application/x-tgsticker", Size: 1}); err != nil {
		t.Fatalf("put document: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET emoji_status_document_id = $2 WHERE id = $1`, userID, docID); err != nil {
		t.Fatalf("set emoji status: %v", err)
	}
	if orphaned, err := media.OrphanDocumentIfUnreferenced(ctx, docID); err != nil || orphaned {
		t.Fatalf("orphan held document = %v/%v, want false", orphaned, err)
	}
	forceOrphaned(t, pool, "documents", docID)
	ids, err := media.ListOrphanedDocumentIDsOlderThan(ctx, domain.MediaCategoryNone, time.Now(), 1000)
	if err != nil || slices.Contains(ids, docID) {
		t.Fatalf("sweep candidates contain the held document (%v)", err)
	}
	if _, err := media.DeleteDocumentAndBlobs(ctx, docID); !errors.Is(err, domain.ErrMediaInUse) {
		t.Fatalf("delete held document err = %v, want ErrMediaInUse", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE users SET emoji_status_document_id = 0 WHERE id = $1`, userID); err != nil {
		t.Fatalf("clear emoji status: %v", err)
	}
	if orphaned, err := media.OrphanDocumentIfUnreferenced(ctx, docID); err != nil || !orphaned {
		t.Fatalf("orphan released document = %v/%v, want true", orphaned, err)
	}
	if _, err := media.DeleteDocumentAndBlobs(ctx, docID); err != nil {
		t.Fatalf("delete released document: %v", err)
	}
}

// The holder check covers the places media ids live outside messages.
func TestMediaHolderExistsCoversHoldersPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	held := func(kind string, id int64) bool {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT public.media_holder_exists($1, $2)`, kind, id).Scan(&ok); err != nil {
			t.Fatalf("media_holder_exists: %v", err)
		}
		return ok
	}
	userID := createRevokeTestUser(t, ctx, pool, "holder-fn")
	docID := time.Now().UnixNano() | 7
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM gif_catalog WHERE document_id = $1`, docID)
		_, _ = pool.Exec(bg, `UPDATE users SET profile_color_background_emoji_id = 0 WHERE id = $1`, userID)
	})
	if held("document", docID) || held("photo", docID) || held("document", 0) {
		t.Fatal("unheld id reported as held")
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET profile_color_background_emoji_id = $2 WHERE id = $1`, userID, docID); err != nil {
		t.Fatalf("set profile color emoji: %v", err)
	}
	if !held("document", docID) {
		t.Fatal("profile color emoji not held")
	}
	if held("photo", docID) {
		t.Fatal("document holder reported for a photo")
	}
}
