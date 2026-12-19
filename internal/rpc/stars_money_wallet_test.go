package rpc

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// wave3-money: who may see a channel's Stars (TDLib can_manage_stars).
func TestCanManageChannelStars(t *testing.T) {
	broadcast := domain.Channel{Broadcast: true}
	group := domain.Channel{Megagroup: true}
	cases := []struct {
		name string
		view domain.ChannelView
		want bool
	}{
		{"creator", domain.ChannelView{Channel: broadcast, Self: domain.ChannelMember{Role: domain.ChannelRoleCreator}}, true},
		{"poster admin", domain.ChannelView{Channel: broadcast, Self: domain.ChannelMember{Role: domain.ChannelRoleAdmin, AdminRights: domain.ChannelAdminRights{PostMessages: true}}}, true},
		{"admin without post right", domain.ChannelView{Channel: broadcast, Self: domain.ChannelMember{Role: domain.ChannelRoleAdmin}}, false},
		{"supergroup admin", domain.ChannelView{Channel: group, Self: domain.ChannelMember{Role: domain.ChannelRoleAdmin}}, true},
		{"member", domain.ChannelView{Channel: broadcast, Self: domain.ChannelMember{Role: domain.ChannelRoleMember}}, false},
	}
	for _, tc := range cases {
		if got := canManageChannelStars(tc.view); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSplitStarsWalletAndPaidOnlyNote(t *testing.T) {
	if a, p := domain.SplitStarsWallet(100, 30); a != 70 || p != 30 {
		t.Fatalf("split = %d/%d", a, p)
	}
	if a, p := domain.SplitStarsWallet(20, 50); a != 0 || p != 20 {
		t.Fatalf("clamped split = %d/%d", a, p)
	}
	if got := withPaidOnlyNote("Item", ""); got != "Item" {
		t.Fatalf("no note = %q", got)
	}
	if got := withPaidOnlyNote("Item", "note"); got != "Item\n\nnote" {
		t.Fatalf("note = %q", got)
	}
	r := &Router{}
	if note := r.botPaymentPaidOnlyNote(context.Background(), 1, 10); note != "" {
		t.Fatalf("note with the rule off = %q", note)
	}
}
