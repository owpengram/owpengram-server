package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/safehttp"
)

const (
	webhookScanInterval = 250 * time.Millisecond
	webhookLeaseTTL     = 30 * time.Second
	webhookIdleDelay    = time.Hour
	webhookBotWorkers   = 16
	webhookHTTPWorkers  = 64
	webhookDueBatch     = 64
)

type webhookDispatcher struct {
	control GatewayWebhookControl
	gateway GatewayService
	client  *http.Client
	logger  *zap.Logger
	botSem  chan struct{}
	httpSem chan struct{}
	// allowPrivate is WithPrivateWebhookNetworks, for clients built per
	// webhook (custom certificate / ip_address).
	allowPrivate bool
	custom       webhookClientCache
	// replies runs a method call the bot returned in its webhook response;
	// nil ignores such calls.
	replies webhookReplyExecutor
}

// webhookReplyExecutor runs a Bot API method found in a webhook response.
type webhookReplyExecutor interface {
	executeWebhookReply(ctx context.Context, botID int64, contentType string, body []byte)
}

func newWebhookHTTPClient() *http.Client {
	return webhookHTTPClient(false)
}

// webhookHTTPClient never uses a proxy (it would hide the real destination from
// the dial check) and, unless allowPrivateNetworks is set, only dials public
// addresses, so a bot cannot point its webhook at the server's own network.
func webhookHTTPClient(allowPrivateNetworks bool) *http.Client {
	dial := safehttp.DialContext
	if allowPrivateNetworks {
		dial = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			// A redirect could leak X-Telegram-Bot-Api-Secret-Token to another host.
			return http.ErrUseLastResponse
		},
	}
}

func runWebhookDispatcher(ctx context.Context, control GatewayWebhookControl, gateway GatewayService, client *http.Client, allowPrivate bool, replies webhookReplyExecutor, logger *zap.Logger) {
	if control == nil || gateway == nil {
		return
	}
	if client == nil {
		client = newWebhookHTTPClient()
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	d := &webhookDispatcher{
		control: control, gateway: gateway, client: client, logger: logger,
		botSem: make(chan struct{}, webhookBotWorkers), httpSem: make(chan struct{}, webhookHTTPWorkers),
		allowPrivate: allowPrivate, replies: replies,
	}
	d.scan(ctx)
	ticker := time.NewTicker(webhookScanInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.scan(ctx)
		}
	}
}

func (d *webhookDispatcher) scan(ctx context.Context) {
	configs, err := d.control.ListDueBotAPIWebhooks(ctx, webhookDueBatch)
	if err != nil {
		d.logger.Warn("list due bot api webhooks", zap.Error(err))
		return
	}
	for _, config := range configs {
		select {
		case d.botSem <- struct{}{}:
			go func(config domain.BotAPIWebhook) {
				defer func() { <-d.botSem }()
				d.deliver(ctx, config)
			}(config)
		default:
			return
		}
	}
}

func (d *webhookDispatcher) deliver(parent context.Context, candidate domain.BotAPIWebhook) {
	ctx, cancel := context.WithTimeout(parent, webhookLeaseTTL)
	defer cancel()
	owner := randomBotAPIOwner()
	acquired, err := d.control.AcquireBotAPIWebhookLease(ctx, candidate.BotUserID, owner, webhookLeaseTTL)
	if err != nil {
		d.logger.Warn("acquire bot api webhook lease", zap.Int64("bot_user_id", candidate.BotUserID), zap.Error(err))
		return
	}
	if !acquired {
		return
	}
	released := false
	defer func() {
		if released {
			return
		}
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer releaseCancel()
		_ = d.control.ReleaseBotAPIWebhookLease(releaseCtx, candidate.BotUserID, owner)
	}()

	// Re-read after taking the lease so a stale due-list row can never deliver to
	// a URL that has since been deleted or replaced.
	config, found, err := d.control.BotAPIWebhook(ctx, candidate.BotUserID)
	if err != nil || !found {
		return
	}
	events, err := d.gateway.BotAPIUpdates(ctx, config.BotUserID, 0)
	if err != nil {
		d.fail(ctx, config, owner, fmt.Errorf("load updates: %w", err))
		released = true
		return
	}
	if len(events) == 0 {
		err = d.control.RecordBotAPIWebhookSuccess(ctx, config.BotUserID, owner, time.Now().Add(webhookIdleDelay))
		if err != nil {
			d.logger.Warn("idle bot api webhook", zap.Int64("bot_user_id", config.BotUserID), zap.Error(err))
		}
		released = err == nil
		return
	}

	limit := config.MaxConnections
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	if limit > len(events) {
		limit = len(events)
	}
	type delivery struct {
		index    int
		updateID int64
		err      error
	}
	results := make(chan delivery, limit)
	for i := 0; i < limit; i++ {
		// Confirm by the Bot API update_id, the id the bot sees: pre-checkout
		// queries and ephemeral messages have no pts.
		updateID := botAPIEventUpdateID(events[i])
		// wave2-profile: like Telegram, a message update older than 24 hours
		// is dropped instead of delivered.
		if botAPIUpdateExpired(events[i], botAPITransportNow()) {
			results <- delivery{index: i, updateID: updateID}
			continue
		}
		item, _, ok := apiUpdate(events[i])
		if !ok {
			// getUpdates skips an update it cannot project; the webhook must
			// too, or that update would block the queue forever.
			d.logger.Debug("skip unprojectable bot api update", zap.Int64("bot_user_id", config.BotUserID), zap.Int64("update_id", updateID))
			results <- delivery{index: i, updateID: updateID}
			continue
		}
		payload, err := json.Marshal(item)
		if err != nil {
			d.logger.Warn("skip unencodable bot api update", zap.Int64("bot_user_id", config.BotUserID), zap.Int64("update_id", updateID), zap.Error(err))
			results <- delivery{index: i, updateID: updateID}
			continue
		}
		go func(index int, updateID int64, payload []byte) {
			select {
			case d.httpSem <- struct{}{}:
				defer func() { <-d.httpSem }()
			case <-ctx.Done():
				results <- delivery{index: index, updateID: updateID, err: ctx.Err()}
				return
			}
			results <- delivery{index: index, updateID: updateID, err: d.post(ctx, config, payload)}
		}(i, updateID, payload)
	}
	deliveries := make([]delivery, limit)
	for i := 0; i < limit; i++ {
		result := <-results
		deliveries[result.index] = result
	}
	confirmedID := int64(0)
	var firstErr error
	for _, result := range deliveries {
		if result.err != nil {
			firstErr = result.err
			break
		}
		if result.updateID > confirmedID {
			confirmedID = result.updateID
		}
	}
	if confirmedID > 0 {
		if err := d.control.ConfirmBotAPIWebhookDelivery(ctx, config.BotUserID, confirmedID); err != nil {
			firstErr = fmt.Errorf("confirm update %d: %w", confirmedID, err)
		}
	}
	if firstErr != nil {
		d.fail(ctx, config, owner, firstErr)
		released = true
		return
	}
	nextAttempt := time.Now()
	if limit == len(events) && len(events) < 100 {
		nextAttempt = nextAttempt.Add(webhookIdleDelay)
	}
	if err := d.control.RecordBotAPIWebhookSuccess(ctx, config.BotUserID, owner, nextAttempt); err != nil {
		d.logger.Warn("complete bot api webhook", zap.Int64("bot_user_id", config.BotUserID), zap.Error(err))
		return
	}
	released = true
}

func (d *webhookDispatcher) post(ctx context.Context, config domain.BotAPIWebhook, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, config.URL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if config.SecretToken != "" {
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", config.SecretToken)
	}
	client, err := d.clientFor(config)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		// WebhookActor's last_error_message text.
		return fmt.Errorf("Wrong response from the webhook: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWebhookReplyBytes+1))
	if err != nil || len(bytes.TrimSpace(body)) == 0 || len(body) > maxWebhookReplyBytes || d.replies == nil {
		// The update was accepted; a broken or oversized reply body is not a
		// delivery failure (Telegram ignores it as well).
		return nil
	}
	// The bot may answer the update with a method call in the response body
	// (WebhookActor::handle). Run it; its result goes nowhere, like Telegram.
	replyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), webhookReplyTimeout)
	defer cancel()
	d.replies.executeWebhookReply(replyCtx, config.BotUserID, resp.Header.Get("Content-Type"), body)
	return nil
}

const (
	maxWebhookReplyBytes = maxBotAPIRequestBytes
	// webhookReplyTimeout keeps a slow reply inside the delivery lease.
	webhookReplyTimeout = 10 * time.Second
)

// botAPIEventUpdateID is the update_id apiUpdate puts in the update.
func botAPIEventUpdateID(event domain.UpdateEvent) int64 {
	if event.BotAPIUpdateID > 0 {
		return event.BotAPIUpdateID
	}
	return int64(event.Pts)
}

// webhookReplyRefusedMethods are never run from a webhook response
// (WebhookActor::handle refuses them and every get* method).
var webhookReplyRefusedMethods = map[string]bool{
	"setwebhook": true, "deletewebhook": true, "close": true, "logout": true,
}

func (h *handler) executeWebhookReply(ctx context.Context, botID int64, contentType string, body []byte) {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" || strings.HasPrefix(strings.ToLower(contentType), "text/plain") {
		if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '{' {
			contentType = "application/json"
		} else {
			contentType = "application/x-www-form-urlencoded"
		}
	}
	newRequest := func() *http.Request {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		return req
	}
	values, err := requestValues(newRequest())
	if err != nil {
		return
	}
	method := strings.ToLower(strings.TrimSpace(values["method"]))
	if method == "" || strings.HasPrefix(method, "get") || webhookReplyRefusedMethods[method] {
		return
	}
	recorder := &webhookReplyRecorder{header: http.Header{}}
	if !h.checkBotAccess(recorder, ctx, botID) {
		return
	}
	h.dispatch(recorder, newRequest(), botID, method)
	if recorder.status >= http.StatusMultipleChoices {
		h.log().Debug("webhook reply method failed", zap.Int64("bot_user_id", botID), zap.String("method", method),
			zap.Int("status", recorder.status), zap.String("response", recorder.body.String()))
	}
}

// webhookReplyRecorder keeps the result of a webhook reply method for logging.
type webhookReplyRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *webhookReplyRecorder) Header() http.Header { return r.header }

func (r *webhookReplyRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *webhookReplyRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if r.body.Len() < 4096 {
		r.body.Write(p[:min(len(p), 4096-r.body.Len())])
	}
	return len(p), nil
}

func (d *webhookDispatcher) fail(ctx context.Context, config domain.BotAPIWebhook, owner string, cause error) {
	exponent := config.FailureCount
	if exponent < 0 {
		exponent = 0
	}
	if exponent > 8 {
		exponent = 8
	}
	delay := time.Second * time.Duration(1<<exponent)
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	// Small deterministic jitter prevents synchronized retries without a global RNG lock.
	delay += time.Duration(config.BotUserID&255) * time.Millisecond
	message := cause.Error()
	if err := d.control.RecordBotAPIWebhookFailure(ctx, config.BotUserID, owner, time.Now().Add(delay), message); err != nil {
		d.logger.Warn("record bot api webhook failure", zap.Int64("bot_user_id", config.BotUserID), zap.Error(err))
		return
	}
	d.logger.Warn("bot api webhook delivery failed", zap.Int64("bot_user_id", config.BotUserID), zap.Duration("retry_in", delay), zap.String("reason", message))
}
