package evasion

import (
	"testing"
	"time"
)

func hasReason(reasons []Reason, code string) bool {
	for _, r := range reasons {
		if r.Code == code {
			return true
		}
	}
	return false
}

func TestScoreSameIPAndDevice(t *testing.T) {
	a := Profile{UserID: 1, Sessions: []Session{{IP: "203.0.113.5", Subnet: "203.0.113.0/24", DeviceModel: "iPhone 13", SystemVersion: "iOS 17.1"}}}
	b := Profile{UserID: 2, Sessions: []Session{{IP: "203.0.113.5", Subnet: "203.0.113.0/24", DeviceModel: "iphone 13", SystemVersion: "iOS 17.1"}}}
	score, reasons := Scorer{}.Score(a, b)
	want := ReasonWeight(ReasonSameIP) + ReasonWeight(ReasonSameDevice) + ReasonWeight(ReasonSameDeviceSameIP)
	if score != want {
		t.Fatalf("score = %d, want %d (%+v)", score, want, reasons)
	}
	if hasReason(reasons, ReasonSameSubnet) {
		t.Fatal("same_subnet must not be added on top of same_ip")
	}
	if reasons[0].Code != ReasonSameIP {
		t.Fatalf("strongest reason first, got %+v", reasons)
	}
}

func TestScoreIgnoredIPGivesNothing(t *testing.T) {
	a := Profile{UserID: 1, Sessions: []Session{{IP: "152.89.254.50", Subnet: "152.89.254.0/24"}}}
	b := Profile{UserID: 2, Sessions: []Session{{IP: "152.89.254.50", Subnet: "152.89.254.0/24"}}}
	sc := Scorer{
		IgnoreIP:     func(ip string) bool { return ip == "152.89.254.50" },
		IgnoreSubnet: func(sn string) bool { return sn == "152.89.254.0/24" },
	}
	if score, reasons := sc.Score(a, b); score != 0 {
		t.Fatalf("a shared/ignored address must not link accounts: %d %+v", score, reasons)
	}
}

func TestScoreSubnetOnlyWithoutCommonIP(t *testing.T) {
	a := Profile{UserID: 1, Sessions: []Session{{IP: "198.51.100.10", Subnet: "198.51.100.0/24"}}}
	b := Profile{UserID: 2, Sessions: []Session{{IP: "198.51.100.77", Subnet: "198.51.100.0/24"}}}
	score, reasons := Scorer{}.Score(a, b)
	if score != ReasonWeight(ReasonSameSubnet) || !hasReason(reasons, ReasonSameSubnet) {
		t.Fatalf("score = %d %+v", score, reasons)
	}
}

func TestScoreSharedSessionAndCoActive(t *testing.T) {
	now := time.Now()
	a := Profile{UserID: 1, Sessions: []Session{
		{AuthKeyID: 42},
		{AuthKeyID: 7, DeviceModel: "PC 64bit", SystemVersion: "Windows 10", AppVersion: "5.9 x64", ActiveAt: now},
	}}
	b := Profile{UserID: 2, Sessions: []Session{
		{AuthKeyID: 42},
		{AuthKeyID: 8, DeviceModel: "PC 64bit", SystemVersion: "Windows 10", AppVersion: "5.9 x64", ActiveAt: now.Add(400 * time.Millisecond)},
	}}
	score, reasons := Scorer{}.Score(a, b)
	if !hasReason(reasons, ReasonSharedSession) || !hasReason(reasons, ReasonCoActiveClient) {
		t.Fatalf("reasons = %+v", reasons)
	}
	if score != MaxScore {
		t.Fatalf("score must be capped at %d, got %d", MaxScore, score)
	}
	// Ten seconds apart is not one client.
	b.Sessions[1].ActiveAt = now.Add(10 * time.Second)
	if _, reasons := (Scorer{}).Score(a, b); hasReason(reasons, ReasonCoActiveClient) {
		t.Fatal("co_active_client needs activity within the skew")
	}
}

func TestScoreEmails(t *testing.T) {
	cases := []struct {
		a, b string
		want string
	}{
		{"John.Doe+spam@gmail.com", "johndoe@googlemail.com", ReasonSameEmail},
		{"massed@mail.ru", "massed@proton.me", ReasonEmailSameName},
		{"massed486@mail.ru", "massed2@gmail.com", ReasonEmailStem},
		{"darkmassed@mail.ru", "massedx@gmail.com", ReasonEmailSimilar},
		{"alice@mail.ru", "bob@mail.ru", ""},
	}
	for _, tc := range cases {
		_, reasons := Scorer{}.Score(Profile{UserID: 1, Emails: []string{tc.a}}, Profile{UserID: 2, Emails: []string{tc.b}})
		if tc.want == "" {
			if len(reasons) != 0 {
				t.Fatalf("%s vs %s: want nothing, got %+v", tc.a, tc.b, reasons)
			}
			continue
		}
		if len(reasons) != 1 || reasons[0].Code != tc.want {
			t.Fatalf("%s vs %s: want %s, got %+v", tc.a, tc.b, tc.want, reasons)
		}
	}
}

func TestScoreUsernames(t *testing.T) {
	_, reasons := Scorer{}.Score(Profile{UserID: 1, Usernames: []string{"bog_km"}}, Profile{UserID: 2, Usernames: []string{"BogKm2"}})
	if len(reasons) != 1 || reasons[0].Code != ReasonUsernameStem {
		t.Fatalf("reasons = %+v", reasons)
	}
	_, reasons = Scorer{}.Score(Profile{UserID: 1, Usernames: []string{"snailcap_news"}}, Profile{UserID: 2, Usernames: []string{"the_snailcap"}})
	if len(reasons) != 1 || reasons[0].Code != ReasonUsernameSimilar {
		t.Fatalf("reasons = %+v", reasons)
	}
	// Short stems say nothing.
	if score, _ := (Scorer{}).Score(Profile{UserID: 1, Usernames: []string{"abc1"}}, Profile{UserID: 2, Usernames: []string{"abc2"}}); score != 0 {
		t.Fatalf("short stem scored %d", score)
	}
}

func TestIPHelpers(t *testing.T) {
	if got := SubnetOf("203.0.113.77"); got != "203.0.113.0/24" {
		t.Fatalf("v4 subnet = %q", got)
	}
	if got := SubnetOf("2001:db8:1234:5678::1"); got != "2001:db8:1234::/48" {
		t.Fatalf("v6 subnet = %q", got)
	}
	if got := NormalizeIP("::ffff:203.0.113.7"); got != "203.0.113.7" {
		t.Fatalf("normalize = %q", got)
	}
	for ip, want := range map[string]bool{
		"203.0.113.7": true, "8.8.8.8": true, "10.1.2.3": false, "192.168.0.1": false,
		"127.0.0.1": false, "100.64.1.1": false, "172.17.0.2": false, "::1": false, "": false,
	} {
		if got := IsPublicIP(ip); got != want {
			t.Fatalf("IsPublicIP(%q) = %v", ip, got)
		}
	}
	p, err := ParseNetwork("::ffff:198.51.100.0/120")
	if err != nil || p.String() != "198.51.100.0/24" {
		t.Fatalf("ParseNetwork = %v %v", p, err)
	}
	if _, err := ParseNetwork("nonsense"); err == nil {
		t.Fatal("want error")
	}
}
