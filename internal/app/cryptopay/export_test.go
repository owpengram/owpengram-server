package cryptopay

import (
	"context"
	"time"
)

// RefreshNowPaymentsMinimum runs one pass of the minimum payment check
// (npMinimumLoop) for the tests.
func RefreshNowPaymentsMinimum(ctx context.Context, s *Service) { s.npRefreshMinimum(ctx) }

// ForceNowPaymentsMinimum measures the minimum payment again now, however
// recent the last measurement is.
func ForceNowPaymentsMinimum(ctx context.Context, s *Service) {
	if m := s.npMin.Load(); m != nil {
		c := *m
		c.checkedAt = time.Time{}
		s.npMin.Store(&c)
	}
	s.npRefreshMinimum(ctx)
}

// SetNowPaymentsMinimumSleep replaces the waits between the minimum calls
// (spacing and backoff): sleep gets each wait instead of waiting.
func SetNowPaymentsMinimumSleep(s *Service, sleep func(time.Duration)) {
	s.npMinSleep = func(ctx context.Context, d time.Duration) bool {
		sleep(d)
		return ctx.Err() == nil
	}
}

// PollNowPayments runs one pass of the NOWPayments poller (npLoop).
func PollNowPayments(ctx context.Context, s *Service) { s.npPoll(ctx) }
