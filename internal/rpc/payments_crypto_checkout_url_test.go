package rpc

import "testing"

// The payment form's url must not sit on the public link host when another
// origin is configured: the apps treat that host as their t.me and Telegram
// Desktop closes the payment WebView on it.
func TestCryptoCheckoutURL(t *testing.T) {
	token := "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	r := &Router{cfg: Config{PublicBaseURL: "https://me.example.test", CryptoCheckoutBaseURL: "https://web.example.test"}}
	if got := r.cryptoCheckoutURL(token); got != "https://web.example.test/pay/"+token {
		t.Fatalf("with checkout base = %q", got)
	}
	r = &Router{cfg: Config{PublicBaseURL: "https://me.example.test"}}
	if got := r.cryptoCheckoutURL(token); got != "https://me.example.test/pay/"+token {
		t.Fatalf("fallback = %q", got)
	}
}
