package cryptopay

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// RateProvider prices one whole coin in USD. The receiver locks the rate into
// each invoice when it is created. Only FixedRates exists today (testnet);
// a market price source can implement this later.
type RateProvider interface {
	USDRate(ctx context.Context, asset Asset) (*big.Rat, error)
}

// FixedRates serves the USD rates configured in the admin panel.
type FixedRates map[string]*big.Rat

// USDRate implements RateProvider.
func (f FixedRates) USDRate(_ context.Context, asset Asset) (*big.Rat, error) {
	if r := f[asset.Key()]; r != nil {
		return new(big.Rat).Set(r), nil
	}
	return nil, fmt.Errorf("no USD rate for %s", asset.Key())
}

// FixedRatesFromCoins builds FixedRates from the parsed settings.
func FixedRatesFromCoins(coins []Coin) FixedRates {
	out := FixedRates{}
	for _, c := range coins {
		out[c.Asset.Key()] = new(big.Rat).Set(c.RateUSD)
	}
	return out
}

// QuoteAmount is the base-unit amount for usdCents at rate (USD per whole
// coin), rounded UP to the asset's display precision so the shown amount is
// never less than the price.
func QuoteAmount(usdCents int64, rate *big.Rat, asset Asset) (*big.Int, error) {
	if usdCents <= 0 || rate == nil || rate.Sign() <= 0 || asset.Decimals < 0 {
		return nil, errors.New("invalid quote input")
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(asset.Decimals)), nil)
	// base units = cents * 10^dec / (100 * rate)
	x := new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(usdCents), scale), big.NewInt(100))
	x.Quo(x, rate)
	units := ceilRat(x)
	step := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(asset.Decimals-asset.Precision())), nil)
	units = ceilDiv(units, step)
	units.Mul(units, step)
	if units.Sign() <= 0 {
		units = step
	}
	return units, nil
}

func ceilRat(x *big.Rat) *big.Int {
	q, r := new(big.Int).QuoRem(x.Num(), x.Denom(), new(big.Int))
	if r.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

func ceilDiv(a, b *big.Int) *big.Int {
	q, r := new(big.Int).QuoRem(a, b, new(big.Int))
	if r.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// FormatAmount renders base units as a decimal without trailing zeros
// ("0.002997", "8.99", "1").
func FormatAmount(raw *big.Int, decimals int) string {
	if raw == nil {
		return "0"
	}
	neg := raw.Sign() < 0
	s := new(big.Int).Abs(raw).String()
	if decimals > 0 {
		if len(s) <= decimals {
			s = strings.Repeat("0", decimals-len(s)+1) + s
		}
		whole, frac := s[:len(s)-decimals], strings.TrimRight(s[len(s)-decimals:], "0")
		s = whole
		if frac != "" {
			s += "." + frac
		}
	}
	if neg {
		s = "-" + s
	}
	return s
}

// FormatRaw is FormatAmount for a decimal base-unit string.
func FormatRaw(raw string, decimals int) string {
	return FormatAmount(ParseRaw(raw), decimals)
}

// ParseRaw parses a base-unit decimal string; anything invalid is 0.
func ParseRaw(s string) *big.Int {
	n, ok := new(big.Int).SetString(strings.TrimSpace(s), 10)
	if !ok {
		return new(big.Int)
	}
	return n
}

// FormatUSD renders cents as "$8.99".
func FormatUSD(cents int64) string {
	return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
}

// RateString renders a rate as a plain decimal (up to 8 decimals, trimmed).
func RateString(r *big.Rat) string {
	s := r.FloatString(8)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
