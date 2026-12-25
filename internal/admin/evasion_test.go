package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/app/evasion"
	"telesrv/internal/domain"
)

type fakeEvasion struct {
	EvasionService
	channels map[int64][]int64
	groups   [][]int64
}

func (f *fakeEvasion) OwnedChannels(context.Context, []int64) (map[int64][]int64, error) {
	return f.channels, nil
}

func (f *fakeEvasion) OwnedBots(context.Context, []int64) (map[int64][]int64, error) {
	return map[int64][]int64{}, nil
}

func (f *fakeEvasion) IsRestricted(int64) bool { return false }

func (f *fakeEvasion) GroupLinked(context.Context, []int64) ([][]int64, error) { return f.groups, nil }

type fakeChannelDeleter struct {
	ChannelsService
	deleted []int64
}

func (f *fakeChannelDeleter) DeleteChannel(_ context.Context, userID int64, req domain.DeleteChannelRequest) (domain.DeleteChannelResult, error) {
	if req.UserID != userID {
		return domain.DeleteChannelResult{}, errors.New("wrong owner")
	}
	f.deleted = append(f.deleted, req.ChannelID)
	return domain.DeleteChannelResult{}, nil
}

func TestFreezeNetworkDryRunThenExecute(t *testing.T) {
	ctx := context.Background()
	restrictions := &fakeRestrictionStore{}
	channels := &fakeChannelDeleter{}
	svc := NewService(Dependencies{
		Commands:     newMemoryCommandRepo(),
		Restrictions: restrictions,
		Channels:     channels,
		Now:          fixedNow,
	})
	if _, err := svc.FreezeNetwork(ctx, FreezeNetworkRequest{}); !errors.Is(err, ErrEvasionUnavailable) {
		t.Fatalf("without the engine err = %v", err)
	}
	svc.SetEvasion(&fakeEvasion{channels: map[int64][]int64{1002: {5001, 5002}}})

	req := FreezeNetworkRequest{
		CommandMeta:    CommandMeta{CommandID: "net-1", Actor: "ops", Reason: "doxxing threats", DryRun: true},
		UserIDs:        []int64{1002, 1001, 1002},
		Until:          time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC),
		AppealURL:      "https://example.test/appeal",
		DeleteChannels: true,
	}
	dry, err := svc.FreezeNetwork(ctx, req)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if restrictions.setCalls != 0 || len(channels.deleted) != 0 {
		t.Fatal("a dry run must not change anything")
	}
	accounts := dry.Details["accounts"].([]FreezeNetworkAccountResult)
	if len(accounts) != 2 || accounts[0].UserID != 1001 || len(accounts[1].Channels) != 2 {
		t.Fatalf("dry run accounts = %+v", accounts)
	}

	req.CommandID, req.DryRun = "net-2", false
	if _, err := svc.FreezeNetwork(ctx, req); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if restrictions.setCalls != 2 || !restrictions.items[1001].Frozen || !restrictions.items[1002].Frozen {
		t.Fatalf("freezes = %+v", restrictions.items)
	}
	if len(channels.deleted) != 2 {
		t.Fatalf("deleted channels = %v", channels.deleted)
	}

	bad := req
	bad.CommandID, bad.UserIDs = "net-3", []int64{domain.OfficialSystemUserID}
	if _, err := svc.FreezeNetwork(ctx, bad); err == nil {
		t.Fatal("a system account must never be frozen")
	}
	bad.UserIDs, bad.Until = []int64{1003}, fixedNow().Add(-time.Hour)
	if _, err := svc.FreezeNetwork(ctx, bad); err == nil {
		t.Fatal("freeze_until must be in the future")
	}
}

func TestFreezeForEvasionIsAudited(t *testing.T) {
	ctx := context.Background()
	repo := newMemoryCommandRepo()
	restrictions := &fakeRestrictionStore{}
	svc := NewService(Dependencies{Commands: repo, Restrictions: restrictions, Now: fixedNow})
	until := fixedNow().Add(30 * 24 * time.Hour)
	if err := svc.FreezeForEvasion(ctx, 1005, until, "https://example.test/appeal", "ban evasion: linked to 1001", "evasion-freeze-1005-1001-1"); err != nil {
		t.Fatal(err)
	}
	cmd := repo.items["evasion-freeze-1005-1001-1"]
	if cmd.Actor != evasion.ActorAuto || cmd.Action != ActionSetAccountFrozen || cmd.Status != domain.AdminCommandCompleted {
		t.Fatalf("command = %+v", cmd)
	}
	if f := restrictions.items[1005]; !f.Frozen || !f.Until.Equal(until) {
		t.Fatalf("freeze = %+v", f)
	}
}
