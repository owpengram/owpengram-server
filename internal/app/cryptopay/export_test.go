package cryptopay

import "context"

// RefreshNowPaymentsMinimum runs one pass of the minimum payment check
// (npMinimumLoop) for the tests.
func RefreshNowPaymentsMinimum(ctx context.Context, s *Service) { s.npRefreshMinimum(ctx) }
