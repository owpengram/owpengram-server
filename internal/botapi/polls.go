package botapi

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// Telegram lets the newest getUpdates (or setWebhook) win: the running long
// poll is answered with 409 "Conflict: terminated by other getUpdates
// request; ..." and the new request is served (telegram-bot-api Client.cpp
// do_get_updates -> abort_long_poll(false); process_set_webhook_query ->
// abort_long_poll(true)). botAPIPollRegistry does that inside one process;
// GatewayPollLeaseTakeover does it across gateway instances.

var (
	errPollTerminatedByGetUpdates = errors.New(apiConflictOtherGetUpdates)
	errPollTerminatedBySetWebhook = errors.New(apiConflictTerminatedBySetHook)
)

// botAPIPollTakeoverWait bounds how long a new request waits for the request
// it terminated to answer and release its lease.
var botAPIPollTakeoverWait = 5 * time.Second

type botAPIPollRegistry struct {
	mu     sync.Mutex
	active map[int64]*botAPIPoll
}

type botAPIPoll struct {
	registry *botAPIPollRegistry
	botID    int64
	ctx      context.Context
	cancel   context.CancelCauseFunc
	done     chan struct{}
	once     sync.Once
}

// start registers a request that owns the bot's update stream. A running
// owner is cancelled with cause and awaited, so its lease is released before
// the new one is taken. The returned poll must be finished.
func (p *botAPIPollRegistry) start(parent context.Context, botID int64, cause error) (*botAPIPoll, error) {
	ctx, cancel := context.WithCancelCause(parent)
	poll := &botAPIPoll{registry: p, botID: botID, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	p.mu.Lock()
	if p.active == nil {
		p.active = make(map[int64]*botAPIPoll)
	}
	previous := p.active[botID]
	p.active[botID] = poll
	p.mu.Unlock()
	if previous != nil {
		previous.cancel(cause)
		timer := time.NewTimer(botAPIPollTakeoverWait)
		defer timer.Stop()
		select {
		case <-previous.done:
		case <-timer.C:
		case <-ctx.Done():
			err := context.Cause(ctx)
			poll.finish()
			return nil, err
		}
	}
	return poll, nil
}

// terminated reports the 409 cause when a newer request took over.
func (poll *botAPIPoll) terminated() error {
	cause := context.Cause(poll.ctx)
	if errors.Is(cause, errPollTerminatedByGetUpdates) || errors.Is(cause, errPollTerminatedBySetWebhook) {
		return cause
	}
	return nil
}

func (poll *botAPIPoll) finish() {
	poll.once.Do(func() {
		p := poll.registry
		p.mu.Lock()
		if p.active[poll.botID] == poll {
			delete(p.active, poll.botID)
		}
		p.mu.Unlock()
		poll.cancel(nil)
		close(poll.done)
	})
}

// GatewayPollLeaseTakeover lets a new getUpdates/setWebhook take the
// cross-instance poll lease from a request served by another gateway
// instance. The old request notices on its next lease renewal and answers 409.
type GatewayPollLeaseTakeover interface {
	TakeOverBotAPIPollLease(ctx context.Context, botID int64, owner string, ttl time.Duration) error
	// RenewBotAPIPollLease extends the lease only while owner still holds it.
	RenewBotAPIPollLease(ctx context.Context, botID int64, owner string, ttl time.Duration) (bool, error)
}

// tdInteger parses an integer argument the way telegram-bot-api's
// get_integer_arg does: missing -> fallback, otherwise td::to_integer (an
// optional '-' and the leading digits; anything else reads as 0), clamped to
// [lo, hi]. Telegram never rejects an out-of-range limit/timeout/offset.
func tdInteger(raw string, fallback, lo, hi int64) int64 {
	raw = strings.TrimSpace(raw)
	value := fallback
	if raw != "" {
		value = tdToInteger(raw)
	}
	if value < lo {
		return lo
	}
	if value > hi {
		return hi
	}
	return value
}

func tdToInteger(raw string) int64 {
	negative := false
	if strings.HasPrefix(raw, "-") {
		negative = true
		raw = raw[1:]
	}
	var value int64
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < '0' || c > '9' {
			break
		}
		if value > (1<<62)/10 {
			break
		}
		value = value*10 + int64(c-'0')
	}
	if negative {
		return -value
	}
	return value
}
