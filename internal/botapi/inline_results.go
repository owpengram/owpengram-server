package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// wave2-updates: answerInlineQuery and every InlineQueryResult type. The
// same parser serves answerWebAppQuery and savePreparedInlineMessage.

// InlineQueryService is implemented by the gateway (rpc.Router). Cached
// results name their media by file_id; the gateway resolves them and checks
// the result the way messages.setInlineBotResults does.
type InlineQueryService interface {
	BotAPIAnswerInlineQuery(ctx context.Context, botID int64, answer domain.BotAPIInlineAnswer) error
	BotAPIResolveInlineResult(ctx context.Context, botID int64, result domain.BotAPIInlineResult) (domain.BotInlineResult, error)
}

const (
	botAPIInlineDefaultCacheTime = 300
	botAPIInlineMaxCacheTime     = 86400
)

type apiInlineQueryResult struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`

	ThumbnailURL      string `json:"thumbnail_url"`
	ThumbURL          string `json:"thumb_url"` // before Bot API 6.6
	ThumbnailMimeType string `json:"thumbnail_mime_type"`
	ThumbnailWidth    int    `json:"thumbnail_width"`
	ThumbnailHeight   int    `json:"thumbnail_height"`

	Caption               string             `json:"caption"`
	ParseMode             string             `json:"parse_mode"`
	CaptionEntities       []apiMessageEntity `json:"caption_entities"`
	ShowCaptionAboveMedia bool               `json:"show_caption_above_media"`
	ReplyMarkup           json.RawMessage    `json:"reply_markup"`
	InputMessageContent   json.RawMessage    `json:"input_message_content"`

	PhotoURL    string `json:"photo_url"`
	PhotoWidth  int    `json:"photo_width"`
	PhotoHeight int    `json:"photo_height"`
	PhotoFileID string `json:"photo_file_id"`

	GifURL      string `json:"gif_url"`
	GifWidth    int    `json:"gif_width"`
	GifHeight   int    `json:"gif_height"`
	GifDuration int    `json:"gif_duration"`
	GifFileID   string `json:"gif_file_id"`

	Mpeg4URL      string `json:"mpeg4_url"`
	Mpeg4Width    int    `json:"mpeg4_width"`
	Mpeg4Height   int    `json:"mpeg4_height"`
	Mpeg4Duration int    `json:"mpeg4_duration"`
	Mpeg4FileID   string `json:"mpeg4_file_id"`

	VideoURL      string `json:"video_url"`
	MimeType      string `json:"mime_type"`
	VideoWidth    int    `json:"video_width"`
	VideoHeight   int    `json:"video_height"`
	VideoDuration int    `json:"video_duration"`
	VideoFileID   string `json:"video_file_id"`

	AudioURL      string `json:"audio_url"`
	Performer     string `json:"performer"`
	AudioDuration int    `json:"audio_duration"`
	AudioFileID   string `json:"audio_file_id"`

	VoiceURL      string `json:"voice_url"`
	VoiceDuration int    `json:"voice_duration"`
	VoiceFileID   string `json:"voice_file_id"`

	DocumentURL    string `json:"document_url"`
	DocumentFileID string `json:"document_file_id"`

	StickerFileID string `json:"sticker_file_id"`

	Latitude           *float64 `json:"latitude"`
	Longitude          *float64 `json:"longitude"`
	HorizontalAccuracy float64  `json:"horizontal_accuracy"`
	LivePeriod         int      `json:"live_period"`

	Address         string `json:"address"`
	FoursquareID    string `json:"foursquare_id"`
	FoursquareType  string `json:"foursquare_type"`
	GooglePlaceID   string `json:"google_place_id"`
	GooglePlaceType string `json:"google_place_type"`

	PhoneNumber string `json:"phone_number"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	Vcard       string `json:"vcard"`

	GameShortName string `json:"game_short_name"`
}

type apiInputMessageContent struct {
	MessageText           string             `json:"message_text"`
	ParseMode             string             `json:"parse_mode"`
	Entities              []apiMessageEntity `json:"entities"`
	DisableWebPagePreview bool               `json:"disable_web_page_preview"`
	LinkPreviewOptions    struct {
		IsDisabled bool `json:"is_disabled"`
	} `json:"link_preview_options"`

	Latitude           *float64 `json:"latitude"`
	Longitude          *float64 `json:"longitude"`
	HorizontalAccuracy float64  `json:"horizontal_accuracy"`

	Title           string `json:"title"`
	Address         string `json:"address"`
	FoursquareID    string `json:"foursquare_id"`
	FoursquareType  string `json:"foursquare_type"`
	GooglePlaceID   string `json:"google_place_id"`
	GooglePlaceType string `json:"google_place_type"`

	PhoneNumber string `json:"phone_number"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	Vcard       string `json:"vcard"`

	Payload  string          `json:"payload"`
	Currency string          `json:"currency"`
	Prices   json.RawMessage `json:"prices"`
}

type apiInlineQueryResultsButton struct {
	Text   string `json:"text"`
	WebApp *struct {
		URL string `json:"url"`
	} `json:"web_app"`
	StartParameter string `json:"start_parameter"`
}

// inlineQueryResultFromAPI parses one InlineQueryResult.
func inlineQueryResultFromAPI(raw json.RawMessage) (domain.BotAPIInlineResult, error) {
	var in apiInlineQueryResult
	if len(raw) == 0 || isJSONNull(raw) || json.Unmarshal(raw, &in) != nil {
		return domain.BotAPIInlineResult{}, errors.New("RESULT_TYPE_INVALID")
	}
	if in.ID == "" {
		return domain.BotAPIInlineResult{}, errors.New("RESULT_ID_EMPTY")
	}
	if len(in.ID) > domain.MaxBotInlineResultIDLen || !utf8.ValidString(in.ID) {
		return domain.BotAPIInlineResult{}, errors.New("RESULT_ID_INVALID")
	}
	markup, err := inlineReplyMarkupFromAPI(in.ReplyMarkup)
	if err != nil {
		return domain.BotAPIInlineResult{}, err
	}
	out := domain.BotAPIInlineResult{Result: domain.BotInlineResult{
		ID: in.ID, Title: in.Title, Description: in.Description, ReplyMarkup: markup,
	}}
	result := &out.Result
	if thumbURL := firstNonEmpty(in.ThumbnailURL, in.ThumbURL); thumbURL != "" {
		mime := in.ThumbnailMimeType
		if mime == "" {
			mime = "image/jpeg"
		}
		if result.Thumb, err = inlineWebDocumentFromAPI(thumbURL, mime, imageSizeAttrs(in.ThumbnailWidth, in.ThumbnailHeight)); err != nil {
			return domain.BotAPIInlineResult{}, err
		}
	}
	captioned := true
	switch strings.ToLower(in.Type) {
	case "article":
		result.Type = "article"
		captioned = false
		if in.URL != "" {
			if !validBotAPIHTTPSURL(in.URL) {
				return domain.BotAPIInlineResult{}, errors.New("BUTTON_URL_INVALID")
			}
			result.URL = in.URL
		}
		if len(in.InputMessageContent) == 0 || isJSONNull(in.InputMessageContent) {
			return domain.BotAPIInlineResult{}, errors.New("MESSAGE_EMPTY")
		}
	case "photo":
		result.Type = "photo"
		err = inlineMediaSource(&out, in.PhotoFileID, in.PhotoURL, "image/jpeg", imageSizeAttrs(in.PhotoWidth, in.PhotoHeight))
	case "gif":
		result.Type = "gif"
		err = inlineMediaSource(&out, in.GifFileID, in.GifURL, "image/gif", imageSizeAttrs(in.GifWidth, in.GifHeight))
	case "mpeg4_gif":
		result.Type = "gif"
		attrs := []domain.DocumentAttribute{{Kind: domain.DocAttrAnimated},
			{Kind: domain.DocAttrVideo, W: in.Mpeg4Width, H: in.Mpeg4Height, Duration: float64(in.Mpeg4Duration)}}
		err = inlineMediaSource(&out, in.Mpeg4FileID, in.Mpeg4URL, "video/mp4", attrs)
	case "video":
		result.Type = "video"
		mime := strings.ToLower(strings.TrimSpace(in.MimeType))
		if in.VideoFileID == "" && mime != "video/mp4" && mime != "text/html" {
			return domain.BotAPIInlineResult{}, errors.New("MEDIA_INVALID")
		}
		attrs := []domain.DocumentAttribute{{Kind: domain.DocAttrVideo, W: in.VideoWidth, H: in.VideoHeight, Duration: float64(in.VideoDuration)}}
		err = inlineMediaSource(&out, in.VideoFileID, in.VideoURL, mime, attrs)
		// An embedded (text/html) video is shown, never uploaded: Telegram
		// requires input_message_content for it.
		if err == nil && mime == "text/html" && (len(in.InputMessageContent) == 0 || isJSONNull(in.InputMessageContent)) {
			return domain.BotAPIInlineResult{}, errors.New("MESSAGE_EMPTY")
		}
	case "audio":
		result.Type = "audio"
		attrs := []domain.DocumentAttribute{{Kind: domain.DocAttrAudio, Title: in.Title, Performer: in.Performer, AudioDuration: in.AudioDuration}}
		err = inlineMediaSource(&out, in.AudioFileID, in.AudioURL, "audio/mpeg", attrs)
	case "voice":
		result.Type = "voice"
		attrs := []domain.DocumentAttribute{{Kind: domain.DocAttrAudio, Voice: true, AudioDuration: in.VoiceDuration}}
		err = inlineMediaSource(&out, in.VoiceFileID, in.VoiceURL, "audio/ogg", attrs)
	case "document":
		result.Type = "file"
		mime := strings.ToLower(strings.TrimSpace(in.MimeType))
		if in.DocumentFileID == "" && mime != "application/pdf" && mime != "application/zip" {
			return domain.BotAPIInlineResult{}, errors.New("MEDIA_INVALID")
		}
		var attrs []domain.DocumentAttribute
		if name := inlineURLFileName(in.DocumentURL); name != "" {
			attrs = append(attrs, domain.DocumentAttribute{Kind: domain.DocAttrFilename, FileName: name})
		}
		err = inlineMediaSource(&out, in.DocumentFileID, in.DocumentURL, mime, attrs)
	case "sticker":
		result.Type = "sticker"
		if in.StickerFileID == "" {
			return domain.BotAPIInlineResult{}, errors.New("FILE_ID_INVALID")
		}
		err = inlineMediaSource(&out, in.StickerFileID, "", "", nil)
	case "location":
		result.Type = "geo"
		captioned = false
		geo, gerr := inlineGeoFromAPI(in.Latitude, in.Longitude, in.HorizontalAccuracy)
		if gerr != nil {
			return domain.BotAPIInlineResult{}, gerr
		}
		result.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindGeo, Geo: geo}
	case "venue":
		result.Type = "venue"
		captioned = false
		venue, verr := inlineVenueFromAPI(in.Latitude, in.Longitude, in.Title, in.Address, in.FoursquareID, in.FoursquareType, in.GooglePlaceID, in.GooglePlaceType)
		if verr != nil {
			return domain.BotAPIInlineResult{}, verr
		}
		result.Media = venue
	case "contact":
		result.Type = "contact"
		captioned = false
		if strings.TrimSpace(in.PhoneNumber) == "" || strings.TrimSpace(in.FirstName) == "" {
			return domain.BotAPIInlineResult{}, errors.New("MEDIA_EMPTY")
		}
		result.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindContact, Contact: &domain.MessageContact{
			PhoneNumber: in.PhoneNumber, FirstName: in.FirstName, LastName: in.LastName, Vcard: in.Vcard,
		}}
		if result.Title == "" {
			result.Title = strings.TrimSpace(in.FirstName + " " + in.LastName)
		}
	case "game": // wave3-games: the gateway fills the game from the short name
		if !domain.ValidBotGameShortName(in.GameShortName) {
			return domain.BotAPIInlineResult{}, errors.New("GAME_SHORT_NAME_INVALID")
		}
		result.Type = "game"
		result.Media = &domain.MessageMedia{Kind: domain.MessageMediaKindGame, Game: &domain.MessageGame{ShortName: in.GameShortName}}
		return out, nil
	default:
		return domain.BotAPIInlineResult{}, errors.New("RESULT_TYPE_INVALID")
	}
	if err != nil {
		return domain.BotAPIInlineResult{}, err
	}
	if captioned {
		caption, entities, err := botAPIFormattedText(in.Caption, in.ParseMode, in.CaptionEntities, domain.BotCaptionLengthLimit(), false)
		if err != nil {
			return domain.BotAPIInlineResult{}, err
		}
		result.Message, result.Entities = caption, entities
		if in.ShowCaptionAboveMedia && result.Media != nil {
			result.Media.InvertMedia = true
		}
	}
	if len(in.InputMessageContent) > 0 && !isJSONNull(in.InputMessageContent) {
		if err := applyInputMessageContent(&out, in.InputMessageContent); err != nil {
			return domain.BotAPIInlineResult{}, err
		}
	}
	return out, nil
}

// inlineMediaSource fills a media result from a file_id (cached result) or a
// URL (fetched when the user sends it).
func inlineMediaSource(out *domain.BotAPIInlineResult, fileID, rawURL, mime string, attrs []domain.DocumentAttribute) error {
	if fileID != "" {
		key, ok := decodeBotAPIFileID(fileID)
		if !ok {
			return errors.New("FILE_ID_INVALID")
		}
		out.LocationKey = key
		return nil
	}
	content, err := inlineWebDocumentFromAPI(rawURL, mime, attrs)
	if err != nil {
		return err
	}
	out.Result.Content = content
	out.Result.MediaAuto = true
	if out.Result.Thumb == nil && strings.HasPrefix(mime, "image/") {
		thumb := *content
		out.Result.Thumb = &thumb
	}
	return nil
}

func inlineWebDocumentFromAPI(rawURL, mime string, attrs []domain.DocumentAttribute) (*domain.BotInlineWebDocument, error) {
	if !validBotAPIHTTPSURL(rawURL) {
		return nil, errors.New("WEBDOCUMENT_URL_INVALID")
	}
	if mime == "" || len(mime) > domain.MaxBotInlineWebMimeLen || !strings.Contains(mime, "/") {
		return nil, errors.New("WEBDOCUMENT_MIME_INVALID")
	}
	// The size is unknown until the file is fetched (TDLib sends 0 too).
	return &domain.BotInlineWebDocument{URL: rawURL, MimeType: mime, Attributes: attrs}, nil
}

func imageSizeAttrs(w, h int) []domain.DocumentAttribute {
	if w <= 0 || h <= 0 {
		return nil
	}
	return []domain.DocumentAttribute{{Kind: domain.DocAttrImageSize, W: w, H: h}}
}

func inlineURLFileName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	name := path.Base(u.Path)
	if name == "." || name == "/" {
		return ""
	}
	return name
}

func inlineGeoFromAPI(lat, long *float64, accuracy float64) (*domain.MessageGeoPoint, error) {
	if lat == nil || long == nil || math.IsNaN(*lat) || math.IsNaN(*long) ||
		*lat < -90 || *lat > 90 || *long < -180 || *long > 180 {
		return nil, errors.New("MEDIA_INVALID")
	}
	geo := &domain.MessageGeoPoint{Lat: *lat, Long: *long}
	if accuracy > 0 {
		geo.AccuracyRadius = int(math.Min(math.Ceil(accuracy), 1500))
	}
	return geo, nil
}

func inlineVenueFromAPI(lat, long *float64, title, address, fsID, fsType, gID, gType string) (*domain.MessageMedia, error) {
	geo, err := inlineGeoFromAPI(lat, long, 0)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("MEDIA_EMPTY")
	}
	venue := &domain.MessageVenue{Geo: *geo, Title: title, Address: address}
	switch {
	case fsID != "":
		venue.Provider, venue.VenueID, venue.VenueType = "foursquare", fsID, fsType
	case gID != "":
		venue.Provider, venue.VenueID, venue.VenueType = "gplaces", gID, gType
	}
	return &domain.MessageMedia{Kind: domain.MessageMediaKindVenue, Venue: venue}, nil
}

// applyInputMessageContent replaces what is sent with input_message_content.
// A text replaces the media; a cached media cannot be shown next to a text
// message by the client, so such a result becomes an article.
func applyInputMessageContent(out *domain.BotAPIInlineResult, raw json.RawMessage) error {
	var content apiInputMessageContent
	if json.Unmarshal(raw, &content) != nil {
		return errors.New("MESSAGE_EMPTY")
	}
	result := &out.Result
	switch {
	case content.MessageText != "":
		message, entities, err := botAPIFormattedText(content.MessageText, content.ParseMode, content.Entities, domain.MaxMessageTextLength, true)
		if err != nil {
			return err
		}
		result.Message, result.Entities = message, entities
		result.NoWebpage = content.DisableWebPagePreview || content.LinkPreviewOptions.IsDisabled
		result.MediaAuto, result.Media = false, nil
		if out.LocationKey != "" {
			out.LocationKey = ""
			result.Type = "article"
		}
	case content.Payload != "" || content.Currency != "" || len(content.Prices) > 0:
		// Inline invoices need the payment flow this server does not have.
		return errors.New("INLINE_INVOICE_UNSUPPORTED")
	case content.PhoneNumber != "":
		if strings.TrimSpace(content.FirstName) == "" {
			return errors.New("MEDIA_EMPTY")
		}
		inlineReplaceWithMedia(out, "contact", &domain.MessageMedia{Kind: domain.MessageMediaKindContact, Contact: &domain.MessageContact{
			PhoneNumber: content.PhoneNumber, FirstName: content.FirstName, LastName: content.LastName, Vcard: content.Vcard,
		}})
	case content.Latitude != nil && content.Longitude != nil && content.Title != "":
		venue, err := inlineVenueFromAPI(content.Latitude, content.Longitude, content.Title, content.Address,
			content.FoursquareID, content.FoursquareType, content.GooglePlaceID, content.GooglePlaceType)
		if err != nil {
			return err
		}
		inlineReplaceWithMedia(out, "venue", venue)
	case content.Latitude != nil || content.Longitude != nil:
		geo, err := inlineGeoFromAPI(content.Latitude, content.Longitude, content.HorizontalAccuracy)
		if err != nil {
			return err
		}
		inlineReplaceWithMedia(out, "geo", &domain.MessageMedia{Kind: domain.MessageMediaKindGeo, Geo: geo})
	default:
		return errors.New("MESSAGE_EMPTY")
	}
	return nil
}

func inlineReplaceWithMedia(out *domain.BotAPIInlineResult, resultType string, media *domain.MessageMedia) {
	out.LocationKey = ""
	out.Result.Type = resultType
	out.Result.Media = media
	out.Result.MediaAuto = false
	out.Result.Content = nil
	out.Result.Message, out.Result.Entities = "", nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// inlineAnswerFromAPI parses the answerInlineQuery parameters.
func inlineAnswerFromAPI(values map[string]string) (domain.BotAPIInlineAnswer, error) {
	queryID, err := strconv.ParseInt(strings.TrimSpace(values["inline_query_id"]), 10, 64)
	if err != nil || queryID == 0 {
		return domain.BotAPIInlineAnswer{}, errors.New("QUERY_ID_INVALID")
	}
	answer := domain.BotAPIInlineAnswer{QueryID: queryID, CacheTime: botAPIInlineDefaultCacheTime}
	var raws []json.RawMessage
	if text := strings.TrimSpace(values["results"]); text != "" {
		if json.Unmarshal([]byte(text), &raws) != nil {
			return domain.BotAPIInlineAnswer{}, errors.New("RESULTS_INVALID")
		}
	}
	if len(raws) > domain.MaxBotInlineResults {
		return domain.BotAPIInlineAnswer{}, errors.New("RESULTS_TOO_MUCH")
	}
	gallery := len(raws) > 0
	seen := make(map[string]struct{}, len(raws))
	for _, raw := range raws {
		item, err := inlineQueryResultFromAPI(raw)
		if err != nil {
			return domain.BotAPIInlineAnswer{}, err
		}
		if _, dup := seen[item.Result.ID]; dup {
			return domain.BotAPIInlineAnswer{}, errors.New("RESULT_ID_DUPLICATE")
		}
		seen[item.Result.ID] = struct{}{}
		switch item.Result.Type {
		case "photo", "gif", "sticker":
		default:
			gallery = false
		}
		answer.Results = append(answer.Results, item)
	}
	answer.Gallery = gallery
	if raw := strings.TrimSpace(values["cache_time"]); raw != "" {
		cacheTime, err := strconv.Atoi(raw)
		if err != nil {
			return domain.BotAPIInlineAnswer{}, errors.New("CACHE_TIME_INVALID")
		}
		answer.CacheTime = min(max(cacheTime, 0), botAPIInlineMaxCacheTime)
	}
	answer.IsPersonal = apiBool(values["is_personal"])
	answer.NextOffset = values["next_offset"]
	if len(answer.NextOffset) > domain.MaxBotInlineNextOffsetLen {
		return domain.BotAPIInlineAnswer{}, errors.New("NEXT_OFFSET_INVALID")
	}
	button := apiInlineQueryResultsButton{
		Text: values["switch_pm_text"], StartParameter: values["switch_pm_parameter"],
	}
	if raw := strings.TrimSpace(values["button"]); raw != "" && raw != "null" {
		button = apiInlineQueryResultsButton{}
		if json.Unmarshal([]byte(raw), &button) != nil {
			return domain.BotAPIInlineAnswer{}, errors.New("BUTTON_INVALID")
		}
	}
	if button.Text != "" || button.StartParameter != "" || button.WebApp != nil {
		if strings.TrimSpace(button.Text) == "" || utf8.RuneCountInString(button.Text) > domain.MaxBotInlineSwitchTextLen {
			return domain.BotAPIInlineAnswer{}, errors.New("BUTTON_INVALID")
		}
		switch {
		case button.WebApp != nil:
			if !validBotAPIHTTPSURL(button.WebApp.URL) {
				return domain.BotAPIInlineAnswer{}, errors.New("BUTTON_URL_INVALID")
			}
			answer.SwitchWeb = &domain.BotInlineSwitchWebView{Text: button.Text, URL: button.WebApp.URL}
		case button.StartParameter != "":
			answer.SwitchPM = &domain.BotInlineSwitchPM{Text: button.Text, StartParam: button.StartParameter}
		default:
			return domain.BotAPIInlineAnswer{}, errors.New("START_PARAM_EMPTY")
		}
	}
	return answer, nil
}

func (h *handler) answerInlineQuery(w http.ResponseWriter, r *http.Request, botID int64) {
	service, ok := h.gateway.(InlineQueryService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "BLOCKED_INLINE_QUERY_SERVICE_MISSING")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	answer, err := inlineAnswerFromAPI(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := service.BotAPIAnswerInlineQuery(r.Context(), botID, answer); err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	writeAPIOK(w, true)
}

// inlineResultForWebApp parses the single result of answerWebAppQuery or
// savePreparedInlineMessage and resolves it through the gateway.
func (h *handler) inlineResultForWebApp(r *http.Request, botID int64, raw string) (domain.BotInlineResult, error) {
	if strings.TrimSpace(raw) == "" {
		return domain.BotInlineResult{}, errors.New("RESULT_ID_INVALID")
	}
	parsed, err := inlineQueryResultFromAPI(json.RawMessage(raw))
	if err != nil {
		return domain.BotInlineResult{}, err
	}
	if parsed.Result.Type == "game" { // wave3-games: games are inline query results only
		return domain.BotInlineResult{}, errors.New("RESULT_TYPE_INVALID")
	}
	if service, ok := h.gateway.(InlineQueryService); ok {
		result, err := service.BotAPIResolveInlineResult(r.Context(), botID, parsed)
		if err != nil {
			return domain.BotInlineResult{}, errors.New(apiErrorDescription(err))
		}
		return result, nil
	}
	if parsed.LocationKey != "" {
		return domain.BotInlineResult{}, errors.New("FILE_ID_INVALID")
	}
	return parsed.Result, nil
}
