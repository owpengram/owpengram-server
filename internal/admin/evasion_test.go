package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

type fakeEvasion struct {
	EvasionService
	channels map[int64][]int64
}

func (f *fakeEvasion) OwnedChannels(context.Context, []int64) (map[int64][]int64, error) {
	return f.channels, nil
}

func (f *fakeEvasion) OwnedBots(context.Context, []int64) (map[int64][]int64, error) {
	return map[int64][]int64{}, nil
}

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
