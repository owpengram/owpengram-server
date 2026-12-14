package cryptopay

import (
	"math/big"
	"testing"
)

func TestNPFloor(t *testing.T) {
	rat := func(s string) *big.Rat { r, _ := new(big.Rat).SetString(s); return r }
	for name, tc := range map[string]struct {
		in      []npCoinMinimum
		floor   int64
		coin    string
		popular bool
	}{
		// The highest popular minimum, not the cheapest coin; XMR is niche.
		"popular max": {[]npCoinMinimum{{coin: "QUACK", fiat: rat("7.58")}, {coin: "BTC", fiat: rat("10.33")},
			{coin: "USDTERC20", fiat: rat("10.53")}, {coin: "XMR", fiat: rat("13.70")}, {coin: "LTC", fiat: rat("9.89")}}, 1159, "USDTERC20", true},
		// 1.10 margin, rounded up to the cent.
		"margin rounds up": {[]npCoinMinimum{{coin: "TRX", fiat: rat("9.9401")}}, 1094, "TRX", true},
		"no popular coin":  {[]npCoinMinimum{{coin: "XMR", fiat: rat("13.70")}, {coin: "QUACK", fiat: rat("7.58")}}, 834, "QUACK", false},
		"popular after junk": {[]npCoinMinimum{{coin: "QUACK", fiat: rat("1")}, {coin: "XMR", fiat: rat("20")},
			{coin: "ETH", fiat: rat("2")}}, 220, "ETH", true},
	} {
		floor, by, popular, ok := npFloor(tc.in)
		if !ok || floor != tc.floor || by.coin != tc.coin || popular != tc.popular {
			t.Errorf("%s: floor=%d coin=%s popular=%v ok=%v", name, floor, by.coin, popular, ok)
		}
	}
	if _, _, _, ok := npFloor(nil); ok {
		t.Error("a floor without any minimum")
	}
}

func TestNPShapePackages(t *testing.T) {
	std, err := ParsePackages(DefaultPackages)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing hidden: no minimum package even far below the first one.
	if out, added := npShapePackages(std, 10); added != nil || len(out) != len(std) {
		t.Fatalf("nothing hidden: added=%v len=%d", added, len(out))
	}
	// A gap: $5.50 -> 1200 Stars at 1500 Stars' price ($7.00) = $5.60.
	out, added := npShapePackages(std, 550)
	if added == nil || *added != (Package{Stars: 1200, USDCents: 560}) || out[0] != *added || out[1].Stars != 1500 {
		t.Fatalf("gap: added=%v out=%v", added, out)
	}
	// Collides with the next package (2500 Stars): nothing added.
	if out, added := npShapePackages(std, 1159); added != nil || out[0].Stars != 2500 {
		t.Fatalf("collision: added=%v out=%v", added, out)
	}
	// Exactly at a package's price: that package stays first.
	if out, added := npShapePackages(std, 700); added != nil || out[0].Stars != 1500 {
		t.Fatalf("at a price: added=%v out=%v", added, out)
	}
	// Rounding up to 50 would pass the next package's Stars: nothing added.
	odd := []Package{{Stars: 10, USDCents: 10}, {Stars: 120, USDCents: 1200}}
	if out, added := npShapePackages(odd, 1100); added != nil || len(out) != 1 {
		t.Fatalf("past the next package: added=%v out=%v", added, out)
	}
	// Everything below the floor: nothing offered.
	if out, added := npShapePackages(std, 100_000_00); added != nil || len(out) != 0 {
		t.Fatalf("all hidden: added=%v out=%v", added, out)
	}
}
