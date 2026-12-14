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
// GET /v1/min-amount, with currency_to left out (NOWPayments then uses the
// account's payout currency, the way it routes the payment) and
// fiat_equivalent=usd, every npMinRefresh, for what the floor needs: the
// popular coins (npPopularCoins) enabled on the account
// (GET /v1/merchant/coins), at most 17 calls; only without any popular coin
// enabled every enabled coin. The calls are spaced (npMinCallGap) and a
// 5xx, 429 or timeout is retried (npMinRetries, backing off): hundreds of
// calls in a row made NOWPayments answer 502 Bad Gateway.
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
// The check never fails open (a package below NOWPayments' minimum cannot
// be paid at all):
//   - a coin that could not be checked does not cancel the floor: the
//     floor is set by the coins measured (a popular coin missing this time
//     counts with its last measured minimum), it is checked again after
//     npMinRetry, and the next complete check replaces it;
//   - with nothing measured (a restart, the API down, every call failed)
//     the floor is the last one measured, else npDefaultFloorCents.

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"sort"
	"strconv"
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
	// npMinCallGap spaces the minimum calls; npMinRetries retries a 5xx,
	// 429 or timeout, waiting npMinBackoff, then twice that.
	npMinCallGap = 250 * time.Millisecond
	npMinRetries = 2
	npMinBackoff = 2 * time.Second
	// npDefaultFloorCents is the floor before anything was measured (just
	// after a restart, or while NOWPayments cannot be asked): $12.00. On
	// 2026-12-14 NOWPayments' minimums for the popular coins with USDT-TRC20
	// payout were about $9.5-10.5 (highest: USDTERC20 $10.53, so a measured
	// floor of $11.59); this is that plus the margin, rounded up.
	npDefaultFloorCents = 1200
	// npDefaultPayout is the payout currency named in the minimum query when
	// NOWPayments cannot work it out itself ("not convertable to false") and
	// the admin panel names none: USDT on Solana, the account's payout. The
	// API offers no API-key call that tells the payout wallet. It only
	// affects which small packages are hidden, never a payment.
	npDefaultPayout = "usdtsol"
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

// npMinimum is one measurement of NOWPayments' minimum payment, or the
// floor in force (npFloorInForce).
type npMinimum struct {
	key       string // the configuration measured (API base and key; memory only)
	cents     int64  // the floor in USD cents, margin included; 0 = unknown
	coin      string // the coin whose minimum set the floor
	coinCents int64  // that coin's minimum, without the margin
	popular   bool   // set by the popular coins (else: the cheapest coin)
	coins     int    // coins measured
	perCoin   []npCoinMinimum
	missing   []string // coins that could not be checked (partial check)
	checkedAt time.Time
	// measuredAt: when the floor was measured (checkedAt is the last check).
	measuredAt time.Time
	// failed: check again after npMinRetry (nothing measured, or partial).
	failed bool
	// stale: the floor is an earlier check's (this one measured nothing);
	// builtin: npDefaultFloorCents (nothing measured yet).
	stale, builtin bool
}

// rule describes how the floor was set, for the admin view and the log.
func (m *npMinimum) rule() string {
	if m.builtin {
		return fmt.Sprintf("built-in default %s (not measured yet)", FormatUSD(npDefaultFloorCents))
	}
	r := "cheapest coin (no popular coin measured)"
	if m.popular {
		r = "highest popular-coin minimum"
	}
	if len(m.missing) > 0 {
		r += "; not checked this time: " + strings.Join(m.missing, " ")
	}
	if m.stale {
		r += "; measured " + m.measuredAt.UTC().Format("2006-01-02 15:04") + " UTC (the latest check measured nothing)"
	}
	return r
}

// coinText is the coin that set the floor and its minimum, for the view.
func (m *npMinimum) coinText() (coin, usd, margin string) {
	if m.builtin {
		return "", "", ""
	}
	return m.coin, FormatUSD(m.coinCents), npMinMargin.FloatString(2)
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
	// The fee switch and the payout change the minimums: measure again.
	return rt.client.BaseURL() + "\x00" + rt.apiKey + "\x00" + strconv.FormatBool(rt.feePaidByUser) + "\x00" + rt.payoutCurrency()
}

// npFloorInForce is the floor the package list is shaped by while rt takes
// app checkouts: the latest check's for rt, else the last good check (of
// any configuration: the minimums are NOWPayments'), else
// npDefaultFloorCents. nil only without rt.
func (s *Service) npFloorInForce(rt *npRuntime) *npMinimum {
	if rt == nil {
		return nil
	}
	if m := s.npMin.Load(); m != nil && m.cents > 0 && m.key == npMinKey(rt) {
		return m
	}
	if g := s.npMinGood.Load(); g != nil && g.cents > 0 {
		c := *g
		c.stale = true
		return &c
	}
	return &npMinimum{cents: npDefaultFloorCents, builtin: true}
}

// npPayable is the package list app checkouts sell while NOWPayments takes
// them: shaped by the floor in force (npShapePackages).
func (s *Service) npPayable(pkgs []Package) []Package {
	m := s.npFloorInForce(s.npActive())
	if m == nil {
		return pkgs
	}
	out, _ := npShapePackages(pkgs, m.cents)
	return out
}

// npWait waits d between minimum calls; false when ctx ended.
func (s *Service) npWait(ctx context.Context, d time.Duration) bool {
	if s.npMinSleep != nil {
		return s.npMinSleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// npTransient: worth asking again (a 5xx, 429 or timeout).
func npTransient(err error) bool {
	var apiErr *nowpayments.APIError
	if errors.As(err, &apiErr) {
		return apiErr.HTTPStatus >= 500 || apiErr.HTTPStatus == http.StatusTooManyRequests
	}
	var netErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
}

// npMinCall makes one minimum-check call, spaced by npMinCallGap from the
// last one, retrying a transient failure npMinRetries times with backoff.
func (s *Service) npMinCall(ctx context.Context, first *bool, call func(context.Context) error) error {
	if !*first && !s.npWait(ctx, npMinCallGap) {
		return ctx.Err()
	}
	*first = false
	for attempt := 0; ; attempt++ {
		cctx, cancel := context.WithTimeout(ctx, npMinCallTimeout)
		err := call(cctx)
		cancel()
		if err == nil || attempt >= npMinRetries || !npTransient(err) || ctx.Err() != nil {
			return err
		}
		if !s.npWait(ctx, npMinBackoff<<attempt) {
			return ctx.Err()
		}
	}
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
// after a check that failed or missed coins.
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
	if prev != nil && prev.key != key {
		prev = nil
	}
	next := s.npMeasureMinimum(ctx, rt, prev)
	if ctx.Err() != nil {
		return
	}
	next.key, next.checkedAt = key, s.now()
	if next.cents > 0 {
		next.measuredAt = next.checkedAt
		s.npMin.Store(next)
		s.npMinGood.Store(next)
		return
	}
	if prev != nil && prev.cents > 0 {
		// Nothing measured: the last check's floor stays, checked again
		// after npMinRetry.
		keep := *prev
		keep.checkedAt, keep.failed, keep.stale = next.checkedAt, true, true
		next = &keep
	}
	s.npMin.Store(next)
	in := s.npFloorInForce(rt)
	s.log.Warn("cryptopay: NOWPayments minimum payment: nothing measured; the floor stays", zap.String("floor_usd", FormatUSD(in.cents)),
		zap.String("rule", in.rule()))
}

// npMeasureMinimum checks the minimums the floor needs (see the top of the
// file). prev is the last check of this configuration (nil = none): a
// popular coin missing now counts with its minimum from there.
func (s *Service) npMeasureMinimum(ctx context.Context, rt *npRuntime, prev *npMinimum) *npMinimum {
	out := &npMinimum{}
	first := true
	var coins []string
	err := s.npMinCall(ctx, &first, func(cctx context.Context) error {
		var err error
		coins, err = rt.client.MerchantCoins(cctx)
		return err
	})
	if err != nil {
		s.log.Warn("cryptopay: NOWPayments minimum payment: the coin list could not be read", zap.Error(err))
		out.failed = true
		return out
	}
	// The popular coins enabled, else (fallback) every coin enabled.
	seen := map[string]bool{}
	var targets []string
	for _, c := range coins {
		c = strings.ToLower(strings.TrimSpace(c))
		if npPopularCoins[c] && !seen[c] {
			seen[c] = true
			targets = append(targets, c)
		}
	}
	fallback := len(targets) == 0
	if fallback {
		targets = coins
		if len(targets) > npMinMaxCoins {
			s.log.Info("cryptopay: NOWPayments minimum payment: only the first coins are checked", zap.Int("coins", len(targets)), zap.Int("checked", npMinMaxCoins))
			targets = targets[:npMinMaxCoins]
		}
	}
	var firstErr error
	var perCoin []npCoinMinimum
	var unpayable, missing []string
	defer func() { s.logPerCoinMinimums(perCoin, unpayable) }()
	for _, coin := range targets {
		if ctx.Err() != nil {
			out.failed = true
			return out
		}
		name := strings.ToUpper(strings.TrimSpace(coin))
		var m nowpayments.MinAmount
		err := s.npMinCall(ctx, &first, func(cctx context.Context) error {
			var err error
			m, err = rt.client.MinAmountFor(cctx, coin, "", rt.feePaidByUser)
			return err
		})
		if nowpayments.IsNotConvertible(err) {
			err = s.npMinCall(ctx, &first, func(cctx context.Context) error {
				var err error
				m, err = rt.client.MinAmountFor(cctx, coin, rt.payoutCurrency(), rt.feePaidByUser)
				return err
			})
		}
		if nowpayments.IsNotConvertible(err) {
			// The coin cannot be paid with now: it does not set the floor and
			// is not a measuring failure.
			unpayable = append(unpayable, name)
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
			if ctx.Err() != nil {
				out.failed = true
				return out
			}
			missing = append(missing, name)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out.coins++
		perCoin = append(perCoin, npCoinMinimum{coin: name, cents: cents, fiat: fiat})
	}
	out.perCoin = append([]npCoinMinimum(nil), perCoin...)
	if len(missing) > 0 {
		out.failed, out.missing = true, missing
		// A popular coin missing now counts with its last measured minimum.
		if !fallback && prev != nil {
			for _, name := range missing {
				for _, c := range prev.perCoin {
					if c.coin == name {
						out.perCoin = append(out.perCoin, c)
					}
				}
			}
		}
		s.log.Warn("cryptopay: NOWPayments minimum payment: some coins could not be checked; the floor is set by the others",
			zap.Strings("missing", missing), zap.Int("measured", len(perCoin)), zap.Int("checked", len(targets)), zap.Error(firstErr))
	}
	floor, by, popular, ok := npFloor(out.perCoin)
	if !ok {
		out.failed = true
		return out
	}
	out.cents, out.coin, out.coinCents, out.popular = floor, by.coin, by.cents, popular
	_, added := npShapePackages(rt.packages, floor)
	s.log.Info("cryptopay: NOWPayments minimum payment", zap.String("floor_usd", FormatUSD(out.cents)),
		zap.String("coin", out.coin), zap.String("coin_min_usd", FormatUSD(out.coinCents)), zap.String("margin", npMinMargin.FloatString(2)),
		zap.String("rule", out.rule()), zap.String("minimum_package", npMinimumPackageText(rt.packages, out.cents, added)),
		zap.Int("coins", out.coins), zap.Int("checked", len(targets)), zap.Strings("missing", missing))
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

// npMinimumNote is the minimum payment in one short line, for the admin
// view.
func npMinimumNote(m *npMinimum) string {
	if m == nil || m.cents <= 0 {
		return ""
	}
	if m.builtin {
		return fmt.Sprintf("Minimum payment %s (built-in default until NOWPayments is measured); smaller packages are not offered.", FormatUSD(m.cents))
	}
	coin, usd, margin := m.coinText()
	note := fmt.Sprintf("Minimum payment %s (NOWPayments' %s minimum %s × %s); smaller packages are not offered.", FormatUSD(m.cents), coin, usd, margin)
	if m.stale {
		note += " Measured " + m.measuredAt.UTC().Format("Jan 2 15:04") + " UTC."
	}
	return note
}
