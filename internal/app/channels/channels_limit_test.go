package channels

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

const channelsLimitOwner = int64(5001)

// newChannelsLimitService builds a service with a 2 (free) / 3 (Premium)
// channel membership limit, plus n channels owned by channelsLimitOwner (who
// is not the user under test), created through an unlimited service on the
// same store.
func newChannelsLimitService(t *testing.T, premium fakePremium, n int) (*Service, []domain.Channel) {
	t.Helper()
	store := memory.NewChannelStore()
	setup := NewService(store)
	out := make([]domain.Channel, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, createPublicLimitChannel(t, setup, channelsLimitOwner, fmt.Sprintf("owned %d", i)))
	}
	return NewService(store, WithChannelsLimit(2, 3, premium)), out
}

func joinAll(t *testing.T, svc *Service, userID int64, channels []domain.Channel) {
	t.Helper()
	for _, ch := range channels {
		if _, err := svc.JoinChannel(context.Background(), userID, ch.ID, 1); err != nil {
			t.Fatalf("join %d: %v", ch.ID, err)
		}
	}
}

// TestChannelsLimitJoinAndCreate: at the free limit joining or creating one
// more channel fails with ErrChannelsTooMuch; Premium raises the limit;
// leaving frees a slot.
func TestChannelsLimitJoinAndCreate(t *testing.T) {
	ctx := context.Background()
	const user = int64(42)
	svc, chs := newChannelsLimitService(t, fakePremium{}, 4)
	joinAll(t, svc, user, chs[:2])
	if _, err := svc.JoinChannel(ctx, user, chs[2].ID, 1); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("join at limit err = %v, want ErrChannelsTooMuch", err)
	}
	if _, err := svc.CreateChannel(ctx, user, domain.CreateChannelRequest{CreatorUserID: user, Title: "mine", Broadcast: true, Date: 1}); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("create at limit err = %v, want ErrChannelsTooMuch", err)
	}
	if _, err := svc.CreateMegagroupFromCreateChat(ctx, user, domain.CreateChannelRequest{Title: "group", Date: 1}); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("createChat at limit err = %v, want ErrChannelsTooMuch", err)
	}
	// Re-joining a channel the user is already in is not "one more".
	if _, err := svc.JoinChannel(ctx, user, chs[0].ID, 1); errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("re-join existing channel hit the limit: %v", err)
	}
	if _, err := svc.LeaveChannel(ctx, user, chs[0].ID, 1); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if _, err := svc.JoinChannel(ctx, user, chs[2].ID, 1); err != nil {
		t.Fatalf("join after leaving one: %v", err)
	}
	if got := svc.ChannelsLimit(ctx, user); got != 2 {
		t.Fatalf("ChannelsLimit(free) = %d, want 2", got)
	}

	premiumSvc, pchs := newChannelsLimitService(t, fakePremium{user: true}, 4)
	joinAll(t, premiumSvc, user, pchs[:3])
	if _, err := premiumSvc.JoinChannel(ctx, user, pchs[3].ID, 1); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("premium join at premium limit err = %v, want ErrChannelsTooMuch", err)
	}
	if got := premiumSvc.ChannelsLimit(ctx, user); got != 3 {
		t.Fatalf("ChannelsLimit(premium) = %d, want 3", got)
	}
}

// TestChannelsLimitExpiredPremiumKeepsMemberships: an account whose Premium
// expired stays in every channel it joined; it just cannot join another.
func TestChannelsLimitExpiredPremiumKeepsMemberships(t *testing.T) {
	ctx := context.Background()
	const user = int64(43)
	premium := fakePremium{user: true}
	svc, chs := newChannelsLimitService(t, premium, 4)
	joinAll(t, svc, user, chs[:3])
	premium[user] = false // Premium expired
	ids, err := svc.ActiveChannelIDsForUser(ctx, user, 0, 0)
	if err != nil {
		t.Fatalf("ActiveChannelIDsForUser: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("memberships after expiry = %d, want 3 kept", len(ids))
	}
	if _, err := svc.JoinChannel(ctx, user, chs[3].ID, 1); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("join after expiry err = %v, want ErrChannelsTooMuch", err)
	}
	// Leaving one of three still leaves the account at its free limit.
	if _, err := svc.LeaveChannel(ctx, user, chs[0].ID, 1); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if _, err := svc.JoinChannel(ctx, user, chs[3].ID, 1); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("join at free limit after leaving err = %v, want ErrChannelsTooMuch", err)
	}
}

// TestChannelsLimitInviteAndImport: adding a user at the limit fails with
// ErrUserChannelsTooMuch (others in the same call are still added), and an
// invite link fails with ErrChannelsTooMuch unless it only files a request.
func TestChannelsLimitInviteAndImport(t *testing.T) {
	ctx := context.Background()
	const full, other = int64(44), int64(45)
	svc, chs := newChannelsLimitService(t, fakePremium{}, 4)
	joinAll(t, svc, full, chs[:2])

	if _, err := svc.InviteToChannel(ctx, channelsLimitOwner, chs[2].ID, []int64{full}, 1); !errors.Is(err, domain.ErrUserChannelsTooMuch) {
		t.Fatalf("invite user at limit err = %v, want ErrUserChannelsTooMuch", err)
	}
	res, err := svc.InviteToChannel(ctx, channelsLimitOwner, chs[2].ID, []int64{full, other}, 1)
	if err != nil {
		t.Fatalf("invite mixed: %v", err)
	}
	for _, m := range res.Members {
		if m.UserID == full {
			t.Fatal("user at limit was added")
		}
	}
	if ids, _ := svc.ActiveChannelIDsForUser(ctx, other, 0, 0); len(ids) != 1 {
		t.Fatalf("other user channels = %d, want 1", len(ids))
	}
	// Creating a channel with an invitee at their limit leaves them out.
	created, err := svc.CreateChannel(ctx, other, domain.CreateChannelRequest{CreatorUserID: other, Title: "with full", Megagroup: true, MemberUserIDs: []int64{full}, Date: 1})
	if err != nil {
		t.Fatalf("create with invitee at limit: %v", err)
	}
	for _, m := range created.Members {
		if m.UserID == full {
			t.Fatal("invitee at limit was added on create")
		}
	}

	link, err := svc.ExportInvite(ctx, channelsLimitOwner, domain.ExportChannelInviteRequest{ChannelID: chs[3].ID, Date: 1})
	if err != nil {
		t.Fatalf("ExportInvite: %v", err)
	}
	if _, err := svc.ImportInvite(ctx, full, domain.ImportChannelInviteRequest{Hash: link.Invite.Hash, Date: 1}); !errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("import invite at limit err = %v, want ErrChannelsTooMuch", err)
	}
	requestLink, err := svc.ExportInvite(ctx, channelsLimitOwner, domain.ExportChannelInviteRequest{ChannelID: chs[3].ID, RequestNeeded: true, Date: 1})
	if err != nil {
		t.Fatalf("ExportInvite(request): %v", err)
	}
	if _, err := svc.ImportInvite(ctx, full, domain.ImportChannelInviteRequest{Hash: requestLink.Invite.Hash, Date: 1}); errors.Is(err, domain.ErrChannelsTooMuch) {
		t.Fatalf("join request at limit was blocked: %v", err)
	}
	// Approving that request would add a member at the limit.
	if _, err := svc.HideChatJoinRequest(ctx, channelsLimitOwner, domain.HideChannelJoinRequestRequest{ChannelID: chs[3].ID, TargetUserID: full, Approved: true, Date: 1}); !errors.Is(err, domain.ErrUserChannelsTooMuch) {
		t.Fatalf("approve request at limit err = %v, want ErrUserChannelsTooMuch", err)
	}
}

// TestChannelsLimitDisabled: without WithChannelsLimit nothing is counted.
func TestChannelsLimitDisabled(t *testing.T) {
	svc := NewService(memory.NewChannelStore())
	for i := 0; i < 3; i++ {
		ch := createPublicLimitChannel(t, svc, channelsLimitOwner, fmt.Sprintf("free %d", i))
		joinAll(t, svc, 46, []domain.Channel{ch})
	}
	if got := svc.ChannelsLimit(context.Background(), 46); got != 0 {
		t.Fatalf("ChannelsLimit disabled = %d, want 0", got)
	}
}
