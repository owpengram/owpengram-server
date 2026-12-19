package domain

import (
	"errors"
	"testing"
	"time"
)

func TestStarRefCommissionIsExactAndFloored(t *testing.T) {
	cases := []struct {
		amount   int64
		permille int
		want     int64
	}{
		{25, 100, 2}, {10, 100, 1}, {1, 900, 0}, {1000, 1, 1}, {999, 1, 0},
		{100, 900, 90}, {7, 333, 2}, {0, 100, 0}, {100, 0, 0}, {100, 1000, 0},
	}
	for _, c := range cases {
		got := StarRefCommission(c.amount, c.permille)
		if got != c.want {
			t.Fatalf("StarRefCommission(%d, %d) = %d, want %d", c.amount, c.permille, got, c.want)
		}
		if got < 0 || (c.amount > 0 && got >= c.amount) {
			t.Fatalf("commission %d of %d leaves the bot nothing", got, c.amount)
		}
	}
}

func TestValidateStarRefProgramChange(t *testing.T) {
	none := StarRefProgram{}
	running := StarRefProgram{ID: 1, CommissionPermille: 100, DurationMonths: 6}
	ending := StarRefProgram{ID: 1, CommissionPermille: 100, DurationMonths: 6, EndDate: 10}
	forever := StarRefProgram{ID: 1, CommissionPermille: 100}
	cases := []struct {
		name     string
		cur      StarRefProgram
		permille int
		months   int
		want     error
	}{
		{"min", none, 1, 1, nil},
		{"max", none, 900, 36, nil},
		{"zero permille", none, 0, 1, ErrStarRefPermilleInvalid},
		{"too high", none, 901, 1, ErrStarRefPermilleInvalid},
		{"too long", none, 100, 37, ErrStarRefDurationInvalid},
		{"forever", none, 100, 0, nil},
		{"raise both", running, 200, 12, nil},
		{"lower commission", running, 99, 6, ErrStarRefPermilleTooLow},
		{"shorter", running, 100, 5, ErrStarRefDurationTooShort},
		{"to forever", running, 100, 0, nil},
		{"forever to months", forever, 100, 36, ErrStarRefDurationTooShort},
		{"after end anything goes", ending, 1, 1, nil},
	}
	for _, c := range cases {
		if err := ValidateStarRefProgramChange(c.cur, c.permille, c.months); !errors.Is(err, c.want) {
			t.Fatalf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

func TestStarRefProgramStates(t *testing.T) {
	p := StarRefProgram{ID: 1, CommissionPermille: 10}
	if !p.Open() || !p.Visible(100) {
		t.Fatal("running program not open")
	}
	p.EndDate = 200
	if p.Open() || !p.Visible(199) || p.Visible(200) {
		t.Fatalf("ending program states wrong: %+v", p)
	}
	c := StarRefConnection{ID: 1, Program: StarRefProgram{ID: 1}}
	if !c.LinkValid() || c.ShownRevoked(0) {
		t.Fatal("fresh connection invalid")
	}
	c.Revoked = true
	if c.LinkValid() || !c.ShownRevoked(0) {
		t.Fatal("revoked connection still valid")
	}
	c = StarRefConnection{ID: 1, Program: StarRefProgram{ID: 1, EndDate: 50}}
	if c.LinkValid() || c.ShownRevoked(49) || !c.ShownRevoked(50) {
		t.Fatal("link of an ending program")
	}
}

func TestStarRefReferralActive(t *testing.T) {
	bound := int(time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC).Unix())
	if !StarRefReferralActive(bound, 0, bound+100*365*86400) {
		t.Fatal("forever referral expired")
	}
	if StarRefReferralActive(bound, 1, bound-1) {
		t.Fatal("payment before binding counted")
	}
	// Calendar months: Jan 31 + 1 month is Mar 3 in Go's normalisation.
	until := int(time.Unix(int64(bound), 0).UTC().AddDate(0, 1, 0).Unix())
	if !StarRefReferralActive(bound, 1, until-1) || StarRefReferralActive(bound, 1, until) {
		t.Fatal("one month boundary wrong")
	}
}

func TestStarRefCodesAndKeys(t *testing.T) {
	if code, ok := StarRefCodeFromStartParam("_tgr_AbC-9_x"); !ok || code != "AbC-9_x" {
		t.Fatalf("code = %q %v", code, ok)
	}
	for _, bad := range []string{"", "_tgr_", "start", "_tgr_a b", "_tgr_" + string(make([]byte, 40))} {
		if _, ok := StarRefCodeFromStartParam(bad); ok {
			t.Fatalf("%q accepted", bad)
		}
	}
	cases := []struct {
		key, charge string
		affiliate   bool
	}{
		{"c1", "c1", false},
		{"c1-refund", "c1", false},
		{"c1-aff", "c1", true},
		{"c1-aff-refund", "c1", true},
		{"botinv-5", "botinv-5", false},
	}
	for _, c := range cases {
		charge, affiliate := StarRefChargeKeyOf(c.key)
		if charge != c.charge || affiliate != c.affiliate {
			t.Fatalf("StarRefChargeKeyOf(%q) = %q,%v", c.key, charge, affiliate)
		}
	}
	if (StarRefAffiliate{Kind: StarRefAffiliateChannel, ID: 5}).Peer() != (Peer{Type: PeerTypeChannel, ID: 5}) {
		t.Fatal("channel affiliate peer")
	}
	if (StarRefAffiliate{Kind: StarRefAffiliateBot, ID: 5}).Peer() != (Peer{Type: PeerTypeUser, ID: 5}) {
		t.Fatal("bot affiliate peer")
	}
	if (StarRefAffiliate{Kind: "x", ID: 5}).Valid() {
		t.Fatal("unknown kind valid")
	}
}
