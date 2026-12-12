package domain

import (
	"errors"
	"testing"
)

func TestCollectibleUsernamePriceTiersDefault(t *testing.T) {
	prices, err := ParseCollectibleUsernamePrices("")
	if err != nil {
		t.Fatal(err)
	}
	if prices.String() != DefaultCollectibleUsernamePrices {
		t.Fatalf("default = %q", prices.String())
	}
	cases := map[int]int64{4: 1000, 5: 500, 6: 300, 7: 200, 8: 200, 9: 100, 20: 100, 32: 100}
	for length, want := range cases {
		got, ok := prices.Price(length)
		if !ok || got != want {
			t.Fatalf("Price(%d) = %d,%v want %d", length, got, ok, want)
		}
	}
	for _, length := range []int{0, 3, 33} {
		if _, ok := prices.Price(length); ok {
			t.Fatalf("Price(%d) must not be for sale", length)
		}
	}
	if got, ok := prices.PriceFor("@Abcdefg"); !ok || got != 200 {
		t.Fatalf("PriceFor(@Abcdefg) = %d,%v", got, ok)
	}
}

func TestCollectibleUsernamePriceTiersCustom(t *testing.T) {
	prices, err := ParseCollectibleUsernamePrices(" 6:900 , 10:10 ")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := prices.Price(5); ok {
		t.Fatal("names below the first tier must not be for sale")
	}
	if got, _ := prices.Price(9); got != 900 {
		t.Fatalf("Price(9) = %d", got)
	}
	if got, _ := prices.Price(10); got != 10 {
		t.Fatalf("Price(10) = %d", got)
	}
}

func TestCollectibleUsernamePriceTiersRejectsInvalid(t *testing.T) {
	for _, raw := range []string{
		"4", "4:", ":100", "x:100", "4:x", "4:0", "4:-5", "3:100", "33:100",
		"5:100,4:200", "4:100,4:200", "4:100,,5:50", "4:1000000001",
	} {
		if _, err := ParseCollectibleUsernamePrices(raw); !errors.Is(err, ErrCollectibleUsernamePricesInvalid) {
			t.Fatalf("%q: err = %v, want invalid", raw, err)
		}
	}
}
