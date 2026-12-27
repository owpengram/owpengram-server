package main

import "testing"

func attentionIDs(items []attentionItem) map[string]bool {
	out := map[string]bool{}
	for _, it := range items {
		out[it.ID] = true
	}
	return out
}

func TestAttentionTestCodeSignIn(t *testing.T) {
	// A phone server on the default (development) delivery signs in by test code.
	if !attentionIDs(attentionItems(attentionInputs{}))["signin-test-code"] {
		t.Fatal("phone server with development codes must be flagged")
	}
	if attentionIDs(attentionItems(attentionInputs{PhoneDelivery: "webhook"}))["signin-test-code"] {
		t.Fatal("real (webhook) codes must not be flagged")
	}
	if attentionIDs(attentionItems(attentionInputs{EmailSignup: true, SMTPHost: "mail.example.org"}))["signin-test-code"] {
		t.Fatal("an email server does not sign in by phone code")
	}
}

func TestAttentionEmailWithoutTransport(t *testing.T) {
	got := attentionIDs(attentionItems(attentionInputs{EmailSignup: true}))
	if !got["email-no-transport"] {
		t.Fatal("email sign-in with no SMTP host must be flagged")
	}
	if attentionIDs(attentionItems(attentionInputs{LoginEmail: true, PhoneDelivery: "webhook", SMTPHost: "smtp.example.org"}))["email-no-transport"] {
		t.Fatal("a configured SMTP host must not be flagged")
	}
	if attentionIDs(attentionItems(attentionInputs{EmailSignup: true, EmailDelivery: "webhook"}))["email-no-transport"] {
		t.Fatal("webhook email delivery needs no SMTP host")
	}
	if attentionIDs(attentionItems(attentionInputs{PhoneDelivery: "webhook"}))["email-no-transport"] {
		t.Fatal("no email sign-in, nothing to flag")
	}
}

func TestAttentionPremiumWithoutPayments(t *testing.T) {
	off, on := false, true
	base := attentionInputs{PhoneDelivery: "webhook", Monetization: true, PremiumPlansOnSale: 2}
	in := base
	in.PaymentsAvailable = &off
	if !attentionIDs(attentionItems(in))["premium-no-payments"] {
		t.Fatal("plans on sale with payments off must be flagged")
	}
	in.PaymentsAvailable = &on
	if attentionIDs(attentionItems(in))["premium-no-payments"] {
		t.Fatal("payments on: nothing to flag")
	}
	in = base
	if attentionIDs(attentionItems(in))["premium-no-payments"] {
		t.Fatal("unknown payments state must not be flagged")
	}
	in = base
	in.PaymentsAvailable = &off
	in.PremiumPlansOnSale = 0
	if attentionIDs(attentionItems(in))["premium-no-payments"] {
		t.Fatal("no plans on sale: nothing to flag")
	}
	in = base
	in.PaymentsAvailable = &off
	in.Monetization = false
	if attentionIDs(attentionItems(in))["premium-no-payments"] {
		t.Fatal("monetization off: Premium is not sold")
	}
}

// The sign-in items open the Settings section that holds Sign-in method
// (web/src/lib/settingsSections.ts: section "sign-in", part "signin").
func TestAttentionSignInItemsOpenSignInSection(t *testing.T) {
	items := attentionItems(attentionInputs{EmailSignup: true})
	items = append(items, attentionItems(attentionInputs{})...)
	found := 0
	for _, it := range items {
		if it.ID != "signin-test-code" && it.ID != "email-no-transport" {
			continue
		}
		found++
		if it.Href != "/server-settings?section=sign-in#signin" {
			t.Fatalf("%s links to %q", it.ID, it.Href)
		}
	}
	if found != 2 {
		t.Fatalf("expected both sign-in items, got %d", found)
	}
}
