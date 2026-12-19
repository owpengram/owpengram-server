package rpc

import (
	"testing"

	"telesrv/internal/domain"
)

// wave3-small: in a supergroup banChatMember's revoke_messages deletes none of
// the user's messages, exactly like TDLib (only basic groups pass it on).
func TestBotAPIBanRevokeMessagesKeepsSupergroupMessages(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	member := f.addMember(t, "15550009401")
	sent, err := f.channels.SendMessage(f.ctx, member.ID, domain.SendChannelMessageRequest{
		UserID: member.ID, ChannelID: f.channel.ID, Message: "stays", RandomID: 9401, Date: 30,
	})
	if err != nil {
		t.Fatalf("member sends: %v", err)
	}
	f.promoteBot(t, allBotAdminRights())
	if ok, err := f.router.BotAPIBanChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID, 0, true); err != nil || !ok {
		t.Fatalf("ban = %v, %v", ok, err)
	}
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.channel.ID, []int{sent.Message.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].Deleted {
		t.Fatalf("banned user's message after revoke_messages = %+v, %v", history.Messages, err)
	}
	if got := f.member(t, member.ID); got.Status != domain.ChannelMemberKicked {
		t.Fatalf("member = %+v, want kicked", got)
	}
}
