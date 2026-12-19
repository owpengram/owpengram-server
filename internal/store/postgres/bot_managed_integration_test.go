package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave5-managed: the managed bot columns of migration 20261224140000.
func TestManagedBotStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	users := NewUserStore(pool)
	bots := NewBotStore(pool)
	suffix := time.Now().UnixNano() % 1_000_000_000

	owner, err := users.Create(ctx, domain.User{AccessHash: 7, Phone: fmt.Sprintf("1667%d", suffix), FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	manager, _, err := bots.CreateBotAccount(ctx, domain.User{AccessHash: 8, FirstName: "Manager", Username: fmt.Sprintf("mgr%d_bot", suffix)},
		domain.BotProfile{OwnerUserID: owner.ID, TokenSecret: "m"})
	if err != nil {
		t.Fatalf("create manager: %v", err)
	}
	managed, _, err := bots.CreateBotAccount(ctx, domain.User{AccessHash: 9, FirstName: "Managed", Username: fmt.Sprintf("mng%d_bot", suffix)},
		domain.BotProfile{OwnerUserID: owner.ID, TokenSecret: "s", Managed: domain.ManagedBotSettings{ManagerBotID: manager.ID}})
	if err != nil {
		t.Fatalf("create managed bot: %v", err)
	}

	before, _, _ := users.ByID(ctx, manager.ID)
	if err := bots.SetBotCanManageBots(ctx, manager.ID, true); err != nil {
		t.Fatalf("SetBotCanManageBots: %v", err)
	}
	after, _, _ := users.ByID(ctx, manager.ID)
	if after.BotInfoVersion <= before.BotInfoVersion {
		t.Fatalf("bot_info_version %d -> %d, want a bump", before.BotInfoVersion, after.BotInfoVersion)
	}
	profile, found, err := bots.GetBot(ctx, manager.ID)
	if err != nil || !found || !profile.Managed.CanManageBots || profile.Managed.ManagerBotID != 0 {
		t.Fatalf("manager profile = %+v found=%v err=%v", profile.Managed, found, err)
	}

	if err := bots.SetManagedBotAccess(ctx, managed.ID, true, []int64{owner.ID + 1000, owner.ID + 1001}); err != nil {
		t.Fatalf("SetManagedBotAccess: %v", err)
	}
	profile, found, err = bots.GetBot(ctx, managed.ID)
	if err != nil || !found || profile.Managed.ManagerBotID != manager.ID || !profile.Managed.AccessRestricted ||
		len(profile.Managed.AccessUserIDs) != 2 || profile.Managed.AccessUserIDs[1] != owner.ID+1001 {
		t.Fatalf("managed profile = %+v found=%v err=%v", profile.Managed, found, err)
	}
	ids := make([]int64, 11)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	if err := bots.SetManagedBotAccess(ctx, managed.ID, true, ids); err == nil {
		t.Fatal("11 access users passed the CHECK constraint")
	}
	if err := bots.SetManagedBotAccess(ctx, managed.ID, false, nil); err != nil {
		t.Fatalf("lift restriction: %v", err)
	}
	profile, _, _ = bots.GetBot(ctx, managed.ID)
	if profile.Managed.AccessRestricted || len(profile.Managed.AccessUserIDs) != 0 {
		t.Fatalf("after lifting = %+v", profile.Managed)
	}
	if err := bots.SetManagedBotAccess(ctx, owner.ID, true, nil); err == nil {
		t.Fatal("access settings on a non-bot succeeded")
	}
}
