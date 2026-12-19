package rpc

import "testing"

// wave3-small: private getChat edge cases checked against Telegram: the bot
// itself, a user who wrote to the bot and a member of a shared group are
// known; a user the bot never met is "chat not found".
func TestBotAPIGetPrivateChatEdgeCases(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	if info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, f.bot.ID); err != nil || info.User == nil || info.User.ID != f.bot.ID {
		t.Fatalf("getChat of the bot itself = %+v, %v", info, err)
	}
	member := f.addMember(t, "15550009601")
	if _, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, member.ID); err != nil {
		t.Fatalf("getChat of a group member: %v", err)
	}
	stranger := f.createUser(t, "15550009602")
	_, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, stranger.ID)
	wantBotAPIErr(t, "stranger", err, "CHAT_ID_INVALID")
	_, err = f.router.BotAPIGetChat(f.ctx, f.bot.ID, 987654321)
	wantBotAPIErr(t, "unknown id", err, "CHAT_ID_INVALID")
}
