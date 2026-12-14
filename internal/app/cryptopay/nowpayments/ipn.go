package nowpayments

// IPN (instant payment notification) verification.
//
// NOWPayments POSTs a JSON body with the hex HMAC-SHA512 of that body, keys
// sorted, in the x-nowpayments-sig header, keyed with the account's IPN
// secret. The exact string signed is JSON.stringify of the sorted object:
//
//   - official Node SDK (src/ipn.js): JSON.stringify(sortObjectDeep(payload)),
//     where sortObjectDeep sorts the keys of every nested object and keeps
//     arrays as arrays (secret trimmed). The Python example of the API
//     documentation (json.dumps(sort_keys=True, separators=(',', ':'))) is the
//     same string.
//   - the API documentation's Node example sortObject turns nested arrays
//     into index-keyed objects ({"0":..}).
//   - the sandbox documentation: JSON.stringify(params, Object.keys(params).sort()),
//     a replacer list of the top-level keys, which also filters nested
//     objects to those names.
//
// They agree for flat bodies and differ only for nested ones (fee,
// payment_extra_ids), so Verify accepts a signature that matches any of the
// three: each is an HMAC with the secret, so this admits nothing unsigned.
// Numbers are re-serialised as the literal digits received (the sender's
// JSON.stringify output), strings with JSON.stringify's escaping.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// SignatureHeader is the IPN signature header.
const SignatureHeader = "x-nowpayments-sig"

// ErrBadSignature: the IPN is unsigned or the signature does not match.
var ErrBadSignature = errors.New("NOWPayments IPN: missing or invalid signature")

// arrayMode is how nested arrays are serialised.
type canonMode int

const (
	modeDeep        canonMode = iota // SDK: keys sorted recursively, arrays kept
	modeArrayObject                  // docs' sortObject: arrays become {"0":..}
	modeReplacer                     // sandbox docs: top-level key list as replacer
)

// Canonical returns the sorted JSON string the official SDK signs
// (JSON.stringify(sortObjectDeep(body))).
func Canonical(body []byte) (string, error) {
	v, err := parseObject(body)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	writeCanon(&b, v, modeDeep, nil)
	return b.String(), nil
}

// Sign is the hex HMAC-SHA512 of Canonical(body) under secret (tests and
// the admin panel's self-check).
func Sign(body []byte, secret string) (string, error) {
	c, err := Canonical(body)
	if err != nil {
		return "", err
	}
	return hmacHex(c, secret), nil
}

func hmacHex(msg, secret string) string {
	m := hmac.New(sha512.New, []byte(strings.TrimSpace(secret)))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

// Verify checks an IPN body against its x-nowpayments-sig header value.
func Verify(body []byte, signature, secret string) error {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return errors.New("NOWPayments IPN: no IPN secret configured")
	}
	got, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(signature)))
	if err != nil || len(got) != sha512.Size {
		return ErrBadSignature
	}
	v, err := parseObject(body)
	if err != nil {
		return ErrBadSignature
	}
	obj := v.(map[string]any)
	keys := sortedKeys(obj)
	ok := false
	for _, mode := range []canonMode{modeDeep, modeArrayObject, modeReplacer} {
		var b strings.Builder
		var allow map[string]bool
		if mode == modeReplacer {
			allow = map[string]bool{}
			for _, k := range keys {
				allow[k] = true
			}
		}
		writeCanon(&b, v, mode, allow)
		want, _ := hex.DecodeString(hmacHex(b.String(), secret))
		if hmac.Equal(got, want) {
			ok = true
		}
	}
	if !ok {
		return ErrBadSignature
	}
	return nil
}

// ParsePayment decodes a payment IPN body.
func ParsePayment(body []byte) (Payment, error) {
	var p Payment
	if err := json.Unmarshal(body, &p); err != nil {
		return Payment{}, fmt.Errorf("NOWPayments IPN: %w", err)
	}
	if p.PaymentID == "" || p.PaymentStatus == "" {
		return Payment{}, errors.New("NOWPayments IPN: not a payment notification (no payment_id/payment_status)")
	}
	return p, nil
}

func parseObject(body []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("NOWPayments IPN: body is not JSON: %w", err)
	}
	if dec.More() {
		return nil, errors.New("NOWPayments IPN: trailing data after the JSON body")
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, errors.New("NOWPayments IPN: body is not a JSON object")
	}
	return v, nil
}

// sortedKeys sorts like JavaScript's default Array.prototype.sort on
// strings: by UTF-16 code units (equal to byte order for ASCII keys).
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return utf16Less(keys[i], keys[j]) })
	return keys
}

func utf16Less(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}

// writeCanon writes v as JSON.stringify would after the given sorting.
// allow (modeReplacer) is the replacer's property list.
func writeCanon(b *strings.Builder, v any, mode canonMode, allow map[string]bool) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case json.Number:
		b.WriteString(x.String())
	case string:
		writeJSString(b, x)
	case []any:
		if mode == modeArrayObject {
			// Object.keys of an array is its indexes, sorted as strings.
			m := make(map[string]any, len(x))
			for i, e := range x {
				m[fmt.Sprint(i)] = e
			}
			writeCanon(b, m, mode, allow)
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanon(b, e, mode, allow)
		}
		b.WriteByte(']')
	case map[string]any:
		keys := sortedKeys(x)
		if mode == modeReplacer {
			// The replacer list (the sorted top-level keys) gives the order
			// and the names kept at every level.
			kept := keys[:0:0]
			for _, k := range keys {
				if allow[k] {
					kept = append(kept, k)
				}
			}
			keys = kept
		}
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSString(b, k)
			b.WriteByte(':')
			writeCanon(b, x[k], mode, allow)
		}
		b.WriteByte('}')
	}
}

// writeJSString quotes s as JSON.stringify does: ", \ and control
// characters escaped (\b \f \n \r \t, else \u00xx), everything else as is
// (no HTML escaping, no   escaping, no escaping of non-ASCII).
func writeJSString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			fmt.Fprintf(b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	b.WriteByte('"')
}
