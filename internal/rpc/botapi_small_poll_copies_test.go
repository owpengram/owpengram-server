package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave3-small: a vote on a forwarded copy of a bot's poll, in a chat the bot
// is not in, reaches the bot as poll and poll_answer.
func TestBotAPIVoteOnForwardedPollCopyReachesTheBot(t *testing.T) {
	f := newBotAPIPollFixture(t)
	groupPeer := &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
	msg := sendTestPoll(t, f.router, f.bot.ID, groupPeer, 9301, func(media *tg.InputMediaPoll) {
		media.Poll.PublicVoters = true
	})
	pollID := msg.Media.(*tg.MessageMediaPoll).Poll.ID

	other, err := f.channels.CreateMegagroupFromCreateChat(f.ctx, f.owner.ID, domain.CreateChannelRequest{Title: "No bots here", Date: 20})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	otherPeer := &tg.InputPeerChannel{ChannelID: other.Channel.ID, AccessHash: other.Channel.AccessHash}
	ownerCtx := WithUserID(f.ctx, f.owner.ID)
	fwd, err := f.router.onMessagesForwardMessages(ownerCtx, &tg.MessagesForwardMessagesRequest{
		FromPeer: groupPeer, ToPeer: otherPeer, ID: []int{msg.ID}, RandomID: []int64{9302},
	})
	if err != nil {
		t.Fatalf("forward: %v", err)
	}
	copyMsg := newMessageFromUpdates(t, fwd)
	if got := copyMsg.Media.(*tg.MessageMediaPoll).Poll.ID; got != pollID {
		t.Fatalf("copy poll id = %d, want %d", got, pollID)
	}
	if _, err := f.router.onMessagesSendVote(ownerCtx, &tg.MessagesSendVoteRequest{
		Peer: otherPeer, MsgID: copyMsg.ID, Options: [][]byte{{1}},
	}); err != nil {
		t.Fatalf("vote on copy: %v", err)
	}
	events := botAPITestEvents(t, f)
	var poll, answer *domain.UpdateEvent
	for i := range events {
		switch events[i].BotAPIEventKind {
		case domain.BotAPIUpdatePoll:
			poll = &events[i]
		case domain.BotAPIUpdatePollAnswer:
			answer = &events[i]
		}
	}
	if poll == nil || poll.BotAPIEvent.Poll.ID != pollID || poll.BotAPIEvent.PollState == nil || poll.BotAPIEvent.PollState.VoterCounts[1] != 1 {
		t.Fatalf("poll events = %+v", events)
	}
	if answer == nil || answer.BotAPIEvent.ActorUserID != f.owner.ID || answer.BotAPIEvent.PollAnswer.PollID != pollID ||
		len(answer.BotAPIEvent.PollAnswer.OptionIDs) != 1 || answer.BotAPIEvent.PollAnswer.OptionIDs[0] != 1 {
		t.Fatalf("poll_answer = %+v", answer)
	}
}
