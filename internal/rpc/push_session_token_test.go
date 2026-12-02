package rpc

import (
	"math"
	"strconv"
	"testing"
)

// Android's tgnet prints its push session id as an unsigned 64-bit number
// (to_string_uint64). About half of all ids are above MaxInt64; ParseInt
// rejected them, and the server then silently registered the main connection
// instead of the push channel.
func TestParsePushSessionToken(t *testing.T) {
	high := uint64(math.MaxInt64) + 12345
	cases := []struct {
		token string
		want  int64
		ok    bool
	}{
		{"356267744601024255", 356267744601024255, true},
		{strconv.FormatUint(high, 10), int64(high), true},
		{"18446744073709551615", -1, true},
		{"-42", -42, true},
		{"0", 0, false},
		{"", 0, false},
		{"abc", 0, false},
		{"18446744073709551616", 0, false}, // > MaxUint64
	}
	for _, tc := range cases {
		got, ok := parsePushSessionToken(tc.token)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parsePushSessionToken(%q) = %d, %v; want %d, %v", tc.token, got, ok, tc.want, tc.ok)
		}
	}
}
