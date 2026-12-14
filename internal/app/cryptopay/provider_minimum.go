package cryptopay

// NOWPayments' minimum payment.
//
// NOWPayments refuses a payment worth less than a per-coin minimum, which
// depends on the coin and on the payout currency of the account
// (GET /v1/min-amount). POST /v1/invoice without pay_currency (ours) does
// not check it: the invoice is created, and its hosted page answers
// "Payment unavailable" ("below the minimum supported for payment") for
// every coin the buyer picks whose minimum is above the price. So a Stars
// package below every coin's minimum cannot be paid at all.
//
// While NOWPayments takes app checkouts, npMinimumLoop asks
// GET /v1/min-amount for every coin enabled on the account
// (GET /v1/merchant/coins), with currency_to left out (NOWPayments then
// uses the account's payout currency, the way it routes the payment) and
// fiat_equivalent=usd, every npMinRefresh. The smallest USD equivalent is
// the floor: packages priced below it are left out of every package list
// (Packages: the apps' Top Up and Gift Stars options, @premiumbot) and of
// new checkouts, since no coin could pay them. A package at or above the
// floor stays even when some coins cannot pay it; NOWPayments' page says so
// for those coins.
//
// The check fails open: until it has an answer for every coin (the API
// down, a key change, a coin it cannot price), nothing is hidden.

import (
	"context"
	"errors"
	"math/big"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay/nowpayments"
)

// ErrBelowProviderMinimum: NOWPayments refused the invoice because its
// price is below the smallest payment it accepts.
var ErrBelowProviderMinimum = errors.New("this package costs less than the smallest payment the payment service accepts: close the page and choose a bigger package")

const (
	npMinRefresh     = 6 * time.Hour
	npMinRetry       = 15 * time.Minute
	npMinTick        = time.Minute
	npMinMaxCoins    = 400
	npMinCallTimeout = 10 * time.Second
	// npPayoutGuess is the payout currency named in the minimum query when
	// NOWPayments cannot work it out itself ("not convertable to false"):
	// USDT on Tron, its most common payout. It only affects which small
	// packages are hidden, never a payment.
	npPayoutGuess = "usdttrc20"
)

// npMinimum is one measurement of NOWPayments' minimum payment.
type npMinimum struct {
	key       string // the configuration measured (API base and key; memory only)
	cents     int64  // the floor in USD cents; 0 = unknown
	coin      string // the coin with the smallest minimum
	coins     int    // coins measured
	checkedAt time.Time
	failed    bool
}

func npMinKey(rt *npRuntime) string {
	if rt == nil || rt.client == nil {
		return ""
	}
	return rt.client.BaseURL() + "\x00" + rt.apiKey
}

// npMinimumFor is the floor measured for rt, or nil when there is none.
func (s *Service) npMinimumFor(rt *npRuntime) *npMinimum {
	if rt == nil {
		return nil
	}
	m := s.npMin.Load()
	if m == nil || m.cents <= 0 || m.key != npMinKey(rt) {
		return nil
	}
	return m
}

// npPayable leaves out the packages below NOWPayments' minimum payment
// while NOWPayments takes app checkouts.
func (s *Service) npPayable(pkgs []Package) []Package {
	m := s.npMinimumFor(s.npActive())
	if m == nil {
		return pkgs
	}
	out := make([]Package, 0, len(pkgs))
	for _, p := range pkgs {
		if p.USDCents >= m.cents {
			out = append(out, p)
		}
	}
	return out
}

// npMinimumLoop keeps the minimum payment measured while NOWPayments takes
// app checkouts.
func (s *Service) npMinimumLoop(ctx context.Context) {
	t := time.NewTicker(npMinTick)
	defer t.Stop()
	for {
		s.npRefreshMinimum(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// npRefreshMinimum measures the minimum payment again when it is due: never
// measured for this configuration, older than npMinRefresh, or npMinRetry
// after a failed measurement (which keeps the last complete one).
func (s *Service) npRefreshMinimum(ctx context.Context) {
	rt := s.npActive()
	if rt == nil {
		return
	}
	key := npMinKey(rt)
	prev := s.npMin.Load()
	if prev != nil && prev.key == key {
		wait := npMinRefresh
		if prev.failed {
			wait = npMinRetry
		}
		if s.now().Sub(prev.checkedAt) < wait {
			return
		}
	}
	next := s.npMeasureMinimum(ctx, rt)
	if ctx.Err() != nil {
		return
	}
	next.key, next.checkedAt = key, s.now()
	if next.failed && prev != nil && prev.key == key {
		next.cents, next.coin, next.coins = prev.cents, prev.coin, prev.coins
	}
	s.npMin.Store(next)
}

func (s *Service) npMeasureMinimum(ctx context.Context, rt *npRuntime) *npMinimum {
	out := &npMinimum{}
	cctx, cancel := context.WithTimeout(ctx, npMinCallTimeout)
	coins, err := rt.client.MerchantCoins(cctx)
	cancel()
	if err != nil {
		s.log.Warn("cryptopay: NOWPayments minimum payment: the coin list could not be read; no package is hidden", zap.Error(err))
		out.failed = true
		return out
	}
	if len(coins) > npMinMaxCoins {
		s.log.Info("cryptopay: NOWPayments minimum payment: only the first coins are checked", zap.Int("coins", len(coins)), zap.Int("checked", npMinMaxCoins))
		coins = coins[:npMinMaxCoins]
	}
	failures := 0
	var firstErr error
	var perCoin []npCoinMinimum
	var unpayable []string
	defer func() { s.logPerCoinMinimums(perCoin, unpayable) }()
	for _, coin := range coins {
		if ctx.Err() != nil {
			out.failed = true
			return out
		}
		cctx, cancel := context.WithTimeout(ctx, npMinCallTimeout)
		m, err := rt.client.MinAmount(cctx, coin)
		cancel()
		if nowpayments.IsNotConvertible(err) {
			cctx, cancel := context.WithTimeout(ctx, npMinCallTimeout)
			m, err = rt.client.MinAmountTo(cctx, coin, npPayoutGuess)
			cancel()
		}
		if nowpayments.IsNotConvertible(err) {
			// The coin cannot be paid with now: it does not lower the floor
			// and is not a measuring failure.
			unpayable = append(unpayable, strings.ToUpper(strings.TrimSpace(coin)))
			continue
		}
		cents, ok := int64(0), false
		if err == nil {
			cents, ok = usdCentsCeil(m.FiatEquivalent.String())
			if !ok {
				err = errors.New("NOWPayments API: fiat_equivalent " + m.FiatEquivalent.String() + " is not a positive amount")
			}
		}
		if err != nil {
			failures++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out.coins++
		perCoin = append(perCoin, npCoinMinimum{coin: strings.ToUpper(strings.TrimSpace(coin)), cents: cents})
		if out.cents == 0 || cents < out.cents {
			out.cents, out.coin = cents, strings.ToUpper(strings.TrimSpace(coin))
		}
	}
	if failures > 0 {
		// A coin that could not be priced may be the cheapest one.
		s.log.Warn("cryptopay: NOWPayments minimum payment: some coins could not be checked; no package is hidden",
			zap.Int("failed", failures), zap.Int("coins", len(coins)), zap.Error(firstErr))
		out.failed, out.cents, out.coin = true, 0, ""
		return out
	}
	if out.cents > 0 {
		s.log.Info("cryptopay: NOWPayments minimum payment", zap.String("usd", FormatUSD(out.cents)),
			zap.String("coin", out.coin), zap.Int("coins", out.coins))
	}
	return out
}

// npCoinMinimum is one coin's measured minimum payment in USD cents.
type npCoinMinimum struct {
	coin  string
	cents int64
}

// logPerCoinMinimums writes one line with every measured coin's minimum,
// cheapest first, so the operator can pick package prices that enough coins
// can pay.
func (s *Service) logPerCoinMinimums(in []npCoinMinimum, unpayable []string) {
	if len(unpayable) > 0 {
		sort.Strings(unpayable)
		s.log.Info("cryptopay: NOWPayments coins not convertible to the payout now", zap.Int("coins", len(unpayable)), zap.String("list", strings.Join(unpayable, " ")))
	}
	if len(in) == 0 {
		return
	}
	sort.Slice(in, func(i, j int) bool {
		if in[i].cents != in[j].cents {
			return in[i].cents < in[j].cents
		}
		return in[i].coin < in[j].coin
	})
	parts := make([]string, 0, len(in))
	for _, c := range in {
		parts = append(parts, c.coin+"="+FormatUSD(c.cents))
	}
	s.log.Info("cryptopay: NOWPayments minimum payment per coin", zap.Int("coins", len(in)), zap.String("minimums", strings.Join(parts, " ")))
}

// usdCentsCeil is a positive USD amount ("2.1834") in cents, rounded up.
func usdCentsCeil(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	r, ok := new(big.Rat).SetString(v)
	if !ok || r.Sign() <= 0 || strings.ContainsAny(v, "/") {
		return 0, false
	}
	c := ceilRat(r.Mul(r, big.NewRat(100, 1)))
	if !c.IsInt64() || c.Int64() <= 0 {
		return 0, false
	}
	return c.Int64(), true
}
