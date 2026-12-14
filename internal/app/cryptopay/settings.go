package cryptopay

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// DefaultPackages are the Stars packages used when the admin panel sets
// none: Telegram's own fifteen Top Up packages at a quarter of the USD
// prices Telegram shows (rounded to cents). They are real default prices,
// not placeholders: a server sells at them unless its owner sets their own.
const DefaultPackages = "100:0.51,150:0.75,250:1.21,350:1.67,500:2.37,750:3.50,1000:4.70,1500:7.00," +
	"2500:11.75,5000:23.25,10000:46.75,25000:117.25,50000:232.25,100000:464.75,150000:699.75"

// MaxPackages is how many Stars packages the list may hold.
const MaxPackages = 20

var usdAmountRE = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,2})?$`)

// Package is one Stars bundle and its USD price.
type Package struct {
	Stars    int64
	USDCents int64
}

// USD formats the price as "$2.37".
func (p Package) USD() string { return FormatUSD(p.USDCents) }

func orDefault(v, def string) string {
	if len(splitList(v)) == 0 {
		return def
	}
	return v
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ParsePackages parses "stars:usd,..." (USD with up to 2 decimals).
func ParsePackages(raw string) ([]Package, error) {
	items := splitList(raw)
	if len(items) == 0 {
		return nil, errors.New("Stars packages: the list is empty")
	}
	seen := map[int64]bool{}
	out := make([]Package, 0, len(items))
	for _, item := range items {
		stars, usd, ok := strings.Cut(item, ":")
		n, err := strconv.ParseInt(strings.TrimSpace(stars), 10, 64)
		if !ok || err != nil || n <= 0 || n > 1_000_000_000 {
			return nil, fmt.Errorf("Stars packages: %q must be stars:usd (e.g. 500:2.37)", item)
		}
		cents, err := parseUSDCents(strings.TrimSpace(usd))
		if err != nil || cents <= 0 {
			return nil, fmt.Errorf("Stars packages: %q has a bad USD price (a positive amount with up to 2 decimals)", item)
		}
		if seen[n] {
			return nil, fmt.Errorf("Stars packages: %d Stars is listed twice", n)
		}
		seen[n] = true
		out = append(out, Package{Stars: n, USDCents: cents})
	}
	if len(out) > MaxPackages {
		return nil, fmt.Errorf("Stars packages: at most %d packages", MaxPackages)
	}
	return out, nil
}

func parseUSDCents(s string) (int64, error) {
	if !usdAmountRE.MatchString(s) {
		return 0, errors.New("bad amount")
	}
	whole, frac, _ := strings.Cut(s, ".")
	for len(frac) < 2 {
		frac += "0"
	}
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	return w*100 + f, nil
}
