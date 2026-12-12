package chatlists

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// channelsAtLimit fails the admin invite into one channel the way the
// channels service does when the joiner is at their channel limit.
type channelsAtLimit struct {
	*fakeChatlistChannels
	failID int64
}

func (f *channelsAtLimit) InviteToChannel(ctx context.Context, userID, channelID int64, userIDs []int64, date int) (domain.CreateChannelResult, error) {
	if channelID == f.failID {
		f.inviteIDs = append(f.inviteIDs, channelID)
		return domain.CreateChannelResult{}, domain.ErrUserChannelsTooMuch
	}
	return f.fakeChatlistChannels.InviteToChannel(ctx, userID, channelID, userIDs, date)
}

func seedSharedFolder(t *testing.T, svc *Service, dialogs *memory.DialogStore, ownerID int64, peers []domain.DialogFolderPeer) {
	t.Helper()
	ctx := context.Background()
	if err := dialogs.UpsertFolder(ctx, ownerID, domain.DialogFolder{ID: 2, Title: "Team", IncludePeers: peers}); err != nil {
		t.Fatalf("seed owner folder: %v", err)
	}
	if _, _, err := svc.ExportInvite(ctx, ownerID, 2, "", peers, 100); err != nil {
		t.Fatalf("ExportInvite: %v", err)
	}
}

// TestChatlistJoinRespectsDialogFiltersLimit: joining a shared folder adds a
// folder, so at dialog_filters_limit_* it fails with
// ErrDialogFiltersTooMuch before joining any channel; Premium raises it.
func TestChatlistJoinRespectsDialogFiltersLimit(t *testing.T) {
	limits := domain.DefaultPremiumLimits()
	limits.DialogFilters = domain.PremiumLimitPair{Default: 1, Premium: 2}
	domain.SetPremiumLimits(limits)
	t.Cleanup(domain.ResetPremiumLimits)

	ctx := context.Background()
	const ownerID, viewerID = int64(1001), int64(2002)
	peer := domain.DialogFolderPeer{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 3001}, AccessHash: 31}
	for _, premium := range []bool{false, true} {
		dialogs := memory.NewDialogStore()
		channels := &fakeChatlistChannels{}
		svc := NewService(memory.NewChatlistStore(), dialogs, WithChannels(channels),
			WithSlugGenerator(func() (string, error) { return "slug-folders", nil }),
			WithPremiumChecker(func(context.Context, int64) bool { return premium }))
		seedSharedFolder(t, svc, dialogs, ownerID, []domain.DialogFolderPeer{peer})
		if err := dialogs.UpsertFolder(ctx, viewerID, domain.DialogFolder{ID: 2, Title: "Mine", Contacts: true}); err != nil {
			t.Fatalf("seed viewer folder: %v", err)
		}
		_, err := svc.JoinInvite(ctx, viewerID, "slug-folders", nil, 101)
		if premium {
			if err != nil {
				t.Fatalf("premium join with 1 folder: %v", err)
			}
			continue
		}
		if !errors.Is(err, domain.ErrDialogFiltersTooMuch) {
			t.Fatalf("free join at folder limit err = %v, want ErrDialogFiltersTooMuch", err)
		}
		if len(channels.inviteIDs)+len(channels.joinIDs) != 0 {
			t.Fatalf("refused join still joined channels: invites %v joins %v", channels.inviteIDs, channels.joinIDs)
		}
	}
}

// TestChatlistJoinRollsBackAtChannelsLimit: when the joiner reaches the
// channel limit part-way through a shared folder, the channels this call
// joined are left again and the join fails with ErrChannelsTooMuch.
func TestChatlistJoinRollsBackAtChannelsLimit(t *testing.T) {
	ctx := context.Background()
	const ownerID, viewerID = int64(1001), int64(2002)
	peerA := domain.DialogFolderPeer{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 3001}, AccessHash: 31}
	peerB := domain.DialogFolderPeer{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 3002}, AccessHash: 32}
	dialogs := memory.NewDialogStore()
	channels := &channelsAtLimit{fakeChatlistChannels: &fakeChatlistChannels{}, failID: peerB.Peer.ID}
	svc := NewService(memory.NewChatlistStore(), dialogs, WithChannels(channels),
		WithSlugGenerator(func() (string, error) { return "slug-rollback", nil }))
	seedSharedFolder(t, svc, dialogs, ownerID, []domain.DialogFolderPeer{peerA, peerB})

	if _, err := svc.JoinInvite(ctx, viewerID, "slug-rollback", nil, 101); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("join at channel limit err = %v, want ErrChannelsTooMuch", err)
	}
	if got := channels.leaveIDs; len(got) != 1 || got[0] != peerA.Peer.ID {
		t.Fatalf("rollback leave calls = %v, want peerA", got)
	}
	list, err := dialogs.ListFolders(ctx, viewerID)
	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	for _, folder := range list.Folders {
		if folder.ID >= domain.DialogCustomFolderMinID {
			t.Fatalf("refused join left folder %+v", folder)
		}
	}
}
