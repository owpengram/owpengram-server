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
// fiat_equivalent=usd, every npMinRefresh.
//
// The floor is the HIGHEST minimum among the popular coins (npPopularCoins)
// that the account has enabled and that were measured, times npMinMargin
// (minimums float with the rates), rounded up to the cent: a package at the
// floor can be paid with every popular coin, not just with the one coin
// whose minimum happens to be the lowest. Without any popular coin measured
// it is the cheapest coin's minimum (times the same margin).
//
// Packages priced below the floor are left out; when that hides any, the
// list starts with a minimum package just at or above the floor, priced at
// the per-Star price of the next package still offered (npShapePackages).
// That one list (npPayable) is what every place offering or selling app
// checkouts uses: the apps' Top Up and Gift Stars options, the payment form
// checks, the checkout and its NOWPayments invoice, the admin view. A form
// issued before the list changed fails as an amount mismatch.
//
// The check fails open: until it has an answer for every coin (the API
// down, a key change, a coin it cannot price), nothing is hidden.

import (
	"context"
	"errors"
	"fmt"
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
	// npMinPackageStep rounds the added minimum package up to whole 50s of
	// Stars.
	npMinPackageStep = 50
)

// npMinMargin is the safety margin on the measured minimum: 1.10.
var npMinMargin = big.NewRat(11, 10)

// npPopularCoins are the coins whose minimums set the floor (lowercase
// NOWPayments tickers). Niche coins with high minimums (XMR, ZEC) and junk
// coins with low ones are left out on purpose.
var npPopularCoins = map[string]bool{
	"btc": true, "eth": true, "usdttrc20": true, "usdterc20": true, "usdtton": true, "usdtbsc": true,
	"usdtsol": true, "usdtmatic": true, "usdc": true, "usdcsol": true, "usdcbase": true, "ton": true,
	"trx": true, "ltc": true, "sol": true, "bnbbsc": true, "doge": true,
}

// npMinimum is one measurement of NOWPayments' minimum payment.
type npMinimum struct {
	key       string // the configuration measured (API base and key; memory only)
	cents     int64  // the floor in USD cents, margin included; 0 = unknown
	coin      string // the coin whose minimum set the floor
	coinCents int64  // that coin's minimum, without the margin
	popular   bool   // set by the popular coins (else: the cheapest coin)
	coins     int    // coins measured
	checkedAt time.Time
	failed    bool
}

// rule describes how the floor was set, for the admin view and the log.
func (m *npMinimum) rule() string {
	if m.popular {
		return "highest popular-coin minimum"
	}
	return "cheapest coin (no popular coin measured)"
}

// npFloor sets the floor from the measured minimums: the highest popular
// coin's minimum, else the cheapest coin's, times npMinMargin, rounded up
// to the cent. ok=false when nothing was measured.
func npFloor(in []npCoinMinimum) (floor int64, by npCoinMinimum, popular, ok bool) {
	for _, c := range in {
		if c.fiat == nil || c.fiat.Sign() <= 0 {
			continue
		}
		pop := npPopularCoins[strings.ToLower(c.coin)]
		switch {
		case !ok, pop && !popular:
			by, popular, ok = c, pop, true
		case pop && c.fiat.Cmp(by.fiat) > 0:
			by = c
		case !pop && !popular && c.fiat.Cmp(by.fiat) < 0:
			by = c
		}
	}
	if !ok {
		return 0, npCoinMinimum{}, false, false
	}
	x := new(big.Rat).Mul(by.fiat, npMinMargin)
	x.Mul(x, big.NewRat(100, 1))
	c := ceilRat(x)
	if !c.IsInt64() || c.Int64() <= 0 {
		return 0, npCoinMinimum{}, false, false
	}
	return c.Int64(), by, popular, true
}

// npShapePackages is the package list for a floor (USD cents): the
// packages priced below it are left out, and when that hides any, the list
// starts with a minimum package just at or above the floor at the per-Star
// price of the cheapest package still offered: Stars = floor / that price,
// rounded up to npMinPackageStep, priced at Stars times that price rounded
// up to the cent. No minimum package when it would not be smaller than that
// package (or would repeat a package's Stars). added is the minimum package
// (nil = none).
func npShapePackages(pkgs []Package, floor int64) (out []Package, added *Package) {
	if floor <= 0 {
		return append([]Package(nil), pkgs...), nil
	}
	hidden := false
	var next *Package
	for i, p := range pkgs {
		if p.USDCents < floor {
			hidden = true
			continue
		}
		out = append(out, p)
		if next == nil || p.USDCents < next.USDCents || (p.USDCents == next.USDCents && p.Stars < next.Stars) {
			next = &pkgs[i]
		}
	}
	if !hidden || next == nil || next.Stars <= 0 {
		return out, nil
	}
	perStar := big.NewRat(next.USDCents, next.Stars) // cents per Star
	stars := ceilRat(new(big.Rat).Quo(big.NewRat(floor, 1), perStar))
	stars = ceilDiv(stars, big.NewInt(npMinPackageStep))
	stars.Mul(stars, big.NewInt(npMinPackageStep))
	if !stars.IsInt64() || stars.Int64() >= next.Stars {
		return out, nil
	}
	for _, p := range out {
		if p.Stars == stars.Int64() {
			return out, nil
		}
	}
	price := ceilRat(new(big.Rat).Mul(new(big.Rat).SetInt(stars), perStar))
	if !price.IsInt64() || price.Int64() < floor {
		return out, nil
	}
	min := Package{Stars: stars.Int64(), USDCents: price.Int64()}
	return append([]Package{min}, out...), &min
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

// npPayable is the package list app checkouts sell while NOWPayments takes
// them: shaped by its minimum payment (npShapePackages) once measured, else
// pkgs as they are.
func (s *Service) npPayable(pkgs []Package) []Package {
	m := s.npMinimumFor(s.npActive())
	if m == nil {
		return pkgs
	}
	out, _ := npShapePackages(pkgs, m.cents)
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
		var fiat *big.Rat
		if err == nil {
			cents, ok = usdCentsCeil(m.FiatEquivalent.String())
			fiat, _ = new(big.Rat).SetString(strings.TrimSpace(m.FiatEquivalent.String()))
			if !ok || fiat == nil {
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
		perCoin = append(perCoin, npCoinMinimum{coin: strings.ToUpper(strings.TrimSpace(coin)), cents: cents, fiat: fiat})
	}
	if failures > 0 {
		// A coin that could not be priced may be the cheapest one.
		s.log.Warn("cryptopay: NOWPayments minimum payment: some coins could not be checked; no package is hidden",
			zap.Int("failed", failures), zap.Int("coins", len(coins)), zap.Error(firstErr))
		out.failed = true
		return out
	}
	floor, by, popular, ok := npFloor(perCoin)
	if !ok {
		return out
	}
	out.cents, out.coin, out.coinCents, out.popular = floor, by.coin, by.cents, popular
	_, added := npShapePackages(rt.packages, floor)
	s.log.Info("cryptopay: NOWPayments minimum payment", zap.String("floor_usd", FormatUSD(out.cents)),
		zap.String("coin", out.coin), zap.String("coin_min_usd", FormatUSD(out.coinCents)), zap.String("margin", npMinMargin.FloatString(2)),
		zap.String("rule", out.rule()), zap.String("minimum_package", npMinimumPackageText(rt.packages, out.cents, added)),
		zap.Int("coins", out.coins))
	return out
}

// npMinimumPackageText describes the first package offered at a floor:
// the added minimum package, or the standard one that already starts there.
func npMinimumPackageText(pkgs []Package, floor int64, added *Package) string {
	if added != nil {
		return fmt.Sprintf("%d Stars = %s (added)", added.Stars, added.USD())
	}
	shaped, _ := npShapePackages(pkgs, floor)
	var first *Package
	for i, p := range shaped {
		if first == nil || p.USDCents < first.USDCents {
			first = &shaped[i]
		}
	}
	if first == nil {
		return "none (every package is below the floor)"
	}
	return fmt.Sprintf("%d Stars = %s (standard)", first.Stars, first.USD())
}

// npCoinMinimum is one coin's measured minimum payment in USD cents.
type npCoinMinimum struct {
	coin  string
	cents int64
	fiat  *big.Rat // the exact USD equivalent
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
