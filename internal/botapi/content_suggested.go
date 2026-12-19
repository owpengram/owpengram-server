package botapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// wave4-content: suggested posts in channel direct messages chats
// (approveSuggestedPost, declineSuggestedPost, Message.suggested_post_* and
// direct_messages_topic) and savePreparedKeyboardButton.

func (h *handler) suggestedPostTarget(w http.ResponseWriter, r *http.Request, botID int64) (SuggestedPostGatewayService, map[string]string, int64, int, bool) {
	gateway, ok := h.gateway.(SuggestedPostGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return nil, nil, 0, 0, false
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return nil, nil, 0, 0, false
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return nil, nil, 0, 0, false
	}
	messageID := apiInt(values["message_id"], 0)
	if messageID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return nil, nil, 0, 0, false
	}
	return gateway, values, chatID, messageID, true
}

func (h *handler) approveSuggestedPost(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, chatID, messageID, ok := h.suggestedPostTarget(w, r, botID)
	if !ok {
		return
	}
	sendDate := 0
	if raw := strings.TrimSpace(values["send_date"]); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			writeAPIError(w, http.StatusBadRequest, "SCHEDULE_DATE_INVALID")
			return
		}
		sendDate = value
	}
	if err := gateway.BotAPIApproveSuggestedPost(r.Context(), botID, chatID, messageID, sendDate); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) declineSuggestedPost(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, values, chatID, messageID, ok := h.suggestedPostTarget(w, r, botID)
	if !ok {
		return
	}
	comment := strings.TrimSpace(values["comment"])
	if utf8.RuneCountInString(comment) > domain.SuggestedPostMaxDeclineComment {
		writeAPIError(w, http.StatusBadRequest, "SUGGESTED_POST_COMMENT_TOO_LONG")
		return
	}
	if err := gateway.BotAPIDeclineSuggestedPost(r.Context(), botID, chatID, messageID, comment); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

// savePreparedKeyboardButton stores a request_users / request_chat button a
// Mini App of the bot may show to the user (MTProto
// bots.requestWebViewButton).
func (h *handler) savePreparedKeyboardButton(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(PreparedKeyboardButtonGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	userID, err := strconv.ParseInt(strings.TrimSpace(values["user_id"]), 10, 64)
	if err != nil || userID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	raw := strings.TrimSpace(values["button"])
	if raw == "" {
		writeAPIError(w, http.StatusBadRequest, "Parameter \"button\" is required")
		return
	}
	button, err := replyKeyboardButtonFromAPI(json.RawMessage(raw))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if button.Type != domain.MarkupButtonRequestPeer {
		// Only request_users, request_chat and request_managed_bot buttons
		// can be prepared.
		writeAPIError(w, http.StatusBadRequest, "BUTTON_TYPE_INVALID")
		return
	}
	id, err := gateway.BotAPISavePreparedKeyboardButton(r.Context(), botID, userID, button)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"id": id})
}

// apiSuggestedPostFields adds the direct messages and suggested post fields
// of a message: direct_messages_topic, suggested_post_info and is_paid_post.
func apiSuggestedPostFields(out map[string]any, msg domain.Message, users map[int64]domain.User) {
	if msg.Peer.Type != domain.PeerTypeChannel {
		return
	}
	if msg.SavedPeer.Type == domain.PeerTypeUser {
		if topicID := domain.BotAPIDirectMessagesTopicID(msg.SavedPeer); topicID != 0 {
			out["direct_messages_topic"] = map[string]any{
				"topic_id": topicID,
				"user":     apiUser(apiKnownUser(users, topicID)),
			}
		}
	}
	if post := msg.SuggestedPost; post != nil && msg.SavedPeer.Type == domain.PeerTypeUser {
		info := map[string]any{"state": "pending"}
		switch {
		case post.Accepted:
			info["state"] = "approved"
		case post.Rejected:
			info["state"] = "declined"
		}
		if price := apiSuggestedPostPrice(post.Price); price != nil {
			info["price"] = price
		}
		if post.ScheduleDate > 0 {
			info["send_date"] = post.ScheduleDate
		}
		out["suggested_post_info"] = info
	}
	// A paid post published in the channel (Client.cpp: is_paid_post).
	if post := msg.SuggestedPost; post != nil && msg.SavedPeer.ID == 0 && post.Accepted && post.Price != nil && post.Price.Amount > 0 {
		out["is_paid_post"] = true
	}
}

// apiSuggestedPostPrice is SuggestedPostPrice.
func apiSuggestedPostPrice(price *domain.SuggestedPostPrice) map[string]any {
	if price == nil || price.Amount <= 0 {
		return nil
	}
	if price.Kind == domain.SuggestedPostPriceTON {
		return map[string]any{"currency": "TON", "amount": price.Amount}
	}
	return map[string]any{"currency": "XTR", "amount": price.Amount}
}

// apiSuggestedPostServiceFields projects the suggested post service actions
// (Client.cpp: messageSuggestedPostApproved / ApprovalFailed / Declined /
// Paid / Refunded).
func apiSuggestedPostServiceFields(out map[string]any, action domain.ChannelMessageAction) bool {
	switch action.Type {
	case domain.ChannelActionSuggestedPostApproval:
		price := apiSuggestedPostPrice(action.SuggestedPostPrice)
		switch {
		case action.SuggestedPostRejected:
			declined := map[string]any{}
			if action.SuggestedPostRejectComment != "" {
				declined["comment"] = action.SuggestedPostRejectComment
			}
			out["suggested_post_declined"] = declined
		case action.SuggestedPostBalanceTooLow:
			failed := map[string]any{}
			if price != nil {
				failed["price"] = price
			}
			out["suggested_post_approval_failed"] = failed
		default:
			approved := map[string]any{"send_date": action.SuggestedPostScheduleDate}
			if price != nil {
				approved["price"] = price
			}
			out["suggested_post_approved"] = approved
		}
	case domain.ChannelActionSuggestedPostSuccess:
		price := action.SuggestedPostPrice
		paid := map[string]any{"currency": "XTR"}
		if price != nil && price.Kind == domain.SuggestedPostPriceTON {
			paid["currency"], paid["amount"] = "TON", price.Amount
		} else if price != nil {
			paid["star_amount"] = map[string]any{"amount": price.Amount}
		}
		out["suggested_post_paid"] = paid
	case domain.ChannelActionSuggestedPostRefund:
		reason := "post_deleted"
		if action.SuggestedPostPayerInitiated {
			reason = "payment_refunded"
		}
		out["suggested_post_refunded"] = map[string]any{"reason": reason}
	default:
		return false
	}
	return true
}

// parseDirectMessagesOptions reads direct_messages_topic_id and
// suggested_post_parameters (SuggestedPostParameters). Only Stars prices are
// accepted: this server has no TON.
func parseDirectMessagesOptions(values map[string]string, opts *domain.BotAPISendOptions) error {
	// A reply to one task of a checklist is not stored by this server:
	// refuse it rather than reply to the whole checklist.
	if raw := strings.TrimSpace(values["reply_parameters"]); raw != "" {
		if reply, ok := jsonObjectValues(json.RawMessage(raw)); ok && apiInt(reply["checklist_task_id"], 0) != 0 {
			return errors.New("TODO_ITEM_ID_INVALID")
		}
	}
	if raw := strings.TrimSpace(values["direct_messages_topic_id"]); raw != "" {
		topicID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || topicID < 0 {
			return errors.New("DIRECT_MESSAGES_TOPIC_ID_INVALID")
		}
		opts.DirectMessagesTopicID = topicID
	}
	raw := strings.TrimSpace(values["suggested_post_parameters"])
	if raw == "" || raw == "null" {
		return nil
	}
	params, ok := jsonObjectValues(json.RawMessage(raw))
	if !ok {
		return errors.New("SUGGESTED_POST_PARAMETERS_INVALID")
	}
	post := &domain.SuggestedPost{}
	if rawPrice := strings.TrimSpace(params["price"]); rawPrice != "" {
		price, ok := jsonObjectValues(json.RawMessage(rawPrice))
		if !ok {
			return errors.New("SUGGESTED_POST_PARAMETERS_INVALID")
		}
		amount, err := strconv.ParseInt(strings.TrimSpace(price["amount"]), 10, 64)
		if err != nil {
			return errors.New("SUGGESTED_POST_AMOUNT_INVALID")
		}
		switch strings.TrimSpace(price["currency"]) {
		case "XTR":
			if amount < domain.SuggestedPostMinStars || amount > domain.SuggestedPostMaxStars {
				return errors.New("SUGGESTED_POST_AMOUNT_INVALID")
			}
			post.Price = &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: amount}
		case "TON":
			return errors.New("SUGGESTED_POST_CURRENCY_UNSUPPORTED")
		default:
			return errors.New("SUGGESTED_POST_CURRENCY_INVALID")
		}
	}
	if rawDate := strings.TrimSpace(params["send_date"]); rawDate != "" {
		sendDate, err := strconv.Atoi(rawDate)
		if err != nil || sendDate <= 0 {
			return errors.New("SCHEDULE_DATE_INVALID")
		}
		post.ScheduleDate = sendDate
	}
	opts.SuggestedPost = post
	return nil
}

// suggestedPostServiceKeys are the Message fields of the suggested post
// service messages; each object has an optional suggested_post_message.
var suggestedPostServiceKeys = []string{
	"suggested_post_approved", "suggested_post_approval_failed", "suggested_post_declined",
	"suggested_post_paid", "suggested_post_refunded",
}

// apiAttachSuggestedPostMessage moves the replied suggestion of a suggested
// post service message into its suggested_post_message, the way Telegram
// does (Client.cpp): the service message has no reply_to_message, and the
// suggestion carries none either. A deleted suggestion is left out.
// suggested-money
func apiAttachSuggestedPostMessage(out map[string]any, msg domain.Message, reply *domain.Message, users []domain.User, channels []domain.Channel) bool {
	if msg.ChannelAction == nil {
		return false
	}
	for _, key := range suggestedPostServiceKeys {
		object, ok := out[key].(map[string]any)
		if !ok {
			continue
		}
		if reply != nil && msg.ReplyTo != nil && reply.ID == msg.ReplyTo.MessageID && reply.ID > 0 {
			suggestion := apiMessage(*reply, users, channels)
			delete(suggestion, "reply_to_message")
			object["suggested_post_message"] = suggestion
		}
		return true
	}
	return false
}
