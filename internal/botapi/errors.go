package botapi

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Telegram-compatible error responses.
//
// Every handler reports an error as writeAPIError(w, status, marker), where
// marker is one of our internal codes (CHAT_ID_INVALID, MESSAGE_NOT_MODIFIED,
// ...), an MTProto error string, or an already human-readable text. The
// response is then built here, in one place, the way telegram-bot-api's
// Client::fail_query_with_error does it (tdlib/telegram-bot-api Client.cpp):
//
//   - the code is one of 400/401/403/404/409/413/429/500 (never 501),
//   - the description is always "<Prefix>: <text>" where the prefix is
//     "Bad Request", "Unauthorized", "Forbidden", "Not Found", "Conflict",
//     "Too Many Requests" or "Internal Server Error",
//   - well-known codes are replaced by Telegram's own texts (apiErrorTexts),
//   - any other upper-case marker is passed through as is
//     ("Bad Request: BUTTON_DATA_INVALID"), as Telegram does with MTProto
//     errors it has no text for,
//   - a human text gets its first letter lower-cased ("Can't parse entities:
//     ..." -> "Bad Request: can't parse entities: ..."),
//   - FLOOD_WAIT_N / SLOWMODE_WAIT_N / RETRY_AFTER_N become
//     429 "Too Many Requests: retry after N" with parameters.retry_after, and
//     MIGRATE_TO_CHAT_ID_<id> becomes parameters.migrate_to_chat_id.
//
// To add a code: put it in apiErrorTexts (or apiMethodErrorTexts when the
// text depends on the method, like "message to edit not found" vs "message to
// delete not found"). Code 0 keeps the status the handler passed; a non-zero
// code overrides it (USER_IS_BLOCKED is reported by the gateway as a plain
// error but must reach the bot as 403). A text that already starts with its
// prefix ("Forbidden: ...") is used verbatim.

type apiErrorText struct {
	code int
	text string
}

// apiErrorTexts maps a marker to Telegram's description. Texts are without the
// prefix unless they need to be verbatim.
var apiErrorTexts = map[string]apiErrorText{
	// Transport and authorization.
	"ACCESS_TOKEN_INVALID":  {401, ""},
	"BOT_BANNED":            {401, ""},
	"METHOD_NOT_FOUND":      {404, "method not found"},
	"BAD_REQUEST":           {400, "invalid request parameters"},
	"INTERNAL_SERVER_ERROR": {500, "internal error"},
	"FILE_NOT_FOUND":        {404, ""},

	// Texts copied from Client::fail_query_with_error.
	"MESSAGE_NOT_MODIFIED":     {0, "message is not modified: specified new message content and reply markup are exactly the same as a current content and reply markup of the message"},
	"WC_CONVERT_URL_INVALID":   {0, "Wrong HTTP URL specified"},
	"EXTERNAL_URL_INVALID":     {0, "Wrong HTTP URL specified"},
	"WEBPAGE_CURL_FAILED":      {0, "Failed to get HTTP URL content"},
	"WEBPAGE_MEDIA_EMPTY":      {0, "Wrong type of the web page content"},
	"MEDIA_GROUPED_INVALID":    {0, "Can't use the media of the specified type in the album"},
	"REPLY_MARKUP_TOO_LONG":    {0, "reply markup is too long"},
	"INPUT_USER_DEACTIVATED":   {403, "Forbidden: user is deactivated"},
	"USER_IS_BLOCKED":          {403, "bot was blocked by the user"},
	"USER_ADMIN_INVALID":       {400, "user is an administrator of the chat"},
	"CHAT_ABOUT_NOT_MODIFIED":  {0, "chat description is not modified"},
	"PACK_SHORT_NAME_INVALID":  {0, "invalid sticker set name is specified"},
	"PACK_SHORT_NAME_OCCUPIED": {0, "sticker set name is already occupied"},
	"STICKER_EMOJI_INVALID":    {0, "invalid sticker emojis"},
	"QUERY_ID_INVALID":         {0, "query is too old and response timeout expired or query ID is invalid"},
	"MESSAGE_DELETE_FORBIDDEN": {0, "message can't be deleted"},
	"MESSAGE_IDS_INVALID":      {0, "message identifiers are invalid"},
	"STARGIFT_SLUG_INVALID":    {0, "gift not found"},

	// Forbidden texts the Bot API (TDLib) uses for chats the bot cannot write to.
	"USER_DEACTIVATED":             {403, "Forbidden: user is deactivated"},
	"BOT_CANT_INITIATE":            {403, "bot can't initiate conversation with a user"},
	"USER_IS_BOT":                  {403, "bot can't send messages to bots"},
	"BOT_CANT_SEND_TO_BOTS":        {403, "bot can't send messages to bots"},
	"BOT_KICKED_FROM_GROUP":        {403, "bot was kicked from the group chat"},
	"BOT_KICKED_FROM_SUPERGROUP":   {403, "bot was kicked from the supergroup chat"},
	"BOT_KICKED_FROM_CHANNEL":      {403, "bot was kicked from the channel chat"},
	"BOT_NOT_MEMBER_OF_GROUP":      {403, "bot is not a member of the group chat"},
	"BOT_NOT_MEMBER_OF_SUPERGROUP": {403, "bot is not a member of the supergroup chat"},
	"BOT_NOT_MEMBER_OF_CHANNEL":    {403, "bot is not a member of the channel chat"},

	// Our own codes, mapped to the text TDLib gives for the same situation.
	"CHAT_ID_INVALID":           {0, "chat not found"},
	"PEER_ID_INVALID":           {0, "chat not found"},
	"CHANNEL_INVALID":           {0, "chat not found"},
	"CHAT_NOT_FOUND":            {0, "chat not found"},
	"USER_NOT_FOUND":            {0, "user not found"},
	"USER_ID_INVALID":           {0, "invalid user_id specified"},
	"MESSAGE_EMPTY":             {0, "message text is empty"},
	"MESSAGE_TOO_LONG":          {0, "message is too long"},
	"MEDIA_CAPTION_TOO_LONG":    {0, "message caption is too long"},
	"MESSAGE_ID_INVALID":        {0, "message not found"},
	"MESSAGE_NOT_FOUND":         {0, "message not found"},
	"MESSAGE_EDIT_TIME_EXPIRED": {0, "message can't be edited"},
	"MESSAGE_AUTHOR_REQUIRED":   {0, "message can't be edited"},
	"REPLY_MESSAGE_ID_INVALID":  {0, "message to be replied not found"},
	"REPLY_MESSAGE_NOT_FOUND":   {0, "message to be replied not found"},
	"FILE_ID_INVALID":           {0, "wrong file identifier/HTTP URL specified"},
	"FILE_TOO_BIG":              {413, ""},
	"CHAT_WRITE_FORBIDDEN":      {0, "have no rights to send a message"},
	"ACTION_INVALID":            {0, "wrong parameter action in request"},
	"OFFSET_INVALID":            {0, "invalid offset specified"},
	"WEBHOOK_URL_INVALID":       {0, "invalid webhook URL specified"},
	"SECRET_TOKEN_INVALID":      {0, "secret token contains illegal characters"},
	"SECRET_TOKEN_TOO_LONG":     {0, "secret token is too long"},
	"IP_ADDRESS_INVALID":        {0, "invalid IP address specified"},
	"CERTIFICATE_INVALID":       {0, "bad webhook: can't parse the certificate"},
	"CERTIFICATE_TOO_BIG":       {0, "certificate size is too big"},

	// wave2-msgs: forward/copy, albums, polls, live locations, reactions.
	"CHAT_FORWARDS_RESTRICTED":          {0, "message can't be forwarded"},
	"MESSAGE_COPY_FORBIDDEN":            {0, "message can't be copied"},
	"MEDIA_GROUP_INVALID":               {0, "can't parse media JSON object"},
	"MEDIA_GROUP_SIZE_INVALID":          {0, "media must include 2-10 items"},
	"MESSAGE_POLL_CLOSED":               {0, "poll has already been closed"},
	"BROADCAST_PUBLIC_VOTERS_FORBIDDEN": {0, "non-anonymous polls can't be sent to channel chats"},
	"MEDIA_PREV_INVALID":                {0, "message can't be edited"},
	"POLL_QUESTION_INVALID":             {0, "poll question must be non-empty"},
	"POLL_OPTIONS_INVALID":              {0, "can't parse options JSON object"},
	"POLL_ANSWERS_INVALID":              {0, "poll must have 2-12 options"},
	"POLL_OPTION_INVALID":               {0, "poll options must be non-empty"},
	"POLL_TYPE_INVALID":                 {0, "unsupported poll type specified"},
	"POLL_CORRECT_OPTION_INVALID":       {0, "wrong correct option ID specified"},
	"POLL_OPEN_PERIOD_INVALID":          {0, "wrong open period specified"},

	// wave3-games: TDLib's text for a game sent to a channel.
	"CHAT_SEND_GAME_FORBIDDEN": {400, "games can't be sent to channel chats"},
}

// apiMethodErrorTexts overrides apiErrorTexts for one marker on a group of
// methods. The key is the lower-case method name or a prefix ending in '*'.
var apiMethodErrorTexts = map[string]map[string]apiErrorText{
	"MESSAGE_ID_INVALID": {
		"editmessage*":            {0, "message to edit not found"},
		"deletemessage":           {0, "message to delete not found"},
		"stopmessagelivelocation": {0, "message to edit not found"},
		"stoppoll":                {0, "message with poll to stop not found"},
		"forwardmessage":          {0, "message to forward not found"},
		"copymessage":             {0, "message to copy not found"},
		"forwardmessages":         {0, "messages to forward not found"},
		"copymessages":            {0, "messages to copy not found"},
		"setmessagereaction":      {0, "message to react not found"},
		"pinchatmessage":          {0, "message to pin not found"},
	},
	"CHAT_FORWARDS_RESTRICTED": {
		"copymessage*": {0, "message can't be copied"},
	},
	"MESSAGE_AUTHOR_REQUIRED": {
		"stoppoll": {0, "poll can't be stopped"},
	},
	"MESSAGE_NOT_FOUND": {
		"editmessage*":  {0, "message to edit not found"},
		"deletemessage": {0, "message to delete not found"},
	},
	"FILE_ID_INVALID": {
		"getfile": {0, "wrong file_id or the file is temporarily unavailable"},
	},
	"FILE_TOO_BIG": {
		"getfile": {400, "file is too big"},
	},
}

// Telegram's 409 texts (Client.cpp process_get_updates_query, abort_long_poll).
const (
	apiConflictWebhookActive       = "Conflict: can't use getUpdates method while webhook is active; use deleteWebhook to delete the webhook first"
	apiConflictOtherGetUpdates     = "Conflict: terminated by other getUpdates request; make sure that only one bot instance is running"
	apiConflictTerminatedBySetHook = "Conflict: terminated by setWebhook request"
	apiConflictOtherSetWebhook     = "Conflict: terminated by other setWebhook"
)

var (
	apiRetryAfterPattern = regexp.MustCompile(`(?:FLOOD_WAIT|FLOOD_PREMIUM_WAIT|SLOWMODE_WAIT|RETRY_AFTER)_(\d+)`)
	apiMigratePattern    = regexp.MustCompile(`MIGRATE_TO_CHAT_ID_(-?\d+)`)
	apiMarkerPattern     = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

// apiErrorResponse is the error body of a Bot API response.
type apiErrorResponse struct {
	Code            int
	Description     string
	RetryAfter      int
	MigrateToChatID int64
}

func (e apiErrorResponse) body() map[string]any {
	body := map[string]any{"ok": false, "error_code": e.Code, "description": e.Description}
	if e.RetryAfter > 0 || e.MigrateToChatID != 0 {
		params := map[string]any{}
		if e.RetryAfter > 0 {
			params["retry_after"] = e.RetryAfter
		}
		if e.MigrateToChatID != 0 {
			params["migrate_to_chat_id"] = e.MigrateToChatID
		}
		body["parameters"] = params
	}
	return body
}

// apiMethodWriter remembers which method a response belongs to, so the error
// mapping can choose a method-specific text without every handler passing it.
type apiMethodWriter struct {
	http.ResponseWriter
	method string
}

func withAPIMethod(w http.ResponseWriter, method string) http.ResponseWriter {
	if mw, ok := w.(*apiMethodWriter); ok {
		mw.method = method
		return mw
	}
	return &apiMethodWriter{ResponseWriter: w, method: method}
}

func apiMethodOf(w http.ResponseWriter) string {
	if mw, ok := w.(*apiMethodWriter); ok {
		return mw.method
	}
	return ""
}

func writeAPIError(w http.ResponseWriter, status int, description string) {
	noteAPIErrorMarker(w, description)
	resp := telegramAPIError(status, description, apiMethodOf(w))
	writeJSON(w, resp.Code, resp.body())
}

// writeAPIRetryAfter answers 429 "Too Many Requests: retry after N"
// (Query::set_retry_after_error).
func writeAPIRetryAfter(w http.ResponseWriter, seconds int) {
	writeAPIError(w, http.StatusTooManyRequests, "RETRY_AFTER_"+strconv.Itoa(max(seconds, 1)))
}

// telegramAPIError turns a handler status and marker into the Telegram
// response. See the comment at the top of this file.
func telegramAPIError(status int, marker, method string) apiErrorResponse {
	marker = strings.TrimSpace(marker)
	method = strings.ToLower(method)
	if m := apiRetryAfterPattern.FindStringSubmatch(marker); m != nil {
		seconds, _ := strconv.Atoi(m[1])
		seconds = max(seconds, 1)
		return apiErrorResponse{
			Code:        http.StatusTooManyRequests,
			Description: "Too Many Requests: retry after " + strconv.Itoa(seconds),
			RetryAfter:  seconds,
		}
	}
	if m := apiMigratePattern.FindStringSubmatch(marker); m != nil {
		chatID, _ := strconv.ParseInt(m[1], 10, 64)
		return apiErrorResponse{
			Code:            http.StatusBadRequest,
			Description:     "Bad Request: group chat was upgraded to a supergroup chat",
			MigrateToChatID: chatID,
		}
	}
	code := status
	text := marker
	entry, mapped := apiErrorTextFor(marker, method)
	if mapped {
		if entry.code != 0 {
			code = entry.code
		}
		text = entry.text
	}
	switch code {
	case http.StatusNotImplemented:
		// Telegram never answers 501; libraries treat 5xx as a network error
		// and retry forever.
		code = http.StatusBadRequest
	case http.StatusForbidden:
		// Client::fail_query_with_error: a 403 that carries a bare MTProto
		// code instead of a human text is reported as 400.
		if !mapped && apiMarkerPattern.MatchString(text) {
			code = http.StatusBadRequest
		}
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound, http.StatusConflict,
		http.StatusRequestEntityTooLarge, http.StatusTooManyRequests, http.StatusInternalServerError:
	default:
		code = http.StatusBadRequest
	}
	return apiErrorResponse{Code: code, Description: apiErrorPrefixed(code, text)}
}

func apiErrorTextFor(marker, method string) (apiErrorText, bool) {
	if byMethod, ok := apiMethodErrorTexts[marker]; ok && method != "" {
		if entry, ok := byMethod[method]; ok {
			return entry, true
		}
		for pattern, entry := range byMethod {
			if prefix, wildcard := strings.CutSuffix(pattern, "*"); wildcard && strings.HasPrefix(method, prefix) {
				return entry, true
			}
		}
	}
	entry, ok := apiErrorTexts[marker]
	return entry, ok
}

func apiErrorPrefix(code int) string {
	switch code {
	case http.StatusUnauthorized:
		return "Unauthorized"
	case http.StatusForbidden:
		return "Forbidden"
	case http.StatusNotFound:
		return "Not Found"
	case http.StatusConflict:
		return "Conflict"
	case http.StatusRequestEntityTooLarge:
		return "Request Entity Too Large"
	case http.StatusTooManyRequests:
		return "Too Many Requests"
	case http.StatusInternalServerError:
		return "Internal Server Error"
	default:
		return "Bad Request"
	}
}

func apiErrorPrefixed(code int, text string) string {
	prefix := apiErrorPrefix(code)
	text = strings.TrimSpace(text)
	if text == "" {
		return prefix
	}
	if strings.HasPrefix(text, prefix) {
		return text
	}
	// Already prefixed with another status ("Forbidden: ..." mapped onto a
	// different code) is kept verbatim as well.
	for _, other := range []string{"Bad Request:", "Unauthorized", "Forbidden:", "Not Found", "Conflict:", "Too Many Requests:", "Internal Server Error"} {
		if strings.HasPrefix(text, other) {
			return text
		}
	}
	// Client::fail_query_with_error lower-cases the first letter unless the
	// text is an upper-case code (second character upper-case or '_').
	if len(text) > 1 && text[0] >= 'A' && text[0] <= 'Z' {
		second := text[1]
		if second != '_' && (second < 'A' || second > 'Z') {
			text = string(text[0]+('a'-'A')) + text[1:]
		}
	}
	return prefix + ": " + text
}

// apiErrorDescription extracts the marker from a gateway error. A bare code
// (errors.New("CHAT_ID_INVALID")) is returned as is, so new codes need no
// registration here; wrapped errors are searched for a known marker; anything
// else becomes BAD_REQUEST so internal error texts never leak to bots.
func apiErrorDescription(err error) string {
	if err == nil {
		return ""
	}
	var coded interface{ BotAPIErrorMarker() string }
	if errors.As(err, &coded) {
		return coded.BotAPIErrorMarker()
	}
	raw := strings.TrimSpace(err.Error())
	if apiMarkerPattern.MatchString(raw) {
		return raw
	}
	text := strings.ToUpper(raw)
	if m := apiRetryAfterPattern.FindString(text); m != "" {
		return m
	}
	if m := apiMigratePattern.FindString(text); m != "" {
		return m
	}
	best := ""
	for _, marker := range apiKnownErrorMarkers {
		// The longest match wins, so REPLY_MESSAGE_ID_INVALID is not reported
		// as MESSAGE_ID_INVALID.
		if len(marker) > len(best) && strings.Contains(text, marker) {
			best = marker
		}
	}
	if best != "" {
		return best
	}
	for marker := range apiErrorTexts {
		if len(marker) > len(best) && strings.Contains(text, marker) {
			best = marker
		}
	}
	if best != "" {
		return best
	}
	return "BAD_REQUEST"
}

// apiKnownErrorMarkers are codes the gateway may return wrapped inside a
// longer error text.
var apiKnownErrorMarkers = []string{
	"QUERY_ID_INVALID",
	"USER_ID_INVALID",
	"RESULT_ID_INVALID",
	"RESULT_ID_EMPTY",
	"RESULT_TYPE_INVALID",
	"MESSAGE_EMPTY",
	"MESSAGE_TOO_LONG",
	"RICH_MESSAGE_INVALID",
	"RICH_MESSAGE_TOO_LONG",
	"RICH_MESSAGE_DATE_INVALID",
	"RICH_MESSAGE_BLOCKS_UNSUPPORTED",
	"RICH_MESSAGE_MEDIA_UNSUPPORTED",
	"RICH_MESSAGE_OPTION_UNSUPPORTED",
	"WEBPAGE_MEDIA_EMPTY",
	"EFFECT_ID_INVALID",
	"BUTTON_INVALID",
	"BUTTON_DATA_INVALID",
	"BUTTON_URL_INVALID",
	"BOT_INVALID",
	"CHAT_ID_INVALID",
	"PEER_ID_INVALID",
	"ENTITY_INVALID",
	"ENTITIES_TOO_LONG",
	"ENTITY_BOUNDS_INVALID",
	"ENTITY_TYPE_UNSUPPORTED",
	"FILE_ID_INVALID",
	"FILE_TOO_BIG",
	"MEDIA_INVALID",
	"USER_BOT_REQUIRED",
	"MESSAGE_THREAD_ID_INVALID",
	"MESSAGE_HAS_NO_CAPTION",
	"MESSAGE_AUTHOR_REQUIRED",
	"ACTION_INVALID",
	"MESSAGE_ID_INVALID",
	"MESSAGE_NOT_MODIFIED",
	"BOT_COMMAND_INVALID",
	"EPHEMERAL_MESSAGE_ID_INVALID",
	"EPHEMERAL_ACTION_EXPIRED",
	"CHAT_WRITE_FORBIDDEN",
	"CHAT_ADMIN_REQUIRED",
	"REPLY_MESSAGE_ID_INVALID",
	"WEBHOOK_NOT_IMPLEMENTED",
	"PAYMENT_FORM_INVALID",
	"INVOICE_INVALID",
	"INVOICE_ALREADY_EXISTS",
	"INVOICE_ALREADY_PAID",
	"INVOICE_REFUNDED",
	"INVOICE_AMOUNT_INVALID",
	"CURRENCY_INVALID",
	"AMOUNT_INVALID",
	"TITLE_INVALID",
	"DESCRIPTION_INVALID",
	"PAYLOAD_INVALID",
	"CHARGE_ID_INVALID",
	"CHARGE_ID_NOT_FOUND",
	"GIFT_ID_INVALID",
	"MONTH_COUNT_INVALID",
	"STAR_COUNT_INVALID",
	"IDEMPOTENCY_KEY_INVALID",
	"BALANCE_TOO_LOW",
	"USER_PRIVACY_RESTRICTED",
	"PREMIUM_GIFT_SELF_INVALID",
	"PREMIUM_SUBSCRIPTION_ACTIVE",
	"GIFT_NOT_AVAILABLE",
	"GIFT_UPGRADE_UNAVAILABLE",
	"PREMIUM_ACCOUNT_REQUIRED",
	"STAR_GIFT_UNAVAILABLE",
	"USER_IS_BLOCKED",
	"BOT_CANT_INITIATE",
	"INPUT_USER_DEACTIVATED",
}
