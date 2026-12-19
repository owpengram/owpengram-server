package rpc

import (
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave4-misc: deleteMessageReaction / deleteAllMessageReactions need an
// admin with can_delete_messages in a supergroup and remove the user's
// reactions; a chat actor has none to remove.
func TestBotAPIDeleteMessageReactions(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	chatID := f.chatID()
	member := f.addMember(t, "15550004301")
	var ids []int
	for i := 0; i < 2; i++ {
		res, err := f.channels.SendMessage(f.ctx, f.owner.ID, domain.SendChannelMessageRequest{
			UserID: f.owner.ID, ChannelID: f.channel.ID, Message: "post", Date: int(time.Now().Unix()),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Message.ID)
		if _, err := f.channels.SetMessageReactions(f.ctx, member.ID, domain.SetChannelMessageReactionsRequest{
			UserID: member.ID, ChannelID: f.channel.ID, MessageID: res.Message.ID,
			Reactions: []domain.MessageReaction{{Type: domain.MessageReactionEmoji, Emoticon: "👍"}},
			Date:      int(time.Now().Unix()),
		}); err != nil {
			t.Fatalf("react: %v", err)
		}
	}
	reacted := func(msgID int) bool {
		t.Helper()
		got, found, err := f.channels.FindMessageReaction(f.ctx, f.owner.ID, domain.ChannelMessageReactionLookupRequest{
			ViewerUserID: f.owner.ID, ChannelID: f.channel.ID, MessageID: msgID, ReactorUserID: member.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return found && len(got.Reactions) > 0
	}
	if !reacted(ids[0]) || !reacted(ids[1]) {
		t.Fatal("reactions not stored")
	}

	_, err := f.router.BotAPIDeleteMessageReaction(f.ctx, f.bot.ID, chatID, ids[0], member.ID, 0)
	wantBotAPIText(t, "no rights", err, "CHAT_ADMIN_REQUIRED")
	f.promoteBot(t, domain.ChannelAdminRights{DeleteMessages: true})
	_, err = f.router.BotAPIDeleteMessageReaction(f.ctx, f.bot.ID, chatID, ids[0], 0, 0)
	wantBotAPIText(t, "no actor", err, "USER_ID_INVALID")
	_, err = f.router.BotAPIDeleteMessageReaction(f.ctx, f.bot.ID, f.owner.ID, ids[0], member.ID, 0)
	if err == nil {
		t.Fatal("private chat accepted")
	}
	if ok, err := f.router.BotAPIDeleteMessageReaction(f.ctx, f.bot.ID, chatID, ids[0], member.ID, 0); err != nil || !ok {
		t.Fatalf("delete one = %v %v", ok, err)
	}
	if reacted(ids[0]) || !reacted(ids[1]) {
		t.Fatalf("after delete one: %v %v", reacted(ids[0]), reacted(ids[1]))
	}
	// A chat actor: nothing to remove.
	if ok, err := f.router.BotAPIDeleteAllMessageReactions(f.ctx, f.bot.ID, chatID, 0, -1001234567890); err != nil || !ok {
		t.Fatalf("chat actor = %v %v", ok, err)
	}
	if ok, err := f.router.BotAPIDeleteAllMessageReactions(f.ctx, f.bot.ID, chatID, member.ID, 0); err != nil || !ok {
		t.Fatalf("delete all = %v %v", ok, err)
	}
	if reacted(ids[1]) {
		t.Fatal("delete all kept a reaction")
	}
}

// wave4-misc: setChatMemberTag sets a regular member's tag with
// can_manage_tags; administrators, emoji and long tags are refused.
func TestBotAPISetChatMemberTag(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	chatID := f.chatID()
	member := f.addMember(t, "15550004302")
	_, err := f.router.BotAPISetChatMemberTag(f.ctx, f.bot.ID, chatID, member.ID, "helper")
	wantBotAPIText(t, "no rights", err, "CHAT_ADMIN_REQUIRED")
	f.promoteBot(t, domain.ChannelAdminRights{ManageRanks: true})
	_, err = f.router.BotAPISetChatMemberTag(f.ctx, f.bot.ID, chatID, member.ID, "seventeen chars!!")
	wantBotAPIText(t, "too long", err, "ADMIN_RANK_INVALID")
	_, err = f.router.BotAPISetChatMemberTag(f.ctx, f.bot.ID, chatID, member.ID, "fire 🔥")
	wantBotAPIText(t, "emoji", err, "ADMIN_RANK_EMOJI_NOT_ALLOWED")
	_, err = f.router.BotAPISetChatMemberTag(f.ctx, f.bot.ID, chatID, f.owner.ID, "boss")
	wantBotAPIText(t, "owner", err, "USER_ADMIN_INVALID")
	stranger := f.createUser(t, "15550004303")
	_, err = f.router.BotAPISetChatMemberTag(f.ctx, f.bot.ID, chatID, stranger.ID, "x")
	wantBotAPIText(t, "not a member", err, "USER_NOT_PARTICIPANT")
	if ok, err := f.router.BotAPISetChatMemberTag(f.ctx, f.bot.ID, chatID, member.ID, "helper"); err != nil || !ok {
		t.Fatalf("set = %v %v", ok, err)
	}
	got, err := f.channels.GetParticipant(f.ctx, f.owner.ID, f.channel.ID, member.ID)
	if err != nil || got.Rank != "helper" {
		t.Fatalf("rank = %q %v", got.Rank, err)
	}
	if ok, err := f.router.BotAPISetChatMemberTag(f.ctx, f.bot.ID, chatID, member.ID, ""); err != nil || !ok {
		t.Fatalf("clear = %v %v", ok, err)
	}
	if got, _ := f.channels.GetParticipant(f.ctx, f.owner.ID, f.channel.ID, member.ID); got.Rank != "" {
		t.Fatalf("rank after clear = %q", got.Rank)
	}
}

// wave4-misc: verifyUser/verifyChat go through the verifier rules; a bot
// that is not a verifier gets BOT_VERIFIER_FORBIDDEN.
func TestBotAPIVerification(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	verify := newFakeBotVerifications()
	f.router.deps.BotVerifications = verify
	user := f.createUser(t, "15550004304")
	_, err := f.router.BotAPISetVerification(f.ctx, f.bot.ID, user.ID, true, "")
	wantBotAPIText(t, "not a verifier", err, "BOT_VERIFIER_FORBIDDEN")

	verify.settings[f.bot.ID] = domain.BotVerifierSettings{BotID: f.bot.ID, IconDocumentID: 77, CompanyName: "Org", Enabled: true}
	_, err = f.router.BotAPISetVerification(f.ctx, f.bot.ID, user.ID, true, "custom")
	wantBotAPIText(t, "custom description not allowed", err, "BOT_VERIFIER_FORBIDDEN")
	if ok, err := f.router.BotAPISetVerification(f.ctx, f.bot.ID, user.ID, true, ""); err != nil || !ok {
		t.Fatalf("verify user = %v %v", ok, err)
	}
	userPeer := domain.Peer{Type: domain.PeerTypeUser, ID: user.ID}
	if mark, ok := verify.marks[userPeer]; !ok || mark.VerifierBotID != f.bot.ID {
		t.Fatalf("mark = %+v", verify.marks)
	}
	if ok, err := f.router.BotAPISetVerification(f.ctx, f.bot.ID, f.chatID(), true, ""); err != nil || !ok {
		t.Fatalf("verify chat = %v %v", ok, err)
	}
	chatPeer := domain.Peer{Type: domain.PeerTypeChannel, ID: f.channel.ID}
	if _, ok := verify.marks[chatPeer]; !ok {
		t.Fatal("chat not marked")
	}
	if ok, err := f.router.BotAPISetVerification(f.ctx, f.bot.ID, user.ID, false, ""); err != nil || !ok {
		t.Fatalf("remove = %v %v", ok, err)
	}
	if _, ok := verify.marks[userPeer]; ok {
		t.Fatal("mark kept after removal")
	}
	// Removing again is still true, like Telegram.
	if ok, err := f.router.BotAPISetVerification(f.ctx, f.bot.ID, user.ID, false, ""); err != nil || !ok {
		t.Fatalf("remove again = %v %v", ok, err)
	}
	_, err = f.router.BotAPISetVerification(f.ctx, f.bot.ID, 987654321, true, "")
	wantBotAPIText(t, "unknown user", err, "USER_NOT_FOUND")
}
