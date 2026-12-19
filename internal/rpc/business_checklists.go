package rpc

import (
	"context"
	"errors"

	"telesrv/internal/domain"
)

// wave4-business: sendChecklist and editMessageChecklist are business-only
// methods. Their HTTP handlers live in the content area
// (BusinessChecklistGatewayService); after both areas are merged the two
// gateway methods there are thin adapters over these.

// businessSendChecklist sends a checklist as the business account.
func (r *Router) businessSendChecklist(ctx context.Context, botID int64, connectionID string, chatID int64, checklist domain.MessageTodo, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	conn, err := r.BotAPIBusinessConnectionForAction(ctx, botID, connectionID)
	if err != nil {
		return domain.Message{}, err
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Message{}, errors.New("CHAT_ID_INVALID")
	}
	if replyMarkup != nil {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
	}
	todo := checklist
	return r.businessDeliver(ctx, botID, conn, peer, botAPIOutgoing{
		media: &domain.MessageMedia{Kind: domain.MessageMediaKindTodo, Todo: &todo},
	}, replyMarkup, opts)
}

// businessEditChecklist replaces a checklist the business account sent.
func (r *Router) businessEditChecklist(ctx context.Context, botID int64, connectionID string, chatID int64, messageID int, checklist domain.MessageTodo, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	conn, err := r.BotAPIBusinessConnectionForAction(ctx, botID, connectionID)
	if err != nil {
		return domain.Message{}, err
	}
	if replyMarkup != nil {
		if err := domain.ValidateReplyMarkup(replyMarkup); err != nil {
			return domain.Message{}, replyMarkupErr(err)
		}
	}
	peer, msg, err := r.businessEditTarget(ctx, conn, chatID, messageID)
	if err != nil {
		return domain.Message{}, err
	}
	if msg.Media == nil || msg.Media.Kind != domain.MessageMediaKindTodo || msg.Media.Todo == nil {
		return domain.Message{}, errors.New("MESSAGE_ID_INVALID")
	}
	todo := checklist
	return r.businessApplyEdit(ctx, conn, domain.EditMessageRequest{
		Peer: peer, ID: messageID, Message: msg.Body, Entities: append([]domain.MessageEntity(nil), msg.Entities...),
		Media:          &domain.MessageMedia{Kind: domain.MessageMediaKindTodo, Todo: &todo},
		SetReplyMarkup: true, ReplyMarkup: replyMarkup,
	})
}

// BotAPISendBusinessChecklist implements botapi.BusinessChecklistGatewayService
// (wave4-content's sendChecklist) over the business connection.
func (r *Router) BotAPISendBusinessChecklist(ctx context.Context, botID int64, target domain.BotAPIChecklistTarget, checklist domain.MessageTodo, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	return r.businessSendChecklist(ctx, botID, target.BusinessConnectionID, target.ChatID, checklist, replyMarkup, opts)
}

// BotAPIEditBusinessChecklist implements botapi.BusinessChecklistGatewayService
// (wave4-content's editMessageChecklist).
func (r *Router) BotAPIEditBusinessChecklist(ctx context.Context, botID int64, target domain.BotAPIChecklistTarget, checklist domain.MessageTodo, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error) {
	return r.businessEditChecklist(ctx, botID, target.BusinessConnectionID, target.ChatID, target.MessageID, checklist, replyMarkup)
}
