package config

import (
	"strings"
	"testing"
)

func TestCryptoPayCheckoutBaseURLDefault(t *testing.T) {
	const public = "https://me.example.test"
	for _, tc := range []struct {
		name, raw, rawWeb, web, want string
		problem                      bool
	}{
		// The built-in web client default is not this server's: keep the
		// public base URL, as before.
		{name: "web unset", web: "https://weba.owpengram.org", want: public},
		{name: "web explicitly empty", web: "", want: public},
		{name: "web on its own host", rawWeb: "https://web.example.test", web: "https://web.example.test", want: "https://web.example.test"},
		{name: "web origin only", rawWeb: "https://web.example.test/app/", web: "https://web.example.test/app", want: "https://web.example.test"},
		{name: "web port kept", rawWeb: "https://web.example.test:8443", web: "https://web.example.test:8443", want: "https://web.example.test:8443"},
		// Same host as the public base URL: the apps would still swallow it.
		{name: "web on the public host", rawWeb: "https://me.example.test/web", web: "https://me.example.test/web", want: public},
		{name: "web on the public host, other port", rawWeb: "https://ME.example.test:8443", web: "https://ME.example.test:8443", want: public},
		{name: "explicit", raw: "https://pay.example.test/", rawWeb: "https://web.example.test", web: "https://web.example.test", want: "https://pay.example.test"},
		{name: "explicit public host", raw: "https://me.example.test", rawWeb: "https://web.example.test", web: "https://web.example.test", want: public},
		{name: "explicit with a path", raw: "https://pay.example.test/x", rawWeb: "https://web.example.test", web: "https://web.example.test", want: "https://web.example.test", problem: true},
		{name: "explicit invalid", raw: "ftp://pay.example.test", want: public, problem: true},
	} {
		got, problem := cryptoPayCheckoutBaseURL(tc.raw, tc.rawWeb, tc.web, public)
		if got != tc.want || (problem != "") != tc.problem {
			t.Errorf("%s: got %q problem %q, want %q problem=%v", tc.name, got, problem, tc.want, tc.problem)
		}
		if problem != "" && !strings.Contains(problem, "TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL") {
			t.Errorf("%s: problem does not name the setting: %q", tc.name, problem)
		}
	}
}

func TestLoadCryptoPayCheckoutBaseURL(t *testing.T) {
	for _, tc := range []struct {
		name, web, checkout, want string
		problems                  int
	}{
		{name: "default", want: "https://me.example.test"},
		{name: "web base set", web: "https://web.example.test", want: "https://web.example.test"},
		{name: "explicit", web: "https://web.example.test", checkout: "https://pay.example.test", want: "https://pay.example.test"},
		// A bad value never stops the server: default plus a problem.
		{name: "invalid", checkout: "not a url", want: "https://me.example.test", problems: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disableDefaultConfigFile(t)
			t.Setenv("TELESRV_PUBLIC_BASE_URL", "https://me.example.test")
			if tc.web != "" {
				t.Setenv("TELESRV_PUBLIC_WEB_BASE_URL", tc.web)
			}
			if tc.checkout != "" {
				t.Setenv("TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL", tc.checkout)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.CryptoPayCheckoutBaseURL != tc.want || len(cfg.CryptoPayProblems) != tc.problems {
				t.Fatalf("checkout base = %q, problems %v; want %q, %d problems", cfg.CryptoPayCheckoutBaseURL, cfg.CryptoPayProblems, tc.want, tc.problems)
			}
		})
	}
}
