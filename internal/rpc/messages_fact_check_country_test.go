package rpc

import "testing"

// factCheck carries country and text under one flag; a check with text and no
// country leaves clients unable to name the checker (tweb drew no box at all).
func TestFactCheckCountryFallsBackToValidCode(t *testing.T) {
	for _, tc := range []struct{ cfg, want string }{
		{"ua", "UA"},
		{" DE ", "DE"},
		{"", "US"},
		{"USA", "US"},
		{"1A", "US"},
	} {
		r := &Router{}
		r.cfg.DefaultCountryCode = tc.cfg
		if got := r.factCheckCountry(); got != tc.want {
			t.Fatalf("DefaultCountryCode %q: country = %q, want %q", tc.cfg, got, tc.want)
		}
	}
}
