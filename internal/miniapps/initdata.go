package miniapps

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/domain"
)

// Mini App launch data ("initData", tgWebAppData), as documented at
// https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app:
//
//	secret_key = HMAC_SHA256(key="WebAppData", msg=<bot_token>)
//	hash       = hex(HMAC_SHA256(key=secret_key, msg=data_check_string))
//
// where data_check_string is every field except hash, sorted by key, as
// "key=value" lines joined by "\n". internal/rpc signs it the same way when it
// answers messages.requestWebView; this file verifies it.

const (
	// maxInitDataLen bounds the raw launch data a request may carry.
	maxInitDataLen = 8 << 10
	// maxAuthDateSkew is how far in the future auth_date may be (clock skew
	// between instances).
	maxAuthDateSkew = 5 * time.Minute
)

var (
	// ErrInitDataMissing means the request carried no launch data.
	ErrInitDataMissing = errors.New("miniapps: init data missing")
	// ErrInitDataInvalid means the launch data is malformed.
	ErrInitDataInvalid = errors.New("miniapps: init data invalid")
	// ErrInitDataSignature means the hash does not match the bot's token.
	ErrInitDataSignature = errors.New("miniapps: init data signature mismatch")
	// ErrInitDataExpired means auth_date is older than the allowed age.
	ErrInitDataExpired = errors.New("miniapps: init data expired")
)

// InitUser is the "user" field of the launch data.
type InitUser struct {
	ID           int64  `json:"id"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name,omitempty"`
	Username     string `json:"username,omitempty"`
	LanguageCode string `json:"language_code,omitempty"`
	IsPremium    bool   `json:"is_premium,omitempty"`
}

// InitData is launch data whose signature has been verified.
type InitData struct {
	QueryID    string
	User       InitUser
	AuthDate   time.Time
	StartParam string
}

// ValidateInitData verifies raw launch data against botToken: the HMAC, then
// auth_date (not older than maxAge, not in the future), then the user. Only
// a nil error means the data was signed for this bot by this server.
func ValidateInitData(raw, botToken string, now time.Time, maxAge time.Duration) (InitData, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return InitData{}, ErrInitDataMissing
	}
	if len(raw) > maxInitDataLen {
		return InitData{}, ErrInitDataInvalid
	}
	// A token without a secret ("<id>:") is public knowledge; never accept a
	// signature made with it.
	if _, _, ok := domain.ParseBotToken(botToken); !ok {
		return InitData{}, ErrInitDataSignature
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return InitData{}, ErrInitDataInvalid
	}
	for _, v := range values {
		// A repeated key would make the check string ambiguous.
		if len(v) != 1 {
			return InitData{}, ErrInitDataInvalid
		}
	}
	got, err := hex.DecodeString(values.Get("hash"))
	if err != nil || len(got) != sha256.Size {
		return InitData{}, ErrInitDataInvalid
	}
	if !hmac.Equal(got, initDataMAC(values, botToken)) {
		return InitData{}, ErrInitDataSignature
	}
	authDate, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || authDate <= 0 {
		return InitData{}, ErrInitDataInvalid
	}
	issued := time.Unix(authDate, 0)
	if issued.Sub(now) > maxAuthDateSkew {
		return InitData{}, ErrInitDataInvalid
	}
	if maxAge > 0 && now.Sub(issued) > maxAge {
		return InitData{}, ErrInitDataExpired
	}
	var user InitUser
	if err := json.Unmarshal([]byte(values.Get("user")), &user); err != nil || user.ID <= 0 {
		return InitData{}, ErrInitDataInvalid
	}
	return InitData{
		QueryID:    values.Get("query_id"),
		User:       user,
		AuthDate:   issued,
		StartParam: values.Get("start_param"),
	}, nil
}

// SignInitData sets the hash of values for botToken and returns the encoded
// launch data. The server's own signer lives in internal/rpc; this one is for
// tests and local previews.
func SignInitData(values url.Values, botToken string) string {
	out := url.Values{}
	for k, v := range values {
		if k != "hash" {
			out[k] = append([]string(nil), v...)
		}
	}
	out.Set("hash", hex.EncodeToString(initDataMAC(out, botToken)))
	return out.Encode()
}

func initDataMAC(values url.Values, botToken string) []byte {
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secretMAC.Write([]byte(botToken))
	dataMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	_, _ = dataMAC.Write([]byte(dataCheckString(values)))
	return dataMAC.Sum(nil)
}

func dataCheckString(values url.Values) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		if key != "hash" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, key := range keys {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(values.Get(key))
	}
	return b.String()
}
