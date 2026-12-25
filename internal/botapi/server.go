package botapi

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

type BotsService interface {
	BotInfo(ctx context.Context, botUserID int64) (domain.BotProfile, bool, error)
	SetBotCommands(ctx context.Context, botUserID int64, commands []domain.BotCommand) (int, error)
	GetBotCommands(ctx context.Context, botUserID int64) ([]domain.BotCommand, error)
	SetBotMenuButton(ctx context.Context, botUserID int64, button domain.BotMenuButton) (int, error)
	GetBotMenuButton(ctx context.Context, botUserID int64) (domain.BotMenuButton, error)
	BotEmojiStatusPermission(ctx context.Context, botUserID, userID int64) (bool, error)
}

type UsersService interface {
	UpdateEmojiStatus(ctx context.Context, userID int64, status domain.UserEmojiStatus) (domain.User, error)
}

type InvoiceService interface {
	BotAPISendInvoice(ctx context.Context, botID, chatID int64, title, description, payload string, amount int64) (domain.Message, error)
	BotAPIRefundStarPayment(ctx context.Context, botID, userID int64, telegramPaymentChargeID string) (bool, error)
}

type WebAppService interface {
	AnswerWebAppQueryFromBotAPI(ctx context.Context, botID int64, webAppQueryID string, result domain.BotInlineResult) (inlineMessageID string, err error)
	SavePreparedInlineMessageFromBotAPI(ctx context.Context, botID, userID int64, result domain.BotInlineResult, peerTypes []string) (id string, expireDate int, err error)
}

type GatewayService interface {
	BotAPISelf(ctx context.Context, botID int64) (domain.User, error)
	// BotAPIDropPendingUpdates discards the queue the bot has not confirmed, which
	// is what dropPendingUpdates does in the Bot API.
	BotAPIDropPendingUpdates(ctx context.Context, botID int64) error
	BotAPIUpdates(ctx context.Context, botID int64, offset int64) ([]domain.UpdateEvent, error)
	BotAPISendMessage(ctx context.Context, botID, chatID int64, text string, entities []domain.MessageEntity, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	BotAPISendRichMessage(ctx context.Context, botID, chatID int64, rich domain.BotAPIRichMessageInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	// BotAPISendMedia sends one file (photo, document, audio, video, ...) or
	// one request-described media (location, live location, venue, contact).
	BotAPISendMedia(ctx context.Context, botID, chatID int64, input domain.BotAPISendMediaInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	BotAPIEditMessageText(ctx context.Context, botID, chatID int64, messageID int, text string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup, disableWebPagePreview bool) (domain.Message, error)
	BotAPIEditRichMessage(ctx context.Context, botID, chatID int64, messageID int, rich domain.BotAPIRichMessageInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error)
	BotAPIEditInlineMessageText(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, text string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup, disableWebPagePreview bool) (bool, error)
	BotAPIEditInlineRichMessage(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, rich domain.BotAPIRichMessageInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (bool, error)
	BotAPIDeleteMessage(ctx context.Context, botID, chatID int64, messageID int) (bool, error)
	BotAPIAnswerCallbackQuery(ctx context.Context, botID int64, callbackQueryID, text, url string, showAlert bool, cacheTime int) (bool, error)
	BotAPIAnswerPreCheckoutQuery(ctx context.Context, botID int64, queryID string, ok bool, errorMessage string) (bool, error)
	BotAPIGetFile(ctx context.Context, botID int64, locationKey string, offset int64, limit int) (domain.FileChunk, bool, error)
}

// MessageActionGatewayService carries the Bot API methods that act on an
// existing chat or message instead of sending a new one: sendChatAction,
// editMessageCaption and editMessageReplyMarkup (gramsrv#137). Like the other
// optional surfaces it is reached by type assertion; gateway_contract_test
// pins the production Router to it.
type MessageActionGatewayService interface {
	BotAPISendChatAction(ctx context.Context, botID, chatID int64, action domain.BotAPIChatAction, topMessageID int) (bool, error)
	BotAPIEditMessageCaption(ctx context.Context, botID, chatID int64, messageID int, caption string, entities []domain.MessageEntity, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error)
	BotAPIEditMessageReplyMarkup(ctx context.Context, botID, chatID int64, messageID int, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error)
}

type EphemeralGatewayService interface {
	BotAPISendEphemeral(ctx context.Context, input domain.BotAPIEphemeralSendInput) (domain.EphemeralMessage, error)
	BotAPIEditEphemeral(ctx context.Context, input domain.BotAPIEphemeralEditInput) (bool, error)
	BotAPIDeleteEphemeral(ctx context.Context, botUserID, chatID, receiverUserID int64, messageID int) (bool, error)
}

// StarGiftGatewayService exposes the Star Gift catalog to bots. Optional: a
// gateway without it answers getAvailableGifts with METHOD_NOT_FOUND.
type StarGiftGatewayService interface {
	BotAPIAvailableGifts(ctx context.Context) ([]domain.StarGift, error)
}

type GatewayUpdateWaiter interface {
	BotAPIUpdateWaitVersion(botID int64) uint64
	WaitBotAPIUpdate(ctx context.Context, botID int64, version uint64, timeout time.Duration) bool
}

type GatewayUpdateControl interface {
	BotAPISetAllowedUpdates(ctx context.Context, botID int64, allowed []domain.BotAPIUpdateKind) error
	BotAPIDropPendingUpdates(ctx context.Context, botID int64) error
	BotAPIPendingUpdateCount(ctx context.Context, botID int64) (int, error)
}

type GatewayPollLease interface {
	AcquireBotAPIPollLease(ctx context.Context, botID int64, owner string, ttl time.Duration) (bool, error)
	ReleaseBotAPIPollLease(ctx context.Context, botID int64, owner string) error
}

type GatewayWebhookControl interface {
	BotAPISetWebhook(ctx context.Context, config domain.BotAPIWebhook, dropPending bool) error
	BotAPIDeleteWebhook(ctx context.Context, botID int64, dropPending bool) error
	BotAPIWebhook(ctx context.Context, botID int64) (domain.BotAPIWebhook, bool, error)
	ListDueBotAPIWebhooks(ctx context.Context, limit int) ([]domain.BotAPIWebhook, error)
	AcquireBotAPIWebhookLease(ctx context.Context, botID int64, owner string, ttl time.Duration) (bool, error)
	ReleaseBotAPIWebhookLease(ctx context.Context, botID int64, owner string) error
	RecordBotAPIWebhookFailure(ctx context.Context, botID int64, owner string, nextAttempt time.Time, message string) error
	RecordBotAPIWebhookSuccess(ctx context.Context, botID int64, owner string, nextAttempt time.Time) error
	ConfirmBotAPIWebhookDelivery(ctx context.Context, botID, updateID int64) error
}

// Option configures the Bot API gateway.
type Option func(*handler)

// WithPrivateWebhookNetworks permits internal webhook destinations for trusted
// self-hosted bots. It grants every bot access to the server's network.
func WithPrivateWebhookNetworks(allow bool) Option {
	return func(h *handler) {
		h.webhookClient = webhookHTTPClient(allow)
		h.webhookPrivateNetworks = allow
	}
}

func Start(ctx context.Context, addr string, bots BotsService, users UsersService, webapps WebAppService, gateway GatewayService, logger *zap.Logger, options ...Option) (*http.Server, error) {
	if strings.TrimSpace(addr) == "" {
		return nil, nil
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	// Stars invoices are an optional gateway surface, reached by type assertion
	// like the other optional services; a nil value answers METHOD_NOT_FOUND.
	invoices, _ := gateway.(InvoiceService)
	handler := &handler{bots: bots, users: users, webapps: webapps, invoices: invoices, gateway: gateway, logger: logger, webhookClient: newWebhookHTTPClient(), flood: newFloodLimiter()}
	for _, option := range options {
		option(handler)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	go func() {
		logger.Info("Bot API gateway enabled", zap.String("addr", addr))
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Warn("Bot API gateway exited", zap.Error(err))
		}
	}()
	go handler.stats.run(ctx, logger.Named("stats"))
	if webhooks, ok := gateway.(GatewayWebhookControl); ok {
		go runWebhookDispatcher(ctx, webhooks, gateway, handler.webhookClient, handler.webhookPrivateNetworks, handler, logger.Named("webhook"))
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	return srv, nil
}

type handler struct {
	invoices      InvoiceService
	bots          BotsService
	users         UsersService
	webapps       WebAppService
	gateway       GatewayService
	logger        *zap.Logger
	polls         botAPIPollRegistry
	webhookClient *http.Client
	// webhookPrivateNetworks lets webhook deliveries dial private addresses
	// (WithPrivateWebhookNetworks).
	webhookPrivateNetworks bool
	// flood enforces the send limits; nil disables them.
	flood *floodLimiter
	// stats counts responses per bot/method/status (WithRequestStats); nil
	// disables counting.
	stats *requestStats
	// lifecycle times close (wave3-small).
	lifecycle botAPILifecycle
	// monetizationDisabled is TELESRV_MONETIZATION_ENABLED=false
	// (monetization_switch.go).
	monetizationDisabled bool
}

const (
	maxBotAPIUploadBytes          = 25 << 20
	maxBotAPIRequestOverheadBytes = 1 << 20
	maxBotAPIRequestBytes         = maxBotAPIUploadBytes + maxBotAPIRequestOverheadBytes
	botAPILongPollFallback        = 5 * time.Second
	// botAPILongPollMaxTimeout is telegram-bot-api's LONG_POLL_MAX_TIMEOUT.
	botAPILongPollMaxTimeout = 50
	// botAPIMaxNegativeOffset matches the queue's tail limit.
	botAPIMaxNegativeOffset = 10000
)

type uploadedFile struct {
	Name     string
	MimeType string
	Bytes    []byte
}

func (h *handler) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", h.handle)
	return mux
}

func (h *handler) handle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBotAPIRequestBytes)
	var (
		botID  int64
		method string
	)
	if h.stats != nil {
		sw := &statsWriter{ResponseWriter: w}
		w = sw
		defer func() { h.stats.record(botID, method, sw.finalStatus(), sw.marker) }()
	}
	if strings.HasPrefix(r.URL.Path, "/file/bot") {
		method = "(file)"
		h.downloadFile(w, r)
		return
	}
	token, method, ok := splitBotPath(r.URL.Path)
	if !ok {
		method = "(bad path)"
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	botID, ok = h.authenticate(r.Context(), token)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "ACCESS_TOKEN_INVALID")
		return
	}
	if !h.checkBotAccess(w, r.Context(), botID) {
		return
	}
	h.dispatch(w, r, botID, method)
}

// dispatch runs one Bot API method for an authenticated bot. It serves both
// /bot<token>/<method> requests and method calls a bot returns in its webhook
// response (webhook.go).
func (h *handler) dispatch(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	method = strings.ToLower(method)
	w = withAPIMethod(w, method)
	h.lifecycle.noteServed(botID) // wave3-small
	r, allowed := h.checkFloodLimit(w, r, botID, method)
	if !allowed {
		return
	}
	if h.refuseMonetization(w, method) {
		return
	}
	// wave4-business
	r, handled := h.dispatchBusiness(w, r, botID, method)
	if handled {
		return
	}
	// wave3-money
	if h.dispatchMoney(w, r, botID, method) {
		return
	}
	// wave2-chat
	if h.dispatchChat(w, r, botID, method) {
		return
	}
	// wave3-stickers
	if h.dispatchStickers(w, r, botID, method) {
		return
	}
	// wave3-small
	if h.dispatchSmall(w, r, botID, method) {
		return
	}
	// wave3-paidmedia
	if h.dispatchPaidMedia(w, r, botID, method) {
		return
	}
	// wave4-content
	if h.dispatchContent(w, r, botID, method) {
		return
	}
	// wave4-misc
	if h.dispatchMisc(w, r, botID, method) {
		return
	}
	switch method {
	case "getme":
		h.getMe(w, r, botID)
	case "setmycommands":
		h.setMyCommands(w, r, botID)
	case "deletemycommands":
		h.deleteMyCommands(w, r, botID)
	case "getmycommands":
		h.getMyCommands(w, r, botID)
	case "getupdates":
		h.getUpdates(w, r, botID)
	case "sendmessage":
		h.sendMessage(w, r, botID)
	case "sendrichmessage":
		h.sendRichMessage(w, r, botID)
	case "sendphoto":
		h.sendMedia(w, r, botID, "photo")
	case "sendanimation":
		h.sendMedia(w, r, botID, "animation")
	case "sendaudio":
		h.sendMedia(w, r, botID, "audio")
	case "senddocument":
		h.sendMedia(w, r, botID, "document")
	case "sendlivephoto":
		h.sendMedia(w, r, botID, "live_photo")
	case "sendsticker":
		h.sendMedia(w, r, botID, "sticker")
	case "sendvideo":
		h.sendMedia(w, r, botID, "video")
	case "sendvideonote":
		h.sendMedia(w, r, botID, "video_note")
	case "sendvoice":
		h.sendMedia(w, r, botID, "voice")
	case "sendcontact":
		h.sendContact(w, r, botID)
	case "sendlocation":
		h.sendLocation(w, r, botID, false)
	case "sendvenue":
		h.sendLocation(w, r, botID, true)
	case "editmessagetext":
		h.editMessageText(w, r, botID)
	case "editmessagecaption":
		h.editMessageCaption(w, r, botID)
	case "editmessagereplymarkup":
		h.editMessageReplyMarkup(w, r, botID)
	case "sendchataction":
		h.sendChatAction(w, r, botID)
	case "deletemessage":
		h.deleteMessage(w, r, botID)
	case "deletemessages":
		h.deleteMessages(w, r, botID)
	case "editephemeralmessagetext":
		h.editEphemeralMessage(w, r, botID, "text")
	case "editephemeralmessagemedia":
		h.editEphemeralMessage(w, r, botID, "media")
	case "editephemeralmessagecaption":
		h.editEphemeralMessage(w, r, botID, "caption")
	case "editephemeralmessagereplymarkup":
		h.editEphemeralMessage(w, r, botID, "reply_markup")
	case "deleteephemeralmessage":
		h.deleteEphemeralMessage(w, r, botID)
	case "answercallbackquery":
		h.answerCallbackQuery(w, r, botID)
	case "getfile":
		h.getFile(w, r, botID)
	case "droppendingupdates":
		h.dropPendingUpdates(w, r, botID)
	case "deletewebhook":
		h.deleteWebhook(w, r, botID)
	case "getwebhookinfo":
		h.getWebhookInfo(w, r, botID)
	case "setwebhook":
		h.setWebhook(w, r, botID)
	case "setchatmenubutton":
		h.setChatMenuButton(w, r, botID)
	case "getchatmenubutton":
		h.getChatMenuButton(w, r, botID)
	case "setuseremojistatus":
		h.setUserEmojiStatus(w, r, botID)
	case "answerwebappquery":
		h.answerWebAppQuery(w, r, botID)
	case "savepreparedinlinemessage":
		h.savePreparedInlineMessage(w, r, botID)
	case "getavailablegifts":
		h.getAvailableGifts(w, r)
	case "sendgift":
		h.sendGift(w, r, botID)
	case "giftpremiumsubscription":
		h.giftPremiumSubscription(w, r, botID)
	case "sendinvoice":
		h.sendInvoice(w, r, botID)
	case "refundstarpayment":
		h.refundStarPayment(w, r, botID)
	case "answerprecheckoutquery":
		h.answerPreCheckoutQuery(w, r, botID)
	case "answershippingquery":
		// Shipping never becomes part of a Stars purchase: telesrv settles XTR
		// only, so no shipping query exists and any id is unknown.
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
	// wave2-msgs
	case "forwardmessage":
		h.forwardMessages(w, r, botID, false)
	case "forwardmessages":
		h.forwardMessages(w, r, botID, true)
	case "copymessage":
		h.copyMessages(w, r, botID, false)
	case "copymessages":
		h.copyMessages(w, r, botID, true)
	case "sendmediagroup":
		h.sendMediaGroup(w, r, botID)
	case "sendpoll":
		h.sendPoll(w, r, botID)
	case "stoppoll":
		h.stopPoll(w, r, botID)
	case "senddice":
		h.sendDice(w, r, botID)
	case "editmessagemedia":
		h.editMessageMedia(w, r, botID)
	case "editmessagelivelocation":
		h.editMessageLiveLocation(w, r, botID, false)
	case "stopmessagelivelocation":
		h.editMessageLiveLocation(w, r, botID, true)
	case "setmessagereaction":
		h.setMessageReaction(w, r, botID)
	// wave2-profile
	case "setmyname":
		h.setMyInfo(w, r, botID, botInfoName)
	case "getmyname":
		h.getMyInfo(w, r, botID, botInfoName)
	case "setmydescription":
		h.setMyInfo(w, r, botID, botInfoDescription)
	case "getmydescription":
		h.getMyInfo(w, r, botID, botInfoDescription)
	case "setmyshortdescription":
		h.setMyInfo(w, r, botID, botInfoShortDescription)
	case "getmyshortdescription":
		h.getMyInfo(w, r, botID, botInfoShortDescription)
	case "setmydefaultadministratorrights":
		h.setMyDefaultAdministratorRights(w, r, botID)
	case "getmydefaultadministratorrights":
		h.getMyDefaultAdministratorRights(w, r, botID)
	case "setmyprofilephoto":
		h.setMyProfilePhoto(w, r, botID)
	case "removemyprofilephoto":
		h.removeMyProfilePhoto(w, r, botID)
	case "logout", "close":
		h.logOutOrClose(w)
	case "getmystarbalance":
		h.getMyStarBalance(w, r, botID)
	case "getstartransactions":
		h.getStarTransactions(w, r, botID)
	case "createforumtopic":
		h.createForumTopic(w, r, botID)
	case "editforumtopic":
		h.forumTopicAction(w, r, botID, forumTopicEdit)
	case "closeforumtopic":
		h.forumTopicAction(w, r, botID, forumTopicClose)
	case "reopenforumtopic":
		h.forumTopicAction(w, r, botID, forumTopicReopen)
	case "deleteforumtopic":
		h.forumTopicAction(w, r, botID, forumTopicDelete)
	case "unpinallforumtopicmessages":
		h.forumTopicAction(w, r, botID, forumTopicUnpinAll)
	case "unpinallgeneralforumtopicmessages":
		h.forumTopicAction(w, r, botID, forumGeneralUnpinAll)
	case "getforumtopiciconstickers":
		h.getForumTopicIconStickers(w, r, botID)
	case "getstickerset":
		h.getStickerSet(w, r, botID)
	case "getcustomemojistickers":
		h.getCustomEmojiStickers(w, r, botID)
	// wave2-updates
	case "answerinlinequery":
		h.answerInlineQuery(w, r, botID)
	// wave3-games
	case "sendgame":
		h.sendGame(w, r, botID)
	case "setgamescore":
		h.setGameScore(w, r, botID)
	case "getgamehighscores":
		h.getGameHighScores(w, r, botID)
	default:
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
	}
}

func splitBotPath(path string) (token, method string, ok bool) {
	rest := strings.TrimPrefix(path, "/bot")
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		return "", "", false
	}
	token, method, found := strings.Cut(rest, "/")
	if !found || token == "" || method == "" {
		return "", "", false
	}
	return token, method, true
}

func splitFilePath(path string) (token, fileID string, ok bool) {
	rest := strings.TrimPrefix(path, "/file/bot")
	rest = strings.TrimPrefix(rest, "/")
	token, fileID, found := strings.Cut(rest, "/")
	if !found || token == "" || fileID == "" || strings.Contains(fileID, "/") {
		return "", "", false
	}
	return token, fileID, true
}

func (h *handler) getMe(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	u, err := h.gateway.BotAPISelf(r.Context(), botID)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	out := apiUser(u)
	var profile domain.BotProfile
	if h.bots != nil {
		if loaded, found, err := h.bots.BotInfo(r.Context(), botID); err == nil && found {
			profile = loaded
		}
	}
	apiBotFullInfo(out, profile)
	writeAPIOK(w, out)
}

func (h *handler) getUpdates(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	// Client.cpp process_get_updates_query: offset, limit and timeout are read
	// with get_integer_arg (garbage reads as 0) and clamped, never rejected.
	// A negative offset -N keeps the last N updates; the queue never holds
	// more than botAPIMaxNegativeOffset, so a larger N means the same.
	// Our update ids are int64 (Telegram's are int32), so the range is wider.
	offset := tdInteger(values["offset"], 0, -1<<62, 1<<62)
	if offset < -botAPIMaxNegativeOffset {
		offset = -botAPIMaxNegativeOffset
	}
	limit := int(tdInteger(values["limit"], 100, 1, 100))
	timeoutSeconds := tdInteger(values["timeout"], 0, 0, botAPILongPollMaxTimeout)
	webhooks, hasWebhooks := h.gateway.(GatewayWebhookControl)
	if hasWebhooks {
		if _, configured, err := webhooks.BotAPIWebhook(r.Context(), botID); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		} else if configured {
			h.writeGetUpdatesConflict(r.Context(), w, botID, apiConflictWebhookActive)
			return
		}
	}
	// The newest getUpdates wins; the one it replaces answers 409.
	poll, err := h.polls.start(r.Context(), botID, errPollTerminatedByGetUpdates)
	if err != nil {
		if errors.Is(err, errPollTerminatedByGetUpdates) || errors.Is(err, errPollTerminatedBySetWebhook) {
			h.writeGetUpdatesConflict(r.Context(), w, botID, err.Error())
		}
		return
	}
	defer poll.finish()
	// wave2-profile: a 409 may be held back 3 s (writeGetUpdatesConflict);
	// the poll is finished first so the request that replaced it never waits.
	conflict := func(text string) {
		poll.finish()
		h.writeGetUpdatesConflict(r.Context(), w, botID, text)
	}
	ctx := poll.ctx
	leaseTTL := time.Duration(timeoutSeconds)*time.Second + 30*time.Second
	renewLease, releaseLease, err := h.takePollLease(ctx, botID, leaseTTL)
	if err != nil {
		if cause := poll.terminated(); cause != nil {
			conflict(cause.Error())
			return
		}
		if errors.Is(err, errPollTerminatedByGetUpdates) {
			conflict(err.Error())
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	defer releaseLease()
	if raw, present := values["allowed_updates"]; present {
		allowed, err := parseAllowedUpdates(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		control, ok := h.gateway.(GatewayUpdateControl)
		if !ok {
			writeAPIError(w, http.StatusNotImplemented, "ALLOWED_UPDATES_UNSUPPORTED")
			return
		}
		if err := control.BotAPISetAllowedUpdates(ctx, botID, allowed); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
	}
	deadline := time.Now().Add(time.Duration(timeoutSeconds) * time.Second)
	for {
		version := botAPIUpdateWaitVersion(h.gateway, botID)
		events, err := h.gateway.BotAPIUpdates(ctx, botID, offset)
		if cause := poll.terminated(); cause != nil {
			conflict(cause.Error())
			return
		}
		if ctx.Err() != nil {
			return // the client went away
		}
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
		// wave2-profile: message updates older than 24 hours are not delivered.
		updates := apiUpdates(dropExpiredBotAPIUpdates(events, botAPITransportNow()), limit)
		if len(updates) > 0 || timeoutSeconds == 0 || time.Now().After(deadline) {
			writeAPIOK(w, updates)
			return
		}
		waitForBotAPIUpdate(ctx, h.gateway, botID, version, time.Until(deadline))
		if cause := poll.terminated(); cause != nil {
			conflict(cause.Error())
			return
		}
		if !renewLease() {
			// Another gateway instance took the stream over.
			if hasWebhooks {
				if _, configured, err := webhooks.BotAPIWebhook(ctx, botID); err == nil && configured {
					conflict(apiConflictTerminatedBySetHook)
					return
				}
			}
			conflict(apiConflictOtherGetUpdates)
			return
		}
	}
}

// writePollTerminated answers a request that was itself replaced while it
// waited to take over the update stream.
func (h *handler) writePollTerminated(w http.ResponseWriter, err error) {
	if errors.Is(err, errPollTerminatedByGetUpdates) || errors.Is(err, errPollTerminatedBySetWebhook) {
		writeAPIError(w, http.StatusConflict, err.Error())
	}
}

// takePollLease takes the cross-instance getUpdates lease. With a store that
// supports it the lease is taken over (the newest request wins, as in
// Telegram); renew then reports whether this request still owns it.
func (h *handler) takePollLease(ctx context.Context, botID int64, ttl time.Duration) (renew func() bool, release func(), err error) {
	leases, ok := h.gateway.(GatewayPollLease)
	if !ok {
		return func() bool { return true }, func() {}, nil
	}
	owner := randomBotAPIOwner()
	renewLease := leases.AcquireBotAPIPollLease
	if takeover, ok := h.gateway.(GatewayPollLeaseTakeover); ok {
		if err := takeover.TakeOverBotAPIPollLease(ctx, botID, owner, ttl); err != nil {
			return nil, nil, err
		}
		renewLease = takeover.RenewBotAPIPollLease
	} else {
		acquired, err := leases.AcquireBotAPIPollLease(ctx, botID, owner, ttl)
		if err != nil {
			return nil, nil, err
		}
		if !acquired {
			return nil, nil, errPollTerminatedByGetUpdates
		}
	}
	renew = func() bool {
		renewed, err := renewLease(ctx, botID, owner, ttl)
		return err != nil || renewed // a store hiccup is not a takeover
	}
	release = func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := leases.ReleaseBotAPIPollLease(releaseCtx, botID, owner); err != nil {
			h.log().Warn("release bot api poll lease", zap.Int64("bot_user_id", botID), zap.Error(err))
		}
	}
	return renew, release, nil
}

func randomBotAPIOwner() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return fmt.Sprintf("%x", raw[:])
	}
	return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
}

// dropPendingUpdates implements the Bot API dropPendingUpdates. It discards the
// queued updates the bot has not confirmed yet, which is how a bot that fell
// behind stops trying to work through a backlog.
func (h *handler) dropPendingUpdates(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	if err := h.gateway.BotAPIDropPendingUpdates(r.Context(), botID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	writeAPIOK(w, true)
}

// webhookLeaseWait bounds how long setWebhook/deleteWebhook wait for an
// in-flight delivery. A delivery holds the lease for at most one webhook round
// trip (webhookHTTPClient timeout), so this outlasts it with some slack.
var webhookLeaseWait = 20 * time.Second

// acquireWebhookLeaseWaiting takes the webhook lease for a config change,
// waiting out a running delivery instead of failing: Telegram never rejects
// setWebhook/deleteWebhook because an update is being delivered, and bots that
// call deleteWebhook right after a delivery would otherwise keep a webhook and
// get 409 from getUpdates (ported from gramsrv de0443d2).
func acquireWebhookLeaseWaiting(ctx context.Context, control GatewayWebhookControl, botID int64, owner string) (bool, error) {
	deadline := time.NewTimer(webhookLeaseWait)
	defer deadline.Stop()
	backoff := 25 * time.Millisecond
	for {
		acquired, err := control.AcquireBotAPIWebhookLease(ctx, botID, owner, webhookLeaseTTL)
		if err != nil || acquired {
			return acquired, err
		}
		retry := time.NewTimer(backoff)
		select {
		case <-retry.C:
		case <-deadline.C:
			retry.Stop()
			return false, nil
		case <-ctx.Done():
			retry.Stop()
			return false, ctx.Err()
		}
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
}

func (h *handler) deleteWebhook(w http.ResponseWriter, r *http.Request, botID int64) {
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	control, ok := h.gateway.(GatewayWebhookControl)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "WEBHOOK_UNSUPPORTED")
		return
	}
	leaseOwner := randomBotAPIOwner()
	if _, found, err := control.BotAPIWebhook(r.Context(), botID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	} else if found {
		acquired, err := acquireWebhookLeaseWaiting(r.Context(), control, botID, leaseOwner)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
		if !acquired {
			writeAPIRetryAfter(w, 1)
			return
		}
		defer func() { _ = control.ReleaseBotAPIWebhookLease(context.Background(), botID, leaseOwner) }()
	}
	if err := control.BotAPIDeleteWebhook(r.Context(), botID, apiBool(values["drop_pending_updates"])); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) getWebhookInfo(w http.ResponseWriter, r *http.Request, botID int64) {
	pending := 0
	if control, ok := h.gateway.(GatewayUpdateControl); ok {
		var err error
		pending, err = control.BotAPIPendingUpdateCount(r.Context(), botID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
	}
	result := map[string]any{"url": "", "has_custom_certificate": false, "pending_update_count": pending}
	if control, ok := h.gateway.(GatewayWebhookControl); ok {
		config, found, err := control.BotAPIWebhook(r.Context(), botID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
		if found {
			result["url"] = config.URL
			result["has_custom_certificate"] = len(config.Certificate) > 0
			if config.IPAddress != "" {
				result["ip_address"] = config.IPAddress
			}
			result["max_connections"] = config.MaxConnections
			if config.AllowedUpdates != nil {
				allowed := make([]string, 0, len(config.AllowedUpdates))
				for _, kind := range config.AllowedUpdates {
					allowed = append(allowed, string(kind))
				}
				result["allowed_updates"] = allowed
			}
			if config.LastErrorDate > 0 {
				result["last_error_date"] = config.LastErrorDate
				result["last_error_message"] = config.LastErrorMessage
			}
		}
	}
	writeAPIOK(w, result)
}

func botAPIUpdateWaitVersion(gateway GatewayService, botID int64) uint64 {
	waiter, ok := gateway.(GatewayUpdateWaiter)
	if !ok {
		return 0
	}
	return waiter.BotAPIUpdateWaitVersion(botID)
}

func waitForBotAPIUpdate(ctx context.Context, gateway GatewayService, botID int64, version uint64, timeout time.Duration) {
	if timeout <= 0 {
		return
	}
	if timeout > botAPILongPollFallback {
		timeout = botAPILongPollFallback
	}
	if waiter, ok := gateway.(GatewayUpdateWaiter); ok {
		waiter.WaitBotAPIUpdate(ctx, botID, version, timeout)
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (h *handler) sendMessage(w http.ResponseWriter, r *http.Request, botID int64) {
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
	text, entities, err := botAPIFormattedTextRaw(values["text"], values["parse_mode"], values["entities"], domain.MaxMessageTextLength, true)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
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
	ephemeral, isEphemeral, err := parseEphemeralSendTarget(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isEphemeral {
		if markup != nil && !markup.IsZero() && markup.Kind() != domain.MessageReplyMarkupInline {
			writeAPIError(w, http.StatusBadRequest, "BUTTON_TYPE_INVALID")
			return
		}
		gateway, ok := h.gateway.(EphemeralGatewayService)
		if !ok {
			writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
			return
		}
		message, err := gateway.BotAPISendEphemeral(r.Context(), domain.BotAPIEphemeralSendInput{
			BotUserID: botID, ChatID: chatID, ReceiverUserID: ephemeral.receiverUserID,
			CallbackQueryID: ephemeral.callbackQueryID, ReplyToEphemeralID: ephemeral.replyToEphemeralID,
			TopMessageID: ephemeral.topMessageID, Kind: "message", Text: text, Entities: entities, ReplyMarkup: markup,
		})
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		h.writeEphemeralMessage(w, r, botID, message)
		return
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	msg, err := h.gateway.BotAPISendMessage(r.Context(), botID, chatID, text, entities, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

func (h *handler) sendRichMessage(w http.ResponseWriter, r *http.Request, botID int64) {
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
	// Ephemeral rich messages are not supported yet; refusing keeps a message
	// meant for one user from being posted to the whole chat.
	if _, isEphemeral, err := parseEphemeralSendTarget(values); err != nil || isEphemeral {
		if err == nil {
			err = errors.New("RICH_MESSAGE_OPTION_UNSUPPORTED")
		}
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	rich, err := richMessageInputFromAPI(values["rich_message"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	var markup *domain.MessageReplyMarkup
	if raw := strings.TrimSpace(values["reply_markup"]); raw != "" {
		markup, err = inlineReplyMarkupFromAPI(json.RawMessage(raw))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	msg, err := h.gateway.BotAPISendRichMessage(r.Context(), botID, chatID, rich, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

func (h *handler) sendMedia(w http.ResponseWriter, r *http.Request, botID int64, kind string) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, files, err := requestValuesWithFiles(r)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	// sendSticker and sendVideoNote have no caption in the Bot API; like any
	// unknown parameter, a caption sent to them is ignored.
	var caption string
	var entities []domain.MessageEntity
	if kind != "sticker" && kind != "video_note" {
		caption, entities, err = botAPIFormattedTextRaw(values["caption"], values["parse_mode"], values["caption_entities"], domain.BotCaptionLengthLimit(), false)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	var markup *domain.MessageReplyMarkup
	if raw := strings.TrimSpace(values["reply_markup"]); raw != "" {
		markup, err = replyMarkupFromAPI(json.RawMessage(raw))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	var file, secondary domain.BotAPIFileInput
	if kind == "live_photo" {
		file, ok = botAPIFileInput(values["photo"], files, "photo", values)
		if ok {
			secondary, ok = botAPIFileInput(values["live_photo"], files, "live_photo", values)
		}
	} else {
		file, ok = botAPIFileInput(values[kind], files, kind, values)
	}
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "FILE_ID_INVALID")
		return
	}
	// The official Bot API does not accept HTTP URLs for the video part of a
	// live photo or for video notes. Reject them before either the ordinary or
	// ephemeral send path can fetch the remote resource.
	if (kind == "live_photo" && secondary.RemoteURL != "") || (kind == "video_note" && file.RemoteURL != "") {
		writeAPIError(w, http.StatusBadRequest, "FILE_ID_INVALID")
		return
	}
	ephemeral, isEphemeral, err := parseEphemeralSendTarget(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isEphemeral {
		if markup != nil && !markup.IsZero() && markup.Kind() != domain.MessageReplyMarkupInline {
			writeAPIError(w, http.StatusBadRequest, "BUTTON_TYPE_INVALID")
			return
		}
		gateway, ok := h.gateway.(EphemeralGatewayService)
		if !ok {
			writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
			return
		}
		message, err := gateway.BotAPISendEphemeral(r.Context(), domain.BotAPIEphemeralSendInput{
			BotUserID: botID, ChatID: chatID, ReceiverUserID: ephemeral.receiverUserID,
			CallbackQueryID: ephemeral.callbackQueryID, ReplyToEphemeralID: ephemeral.replyToEphemeralID,
			TopMessageID: ephemeral.topMessageID, Kind: kind, Text: caption, Entities: entities,
			ReplyMarkup: markup, File: file, SecondaryFile: secondary,
		})
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		h.writeEphemeralMessage(w, r, botID, message)
		return
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	msg, err := h.gateway.BotAPISendMedia(r.Context(), botID, chatID, domain.BotAPISendMediaInput{
		Kind: kind, File: file, SecondaryFile: secondary, Caption: caption, Entities: entities,
	}, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

func (h *handler) editMessageText(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	rawInlineID := strings.TrimSpace(values["inline_message_id"])
	var chatID int64
	messageID := 0
	if rawInlineID == "" {
		var ok bool
		chatID, ok = h.resolveChatID(r.Context(), botID, values["chat_id"])
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
			return
		}
		messageID = apiInt(values["message_id"], 0)
		if messageID <= 0 {
			writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
			return
		}
	} else if strings.TrimSpace(values["chat_id"]) != "" || strings.TrimSpace(values["message_id"]) != "" {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_IDENTIFIER_INVALID")
		return
	}
	rawRich := strings.TrimSpace(values["rich_message"])
	_, textSpecified := values["text"]
	if rawRich != "" && textSpecified {
		writeAPIError(w, http.StatusBadRequest, "RICH_MESSAGE_INVALID")
		return
	}
	var (
		text     string
		entities []domain.MessageEntity
		rich     domain.BotAPIRichMessageInput
	)
	if rawRich != "" {
		rich, err = richMessageInputFromAPI(rawRich)
	} else {
		if !textSpecified {
			writeAPIError(w, http.StatusBadRequest, "MESSAGE_EMPTY")
			return
		}
		text, entities, err = botAPIFormattedTextRaw(values["text"], values["parse_mode"], values["entities"], domain.MaxMessageTextLength, true)
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	// link_preview_options (or the legacy disable_web_page_preview) reaches
	// the edit as "no preview"; the other preview options only shape a
	// preview the edit path does not build.
	linkPreview, err := parseLinkPreviewOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	var markup *domain.MessageReplyMarkup
	_, setReplyMarkup := values["reply_markup"]
	if raw := strings.TrimSpace(values["reply_markup"]); raw != "" {
		markup, err = inlineReplyMarkupFromAPI(json.RawMessage(raw))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if rawInlineID != "" {
		inlineID, err := decodeBotAPIInlineMessageID(rawInlineID)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		var ok bool
		if rawRich != "" {
			ok, err = h.gateway.BotAPIEditInlineRichMessage(r.Context(), botID, inlineID, rich, setReplyMarkup, markup)
		} else {
			ok, err = h.gateway.BotAPIEditInlineMessageText(r.Context(), botID, inlineID, text, entities, setReplyMarkup, markup, linkPreview.Disabled)
		}
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, ok)
		return
	}
	var msg domain.Message
	if rawRich != "" {
		msg, err = h.gateway.BotAPIEditRichMessage(r.Context(), botID, chatID, messageID, rich, setReplyMarkup, markup)
	} else {
		msg, err = h.gateway.BotAPIEditMessageText(r.Context(), botID, chatID, messageID, text, entities, setReplyMarkup, markup, linkPreview.Disabled)
	}
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	users := []domain.User(nil)
	if self, err := h.gateway.BotAPISelf(r.Context(), botID); err == nil && self.ID != 0 {
		users = append(users, self)
	}
	h.writeAPIMessage(w, r, botID, msg, users)
}

func (h *handler) deleteMessage(w http.ResponseWriter, r *http.Request, botID int64) {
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
	messageID := apiInt(values["message_id"], 0)
	if messageID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return
	}
	deleted, err := h.gateway.BotAPIDeleteMessage(r.Context(), botID, chatID, messageID)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, deleted)
}

// answerPreCheckoutQuery implements the Bot API answerPreCheckoutQuery. It is the
// only thing that opens the payment gate: the payer waits up to 10 seconds for it.
func (h *handler) answerPreCheckoutQuery(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	queryID := strings.TrimSpace(values["pre_checkout_query_id"])
	if queryID == "" {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	ok, err := h.gateway.BotAPIAnswerPreCheckoutQuery(r.Context(), botID, queryID,
		apiBool(values["ok"]), values["error_message"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	writeAPIOK(w, ok)
}

func (h *handler) answerCallbackQuery(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	queryID := strings.TrimSpace(values["callback_query_id"])
	if queryID == "" {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	ok, err := h.gateway.BotAPIAnswerCallbackQuery(r.Context(), botID, queryID, values["text"], values["url"], apiBool(values["show_alert"]), apiInt(values["cache_time"], 0))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	writeAPIOK(w, ok)
}

func (h *handler) getFile(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	fileID := strings.TrimSpace(values["file_id"])
	locationKey, ok := decodeBotAPIFileID(fileID)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "FILE_ID_INVALID")
		return
	}
	chunk, found, err := h.gateway.BotAPIGetFile(r.Context(), botID, locationKey, 0, 1)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	if !found {
		writeAPIError(w, http.StatusBadRequest, "FILE_ID_INVALID")
		return
	}
	writeAPIOK(w, map[string]any{
		"file_id":        fileID,
		"file_unique_id": fileID,
		"file_size":      chunk.Total,
		"file_path":      fileID,
	})
}

func (h *handler) downloadFile(w http.ResponseWriter, r *http.Request) {
	if h.gateway == nil {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return
	}
	token, fileID, ok := splitFilePath(r.URL.Path)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "FILE_NOT_FOUND")
		return
	}
	botID, ok := h.authenticate(r.Context(), token)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "ACCESS_TOKEN_INVALID")
		return
	}
	if !h.checkBotAccess(w, r.Context(), botID) {
		return
	}
	locationKey, ok := decodeBotAPIFileID(fileID)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "FILE_ID_INVALID")
		return
	}
	var offset int64
	for {
		chunk, found, err := h.gateway.BotAPIGetFile(r.Context(), botID, locationKey, offset, 1<<20)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
		if !found {
			writeAPIError(w, http.StatusBadRequest, "FILE_ID_INVALID")
			return
		}
		if offset == 0 {
			if chunk.MimeType != "" {
				w.Header().Set("Content-Type", chunk.MimeType)
			}
			if chunk.Total > 0 {
				w.Header().Set("Content-Length", strconv.FormatInt(chunk.Total, 10))
			}
		}
		if len(chunk.Bytes) == 0 {
			return
		}
		if _, err := w.Write(chunk.Bytes); err != nil {
			return
		}
		offset += int64(len(chunk.Bytes))
		if chunk.Total == 0 || offset >= chunk.Total {
			return
		}
	}
}

func (h *handler) setWebhook(w http.ResponseWriter, r *http.Request, botID int64) {
	values, files, err := requestValuesWithFiles(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	control, ok := h.gateway.(GatewayWebhookControl)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "WEBHOOK_UNSUPPORTED")
		return
	}
	rawURL := strings.TrimSpace(values["url"])
	if rawURL == "" {
		if err := control.BotAPIDeleteWebhook(r.Context(), botID, apiBool(values["drop_pending_updates"])); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
		writeAPIOK(w, true)
		return
	}
	// wave2-profile: one setWebhook with a url per second (Client.cpp
	// next_allowed_set_webhook_time_), checked before the url is validated.
	if !h.allowSetWebhook(botID) {
		writeAPIRetryAfter(w, 1)
		return
	}
	if err := validateWebhookURL(rawURL); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	// A self-signed certificate is uploaded as the multipart file
	// "certificate" (or referenced as attach://<name>); deliveries then trust
	// it (webhook_tls.go).
	certificate, err := webhookCertificateFromRequest(values["certificate"], files)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	ipAddress := strings.TrimSpace(values["ip_address"])
	if ipAddress != "" {
		ip := net.ParseIP(ipAddress)
		if ip == nil {
			writeAPIError(w, http.StatusBadRequest, "IP_ADDRESS_INVALID")
			return
		}
		ipAddress = ip.String()
	}
	secret := strings.TrimSpace(values["secret_token"])
	if len(secret) > 256 {
		writeAPIError(w, http.StatusBadRequest, "SECRET_TOKEN_TOO_LONG")
		return
	}
	if !validWebhookSecret(secret) {
		writeAPIError(w, http.StatusBadRequest, "SECRET_TOKEN_INVALID")
		return
	}
	// get_integer_arg("max_connections", default, 1, 100): clamped, not rejected.
	maxConnections := int(tdInteger(values["max_connections"], 40, 1, 100))
	var allowed []domain.BotAPIUpdateKind
	_, allowedUpdatesSet := values["allowed_updates"]
	if raw, present := values["allowed_updates"]; present {
		allowed, err = parseAllowedUpdates(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(allowed) == 0 {
			allowed = nil
		}
	}
	// A running long poll is terminated with "Conflict: terminated by
	// setWebhook request" (Client.cpp abort_long_poll(true)) instead of
	// failing setWebhook.
	poll, err := h.polls.start(r.Context(), botID, errPollTerminatedBySetWebhook)
	if err != nil {
		h.writePollTerminated(w, err)
		return
	}
	defer poll.finish()
	if leases, ok := h.gateway.(GatewayPollLease); ok {
		owner := randomBotAPIOwner()
		if takeover, ok := h.gateway.(GatewayPollLeaseTakeover); ok {
			// Keep the lease until it expires: a poll on another instance
			// sees it lost and stops.
			if err := takeover.TakeOverBotAPIPollLease(r.Context(), botID, owner, 30*time.Second); err != nil {
				writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
				return
			}
		} else {
			acquired, err := leases.AcquireBotAPIPollLease(r.Context(), botID, owner, 30*time.Second)
			if err != nil {
				writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
				return
			}
			if !acquired {
				writeAPIError(w, http.StatusConflict, apiConflictOtherGetUpdates)
				return
			}
			defer func() {
				releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = leases.ReleaseBotAPIPollLease(releaseCtx, botID, owner)
			}()
		}
	}
	webhookOwner := randomBotAPIOwner()
	if _, found, err := control.BotAPIWebhook(r.Context(), botID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	} else if found {
		acquired, err := acquireWebhookLeaseWaiting(r.Context(), control, botID, webhookOwner)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
			return
		}
		if !acquired {
			writeAPIRetryAfter(w, 1)
			return
		}
		defer func() { _ = control.ReleaseBotAPIWebhookLease(context.Background(), botID, webhookOwner) }()
	}
	if err := control.BotAPISetWebhook(r.Context(), domain.BotAPIWebhook{
		BotUserID: botID, URL: rawURL, SecretToken: secret,
		MaxConnections: maxConnections, AllowedUpdates: allowed, AllowedUpdatesSet: allowedUpdatesSet,
		Certificate: certificate, IPAddress: ipAddress,
	}, apiBool(values["drop_pending_updates"])); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	writeAPIOK(w, true)
}

func validateWebhookURL(raw string) error {
	if len(raw) > 2048 {
		return errors.New("WEBHOOK_URL_INVALID")
	}
	u, err := neturl.ParseRequestURI(raw)
	if err != nil {
		return errors.New("WEBHOOK_URL_INVALID")
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("WEBHOOK_URL_INVALID")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("WEBHOOK_URL_INVALID")
		}
	}
	return nil
}

func validWebhookSecret(secret string) bool {
	if secret == "" {
		return true
	}
	if len(secret) > 256 {
		return false
	}
	for _, r := range secret {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// BotAccessChecker is implemented by the gateway when moderation can refuse a
// bot (a frozen bot, or a bot whose owner is frozen, while frozen accounts
// are banned).
type BotAccessChecker interface {
	BotAPIAccessBlocked(ctx context.Context, botID int64) (bool, error)
}

// checkBotAccess writes the error response and returns false when the bot
// must be refused. A lookup failure is a 500 (retryable), never a 401, so bot
// libraries do not treat a transient error as a revoked token.
func (h *handler) checkBotAccess(w http.ResponseWriter, ctx context.Context, botID int64) bool {
	checker, ok := h.gateway.(BotAccessChecker)
	if !ok || checker == nil {
		return true
	}
	blocked, err := checker.BotAPIAccessBlocked(ctx, botID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return false
	}
	if blocked {
		writeAPIError(w, http.StatusUnauthorized, "BOT_BANNED")
		return false
	}
	return true
}

func (h *handler) log() *zap.Logger {
	if h.logger == nil {
		return zap.NewNop()
	}
	return h.logger
}

func (h *handler) authenticate(ctx context.Context, token string) (int64, bool) {
	if h.bots == nil {
		return 0, false
	}
	botID, secret, ok := domain.ParseBotToken(token)
	// Built-in bots are driven by the server itself. Their secret (when they
	// have one, for signing Mini App launch data) is never a Bot API login.
	if !ok || domain.IsSystemUserID(botID) {
		return 0, false
	}
	profile, found, err := h.bots.BotInfo(ctx, botID)
	if err != nil || !found || profile.TokenSecret != secret {
		return 0, false
	}
	return botID, true
}

func (h *handler) setUserEmojiStatus(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.bots == nil || h.users == nil {
		writeAPIError(w, http.StatusNotImplemented, "BLOCKED_USER_EMOJI_STATUS_SERVICE_MISSING")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	userID, err := strconv.ParseInt(values["user_id"], 10, 64)
	if err != nil || userID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	allowed, err := h.bots.BotEmojiStatusPermission(r.Context(), botID, userID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	if !allowed {
		writeAPIError(w, http.StatusForbidden, "USER_PERMISSION_DENIED")
		return
	}
	var documentID int64
	if raw := strings.TrimSpace(values["emoji_status_custom_emoji_id"]); raw != "" {
		documentID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || documentID < 0 {
			writeAPIError(w, http.StatusBadRequest, "EMOJI_STATUS_INVALID")
			return
		}
	}
	var until int
	if raw := strings.TrimSpace(values["emoji_status_expiration_date"]); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeAPIError(w, http.StatusBadRequest, "EMOJI_STATUS_INVALID")
			return
		}
		until = n
	}
	if _, err := h.users.UpdateEmojiStatus(r.Context(), userID, domain.UserEmojiStatus{DocumentID: documentID, Until: until}); err != nil {
		if errors.Is(err, domain.ErrPremiumRequired) {
			writeAPIError(w, http.StatusBadRequest, "PREMIUM_ACCOUNT_REQUIRED")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR")
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) answerWebAppQuery(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.webapps == nil {
		writeAPIError(w, http.StatusNotImplemented, "BLOCKED_WEBAPP_QUERY_SERVICE_MISSING")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	queryID := strings.TrimSpace(values["web_app_query_id"])
	if queryID == "" {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	result, err := h.inlineResultForWebApp(r, botID, values["result"]) // wave2-updates: every result type
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	inlineID, err := h.webapps.AnswerWebAppQueryFromBotAPI(r.Context(), botID, queryID, result)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	resp := map[string]any{}
	if inlineID != "" {
		resp["inline_message_id"] = inlineID
	}
	writeAPIOK(w, resp)
}

func (h *handler) savePreparedInlineMessage(w http.ResponseWriter, r *http.Request, botID int64) {
	if h.webapps == nil {
		writeAPIError(w, http.StatusNotImplemented, "BLOCKED_PREPARED_INLINE_SERVICE_MISSING")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	userID, err := strconv.ParseInt(values["user_id"], 10, 64)
	if err != nil || userID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	result, err := h.inlineResultForWebApp(r, botID, values["result"]) // wave2-updates: every result type
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	peerTypes := preparedPeerTypesFromAPI(values)
	id, expireDate, err := h.webapps.SavePreparedInlineMessageFromBotAPI(r.Context(), botID, userID, result, peerTypes)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiErrorDescription(err))
		return
	}
	writeAPIOK(w, map[string]any{"id": id, "expiration_date": expireDate})
}

func requestValues(r *http.Request) (map[string]string, error) {
	values, _, err := requestValuesWithFiles(r)
	return values, err
}

// requestValuesWithFiles reads the method parameters. Like telegram-bot-api
// (HttpReader parses the URL query before the body, HttpQuery::get_arg returns
// the first match) the query string is merged with any body type and wins on
// a duplicate key.
func requestValuesWithFiles(r *http.Request) (map[string]string, map[string]uploadedFile, error) {
	if cache, ok := cachedRequestValues(r); ok { // wave4-business
		return cache.copy()
	}
	out, files, err := requestBodyValuesWithFiles(r)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out, files, nil
}

func requestBodyValuesWithFiles(r *http.Request) (map[string]string, map[string]uploadedFile, error) {
	out := map[string]string{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var body map[string]any
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		dec.UseNumber() // exact int64 ids/offsets instead of float64
		if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			// An empty body (a GET with a JSON content type) has no parameters.
			return nil, nil, err
		}
		for k, v := range body {
			switch x := v.(type) {
			case nil:
				// Telegram treats "param": null as the parameter being
				// absent (python-telegram-bot sends offset: null first).
				continue
			case string:
				out[k] = x
			default:
				b, _ := json.Marshal(x)
				out[k] = string(b)
			}
		}
		if _, nested := out["menu_button"]; !nested {
			if _, direct := body["type"]; direct {
				b, _ := json.Marshal(body)
				out["menu_button"] = string(b)
			}
		}
		return out, nil, nil
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		err, _ := r.Context().Value(multipartParseErrorKey{}).(error)
		if err == nil {
			err = r.ParseMultipartForm(maxBotAPIUploadBytes)
		}
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "request body too large") {
				return nil, nil, errors.New("FILE_TOO_BIG")
			}
			return nil, nil, errors.New("FILE_ID_INVALID")
		}
		for k, v := range r.MultipartForm.Value {
			if len(v) > 0 {
				out[k] = v[0]
			}
		}
		files := map[string]uploadedFile{}
		for field, headers := range r.MultipartForm.File {
			if len(headers) == 0 {
				continue
			}
			header := headers[0]
			file, err := header.Open()
			if err != nil {
				return nil, nil, errors.New("FILE_ID_INVALID")
			}
			data, readErr := io.ReadAll(io.LimitReader(file, maxBotAPIUploadBytes+1))
			closeErr := file.Close()
			if readErr != nil {
				return nil, nil, errors.New("FILE_ID_INVALID")
			}
			if closeErr != nil {
				return nil, nil, errors.New("FILE_ID_INVALID")
			}
			if len(data) > maxBotAPIUploadBytes {
				return nil, nil, errors.New("FILE_TOO_BIG")
			}
			files[field] = uploadedFile{
				Name:     header.Filename,
				MimeType: header.Header.Get("Content-Type"),
				Bytes:    data,
			}
		}
		return out, files, nil
	}
	if err := r.ParseForm(); err != nil {
		return nil, nil, err
	}
	for k, v := range r.PostForm {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out, nil, nil
}

func mediaInput(raw string, files map[string]uploadedFile, defaultField string) (locationKey, remoteURL, fileName, mimeType string, fileBytes []byte, ok bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "attach://") {
		field := strings.TrimPrefix(raw, "attach://")
		if file, found := files[field]; found && len(file.Bytes) > 0 {
			return "", "", file.Name, file.MimeType, file.Bytes, true
		}
		return "", "", "", "", nil, false
	}
	if file, found := files[defaultField]; found && len(file.Bytes) > 0 {
		return "", "", file.Name, file.MimeType, file.Bytes, true
	}
	if strings.HasPrefix(strings.ToLower(raw), "http://") || strings.HasPrefix(strings.ToLower(raw), "https://") {
		return "", raw, "", "", nil, true
	}
	if key, decoded := decodeBotAPIFileID(raw); decoded {
		return key, "", "", "", nil, true
	}
	return "", "", "", "", nil, false
}

func menuButtonFromAPI(raw string) (domain.BotMenuButton, error) {
	if strings.TrimSpace(raw) == "" {
		return domain.BotMenuButton{Type: domain.BotMenuButtonDefault}, nil
	}
	var payload struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		WebApp struct {
			URL string `json:"url"`
		} `json:"web_app"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return domain.BotMenuButton{}, err
	}
	switch payload.Type {
	case "default":
		return domain.BotMenuButton{Type: domain.BotMenuButtonDefault}, nil
	case "commands":
		return domain.BotMenuButton{Type: domain.BotMenuButtonCommands}, nil
	case "web_app":
		return domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: payload.Text, URL: payload.WebApp.URL}, nil
	default:
		return domain.BotMenuButton{}, fmt.Errorf("unknown menu button type")
	}
}

func apiMenuButton(button domain.BotMenuButton) map[string]any {
	switch button.Type {
	case domain.BotMenuButtonCommands:
		return map[string]any{"type": "commands"}
	case domain.BotMenuButtonWebView:
		return map[string]any{
			"type": "web_app",
			"text": button.Text,
			"web_app": map[string]any{
				"url": button.URL,
			},
		}
	default:
		return map[string]any{"type": "default"}
	}
}

func writeAPIOK(w http.ResponseWriter, result any) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": result})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func randomNonZeroInt64() int64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UnixNano()
	}
	v := int64(binary.LittleEndian.Uint64(b[:]) & 0x7fffffffffffffff)
	if v == 0 {
		return time.Now().UnixNano()
	}
	return v
}
