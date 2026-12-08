package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

type fakeAdminStars struct {
	balances  map[int64]int64
	allCount  int64
	allAmount int64
}

func (f *fakeAdminStars) Credit(_ context.Context, userID, amount int64, _ domain.StarsTransactionReason, _ domain.Peer, _, _ string) (domain.StarsBalance, error) {
	f.balances[userID] += amount
	return domain.StarsBalance{UserID: userID, Balance: f.balances[userID]}, nil
}

func (f *fakeAdminStars) Debit(_ context.Context, userID, amount int64, _ domain.StarsTransactionReason, _ domain.Peer, _, _ string) (domain.StarsBalance, error) {
	if f.balances[userID] < amount {
		return domain.StarsBalance{}, domain.ErrStarsInsufficient
	}
	f.balances[userID] -= amount
	return domain.StarsBalance{UserID: userID, Balance: f.balances[userID]}, nil
}

func (f *fakeAdminStars) CountStarsAllUsers(context.Context) (int64, error) { return f.allCount, nil }

func (f *fakeAdminStars) GrantStarsAll(_ context.Context, amount int64, _, _ string) (int64, error) {
	f.allAmount += amount
	return f.allCount, nil
}

func TestDebitStarsNeverGoesNegative(t *testing.T) {
	ctx := context.Background()
	stars := &fakeAdminStars{balances: map[int64]int64{7: 100}}
	svc := NewService(Dependencies{
		Commands: newMemoryCommandRepo(),
		Users:    &fakeUsersService{users: map[int64]domain.User{7: {ID: 7}}},
		Stars:    stars,
		Now:      fixedNow,
	})
	if _, err := svc.DebitStars(ctx, DebitStarsRequest{CommandMeta: meta("debit-1", false), UserID: 7, Amount: 40}); err != nil {
		t.Fatalf("debit: %v", err)
	}
	if stars.balances[7] != 60 {
		t.Fatalf("balance = %d, want 60", stars.balances[7])
	}
	if _, err := svc.DebitStars(ctx, DebitStarsRequest{CommandMeta: meta("debit-2", false), UserID: 7, Amount: 61}); err == nil {
		t.Fatal("debit past the balance succeeded")
	}
	if stars.balances[7] != 60 {
		t.Fatalf("balance after refused debit = %d, want 60", stars.balances[7])
	}
}

func TestGrantStarsAllDryRunOnlyCounts(t *testing.T) {
	ctx := context.Background()
	stars := &fakeAdminStars{balances: map[int64]int64{}, allCount: 42}
	svc := NewService(Dependencies{Commands: newMemoryCommandRepo(), Stars: stars, Now: fixedNow})
	res, err := svc.GrantStarsAll(ctx, GrantStarsAllRequest{CommandMeta: meta("all-dry", true), Amount: 10})
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if stars.allAmount != 0 || res.Details["eligible_users"] != int64(42) {
		t.Fatalf("dry-run credited=%d details=%v", stars.allAmount, res.Details)
	}
	res, err = svc.GrantStarsAll(ctx, GrantStarsAllRequest{CommandMeta: meta("all-real", false), Amount: 10})
	if err != nil {
		t.Fatalf("grant all: %v", err)
	}
	if stars.allAmount != 10 || res.Details["users_credited"] != int64(42) {
		t.Fatalf("grant all credited=%d details=%v", stars.allAmount, res.Details)
	}
	if _, err := svc.GrantStarsAll(ctx, GrantStarsAllRequest{CommandMeta: meta("all-zero", false), Amount: 0}); err == nil {
		t.Fatal("zero amount accepted")
	}
}

type fakeAccountDeletion struct {
	calls  int
	reason string
}

func (f *fakeAccountDeletion) ExecuteAccountDeletion(_ context.Context, userID int64, source domain.AccountDeletionSource, reason string, _ time.Time) (domain.AccountDeletionResult, error) {
	f.calls++
	f.reason = reason
	if source != domain.AccountDeletionManual {
		return domain.AccountDeletionResult{}, errors.New("unexpected source")
	}
	return domain.AccountDeletionResult{User: domain.User{ID: userID, Deleted: true}, Changed: true,
		RevokedAuthorizations: []domain.Authorization{{UserID: userID}}}, nil
}

type fakeDeletionNotifier struct {
	results []domain.AccountDeletionResult
}

func (f *fakeDeletionNotifier) NotifyModerationAccountDeletion(_ context.Context, result domain.AccountDeletionResult) {
	f.results = append(f.results, result)
}

func TestDeleteAccountRunsDeletionAndPostCommitNotifier(t *testing.T) {
	ctx := context.Background()
	deletion := &fakeAccountDeletion{}
	notifier := &fakeDeletionNotifier{}
	svc := NewService(Dependencies{
		Commands:                newMemoryCommandRepo(),
		Users:                   &fakeUsersService{users: map[int64]domain.User{5: {ID: 5, Username: "victim"}, 6: {ID: 6, Bot: true}}},
		AccountDeletion:         deletion,
		AccountDeletionNotifier: notifier,
		Now:                     fixedNow,
	})
	if _, err := svc.DeleteAccount(ctx, DeleteAccountRequest{CommandMeta: meta("del-dry", true), UserID: 5}); err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if deletion.calls != 0 {
		t.Fatal("dry-run executed the deletion")
	}
	res, err := svc.DeleteAccount(ctx, DeleteAccountRequest{CommandMeta: meta("del-real", false), UserID: 5})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deletion.calls != 1 || len(notifier.results) != 1 || res.Details["revoked_authorizations"] != 1 {
		t.Fatalf("calls=%d notified=%d details=%v", deletion.calls, len(notifier.results), res.Details)
	}
	if deletion.reason != "admin: operator decision" {
		t.Fatalf("reason = %q", deletion.reason)
	}
	if _, err := svc.DeleteAccount(ctx, DeleteAccountRequest{CommandMeta: meta("del-bot", false), UserID: 6}); err == nil {
		t.Fatal("bot deletion accepted")
	}
	if _, err := svc.DeleteAccount(ctx, DeleteAccountRequest{CommandMeta: meta("del-sys", false), UserID: domain.OfficialSystemUserID}); err == nil {
		t.Fatal("system account deletion accepted")
	}
}

type fakeJoiner struct {
	members map[[2]int64]bool
	joins   int
}

func (f *fakeJoiner) JoinChannel(_ context.Context, userID, channelID int64, _ int) (domain.CreateChannelResult, error) {
	key := [2]int64{userID, channelID}
	if f.members[key] {
		return domain.CreateChannelResult{}, domain.ErrUserAlreadyParticipant
	}
	f.members[key] = true
	f.joins++
	return domain.CreateChannelResult{}, nil
}

type fakeCandidates []int64

func (f fakeCandidates) AutoSubscribeCandidateUserIDs(context.Context) ([]int64, error) {
	return f, nil
}

func TestAutoSubscribeBackfillIsIdempotent(t *testing.T) {
	ctx := context.Background()
	joiner := &fakeJoiner{members: map[[2]int64]bool{{2, 100}: true}}
	svc := NewService(Dependencies{
		Commands:                newMemoryCommandRepo(),
		Channels:                &fakeChannelsService{channels: map[int64]domain.Channel{100: {ID: 100, Title: "News"}}},
		ChannelJoiner:           joiner,
		AutoSubscribeCandidates: fakeCandidates{1, 2, 3},
		AutoSubscribeChannels:   []int64{100},
		Now:                     fixedNow,
	})
	res, err := svc.AutoSubscribeBackfill(ctx, AutoSubscribeBackfillRequest{CommandMeta: meta("bf-1", false)})
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if joiner.joins != 2 || res.Details["joined"] != 2 || res.Details["already_member"] != 1 {
		t.Fatalf("joins=%d details=%v", joiner.joins, res.Details)
	}
	res, err = svc.AutoSubscribeBackfill(ctx, AutoSubscribeBackfillRequest{CommandMeta: meta("bf-2", false)})
	if err != nil {
		t.Fatalf("second backfill: %v", err)
	}
	if joiner.joins != 2 || res.Details["already_member"] != 3 {
		t.Fatalf("second run joins=%d details=%v", joiner.joins, res.Details)
	}
	if _, err := svc.AutoSubscribeBackfill(ctx, AutoSubscribeBackfillRequest{CommandMeta: meta("bf-3", false), ChannelIDs: []int64{999}}); err == nil {
		t.Fatal("unknown channel accepted")
	}
}

type fakeOrphanStorage struct {
	dryRuns, realRuns int
}

func (f *fakeOrphanStorage) CountManualPurgeCandidates(context.Context, []domain.MediaCategory, bool, *time.Time) (int, int, error) {
	return 0, 0, nil
}

func (f *fakeOrphanStorage) ManualPurge(context.Context, []domain.MediaCategory, bool, *time.Time, int) (int, int, int64, error) {
	return 0, 0, 0, nil
}

func (f *fakeOrphanStorage) StorageOrphanReport(context.Context, int) (domain.StorageOrphanReport, error) {
	return domain.StorageOrphanReport{Supported: true, OrphanCount: 2}, nil
}

func (f *fakeOrphanStorage) PurgeStorageOrphans(_ context.Context, dryRun bool, _ int) (domain.PurgeStorageOrphansResult, error) {
	if dryRun {
		f.dryRuns++
	} else {
		f.realRuns++
	}
	return domain.PurgeStorageOrphansResult{Scanned: 2, Deleted: 2, FreedBytes: 10}, nil
}

func TestPurgeStorageOrphansPassesDryRun(t *testing.T) {
	ctx := context.Background()
	storage := &fakeOrphanStorage{}
	svc := NewService(Dependencies{Commands: newMemoryCommandRepo(), Storage: storage, Now: fixedNow})
	if report, err := svc.StorageOrphans(ctx, 10); err != nil || report.OrphanCount != 2 {
		t.Fatalf("report = %+v, %v", report, err)
	}
	if _, err := svc.PurgeStorageOrphans(ctx, PurgeStorageOrphansRequest{CommandMeta: meta("orph-dry", true)}); err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	res, err := svc.PurgeStorageOrphans(ctx, PurgeStorageOrphansRequest{CommandMeta: meta("orph-real", false)})
	if err != nil || storage.dryRuns != 1 || storage.realRuns != 1 || res.Details["deleted"] != int64(2) {
		t.Fatalf("dry=%d real=%d res=%+v err=%v", storage.dryRuns, storage.realRuns, res, err)
	}
}
