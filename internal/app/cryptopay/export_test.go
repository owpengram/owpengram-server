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
