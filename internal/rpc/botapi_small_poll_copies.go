package rpc

import (
	"context"

	"telesrv/internal/domain"
)

// wave3-small: votes on forwarded copies of a bot's poll. A forwarded poll
// keeps its poll id, so its votes are the original poll's votes; the poll
// row remembers its creator. As in Telegram, the bot that sent the poll gets
// poll and poll_answer for votes cast on any copy.
func (r *Router) botAPIForwardedPollChanged(ctx context.Context, voterID int64, chat domain.Peer, voterPoll *domain.MessagePoll) {
	if r == nil || r.deps.BotAPIUpdates == nil || r.deps.Polls == nil || voterPoll == nil || voterPoll.ID == 0 {
		return
	}
	poll := clonePollForBot(voterPoll)
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		def, found, err := r.deps.Polls.GetPollDefinition(jobCtx, poll.ID)
		if err != nil || !found || def.CreatorUserID == 0 || def.CreatorUserID == voterID {
			return
		}
		if isBot, err := r.botAPIKnownBot(jobCtx, def.CreatorUserID); err != nil || !isBot {
			return
		}
		r.botAPIPollChanged(jobCtx, def.CreatorUserID, voterID, chat, poll, voterPoll)
	})
}

// clonePollForBot is the voter's view of a poll without the voter's own
// choices: the shared counts are what the poll's bot sees.
func clonePollForBot(in *domain.MessagePoll) *domain.MessagePoll {
	out := *in
	if in.Results != nil {
		results := *in.Results
		results.Voters = append([]domain.MessagePollAnswerVoters(nil), in.Results.Voters...)
		for i := range results.Voters {
			results.Voters[i].Chosen = false
		}
		results.ViewerVoted = false
		out.Results = &results
	}
	return &out
}
