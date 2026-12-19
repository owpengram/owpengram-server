package rpc

import (
	"testing"

	"telesrv/internal/domain"
)

// money-screens: channelFull.can_view_stars_revenue must follow exactly the
// channel Stars wallet read check (canManageChannelStars), and
// can_view_revenue (TON / ad revenue) must never be set.
func TestChannelFullCanViewStarsRevenueMatchesWalletCheck(t *testing.T) {
	tests := []struct {
		name      string
		megagroup bool
		role      domain.ChannelMemberRole
		post      bool
		forbidden bool
		want      bool
	}{
		{name: "channel creator", role: domain.ChannelRoleCreator, want: true},
		{name: "channel admin who posts", role: domain.ChannelRoleAdmin, post: true, want: true},
		{name: "channel admin without post right", role: domain.ChannelRoleAdmin},
		{name: "channel subscriber", role: domain.ChannelRoleMember},
		{name: "supergroup admin", megagroup: true, role: domain.ChannelRoleAdmin, want: true},
		{name: "supergroup member", megagroup: true, role: domain.ChannelRoleMember},
		{name: "forbidden creator", role: domain.ChannelRoleCreator, forbidden: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			view := domain.ChannelView{
				Channel: domain.Channel{ID: 1004, Broadcast: !tc.megagroup, Megagroup: tc.megagroup},
				Self: domain.ChannelMember{
					ChannelID:   1004,
					UserID:      10,
					Status:      domain.ChannelMemberActive,
					Role:        tc.role,
					AdminRights: domain.ChannelAdminRights{PostMessages: tc.post},
				},
				Forbidden: tc.forbidden,
			}
			full := tgChannelFull(view)
			if full.CanViewStarsRevenue != tc.want {
				t.Fatalf("can_view_stars_revenue = %v, want %v", full.CanViewStarsRevenue, tc.want)
			}
			if wallet := !view.Forbidden && canManageChannelStars(view); wallet != full.CanViewStarsRevenue {
				t.Fatalf("can_view_stars_revenue = %v, wallet read check = %v", full.CanViewStarsRevenue, wallet)
			}
			if full.CanViewRevenue {
				t.Fatalf("can_view_revenue set, want unset (no TON revenue)")
			}
		})
	}
}
