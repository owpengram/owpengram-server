package rpc

import (
	"context"
	"errors"
	"strconv"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// wave2-updates: inline mode for Bot API bots (inline_query,
// answerInlineQuery, chosen_inline_result).

// BotAPIResolveInlineResult turns a parsed Bot API result into the result
// stored by the inline registry: file_ids become media, web documents get an
// access hash, and the checks of messages.setInlineBotResults apply.
func (r *Router) BotAPIResolveInlineResult(ctx context.Context, botID int64, in domain.BotAPIInlineResult) (domain.BotInlineResult, error) {
	result := in.Result
	if result.Type == inlineGameResultType { // wave3-games
		return r.resolveBotAPIInlineGameResult(ctx, botID, result)
	}
	if in.LocationKey != "" {
		media, err := r.botAPIInlineCachedMedia(ctx, in.LocationKey)
		if err != nil {
			return domain.BotInlineResult{}, err
		}
		result.Media = media
	}
	for _, doc := range []*domain.BotInlineWebDocument{result.Thumb, result.Content} {
		if doc != nil && doc.AccessHash == 0 {
			doc.AccessHash = randomNonZeroInt64()
		}
	}
	if result.MediaAuto && (result.Content == nil || !inlineExternalContentMimeAllowed(result.Type, result.Content.MimeType)) {
		return domain.BotInlineResult{}, errors.New("MEDIA_INVALID")
	}
	if err := r.prepareTelegramLoginMarkup(ctx, botID, result.ReplyMarkup); err != nil {
		return domain.BotInlineResult{}, replyMarkupErr(err)
	}
	if err := r.checkMessageTextPolicy(ctx, "answerInlineQuery", result.Message); err != nil {
		return domain.BotInlineResult{}, err
	}
	return result, nil
}

func (r *Router) botAPIInlineCachedMedia(ctx context.Context, locationKey string) (*domain.MessageMedia, error) {
	if r.deps.Files == nil {
		return nil, errors.New("FILE_ID_INVALID")
	}
	if id, ok := botAPIPhotoID(locationKey); ok {
		photo, found, err := r.deps.Files.GetPhoto(ctx, id)
		if err != nil {
			return nil, internalErr()
		}
		if !found {
			return nil, errors.New("FILE_ID_INVALID")
		}
		return &domain.MessageMedia{Kind: domain.MessageMediaKindPhoto, Photo: &photo}, nil
	}
	if id, ok := botAPIDocumentID(locationKey); ok {
		doc, found, err := r.deps.Files.GetDocument(ctx, id)
		if err != nil {
			return nil, internalErr()
		}
		if !found {
			return nil, errors.New("FILE_ID_INVALID")
		}
		return messageMediaFromDocument(doc, false, 0), nil
	}
	return nil, errors.New("FILE_ID_INVALID")
}

// BotAPIAnswerInlineQuery answers a pending inline query, like
// messages.setInlineBotResults.
func (r *Router) BotAPIAnswerInlineQuery(ctx context.Context, botID int64, answer domain.BotAPIInlineAnswer) error {
	if botID == 0 || answer.QueryID == 0 {
		return queryIDInvalidErr()
	}
	if len(answer.Results) > domain.MaxBotInlineResults {
		return resultsTooMuchErr()
	}
	if answer.SwitchPM != nil && !validInlineStartParam(answer.SwitchPM.StartParam) {
		return startParamInvalidErr()
	}
	if answer.SwitchWeb != nil && validateInlineWebURL(answer.SwitchWeb.URL, true) != nil {
		return switchWebviewInvalidErr()
	}
	results := domain.BotInlineResults{
		BotUserID:  botID,
		QueryID:    answer.QueryID,
		Gallery:    answer.Gallery,
		Private:    answer.IsPersonal,
		CacheTime:  answer.CacheTime,
		NextOffset: answer.NextOffset,
		SwitchPM:   answer.SwitchPM,
		SwitchWeb:  answer.SwitchWeb,
		Results:    make([]domain.BotInlineResult, 0, len(answer.Results)),
	}
	seen := make(map[string]struct{}, len(answer.Results))
	for _, item := range answer.Results {
		result, err := r.BotAPIResolveInlineResult(ctx, botID, item)
		if err != nil {
			return err
		}
		if _, dup := seen[result.ID]; dup {
			return resultIDDuplicateErr()
		}
		seen[result.ID] = struct{}{}
		results.Results = append(results.Results, result)
	}
	if !r.inlines.resolveContext(ctx, r.clock.Now(), botID, answer.QueryID, results) {
		return queryIDInvalidErr()
	}
	return nil
}

// botAPIInlineChatType is InlineQuery.chat_type for the stored peer type.
func botAPIInlineChatType(peerType string) string {
	switch peerType {
	case store.InlineQueryPeerTypeSameBotPM:
		return "sender"
	case store.InlineQueryPeerTypePM, store.InlineQueryPeerTypeBotPM:
		return "private"
	case store.InlineQueryPeerTypeChat:
		return "group"
	case store.InlineQueryPeerTypeMegagroup:
		return "supergroup"
	case store.InlineQueryPeerTypeBroadcast:
		return "channel"
	default:
		return ""
	}
}

// enqueueBotAPIInlineQuery queues inline_query for a Bot API bot. The query
// stays answerable for botInlineQueryTTL; the queue drops it after that.
func (r *Router) enqueueBotAPIInlineQuery(ctx context.Context, push store.BotInlineQueryPush) {
	if r == nil || r.deps.BotAPIUpdates == nil || push.BotUserID == 0 || push.QueryID == 0 {
		return
	}
	query := &domain.BotAPIInlineQuery{
		QueryID:  push.QueryID,
		Query:    push.Query,
		Offset:   push.Offset,
		ChatType: botAPIInlineChatType(push.PeerType),
	}
	if push.Geo != nil {
		geo := *push.Geo
		query.Location = &geo
	}
	r.enqueueBotAPIEvent(ctx, push.BotUserID, domain.BotAPIUpdateInlineQuery, domain.BotAPIEvent{
		Key:  "iq:" + strconv.FormatInt(push.QueryID, 10),
		Chat: domain.Peer{Type: domain.PeerTypeUser, ID: push.UserID}, ActorUserID: push.UserID, Date: push.Date,
		InlineQuery: query,
	})
}

// enqueueBotAPIChosenInlineResult queues chosen_inline_result when the bot
// asked for inline feedback (BotFather /setinlinefeedback). inline_message_id
// is set when the sent message has an inline keyboard, as in Telegram.
func (r *Router) enqueueBotAPIChosenInlineResult(ctx context.Context, userID int64, results domain.BotInlineResults, result domain.BotInlineResult, updates tg.UpdatesClass) {
	if r == nil || r.deps.BotAPIUpdates == nil || results.BotUserID == 0 || result.ID == "" {
		return
	}
	if !r.botInlineFeedbackEnabled(ctx, results.BotUserID) {
		return
	}
	chosen := &domain.BotAPIChosenInlineResult{ResultID: result.ID, Query: results.Query}
	if results.Geo != nil {
		geo := *results.Geo
		chosen.Location = &geo
	}
	if result.ReplyMarkup != nil && !result.ReplyMarkup.IsZero() {
		msgID := r.privateInlineMessageIDFromSendUpdates(ctx, results.BotUserID, userID, updates)
		if msgID == nil {
			msgID = r.channelInlineMessageIDFromSendUpdates(ctx, results.BotUserID, userID, updates)
		}
		if id, ok := msgID.(*tg.InputBotInlineMessageID64); ok {
			chosen.InlineMessageID = domainInlineMessageID(id)
		}
	}
	now := r.clock.Now()
	r.enqueueBotAPIEventAsync(ctx, results.BotUserID, domain.BotAPIUpdateChosenInlineResult, domain.BotAPIEvent{
		Key:  "cir:" + strconv.FormatInt(results.QueryID, 10) + ":" + strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(now.UnixNano(), 10),
		Chat: domain.Peer{Type: domain.PeerTypeUser, ID: userID}, ActorUserID: userID, Date: int(now.Unix()),
		ChosenInline: chosen,
	})
}

type botInlineFeedbackReader interface {
	InlineFeedbackPermille(ctx context.Context, botUserID int64) (int, error)
}

// botInlineFeedbackEnabled samples one chosen result by the bot's inline
// feedback probability (wave3-small: BotFather's percentages).
func (r *Router) botInlineFeedbackEnabled(ctx context.Context, botID int64) bool {
	reader, ok := r.deps.Bots.(botInlineFeedbackReader)
	if !ok {
		return false
	}
	permille, err := reader.InlineFeedbackPermille(ctx, botID)
	if err != nil || permille <= 0 {
		return false
	}
	return permille >= 1000 || botAPIInlineFeedbackRoll() < permille
}
