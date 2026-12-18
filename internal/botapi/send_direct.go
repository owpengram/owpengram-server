package botapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// Bot API limits for sendLocation (Client.cpp passes them to TDLib, which
// enforces the same ranges as messages.sendMedia).
const (
	botAPIMinLivePeriod         = 60
	botAPIMaxLivePeriod         = 86400
	botAPIForeverLivePeriod     = 0x7FFFFFFF
	botAPIMaxHeading            = 360
	botAPIMaxProximityRadius    = 100000
	botAPIMaxHorizontalAccuracy = 1500
)

// sendContact implements Bot API sendContact: an ordinary contact message, or
// an ephemeral one when ephemeral_message_parameters names a receiver.
func (h *handler) sendContact(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	if strings.TrimSpace(values["phone_number"]) == "" || strings.TrimSpace(values["first_name"]) == "" || len(values["vcard"]) > 2048 {
		writeAPIError(w, http.StatusBadRequest, "MEDIA_INVALID")
		return
	}
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindContact, Contact: &domain.MessageContact{
		PhoneNumber: values["phone_number"], FirstName: values["first_name"], LastName: values["last_name"], Vcard: values["vcard"],
	}}
	h.sendDirectMedia(w, r, botID, chatID, values, "contact", media)
}

// sendLocation implements Bot API sendLocation (venue=false) and sendVenue
// (venue=true). live_period turns a location into a live location; ephemeral
// messages cannot be live because they cannot be edited into new positions.
func (h *handler) sendLocation(w http.ResponseWriter, r *http.Request, botID int64, venue bool) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	latitude, latErr := strconv.ParseFloat(strings.TrimSpace(values["latitude"]), 64)
	longitude, longErr := strconv.ParseFloat(strings.TrimSpace(values["longitude"]), 64)
	accuracy, accuracyErr := strconv.ParseFloat(defaultString(values["horizontal_accuracy"], "0"), 64)
	if latErr != nil || longErr != nil || accuracyErr != nil || latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180 ||
		accuracy < 0 || accuracy > botAPIMaxHorizontalAccuracy {
		writeAPIError(w, http.StatusBadRequest, "MEDIA_INVALID")
		return
	}
	geo := domain.MessageGeoPoint{Lat: latitude, Long: longitude, AccuracyRadius: int(accuracy)}
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindGeo, Geo: &geo}
	if venue {
		if strings.TrimSpace(values["title"]) == "" || strings.TrimSpace(values["address"]) == "" {
			writeAPIError(w, http.StatusBadRequest, "MEDIA_INVALID")
			return
		}
		provider, venueID, venueType := "", "", ""
		if values["foursquare_id"] != "" || values["foursquare_type"] != "" {
			provider, venueID, venueType = "foursquare", values["foursquare_id"], values["foursquare_type"]
		} else if values["google_place_id"] != "" || values["google_place_type"] != "" {
			provider, venueID, venueType = "gplaces", values["google_place_id"], values["google_place_type"]
		}
		media = &domain.MessageMedia{Kind: domain.MessageMediaKindVenue, Venue: &domain.MessageVenue{
			Geo: geo, Title: values["title"], Address: values["address"], Provider: provider, VenueID: venueID, VenueType: venueType,
		}}
	} else if period := apiInt(values["live_period"], 0); period != 0 {
		heading := apiInt(values["heading"], 0)
		radius := apiInt(values["proximity_alert_radius"], 0)
		if (period != botAPIForeverLivePeriod && (period < botAPIMinLivePeriod || period > botAPIMaxLivePeriod)) ||
			heading < 0 || heading > botAPIMaxHeading || radius < 0 || radius > botAPIMaxProximityRadius {
			writeAPIError(w, http.StatusBadRequest, "MEDIA_INVALID")
			return
		}
		media = &domain.MessageMedia{Kind: domain.MessageMediaKindGeoLive, GeoLive: &domain.MessageGeoLive{
			Geo: geo, Period: period, Heading: heading, ProximityNotificationRadius: radius,
		}}
	}
	h.sendDirectMedia(w, r, botID, chatID, values, "location", media)
}

// sendDirectMedia sends media the request itself describes (no file): to one
// receiver when the request is ephemeral, otherwise as an ordinary message.
func (h *handler) sendDirectMedia(w http.ResponseWriter, r *http.Request, botID, chatID int64, values map[string]string, ephemeralKind string, media *domain.MessageMedia) {
	target, isEphemeral, err := parseEphemeralSendTarget(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isEphemeral {
		if media.Kind == domain.MessageMediaKindGeoLive {
			writeAPIError(w, http.StatusBadRequest, "MEDIA_INVALID")
			return
		}
		markup, _, err := optionalInlineReplyMarkup(values)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		gateway, ok := h.gateway.(EphemeralGatewayService)
		if !ok {
			writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
			return
		}
		message, err := gateway.BotAPISendEphemeral(r.Context(), domain.BotAPIEphemeralSendInput{
			BotUserID: botID, ChatID: chatID, ReceiverUserID: target.receiverUserID,
			CallbackQueryID: target.callbackQueryID, ReplyToEphemeralID: target.replyToEphemeralID, TopMessageID: target.topMessageID,
			Kind: ephemeralKind, ReplyMarkup: markup, DirectMedia: media,
		})
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
			return
		}
		h.writeEphemeralMessage(w, r, botID, message)
		return
	}
	var markup *domain.MessageReplyMarkup
	if raw := strings.TrimSpace(values["reply_markup"]); raw != "" {
		markup, err = replyMarkupFromAPI(json.RawMessage(raw))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	msg, err := h.gateway.BotAPISendMedia(r.Context(), botID, chatID, domain.BotAPISendMediaInput{Kind: ephemeralKind, DirectMedia: media}, markup, opts)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

// writeSentMessage answers a send method with the Message the bot sent.
func (h *handler) writeSentMessage(w http.ResponseWriter, r *http.Request, botID int64, msg domain.Message) {
	users := []domain.User(nil)
	if self, err := h.gateway.BotAPISelf(r.Context(), botID); err == nil && self.ID != 0 {
		users = append(users, self)
	}
	h.writeAPIMessage(w, r, botID, msg, users)
}
