package rpc

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// wave4-content: Bot API widgets (Bot API 10.4) on top of the layer-233
// widget media: sendWidget, sendSharedWidget, answerWidgetQuery,
// editMessageWidgetData, editSharedWidgetData, and the widget_query /
// shared_widget_query updates.

// BotAPISendWidget implements sendWidget. As in Telegram's production
// environment, widgets go to private chats only and are always protected
// (they can't be forwarded or saved).
func (r *Router) BotAPISendWidget(ctx context.Context, botID, chatID int64, input domain.BotAPIWidgetInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, err := r.botAPIWidgetPeer(ctx, botID, chatID)
	if err != nil {
		return domain.Message{}, err
	}
	if input.PublicData != nil && !domain.ValidWidgetData(*input.PublicData) {
		return domain.Message{}, errors.New("PUBLIC_DATA_INVALID")
	}
	if input.ChatData != nil && !domain.ValidWidgetData(*input.ChatData) {
		return domain.Message{}, errors.New("CHAT_DATA_INVALID")
	}
	width, height := domain.ClampWidgetSize(input.Width, input.Height)
	wire := &tg.InputMediaWidget{
		AllowQueries: input.AllowQueries, SharedWidget: input.Shared,
		Width: width, Height: height, HTML: input.HTML,
	}
	if input.PublicData != nil {
		wire.SetPublicData(*input.PublicData)
	}
	if input.ChatData != nil {
		wire.SetChatData(*input.ChatData)
	}
	media, err := r.domainWidgetFromInline(ctx, botID, wire)
	if err != nil {
		return domain.Message{}, botAPIMsgsRPCErr(err)
	}
	media.InvertMedia = input.InvertMedia && input.Caption != ""
	opts.NoForwards, opts.Spoiler, opts.LinkPreview = true, false, domain.BotAPILinkPreviewOptions{}
	return r.botAPISendBuiltMedia(ctx, botID, peer.ID, media, input.Caption, input.Entities, replyMarkup, opts)
}

// BotAPISendSharedWidget implements sendSharedWidget: one more message of a
// shared widget the bot created. The message is the bot's own, so a query
// from it is a widget_query, not a shared_widget_query.
func (r *Router) BotAPISendSharedWidget(ctx context.Context, botID, chatID int64, input domain.BotAPISharedWidgetInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error) {
	if r == nil || botID == 0 {
		return domain.Message{}, errors.New("BOT_INVALID")
	}
	peer, err := r.botAPIWidgetPeer(ctx, botID, chatID)
	if err != nil {
		return domain.Message{}, err
	}
	if input.ChatData != nil && !domain.ValidWidgetData(*input.ChatData) {
		return domain.Message{}, errors.New("CHAT_DATA_INVALID")
	}
	if _, err := r.botAPIOwnWidget(ctx, botID, input.WidgetID); err != nil {
		return domain.Message{}, err
	}
	wire := &tg.InputMediaWidgetID{WidgetID: input.WidgetID}
	if input.ChatData != nil {
		wire.SetChatData(*input.ChatData)
	}
	media, err := r.domainWidgetFromID(ctx, botID, wire)
	if err != nil {
		return domain.Message{}, botAPIMsgsRPCErr(err)
	}
	media.Widget.IsCopy = false
	media.InvertMedia = input.InvertMedia && input.Caption != ""
	opts.NoForwards, opts.Spoiler, opts.LinkPreview = true, false, domain.BotAPILinkPreviewOptions{}
	return r.botAPISendBuiltMedia(ctx, botID, peer.ID, media, input.Caption, input.Entities, replyMarkup, opts)
}

// botAPIWidgetPeer checks the destination of a widget: a private chat with a
// user who can receive messages from the bot.
func (r *Router) botAPIWidgetPeer(ctx context.Context, botID, chatID int64) (domain.Peer, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.Peer{}, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type != domain.PeerTypeUser {
		return domain.Peer{}, errors.New("INPUT_MEDIA_WIDGET_NOT_ALLOWED")
	}
	if r.deps.Messages != nil {
		if err := r.botAPICheckPrivateRecipient(ctx, botID, peer.ID); err != nil {
			return domain.Peer{}, err
		}
	}
	return peer, nil
}

// botAPIOwnWidget loads a shared widget of the bot; another bot's or an
// unknown id is WIDGET_ID_INVALID.
func (r *Router) botAPIOwnWidget(ctx context.Context, botID, widgetID int64) (domain.BotWidget, error) {
	if widgetID <= 0 {
		return domain.BotWidget{}, errors.New("WIDGET_ID_INVALID")
	}
	if r.deps.Widgets == nil {
		return domain.BotWidget{}, errors.New("WIDGET_ID_INVALID")
	}
	def, found, err := r.deps.Widgets.GetWidget(ctx, widgetID)
	if err != nil {
		return domain.BotWidget{}, errors.New("INTERNAL_SERVER_ERROR")
	}
	if !found || def.BotUserID != botID {
		return domain.BotWidget{}, errors.New("WIDGET_ID_INVALID")
	}
	return def, nil
}

// BotAPIAnswerWidgetQuery implements answerWidgetQuery: the answer goes only
// to the client waiting for this query and changes no widget data.
func (r *Router) BotAPIAnswerWidgetQuery(ctx context.Context, botID, queryID int64, data string) error {
	if r == nil || botID == 0 || r.widgets == nil {
		return errors.New("BOT_INVALID")
	}
	if queryID == 0 {
		return errors.New("QUERY_ID_INVALID")
	}
	req := &tg.MessagesSetBotWidgetQueryAnswerRequest{QueryID: queryID}
	if data != "" {
		req.SetResult(data)
	}
	if _, err := r.onMessagesSetBotWidgetQueryAnswer(WithUserID(ctx, botID), req); err != nil {
		return botAPIMsgsRPCErr(err)
	}
	return nil
}

// widgetEditLimiter keeps Telegram's "at most once per second" for the
// public data of one shared widget.
var widgetEditLimiter struct {
	sync.Mutex
	last map[int64]time.Time
}

func (r *Router) allowWidgetPublicEdit(widgetID int64) bool {
	now := r.clock.Now()
	widgetEditLimiter.Lock()
	defer widgetEditLimiter.Unlock()
	if widgetEditLimiter.last == nil {
		widgetEditLimiter.last = map[int64]time.Time{}
	}
	if last, ok := widgetEditLimiter.last[widgetID]; ok && now.Sub(last) < time.Second {
		return false
	}
	if len(widgetEditLimiter.last) > 100_000 {
		for id, at := range widgetEditLimiter.last {
			if now.Sub(at) >= time.Second {
				delete(widgetEditLimiter.last, id)
			}
		}
	}
	widgetEditLimiter.last[widgetID] = now
	return true
}

// BotAPIEditSharedWidgetData implements editSharedWidgetData. cacheTime 0
// keeps the widget's current period.
func (r *Router) BotAPIEditSharedWidgetData(ctx context.Context, botID, widgetID int64, publicData string, cacheTime int) error {
	if r == nil || botID == 0 {
		return errors.New("BOT_INVALID")
	}
	if !domain.ValidWidgetData(publicData) {
		if len(publicData) > domain.WidgetMaxDataBytes {
			return errors.New("PUBLIC_DATA_TOO_LARGE")
		}
		return errors.New("PUBLIC_DATA_INVALID")
	}
	if _, err := r.botAPIOwnWidget(ctx, botID, widgetID); err != nil {
		return err
	}
	if !r.allowWidgetPublicEdit(widgetID) {
		return errors.New("FLOOD_WAIT_1")
	}
	req := &tg.MessagesEditWidgetDataRequest{WidgetID: widgetID, PublicData: publicData}
	if cacheTime > 0 {
		req.SetCacheTime(cacheTime)
	}
	if _, err := r.onMessagesEditWidgetData(WithUserID(ctx, botID), req); err != nil {
		return botAPIMsgsRPCErr(err)
	}
	return nil
}

// BotAPIEditMessageWidgetData implements editMessageWidgetData. The public
// data of a shared widget is the widget's own (all its messages show it), so
// it is written to the widget; the chat data is the message's.
func (r *Router) BotAPIEditMessageWidgetData(ctx context.Context, botID int64, edit domain.BotAPIWidgetDataEdit) error {
	if r == nil || botID == 0 || !r.userIsBot(ctx, botID) {
		return errors.New("BOT_INVALID")
	}
	if edit.PublicData == nil && edit.ChatData == nil {
		return errors.New("WIDGET_DATA_NOT_MODIFIED")
	}
	for kind, value := range map[string]*string{"PUBLIC": edit.PublicData, "CHAT": edit.ChatData} {
		if value == nil {
			continue
		}
		if len(*value) > domain.WidgetMaxDataBytes {
			return errors.New(kind + "_DATA_TOO_LARGE")
		}
		if !domain.ValidWidgetData(*value) {
			return errors.New(kind + "_DATA_INVALID")
		}
	}
	botCtx := WithUserID(ctx, botID)
	if edit.Inline != nil {
		media, err := r.botAPIInlineMessageMedia(ctx, botID, *edit.Inline)
		if err != nil {
			return botAPIMsgsRPCErr(err)
		}
		widget := widgetMediaOf(media)
		if widget == nil {
			return errors.New("MESSAGE_ID_INVALID")
		}
		publicData := edit.PublicData
		if publicData != nil && widget.WidgetID != 0 {
			if err := r.botAPIWriteSharedPublicData(ctx, botID, widget.WidgetID, *publicData); err != nil {
				return err
			}
			publicData = nil
			if edit.ChatData == nil {
				return nil
			}
		}
		req := &tg.MessagesEditInlineBotMessageWidgetDataRequest{ID: tgInputBotInlineMessageID(*edit.Inline)}
		if publicData != nil {
			req.SetPublicData(*publicData)
		}
		if edit.ChatData != nil {
			req.SetChatData(*edit.ChatData)
		}
		if _, err := r.onMessagesEditInlineBotMessageWidgetData(botCtx, req); err != nil {
			return botAPIMsgsRPCErr(err)
		}
		return nil
	}
	peer, ok := botAPIPeerFromChatID(edit.ChatID)
	if !ok {
		return errors.New("CHAT_ID_INVALID")
	}
	if edit.MessageID <= 0 || edit.MessageID > domain.MaxMessageBoxID {
		return errors.New("MESSAGE_ID_INVALID")
	}
	target, found := r.loadWidgetMessage(ctx, botID, peer, edit.MessageID)
	if !found {
		return errors.New("MESSAGE_ID_INVALID")
	}
	if target.senderBotID != botID && target.viaBotID != botID {
		return errors.New("MESSAGE_ID_INVALID")
	}
	widget := widgetMediaOf(target.media)
	publicData := edit.PublicData
	if publicData != nil && widget != nil && widget.WidgetID != 0 {
		if err := r.botAPIWriteSharedPublicData(ctx, botID, widget.WidgetID, *publicData); err != nil {
			return err
		}
		publicData = nil
		if edit.ChatData == nil {
			return nil
		}
	}
	inputPeer := r.inputPeerForDomainPeer(ctx, botID, peer)
	if inputPeer == nil {
		return errors.New("CHAT_ID_INVALID")
	}
	req := &tg.MessagesEditMessageWidgetDataRequest{Peer: inputPeer, ID: edit.MessageID}
	if publicData != nil {
		req.SetPublicData(*publicData)
	}
	if edit.ChatData != nil {
		req.SetChatData(*edit.ChatData)
	}
	if _, err := r.onMessagesEditMessageWidgetData(botCtx, req); err != nil {
		return botAPIMsgsRPCErr(err)
	}
	return nil
}

// botAPIWriteSharedPublicData writes a shared widget's public data (at most
// once per second), keeping its period.
func (r *Router) botAPIWriteSharedPublicData(ctx context.Context, botID, widgetID int64, publicData string) error {
	def, err := r.botAPIOwnWidget(ctx, botID, widgetID)
	if err != nil {
		return err
	}
	if def.PublicData == publicData {
		return errors.New("WIDGET_DATA_NOT_MODIFIED")
	}
	if !r.allowWidgetPublicEdit(widgetID) {
		return errors.New("FLOOD_WAIT_1")
	}
	if _, err := r.onMessagesEditWidgetData(WithUserID(ctx, botID), &tg.MessagesEditWidgetDataRequest{WidgetID: widgetID, PublicData: publicData}); err != nil {
		return botAPIMsgsRPCErr(err)
	}
	return nil
}

// enqueueBotAPIWidgetQuery gives a Bot API bot the query a user's widget
// sent: widget_query for the bot's own (or via-bot) message, and
// shared_widget_query for a forwarded shared widget, which tells the bot
// nothing about the chat it was forwarded to.
func (r *Router) enqueueBotAPIWidgetQuery(ctx context.Context, botID int64, update tg.UpdateClass) {
	if r == nil || r.deps.BotAPIUpdates == nil || botID == 0 || update == nil {
		return
	}
	var (
		kind  domain.BotAPIUpdateKind
		event domain.BotAPIEvent
		query domain.BotAPIWidgetQuery
	)
	switch u := update.(type) {
	case *tg.UpdateBotWidgetQuery:
		kind = domain.BotAPIUpdateWidgetQuery
		switch p := u.Peer.(type) {
		case *tg.PeerUser:
			event.Chat = domain.Peer{Type: domain.PeerTypeUser, ID: p.UserID}
		case *tg.PeerChannel:
			event.Chat = domain.Peer{Type: domain.PeerTypeChannel, ID: p.ChannelID}
		default:
			return
		}
		event.ActorUserID = u.UserID
		query = domain.BotAPIWidgetQuery{QueryID: u.QueryID, MessageID: u.MsgID, ChatInstance: u.ChatInstance, Data: u.Data}
		query.WidgetID, _ = u.GetWidgetID()
		query.Type, query.Wallet, query.SignData, query.MsgHash = botAPIWidgetQueryType(u.QueryType)
	case *tg.UpdateInlineBotWidgetQuery:
		kind = domain.BotAPIUpdateWidgetQuery
		inline, ok := u.InlineMessageID.(*tg.InputBotInlineMessageID64)
		if !ok {
			return
		}
		event.ActorUserID = u.UserID
		query = domain.BotAPIWidgetQuery{
			QueryID: u.QueryID, InlineMessageID: domainInlineMessageID(inline),
			ChatInstance: u.ChatInstance, ChatType: botAPIInlineWidgetChatType(u.ChatType), Data: u.Data,
		}
		query.WidgetID, _ = u.GetWidgetID()
		query.Type, query.Wallet, query.SignData, query.MsgHash = botAPIWidgetQueryType(u.QueryType)
	case *tg.UpdateBotWidgetCopyQuery:
		kind = domain.BotAPIUpdateSharedWidgetQuery
		event.ActorUserID = u.UserID
		query = domain.BotAPIWidgetQuery{QueryID: u.QueryID, Data: u.Data, WidgetID: u.WidgetID}
		query.Type, query.Wallet, query.SignData, query.MsgHash = botAPIWidgetQueryType(u.QueryType)
	default:
		return
	}
	event.Key = "widget-query:" + strconv.FormatInt(query.QueryID, 10)
	event.Date = int(r.clock.Now().Unix())
	event.WidgetQuery = &query
	if !r.enqueueBotAPIEvent(ctx, botID, kind, event) && r.log != nil {
		r.log.Debug("bot api widget query not queued", zap.Int64("bot_user_id", botID), zap.Int64("query_id", query.QueryID))
	}
}

// botAPIInlineWidgetChatType maps the MTProto chat type of an inline
// message to the Bot API's ("sender", "private", "group", "supergroup",
// "channel").
func botAPIInlineWidgetChatType(chatType string) string {
	switch chatType {
	case "sender", "private", "group", "supergroup", "channel":
		return chatType
	case "chat":
		return "group"
	case "broadcast":
		return "channel"
	default:
		return ""
	}
}

// botAPIWidgetQueryType reads the WidgetQueryType of a query. There is no
// built-in TON wallet on this server, so a data query never carries a
// wallet card.
func botAPIWidgetQueryType(queryType tg.WidgetQueryTypeClass) (string, *domain.BotAPIWidgetWallet, string, string) {
	wallet := func(w tg.UserWallet) *domain.BotAPIWidgetWallet {
		out := &domain.BotAPIWidgetWallet{Address: w.Address, Amount: w.Balance}
		if len(w.PublicKey) > 0 {
			out.PublicKey, out.StateInit = append([]byte(nil), w.PublicKey...), append([]byte(nil), w.StateInit...)
		}
		return out
	}
	switch t := queryType.(type) {
	case *tg.WidgetQueryTypeSignData:
		return "sign_data", wallet(t.Wallet), t.SignData.Data, ""
	case *tg.WidgetQueryTypeSentTransaction:
		return "sent_transaction", wallet(t.Wallet), "", t.MsgHash
	default:
		return "data", nil, "", ""
	}
}

// widgetQueryNotAllowedErr is Telegram's error for a query from a widget
// that does not accept queries.
func widgetQueryNotAllowedErr() error { return tgerr.New(400, "WIDGET_QUERY_NOT_ALLOWED") }
