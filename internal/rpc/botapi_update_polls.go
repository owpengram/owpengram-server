package rpc

import (
	"context"
	"encoding/base64"
	"strconv"
	"sync/atomic"
	"time"

	"telesrv/internal/domain"
)

// botAPIEventSeq makes event nonces unique within the process: two events
// in the same clock tick (coarse on Windows, possible anywhere) would
// otherwise share a key and the second would be dropped as a duplicate.
var botAPIEventSeq atomic.Uint64

// botAPIEventNonce is the per-event part of a poll/reaction update key.
func botAPIEventNonce(now time.Time) string {
	return strconv.FormatInt(now.UnixNano(), 10) + "." + strconv.FormatUint(botAPIEventSeq.Add(1), 10)
}

// wave2-updates: poll and poll_answer updates.
//
// Telegram sends a bot the state of the polls it sent (poll) and, for its
// non-anonymous polls, every vote change (poll_answer). Votes on forwarded
// copies of a bot's poll reach it too (wave3-small, botapi_small_poll_copies.go).

// botAPIPollChosen lists the chosen option indexes and their persistent ids
// in the voter's view of a poll.
func botAPIPollChosen(poll *domain.MessagePoll) ([]int, []string) {
	ids := []int{}
	var persistent []string
	if poll == nil || poll.Results == nil {
		return ids, persistent
	}
	chosen := make(map[string]bool, len(poll.Results.Voters))
	for _, item := range poll.Results.Voters {
		if item.Chosen {
			chosen[string(item.Option)] = true
		}
	}
	for i, answer := range poll.Answers {
		if chosen[string(answer.Option)] {
			ids = append(ids, i)
			persistent = append(persistent, base64.RawURLEncoding.EncodeToString(answer.Option))
		}
	}
	return ids, persistent
}

// botAPIPollChanged enqueues poll (state seen by the bot) and poll_answer
// (the voter's choice) for a bot's own poll. botPoll is the bot's view,
// voterPoll the voter's view; voterPoll is nil when the poll was closed.
func (r *Router) botAPIPollChanged(ctx context.Context, botID, voterID int64, chat domain.Peer, botPoll, voterPoll *domain.MessagePoll) {
	if botPoll == nil || botPoll.ID == 0 || botID == 0 || botID == voterID {
		return
	}
	now := r.clock.Now()
	nonce := botAPIEventNonce(now)
	poll := *botPoll
	poll.Results = nil
	state := domain.BotAPIEvent{
		Key:  "poll:" + strconv.FormatInt(poll.ID, 10) + ":" + nonce,
		Chat: chat, Date: int(now.Unix()),
		Poll: &poll, PollState: domain.NewBotAPIPollState(botPoll),
	}
	r.enqueueBotAPIEvent(ctx, botID, domain.BotAPIUpdatePoll, state)
	if voterPoll == nil || !botPoll.PublicVoters || voterID == 0 {
		return
	}
	ids, persistent := botAPIPollChosen(voterPoll)
	answer := domain.BotAPIEvent{
		Key:  "pa:" + strconv.FormatInt(poll.ID, 10) + ":" + strconv.FormatInt(voterID, 10) + ":" + nonce,
		Chat: chat, ActorUserID: voterID, Date: int(now.Unix()),
		PollAnswer: &domain.BotAPIPollAnswer{PollID: poll.ID, OptionIDs: ids, OptionPersistentIDs: persistent},
	}
	r.enqueueBotAPIEvent(ctx, botID, domain.BotAPIUpdatePollAnswer, answer)
}

// botAPIChannelPollChanged handles a vote or close on a group/channel poll.
// The bot's view is loaded as the bot, so a bot that left the chat gets
// nothing.
func (r *Router) botAPIChannelPollChanged(ctx context.Context, voterID int64, res domain.ChannelMessagePollResult, voted bool) {
	if r == nil || r.deps.BotAPIUpdates == nil || r.deps.Channels == nil {
		return
	}
	msg := res.Message
	botID := msg.SenderUserID
	if msg.Forward != nil && voted && msg.Media != nil { // wave3-small: a forwarded copy
		r.botAPIForwardedPollChanged(ctx, voterID, domain.Peer{Type: domain.PeerTypeChannel, ID: msg.ChannelID}, msg.Media.Poll)
		return
	}
	if botID == 0 || botID == voterID || msg.Forward != nil || msg.ID <= 0 {
		return
	}
	var voterPoll *domain.MessagePoll
	if voted && msg.Media != nil {
		voterPoll = msg.Media.Poll
	}
	peer := domain.Peer{Type: domain.PeerTypeChannel, ID: msg.ChannelID}
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		if isBot, err := r.botAPIKnownBot(jobCtx, botID); err != nil || !isBot {
			return
		}
		botPoll, _, ok := r.loadMessagePoll(jobCtx, botID, peer, msg.ID)
		if !ok {
			return
		}
		r.botAPIPollChanged(jobCtx, botID, voterID, peer, botPoll, voterPoll)
	})
}

// botAPIPrivatePollChanged handles a vote or close on a poll a bot sent in a
// private chat. res carries both owners' copies.
func (r *Router) botAPIPrivatePollChanged(ctx context.Context, voterID int64, res domain.PrivateMessagePollResult, voted bool) {
	if r == nil || r.deps.BotAPIUpdates == nil {
		return
	}
	var botMsg, voterMsg *domain.Message
	for i := range res.Messages {
		msg := &res.Messages[i]
		switch {
		case msg.OwnerUserID == voterID:
			voterMsg = msg
		case msg.Out && msg.Forward == nil:
			botMsg = msg
		}
	}
	if botMsg == nil && voted && voterMsg != nil && voterMsg.Forward != nil && voterMsg.Media != nil { // wave3-small: a forwarded copy
		r.botAPIForwardedPollChanged(ctx, voterID, domain.Peer{Type: domain.PeerTypeUser, ID: voterID}, voterMsg.Media.Poll)
		return
	}
	if botMsg == nil || botMsg.Media == nil || botMsg.Media.Poll == nil {
		return
	}
	botID := botMsg.OwnerUserID
	var voterPoll *domain.MessagePoll
	if voted && voterMsg != nil && voterMsg.Media != nil {
		voterPoll = voterMsg.Media.Poll
	}
	botPoll := botMsg.Media.Poll
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		if isBot, err := r.botAPIKnownBot(jobCtx, botID); err != nil || !isBot {
			return
		}
		r.botAPIPollChanged(jobCtx, botID, voterID, domain.Peer{Type: domain.PeerTypeUser, ID: voterID}, botPoll, voterPoll)
	})
}
