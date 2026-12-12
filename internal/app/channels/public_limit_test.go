package channels

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type fakePremium map[int64]bool

func (f fakePremium) PremiumActive(_ context.Context, userID int64) bool { return f[userID] }

func createPublicLimitChannel(t *testing.T, svc *Service, ownerID int64, title string, members ...int64) domain.Channel {
	t.Helper()
	res, err := svc.CreateChannel(context.Background(), ownerID, domain.CreateChannelRequest{
		CreatorUserID: ownerID,
		Title:         title,
		Broadcast:     true,
		MemberUserIDs: members,
		Date:          1,
	})
	if err != nil {
		t.Fatalf("CreateChannel %q: %v", title, err)
	}
	return res.Channel
}

func makePublic(t *testing.T, svc *Service, ownerID, channelID int64, username string) error {
	t.Helper()
	_, err := svc.UpdateUsername(context.Background(), ownerID, domain.UpdateChannelUsernameRequest{
		ChannelID: channelID,
		Username:  username,
	})
	return err
}

// TestPublicChannelsLimitBlocksClaimAtLimit: an account owning `limit` public
// channels can still create channels, but cannot make one more public --
// both channels.checkUsername (existing and not-yet-created channel) and
// channels.updateUsername answer ErrChannelsAdminPublicTooMuch -- while
// renaming an already-public channel stays allowed.
func TestPublicChannelsLimitBlocksClaimAtLimit(t *testing.T) {
	ctx := context.Background()
	const owner = int64(1001)
	svc := NewService(memory.NewChannelStore(), WithPublicChannelsLimit(2, 4, fakePremium{}))

	var public []domain.Channel
	for i := 0; i < 2; i++ {
		ch := createPublicLimitChannel(t, svc, owner, fmt.Sprintf("public %d", i))
		if err := makePublic(t, svc, owner, ch.ID, fmt.Sprintf("publiclink%d", i)); err != nil {
			t.Fatalf("make channel %d public under the limit: %v", i, err)
		}
		public = append(public, ch)
	}
	// Creating a channel never fails.
	private := createPublicLimitChannel(t, svc, owner, "private")

	if err := makePublic(t, svc, owner, private.ID, "publiclink9"); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("updateUsername over limit err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}
	if _, err := svc.CheckUsername(ctx, owner, private.ID, "publiclink9"); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("checkUsername(existing private) over limit err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}
	if _, err := svc.CheckUsername(ctx, owner, 0, "publiclink9"); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("checkUsername(new channel) over limit err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}
	if err := svc.CheckPublicChannelsLimit(ctx, owner); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("CheckPublicChannelsLimit err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}

	// Renaming an already-public channel does not add a public link.
	if ok, err := svc.CheckUsername(ctx, owner, public[0].ID, "renamedlink0"); err != nil || !ok {
		t.Fatalf("checkUsername(rename public) = %v, %v; want true, nil", ok, err)
	}
	if err := makePublic(t, svc, owner, public[0].ID, "renamedlink0"); err != nil {
		t.Fatalf("rename public channel at limit: %v", err)
	}

	// The revoke sheet lists exactly the owned public channels.
	owned, err := svc.ListOwnedPublicChannels(ctx, owner)
	if err != nil || len(owned) != 2 {
		t.Fatalf("ListOwnedPublicChannels = %d channels, err %v; want 2", len(owned), err)
	}

	// Revoking a link frees a slot.
	if err := makePublic(t, svc, owner, public[1].ID, ""); err != nil {
		t.Fatalf("revoke link: %v", err)
	}
	if err := makePublic(t, svc, owner, private.ID, "publiclink9"); err != nil {
		t.Fatalf("make public after revoking one: %v", err)
	}
}

// TestPublicChannelsLimitPremiumHigherLimit: a Premium owner gets the premium
// limit, a regular owner the default one.
func TestPublicChannelsLimitPremiumHigherLimit(t *testing.T) {
	ctx := context.Background()
	const regular, premium = int64(1001), int64(1002)
	svc := NewService(memory.NewChannelStore(), WithPublicChannelsLimit(1, 3, fakePremium{premium: true}))

	if got := svc.PublicChannelsLimit(ctx, regular); got != 1 {
		t.Fatalf("regular limit = %d, want 1", got)
	}
	if got := svc.PublicChannelsLimit(ctx, premium); got != 3 {
		t.Fatalf("premium limit = %d, want 3", got)
	}
	for i := 0; i < 3; i++ {
		ch := createPublicLimitChannel(t, svc, premium, fmt.Sprintf("premium %d", i))
		if err := makePublic(t, svc, premium, ch.ID, fmt.Sprintf("premiumlink%d", i)); err != nil {
			t.Fatalf("premium channel %d public: %v", i, err)
		}
	}
	extra := createPublicLimitChannel(t, svc, premium, "premium extra")
	if err := makePublic(t, svc, premium, extra.ID, "premiumlink9"); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("premium 4th public err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}

	first := createPublicLimitChannel(t, svc, regular, "regular 0")
	if err := makePublic(t, svc, regular, first.ID, "regularlink0"); err != nil {
		t.Fatalf("regular first public: %v", err)
	}
	second := createPublicLimitChannel(t, svc, regular, "regular 1")
	if err := makePublic(t, svc, regular, second.ID, "regularlink1"); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("regular 2nd public err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}
}

// TestPublicChannelsLimitCountsOnlyOwnedChannels: being an admin of someone
// else's public channel does not use the admin's own public links.
func TestPublicChannelsLimitCountsOnlyOwnedChannels(t *testing.T) {
	ctx := context.Background()
	const owner, admin = int64(1001), int64(1002)
	svc := NewService(memory.NewChannelStore(), WithPublicChannelsLimit(1, 1, nil))
	foreign := createPublicLimitChannel(t, svc, owner, "foreign", admin)
	if err := makePublic(t, svc, owner, foreign.ID, "foreignlink"); err != nil {
		t.Fatalf("owner public: %v", err)
	}
	if _, err := svc.EditAdmin(ctx, owner, domain.EditChannelAdminRequest{
		ChannelID:   foreign.ID,
		MemberID:    admin,
		AdminRights: domain.ChannelAdminRights{ChangeInfo: true},
	}); err != nil {
		t.Fatalf("EditAdmin: %v", err)
	}
	own := createPublicLimitChannel(t, svc, admin, "own")
	if err := makePublic(t, svc, admin, own.ID, "ownlink1"); err != nil {
		t.Fatalf("admin of a foreign public channel making own channel public: %v", err)
	}
}

// TestPublicChannelsLimitExistingOverLimitKeepsLinks: an owner already above
// the limit (links set before enforcement) keeps every link and can still
// rename them, but cannot add another.
func TestPublicChannelsLimitExistingOverLimitKeepsLinks(t *testing.T) {
	ctx := context.Background()
	const owner = int64(1001)
	store := memory.NewChannelStore()
	unlimited := NewService(store)
	var chans []domain.Channel
	for i := 0; i < 3; i++ {
		ch := createPublicLimitChannel(t, unlimited, owner, fmt.Sprintf("legacy %d", i))
		if err := makePublic(t, unlimited, owner, ch.ID, fmt.Sprintf("legacylink%d", i)); err != nil {
			t.Fatalf("seed legacy public %d: %v", i, err)
		}
		chans = append(chans, ch)
	}
	limited := NewService(store, WithPublicChannelsLimit(1, 1, nil))
	if err := makePublic(t, limited, owner, chans[2].ID, "legacyrenamed2"); err != nil {
		t.Fatalf("rename while over limit: %v", err)
	}
	owned, err := limited.ListOwnedPublicChannels(ctx, owner)
	if err != nil || len(owned) != 3 {
		t.Fatalf("owned public = %d, err %v; want 3 kept", len(owned), err)
	}
	fresh := createPublicLimitChannel(t, limited, owner, "fresh")
	if err := makePublic(t, limited, owner, fresh.ID, "freshlink1"); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("new public over limit err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}
}

// TestPublicChannelsLimitTransferOwnership: a public channel cannot be handed
// to an owner already at the limit; a private one can.
func TestPublicChannelsLimitTransferOwnership(t *testing.T) {
	ctx := context.Background()
	const owner, target = int64(1001), int64(1002)
	svc := NewService(memory.NewChannelStore(), WithPublicChannelsLimit(1, 1, nil))
	targetOwn := createPublicLimitChannel(t, svc, target, "target own")
	if err := makePublic(t, svc, target, targetOwn.ID, "targetlink"); err != nil {
		t.Fatalf("target public: %v", err)
	}
	public := createPublicLimitChannel(t, svc, owner, "to transfer", target)
	if err := makePublic(t, svc, owner, public.ID, "transferlink"); err != nil {
		t.Fatalf("owner public: %v", err)
	}
	if _, err := svc.TransferOwnership(ctx, owner, domain.TransferChannelOwnershipRequest{
		ChannelID:  public.ID,
		NewOwnerID: target,
		Date:       2,
	}); !errors.Is(err, domain.ErrChannelsAdminPublicTooMuch) {
		t.Fatalf("transfer public channel to owner at limit err = %v, want ErrChannelsAdminPublicTooMuch", err)
	}
	private := createPublicLimitChannel(t, svc, owner, "private transfer", target)
	if _, err := svc.TransferOwnership(ctx, owner, domain.TransferChannelOwnershipRequest{
		ChannelID:  private.ID,
		NewOwnerID: target,
		Date:       3,
	}); err != nil {
		t.Fatalf("transfer private channel: %v", err)
	}
}

// TestChannelCheckUsernameReportsReservedAsTaken: channels.checkUsername
// reports a config.ReservedUsernames name as taken for a new claim, but not
// to the channel that already holds it.
func TestChannelCheckUsernameReportsReservedAsTaken(t *testing.T) {
	ctx := context.Background()
	store := memory.NewChannelStore()
	svc := NewService(store, WithReservedUsernames([]string{"officialnews", "officialteam"}))
	holder := createPublicLimitChannel(t, svc, 1001, "holder")
	if _, err := store.UpdateUsername(ctx, domain.UpdateChannelUsernameRequest{ChannelID: holder.ID, UserID: 1001, Username: "officialnews"}); err != nil {
		t.Fatalf("seed reserved username on store: %v", err)
	}
	if ok, err := svc.CheckUsername(ctx, 1001, holder.ID, "OfficialNews"); err != nil || !ok {
		t.Fatalf("holder check = %v, %v; want true", ok, err)
	}
	other := createPublicLimitChannel(t, svc, 1002, "other")
	// officialteam is free in the store; only the reserved list refuses it.
	if ok, err := svc.CheckUsername(ctx, 1002, other.ID, "officialteam"); err != nil || ok {
		t.Fatalf("other channel check = %v, %v; want false", ok, err)
	}
	if ok, err := svc.CheckUsername(ctx, 1002, 0, "officialteam"); err != nil || ok {
		t.Fatalf("new channel check = %v, %v; want false", ok, err)
	}
	if ok, err := svc.CheckUsername(ctx, 1002, other.ID, "plainfreename"); err != nil || !ok {
		t.Fatalf("free unreserved check = %v, %v; want true", ok, err)
	}
}
