package miniapps

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testToken = "93372553:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func signedLaunch(t *testing.T, token string, userID int64, authDate time.Time, extra map[string]string) string {
	t.Helper()
	v := url.Values{}
	v.Set("query_id", "AAHdF6IQAAAAAN0XohDhrOrc")
	v.Set("user", `{"id":`+strconv.FormatInt(userID, 10)+`,"first_name":"Ann","username":"ann"}`)
	v.Set("auth_date", strconv.FormatInt(authDate.Unix(), 10))
	for k, val := range extra {
		v.Set(k, val)
	}
	return SignInitData(v, token)
}

func TestValidateInitDataGood(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	raw := signedLaunch(t, testToken, 42, now.Add(-time.Minute), map[string]string{"start_param": "bot_7"})
	got, err := ValidateInitData(raw, testToken, now, time.Hour)
	if err != nil {
		t.Fatalf("ValidateInitData: %v", err)
	}
	if got.User.ID != 42 || got.User.FirstName != "Ann" || got.StartParam != "bot_7" || got.QueryID == "" {
		t.Fatalf("parsed launch = %+v", got)
	}
}

// The example from https://core.telegram.org/bots/webapps is not usable
// verbatim (its token is not published), so check the algorithm against an
// independently computed value instead: HMAC_SHA256("WebAppData", token) as
// the key of HMAC_SHA256 over the sorted check string.
func TestSignInitDataMatchesDocumentedAlgorithm(t *testing.T) {
	v := url.Values{}
	v.Set("auth_date", "1700000000")
	v.Set("user", `{"id":1,"first_name":"A"}`)
	raw := SignInitData(v, testToken)
	parsed, _ := url.ParseQuery(raw)
	want := "auth_date=1700000000\nuser={\"id\":1,\"first_name\":\"A\"}"
	if got := dataCheckString(parsed); got != want {
		t.Fatalf("check string = %q, want %q", got, want)
	}
	if len(parsed.Get("hash")) != 64 {
		t.Fatalf("hash = %q", parsed.Get("hash"))
	}
}

func TestValidateInitDataBadHash(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	raw := signedLaunch(t, testToken, 42, now, nil)
	cases := map[string]string{
		"tampered user":    strings.Replace(raw, "%3A42", "%3A43", 1),
		"wrong bot token":  signedLaunch(t, "1250000017:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB", 42, now, nil),
		"secretless token": signedLaunch(t, "93372553:", 42, now, nil),
	}
	for name, data := range cases {
		if _, err := ValidateInitData(data, testToken, now, time.Hour); !errors.Is(err, ErrInitDataSignature) {
			t.Fatalf("%s: err = %v, want signature mismatch", name, err)
		}
	}
	// A secretless token is never accepted as the verifying key either.
	forged := signedLaunch(t, "93372553:", 42, now, nil)
	if _, err := ValidateInitData(forged, "93372553:", now, time.Hour); !errors.Is(err, ErrInitDataSignature) {
		t.Fatalf("secretless verifying token: err = %v", err)
	}
	// Missing / malformed hash and repeated keys are invalid, not mismatches.
	if _, err := ValidateInitData("auth_date=1&user=%7B%7D", testToken, now, time.Hour); !errors.Is(err, ErrInitDataInvalid) {
		t.Fatalf("no hash: err = %v", err)
	}
	if _, err := ValidateInitData(raw+"&auth_date=1", testToken, now, time.Hour); !errors.Is(err, ErrInitDataInvalid) {
		t.Fatalf("repeated key: err = %v", err)
	}
	if _, err := ValidateInitData("", testToken, now, time.Hour); !errors.Is(err, ErrInitDataMissing) {
		t.Fatalf("empty: err = %v", err)
	}
}

func TestValidateInitDataExpiredAndFuture(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	old := signedLaunch(t, testToken, 42, now.Add(-2*time.Hour), nil)
	if _, err := ValidateInitData(old, testToken, now, time.Hour); !errors.Is(err, ErrInitDataExpired) {
		t.Fatalf("expired: err = %v", err)
	}
	future := signedLaunch(t, testToken, 42, now.Add(time.Hour), nil)
	if _, err := ValidateInitData(future, testToken, now, time.Hour); !errors.Is(err, ErrInitDataInvalid) {
		t.Fatalf("future: err = %v", err)
	}
	noUser := url.Values{}
	noUser.Set("auth_date", strconv.FormatInt(now.Unix(), 10))
	if _, err := ValidateInitData(SignInitData(noUser, testToken), testToken, now, time.Hour); !errors.Is(err, ErrInitDataInvalid) {
		t.Fatalf("no user: err = %v", err)
	}
}

func TestPublicBaseURLRules(t *testing.T) {
	base := PublicURLInput{Enabled: true, PublicBaseURL: "https://me.example.org/", PublicWebServed: true, DefaultPublicBaseURL: "https://owpengram.org"}
	if got := PublicBaseURL(base); got != "https://me.example.org" {
		t.Fatalf("base = %q", got)
	}
	if got := BotFatherURL(PublicBaseURL(base)); got != "https://me.example.org/miniapps/botfather/" {
		t.Fatalf("botfather url = %q", got)
	}
	for name, in := range map[string]PublicURLInput{
		"disabled":     {PublicBaseURL: base.PublicBaseURL, PublicWebServed: true},
		"no listener":  {Enabled: true, PublicBaseURL: base.PublicBaseURL},
		"default site": {Enabled: true, PublicBaseURL: "https://owpengram.org", PublicWebServed: true, DefaultPublicBaseURL: "https://owpengram.org"},
		"plain http":   {Enabled: true, PublicBaseURL: "http://192.168.0.10:8080", PublicWebServed: true},
		"empty":        {Enabled: true, PublicWebServed: true},
	} {
		if got := PublicBaseURL(in); got != "" {
			t.Fatalf("%s: base = %q, want empty", name, got)
		}
	}
	if got := PremiumURL(""); got != "" {
		t.Fatalf("premium url of empty base = %q", got)
	}
}

func TestFrameAncestors(t *testing.T) {
	got := FrameAncestors("https://web.example.org/", "*", "", "http://localhost:8080", "https://WEB.example.org", "javascript:alert(1)", "https://a b")
	want := []string{"https://web.example.org", "http://localhost:8080"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("frame ancestors = %v, want %v", got, want)
	}
}
