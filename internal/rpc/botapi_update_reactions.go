package rpc

import (
	"context"
	"sort"
	"strconv"

	"telesrv/internal/domain"
)

// wave2-updates: message_reaction and message_reaction_count.
//
// Like Telegram: in groups an admin bot gets message_reaction (who changed
// what), in broadcast channels (anonymous reactions) message_reaction_count;
// in a private chat with a bot the bot gets message_reaction for its
// messages. Both kinds are opt-in through allowed_updates, which the queue
// store enforces.

func botAPIReactionTypes(in []domain.MessageReaction) []domain.BotAPIReactionType {
	out := make([]domain.BotAPIReactionType, 0, len(in))
	for _, reaction := range in {
		switch reaction.Type {
		case domain.MessageReactionEmoji:
			if reaction.Emoticon != "" {
				out = append(out, domain.BotAPIReactionType{Emoji: reaction.Emoticon})
			}
		case domain.MessageReactionCustomEmoji:
			if reaction.DocumentID > 0 {
				out = append(out, domain.BotAPIReactionType{CustomEmojiID: reaction.DocumentID})
			}
		}
	}
	return out
}

// botAPIChosenReactions lists the viewer's own reactions in choice order.
func botAPIChosenReactions(reactions *domain.ChannelMessageReactions) []domain.MessageReaction {
	if reactions == nil {
		return nil
	}
	chosen := make([]domain.ChannelMessageReactionCount, 0, len(reactions.Results))
	for _, item := range reactions.Results {
		if item.ChosenOrder > 0 {
			chosen = append(chosen, item)
		}
	}
	sort.SliceStable(chosen, func(i, j int) bool { return chosen[i].ChosenOrder < chosen[j].ChosenOrder })
	out := make([]domain.MessageReaction, 0, len(chosen))
	for _, item := range chosen {
		out = append(out, item.Reaction)
	}
	return out
}

func botAPIReactionCounts(reactions domain.ChannelMessageReactions) []domain.BotAPIReactionCount {
	out := make([]domain.BotAPIReactionCount, 0, len(reactions.Results)+1)
	for _, item := range reactions.Results {
		if item.Count <= 0 {
			continue
		}
		if types := botAPIReactionTypes([]domain.MessageReaction{item.Reaction}); len(types) == 1 {
			out = append(out, domain.BotAPIReactionCount{Type: types[0], Count: item.Count})
		}
	}
	if reactions.Paid != nil && reactions.Paid.TotalStars > 0 {
		out = append(out, domain.BotAPIReactionCount{Type: domain.BotAPIReactionType{Paid: true}, Count: int(reactions.Paid.TotalStars)})
	}
	return out
}

func botAPIReactionNonce(r *Router) string {
	return strconv.FormatInt(r.clock.Now().UnixNano(), 10)
}

// botAPIChannelReactionBefore reads the user's reactions before a change,
// only when the chat has bots at all (cached lookup), so ordinary chats pay
// nothing. ok=false means no bot can be interested.
func (r *Router) botAPIChannelReactionBefore(ctx context.Context, userID, channelID int64, msgID int) ([]domain.MessageReaction, bool) {
	if r == nil || r.deps.BotAPIUpdates == nil || r.deps.Channels == nil {
		return nil, false
	}
	bots, err := r.botAPIChannelBotCandidates(ctx, userID, channelID)
	if err != nil || len(bots) == 0 {
		return nil, false
	}
	res, err := r.deps.Channels.GetMessageReactions(ctx, userID, domain.ChannelMessageReactionsRequest{
		UserID: userID, ChannelID: channelID, IDs: []int{msgID},
	})
	if err != nil {
		return nil, true
	}
	for _, msg := range res.Messages {
		if msg.ID == msgID {
			return botAPIChosenReactions(msg.Reactions), true
		}
	}
	return nil, true
}

// botAPIChannelReactionChanged sends the change to the chat's admin bots.
func (r *Router) botAPIChannelReactionChanged(ctx context.Context, userID int64, res domain.ChannelMessageReactionsResult, old, current []domain.MessageReaction, date int) {
	if r == nil || r.deps.BotAPIUpdates == nil || res.Channel.ID == 0 || res.Message.ID <= 0 {
		return
	}
	channel := res.Channel
	chat := domain.Peer{Type: domain.PeerTypeChannel, ID: channel.ID}
	msgID := res.Message.ID
	counts := botAPIReactionCounts(res.Reactions)
	oldTypes, newTypes := botAPIReactionTypes(old), botAPIReactionTypes(current)
	nonce := botAPIReactionNonce(r)
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		for _, botID := range r.botAPIChannelAdminBots(jobCtx, channel) {
			if botID == userID {
				continue
			}
			key := "rx:" + strconv.FormatInt(channel.ID, 10) + ":" + strconv.Itoa(msgID) + ":" + nonce
			if channel.Broadcast {
				r.enqueueBotAPIEvent(jobCtx, botID, domain.BotAPIUpdateMessageReactionCount, domain.BotAPIEvent{
					Key: key, Chat: chat, Date: date,
					ReactionCount: &domain.BotAPIMessageReactionCount{MessageID: msgID, Reactions: counts},
				})
				continue
			}
			r.enqueueBotAPIEvent(jobCtx, botID, domain.BotAPIUpdateMessageReaction, domain.BotAPIEvent{
				Key: key + ":" + strconv.FormatInt(userID, 10), Chat: chat, ActorUserID: userID, Date: date,
				Reaction: &domain.BotAPIMessageReaction{MessageID: msgID, Old: oldTypes, New: newTypes},
			})
		}
	})
}

// botAPIPrivateReactionBefore reads the user's reactions on a message in a
// private chat with a bot. ok=false when the peer is not a bot.
func (r *Router) botAPIPrivateReactionBefore(ctx context.Context, userID int64, peer domain.Peer, msgID int) ([]domain.MessageReaction, bool) {
	if r == nil || r.deps.BotAPIUpdates == nil || r.deps.Messages == nil || peer.Type != domain.PeerTypeUser || peer.ID == userID {
		return nil, false
	}
	if isBot, err := r.botAPIKnownBot(ctx, peer.ID); err != nil || !isBot {
		return nil, false
	}
	res, err := r.deps.Messages.GetMessageReactions(ctx, userID, domain.PrivateMessageReactionsRequest{
		OwnerUserID: userID, Peer: peer, IDs: []int{msgID},
	})
	if err != nil {
		return nil, true
	}
	for _, msg := range res.Messages {
		if msg.ID == msgID && msg.OwnerUserID == userID {
			return botAPIChosenReactions(msg.Reactions), true
		}
	}
	return botAPIChosenReactions(&res.Reactions), true
}

// botAPIPrivateReactionChanged sends message_reaction to the bot, with the
// bot's own message id.
func (r *Router) botAPIPrivateReactionChanged(ctx context.Context, userID, botID int64, res domain.PrivateMessageReactionsResult, old, current []domain.MessageReaction, date int) {
	msgID := 0
	for _, msg := range res.Messages {
		if msg.OwnerUserID == botID {
			msgID = msg.ID
		}
	}
	if msgID <= 0 {
		return
	}
	r.enqueueBotAPIEventAsync(ctx, botID, domain.BotAPIUpdateMessageReaction, domain.BotAPIEvent{
		Key:  "rx:u" + strconv.FormatInt(userID, 10) + ":" + strconv.Itoa(msgID) + ":" + botAPIReactionNonce(r),
		Chat: domain.Peer{Type: domain.PeerTypeUser, ID: userID}, ActorUserID: userID, Date: date,
		Reaction: &domain.BotAPIMessageReaction{MessageID: msgID, Old: botAPIReactionTypes(old), New: botAPIReactionTypes(current)},
	})
}
