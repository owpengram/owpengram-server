package userprojection

import (
	"context"
	"reflect"
	"testing"
	"time"

	privacyapp "telesrv/internal/app/privacy"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// Last-seen reciprocity: a viewer who hides their own last seen from the
// owner gets only an approximate status with by_me, in every projector path.
func TestProjectorAppliesLastSeenReciprocity(t *testing.T) {
	ctx := context.Background()
	const (
		hider = int64(6001) // hides last seen from everyone
		open  = int64(6002)
		owner = int64(6101) // shows last seen to everyone
		shy   = int64(6102) // hides last seen from everyone
	)
	contacts := memory.NewContactStore()
	privacy := privacyapp.NewService(memory.NewPrivacyStore(), contacts)
	for _, id := range []int64{hider, shy} {
		if _, err := privacy.SetRules(ctx, id, domain.PrivacyKeyStatusTimestamp, []domain.PrivacyRule{{Kind: domain.PrivacyRuleDisallowAll}}); err != nil {
			t.Fatalf("set rules: %v", err)
		}
	}
	projector := New(WithContactStore(contacts), WithPrivacyEvaluator(privacy))
	lastSeen := int(time.Now().Add(-time.Minute).Unix())
	users := []domain.User{
		{ID: owner, AccessHash: 1, FirstName: "Owner", LastSeenAt: lastSeen},
		{ID: shy, AccessHash: 2, FirstName: "Shy", LastSeenAt: lastSeen},
	}

	batch, err := projector.ForViewers(ctx, []int64{hider, open}, users)
	if err != nil {
		t.Fatalf("ForViewers: %v", err)
	}
	if got := projectionUser(t, batch[hider], owner); got.Status.Kind != domain.UserStatusRecently || !got.Status.ByMe || got.LastSeenAt != 0 {
		t.Fatalf("hider sees owner = %+v last seen %d, want recently by_me", got.Status, got.LastSeenAt)
	}
	if got := projectionUser(t, batch[hider], shy); got.Status.Kind != domain.UserStatusRecently || got.Status.ByMe {
		t.Fatalf("hider sees shy = %+v, want recently without by_me (owner rule wins)", got.Status)
	}
	if got := projectionUser(t, batch[open], owner); got.Status.ByMe || got.LastSeenAt != lastSeen {
		t.Fatalf("open viewer sees owner = %+v last seen %d, want exact", got.Status, got.LastSeenAt)
	}
	sparse, err := projector.ForViewerUserIDs(ctx, map[int64][]int64{hider: {owner, shy}, open: {owner, shy}}, users)
	if err != nil {
		t.Fatalf("ForViewerUserIDs: %v", err)
	}
	for _, viewer := range []int64{hider, open} {
		if !reflect.DeepEqual(sparse[viewer], batch[viewer]) {
			t.Fatalf("viewer %d: ForViewerUserIDs != ForViewers\n got=%+v\nwant=%+v", viewer, sparse[viewer], batch[viewer])
		}
	}
	for _, viewer := range []int64{hider, open} {
		single, err := projector.ForViewer(ctx, viewer, users)
		if err != nil {
			t.Fatalf("ForViewer(%d): %v", viewer, err)
		}
		if !reflect.DeepEqual(single, batch[viewer]) {
			t.Fatalf("viewer %d: ForViewer != ForViewers\n got=%+v\nwant=%+v", viewer, single, batch[viewer])
		}
	}
}
