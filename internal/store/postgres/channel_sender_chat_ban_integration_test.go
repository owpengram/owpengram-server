package postgres

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// wave3-small: sender chat bans are stored and logged.
func TestSenderChatBanPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 153, Phone: "+1889" + suffix + "01", FirstName: "BanOwner"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", id)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", owner.ID)
	})
	channels := NewChannelStore(pool)
	group, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "Group " + suffix, Megagroup: true, Date: 1700000800})
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, group.Channel.ID)
	sender, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "Sender " + suffix, Broadcast: true, Date: 1700000801})
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, sender.Channel.ID)
	req := domain.SetChannelSenderChatBanRequest{UserID: owner.ID, ChannelID: group.Channel.ID, SenderChatID: sender.Channel.ID, Banned: true, Date: 1700000802}
	res, err := channels.SetChannelSenderChatBanned(ctx, req)
	if err != nil || !res.Changed || res.Current.SenderChatID != sender.Channel.ID || res.Current.Status != domain.ChannelMemberKicked {
		t.Fatalf("ban = %+v, %v", res, err)
	}
	if again, err := channels.SetChannelSenderChatBanned(ctx, req); err != nil || again.Changed {
		t.Fatalf("second ban = %+v, %v", again, err)
	}
	if banned, err := channels.ChannelSenderChatBanned(ctx, group.Channel.ID, sender.Channel.ID); err != nil || !banned {
		t.Fatalf("banned = %v, %v", banned, err)
	}
	list, err := channels.ListChannelBannedSenderChats(ctx, group.Channel.ID, 0)
	if err != nil || len(list) != 1 || list[0].KickedBy != owner.ID || list[0].Date != 1700000802 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	logs, err := channels.ListAdminLog(ctx, domain.ChannelAdminLogRequest{UserID: owner.ID, ChannelID: group.Channel.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	logged := false
	for _, event := range logs.Events {
		if event.Type == domain.ChannelAdminLogParticipantBan && event.NewParticipant != nil && event.NewParticipant.SenderChatID == sender.Channel.ID {
			logged = true
		}
	}
	if !logged {
		t.Fatalf("admin log = %+v", logs.Events)
	}
	req.Banned = false
	if res, err := channels.SetChannelSenderChatBanned(ctx, req); err != nil || !res.Changed {
		t.Fatalf("unban = %+v, %v", res, err)
	}
	if banned, _ := channels.ChannelSenderChatBanned(ctx, group.Channel.ID, sender.Channel.ID); banned {
		t.Fatal("still banned after unban")
	}
	req.SenderChatID = group.Channel.ID
	if _, err := channels.SetChannelSenderChatBanned(ctx, req); !errors.Is(err, domain.ErrChannelInvalid) {
		t.Fatalf("ban self = %v", err)
	}
}
