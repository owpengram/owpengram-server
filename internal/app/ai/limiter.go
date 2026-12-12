package ai

import (
	"context"
	"sync/atomic"

	"telesrv/internal/domain"
)

// ConcurrencyLimiter bounds how many requests run against one model server
// at once and how many may wait for a turn. A CPU model answers one or two
// requests at a time; without the bound a burst of translations would pile
// up inside llama-server until every one of them times out. With it, extra
// requests fail fast with domain.ErrAIComposeProviderBusy (mapped to the same
// "timeout" errors clients already handle) and the queue stays short enough
// to finish within the request deadline.
//
// One limiter is shared by every provider instance that talks to the same
// model server (AI compose and translation build separate instances).
type ConcurrencyLimiter struct {
	slots   chan struct{}
	admit   chan struct{}
	waiting atomic.Int64
	running atomic.Int64
}

// NewConcurrencyLimiter returns nil (no limit) when concurrency <= 0. queue
// is the number of requests allowed to wait beyond the running ones; a
// negative queue means "same as concurrency".
func NewConcurrencyLimiter(concurrency, queue int) *ConcurrencyLimiter {
	if concurrency <= 0 {
		return nil
	}
	if queue < 0 {
		queue = concurrency
	}
	return &ConcurrencyLimiter{
		slots: make(chan struct{}, concurrency),
		admit: make(chan struct{}, concurrency+queue),
	}
}

// Acquire waits for a slot. It returns domain.ErrAIComposeProviderBusy at once when
// the queue is full and domain.ErrAIComposeProviderTimeout when ctx ends while
// waiting. The returned release must be called exactly once.
func (l *ConcurrencyLimiter) Acquire(ctx context.Context) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	select {
	case l.admit <- struct{}{}:
	default:
		return nil, domain.ErrAIComposeProviderBusy
	}
	l.waiting.Add(1)
	select {
	case l.slots <- struct{}{}:
		l.waiting.Add(-1)
		l.running.Add(1)
	case <-ctx.Done():
		l.waiting.Add(-1)
		<-l.admit
		return nil, domain.ErrAIComposeProviderTimeout
	}
	var released atomic.Bool
	return func() {
		if released.Swap(true) {
			return
		}
		l.running.Add(-1)
		<-l.slots
		<-l.admit
	}, nil
}

// Stats reports requests running and waiting (for logs and tests).
func (l *ConcurrencyLimiter) Stats() (running, waiting int) {
	if l == nil {
		return 0, 0
	}
	return int(l.running.Load()), int(l.waiting.Load())
}
