package botapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// Bot API sendGift and giftPremiumSubscription (ported from gramsrv
// f1d307c1 and its giftPremiumSubscription gateway). Both are paid from the
// bot's own Stars wallet, which XTR invoice settlement credits.

// StarGiftSendGatewayService buys and sends one Star Gift out of the bot's
// Stars wallet. It is optional, like StarGiftGatewayService: a gateway without
// it answers sendGift with METHOD_NOT_FOUND.
type StarGiftSendGatewayService interface {
	// BotAPISendStarGift purchases and sends one gift. userID and chatID are the
	// two mutually exclusive Bot API recipient selectors; the gateway resolves
	// whichever is non-zero into a peer. requestID is the idempotency key.
	BotAPISendStarGift(ctx context.Context, botID, giftID, userID, chatID int64, payForUpgrade bool, message domain.PremiumGiftMessage, requestID string) (bool, error)
}

// PremiumGatewayService is optional so lightweight Bot API gateways keep
// answering giftPremiumSubscription with METHOD_NOT_FOUND.
type PremiumGatewayService interface {
	BotAPIGiftPremiumSubscription(
		ctx context.Context,
		botID, userID int64,
		monthCount int,
		starCount int64,
		message domain.PremiumGiftMessage,
		requestID string,
	) (bool, error)
}

// giftPremiumSubscription implements Bot API giftPremiumSubscription: the bot
// gifts Telegram Premium to a user and pays the plan price in Stars from its
// own wallet.
func (h *handler) giftPremiumSubscription(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(PremiumGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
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
	monthCount, err := strconv.Atoi(strings.TrimSpace(values["month_count"]))
	if err != nil || monthCount <= 0 || monthCount > domain.MaxPremiumPlanMonths {
		writeAPIError(w, http.StatusBadRequest, "MONTH_COUNT_INVALID")
		return
	}
	starCount, err := strconv.ParseInt(strings.TrimSpace(values["star_count"]), 10, 64)
	if err != nil || starCount <= 0 || starCount > domain.MaxPremiumPlanAmountStars {
		writeAPIError(w, http.StatusBadRequest, "STAR_COUNT_INVALID")
		return
	}
	text, entities, err := botAPIFormattedTextRaw(
		values["text"], values["text_parse_mode"], values["text_entities"],
		domain.MaxPremiumGiftMessageRunes, false,
	)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !premiumGiftBotAPIEntitiesAllowed(entities) {
		writeAPIError(w, http.StatusBadRequest, "ENTITY_TYPE_UNSUPPORTED")
		return
	}
	requestID, err := botAPIRequestID(r, values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	success, err := gateway.BotAPIGiftPremiumSubscription(
		r.Context(),
		botID,
		userID,
		monthCount,
		starCount,
		domain.PremiumGiftMessage{Text: text, Entities: entities},
		requestID,
	)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	writeAPIOK(w, success)
}

// sendGift implements Bot API sendGift: a bot buys a Star Gift from its own
// Stars wallet and sends it to a user or channel.
//
// gift_id is required, user_id and chat_id are mutually exclusive,
// pay_for_upgrade buys a collectible upgrade, and
// text/text_parse_mode/text_entities is the short text shown with the gift.
// request_id and the Idempotency-Key header are telesrv idempotency
// extensions: the same key with the same request returns true without
// charging again, the same key with a different request errors.
func (h *handler) sendGift(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(StarGiftSendGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	giftID, err := strconv.ParseInt(strings.TrimSpace(values["gift_id"]), 10, 64)
	if err != nil || giftID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "GIFT_ID_INVALID")
		return
	}
	userID, userErr := botAPIOptionalInt64(values["user_id"])
	chatID, chatErr := h.resolveOptionalChatID(r.Context(), botID, values["chat_id"])
	// Neither or both is not a valid request: the selectors are exclusive and
	// without one there is no recipient.
	if userErr != nil || chatErr != nil ||
		(userID == 0 && chatID == 0) || (userID != 0 && chatID != 0) {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	text, entities, err := botAPIFormattedTextRaw(
		values["text"], values["text_parse_mode"], values["text_entities"],
		domain.MaxPremiumGiftMessageRunes, false,
	)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !premiumGiftBotAPIEntitiesAllowed(entities) {
		writeAPIError(w, http.StatusBadRequest, "ENTITY_TYPE_UNSUPPORTED")
		return
	}
	requestID, err := botAPIRequestID(r, values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	success, err := gateway.BotAPISendStarGift(
		r.Context(),
		botID,
		giftID,
		userID,
		chatID,
		apiBool(values["pay_for_upgrade"]),
		domain.PremiumGiftMessage{Text: text, Entities: entities},
		requestID,
	)
	if err != nil {
		// STAR_GIFT_UNAVAILABLE means the gift subsystem itself is down, not that
		// the request is wrong: 500, so the bot does not blame its own call.
		description := apiErrorDescription(err)
		if description == "STAR_GIFT_UNAVAILABLE" {
			writeAPIError(w, http.StatusInternalServerError, description)
			return
		}
		writeAPIError(w, http.StatusBadRequest, description)
		return
	}
	writeAPIOK(w, success)
}

// botAPIOptionalInt64 parses an optional integer field: empty means "not
// given", malformed content is an error.
func botAPIOptionalInt64(raw string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	return strconv.ParseInt(trimmed, 10, 64)
}

// botAPIRequestID normalizes the idempotency key: a local request_id and an
// Idempotency-Key header must agree when both are present, and a missing key
// becomes a random one (a keyless retry charges again, so every call gets a
// unique key rather than sharing one).
func botAPIRequestID(r *http.Request, values map[string]string) (string, error) {
	requestID := strings.TrimSpace(values["request_id"])
	headerID := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if requestID != "" && headerID != "" && requestID != headerID {
		return "", errors.New("IDEMPOTENCY_KEY_INVALID")
	}
	if requestID == "" {
		requestID = headerID
	}
	if requestID == "" {
		requestID = randomBotAPIOwner()
	}
	if !validBotAPIIdempotencyKey(requestID) {
		return "", errors.New("IDEMPOTENCY_KEY_INVALID")
	}
	return requestID, nil
}

func premiumGiftBotAPIEntitiesAllowed(entities []domain.MessageEntity) bool {
	for _, entity := range entities {
		if !domain.PremiumGiftEntityTypeAllowed(entity.Type) {
			return false
		}
	}
	return true
}

func validBotAPIIdempotencyKey(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			continue
		}
		switch r {
		case '-', '_', '.', ':':
		default:
			return false
		}
	}
	return true
}
