package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// TestAIComposeChatStyleRoundTripPostgres covers aicompose.setChatStyle
// storage: upsert, per-peer get, list, delete and the user cascade.
func TestAIComposeChatStyleRoundTripPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := NewAIComposeStore(pool)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)

	owner, err := users.Create(ctx, domain.User{AccessHash: randomAIComposeID(), Phone: "+1772" + suffix + "01", FirstName: "StyleOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", owner.ID)
	})

	chat := domain.Peer{Type: domain.PeerTypeChannel, ID: 4242}
	friend := domain.Peer{Type: domain.PeerTypeUser, ID: 77}
	style := domain.AIComposeStyle{
		Tone:   domain.AIComposeToneRef{Kind: domain.AIComposeToneRefID, ID: 11, AccessHash: 22},
		ToLang: "uk",
	}
	if err := store.SetAIComposeChatStyle(ctx, owner.ID, chat, style); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, ok, err := store.GetAIComposeChatStyle(ctx, owner.ID, chat); err != nil || !ok || got.Tone != style.Tone || got.ToLang != "uk" {
		t.Fatalf("get = %#v %v %v", got, ok, err)
	}
	updated := domain.AIComposeStyle{Tone: domain.AIComposeToneRef{Kind: domain.AIComposeToneRefDefault, DefaultTone: "formal"}, Emojify: true, Proofread: true}
	if err := store.SetAIComposeChatStyle(ctx, owner.ID, chat, updated); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := store.SetAIComposeChatStyle(ctx, owner.ID, friend, domain.AIComposeStyle{ToLang: "en"}); err != nil {
		t.Fatalf("set friend: %v", err)
	}
	list, err := store.ListAIComposeChatStyles(ctx, owner.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %#v %v", list, err)
	}
	for _, item := range list {
		if item.Peer == chat && (item.Style.ToLang != "" || !item.Style.Emojify || item.Style.Tone.DefaultTone != "formal") {
			t.Fatalf("upserted style = %#v", item.Style)
		}
	}
	if _, ok, err := store.GetAIComposeChatStyle(ctx, owner.ID, domain.Peer{Type: domain.PeerTypeCommunity, ID: 4242}); err != nil || ok {
		t.Fatalf("other peer type must not match: %v %v", ok, err)
	}
	if err := store.DeleteAIComposeChatStyle(ctx, owner.ID, chat); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok, _ := store.GetAIComposeChatStyle(ctx, owner.ID, chat); ok {
		t.Fatal("style survived delete")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM users WHERE id = $1", owner.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if list, err := store.ListAIComposeChatStyles(ctx, owner.ID); err != nil || len(list) != 0 {
		t.Fatalf("styles after user delete = %#v %v", list, err)
	}
}
