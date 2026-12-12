package domain

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Collectible username prices, by name length, for the @PremiumBot username
// shop. The configuration is a comma-separated list of "length:stars" entries,
// each setting the price from that length up until the next entry:
//
//	4:1000,5:500,6:300,7:200,9:100
//
// prices 4-char names at 1000 Stars, 5 at 500, 6 at 300, 7 and 8 at 200 and
// every name of 9 or more characters at 100. A name shorter than the first
// entry has no price and is not for sale.

// DefaultCollectibleUsernamePrices is the shipped price list.
const DefaultCollectibleUsernamePrices = "4:1000,5:500,6:300,7:200,9:100"

// MaxCollectibleUsernamePriceStars bounds one configured price. It is far above
// any sane price and keeps the amount well inside every int64 ledger column.
const MaxCollectibleUsernamePriceStars = int64(1_000_000_000)

// ErrCollectibleUsernamePricesInvalid rejects a malformed price list.
var ErrCollectibleUsernamePricesInvalid = errors.New("collectible username prices invalid")

// CollectibleUsernamePriceTier prices every name of at least MinLength
// characters (up to the next tier's MinLength).
type CollectibleUsernamePriceTier struct {
	MinLength int
	Stars     int64
}

// CollectibleUsernamePrices is a validated tier list in ascending MinLength
// order.
type CollectibleUsernamePrices []CollectibleUsernamePriceTier

// ParseCollectibleUsernamePrices parses and validates a "length:stars,..." list.
// An empty (or all-blank) value means the default list. Lengths must lie within
// the collectible username length range, appear once each and be given in
// ascending order; prices must be positive and at most
// MaxCollectibleUsernamePriceStars.
func ParseCollectibleUsernamePrices(raw string) (CollectibleUsernamePrices, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = DefaultCollectibleUsernamePrices
	}
	parts := strings.Split(raw, ",")
	out := make(CollectibleUsernamePrices, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("%w: empty entry", ErrCollectibleUsernamePricesInvalid)
		}
		lengthText, starsText, ok := strings.Cut(part, ":")
		if !ok {
			return nil, fmt.Errorf("%w: entry %q is not length:stars", ErrCollectibleUsernamePricesInvalid, part)
		}
		length, err := strconv.Atoi(strings.TrimSpace(lengthText))
		if err != nil || length < MinCollectibleUsernameLength || length > MaxCollectibleUsernameLength {
			return nil, fmt.Errorf("%w: length in %q must be %d..%d", ErrCollectibleUsernamePricesInvalid,
				part, MinCollectibleUsernameLength, MaxCollectibleUsernameLength)
		}
		stars, err := strconv.ParseInt(strings.TrimSpace(starsText), 10, 64)
		if err != nil || stars <= 0 || stars > MaxCollectibleUsernamePriceStars {
			return nil, fmt.Errorf("%w: price in %q must be 1..%d", ErrCollectibleUsernamePricesInvalid,
				part, MaxCollectibleUsernamePriceStars)
		}
		if n := len(out); n > 0 && length <= out[n-1].MinLength {
			return nil, fmt.Errorf("%w: lengths must be ascending and unique (%q)", ErrCollectibleUsernamePricesInvalid, part)
		}
		out = append(out, CollectibleUsernamePriceTier{MinLength: length, Stars: stars})
	}
	return out, nil
}

// MustParseCollectibleUsernamePrices is ParseCollectibleUsernamePrices for
// values that were already validated (config load) or are constants.
func MustParseCollectibleUsernamePrices(raw string) CollectibleUsernamePrices {
	prices, err := ParseCollectibleUsernamePrices(raw)
	if err != nil {
		panic(err)
	}
	return prices
}

// Price returns the price of a name of the given length; ok=false when the
// length is outside the collectible range or below the first tier.
func (p CollectibleUsernamePrices) Price(length int) (int64, bool) {
	if length < MinCollectibleUsernameLength || length > MaxCollectibleUsernameLength {
		return 0, false
	}
	i := sort.Search(len(p), func(i int) bool { return p[i].MinLength > length })
	if i == 0 {
		return 0, false
	}
	return p[i-1].Stars, true
}

// PriceFor prices a username by its length in characters.
func (p CollectibleUsernamePrices) PriceFor(username string) (int64, bool) {
	return p.Price(len(NormalizeUsername(username)))
}

// String renders the list back in its configuration form.
func (p CollectibleUsernamePrices) String() string {
	parts := make([]string, 0, len(p))
	for _, tier := range p {
		parts = append(parts, strconv.Itoa(tier.MinLength)+":"+strconv.FormatInt(tier.Stars, 10))
	}
	return strings.Join(parts, ",")
}
