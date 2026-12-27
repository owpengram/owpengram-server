package main

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// "Needs attention": settings that are valid -- the server starts and runs --
// but leave the public server in a state an operator almost never wants:
//
//   - sign-in by fixed test code: a phone server whose codes are the
//     development code from .env, so anyone who knows it signs in as anyone;
//   - email sign-in with no mail transport: codes cannot reach anyone;
//   - Premium plans on sale while no payment method can take money.
//
// GET /api/server/attention lists them for the config-issues banner and the
// Overview. Each item names where it is fixed in the panel.

type attentionItem struct {
	// ID is stable, for the UI's keys and tests.
	ID string `json:"id"`
	// Title and Text are what the operator reads.
	Title string `json:"title"`
	Text  string `json:"text"`
	// Href is the panel page that fixes it; Key an .env key to focus there.
	Href string `json:"href"`
	Key  string `json:"key,omitempty"`
}

type attentionInputs struct {
	EmailSignup        bool
	LoginEmail         bool
	PhoneDelivery      string
	EmailDelivery      string
	SMTPHost           string
	Monetization       bool
	PremiumPlansOnSale int
	// PaymentsAvailable is nil when the main server could not be asked.
	PaymentsAvailable *bool
}

func attentionItems(in attentionInputs) []attentionItem {
	out := []attentionItem{}
	phoneDelivery := strings.ToLower(strings.TrimSpace(in.PhoneDelivery))
	if phoneDelivery == "" {
		phoneDelivery = "development"
	}
	if !in.EmailSignup && phoneDelivery == "development" {
		out = append(out, attentionItem{
			ID:    "signin-test-code",
			Title: "Sign-in uses a fixed test code",
			Text:  "Every phone number signs in with the same development code, so anyone who knows it can open any account. Switch to real codes before people use this server.",
			Href:  "/server-settings?section=sign-in#signin",
			Key:   "TELESRV_PHONE_CODE_DELIVERY_PROVIDER",
		})
	}
	emailDelivery := strings.ToLower(strings.TrimSpace(in.EmailDelivery))
	if emailDelivery == "" {
		emailDelivery = "smtp"
	}
	if (in.EmailSignup || in.LoginEmail) && emailDelivery == "smtp" && strings.TrimSpace(in.SMTPHost) == "" {
		out = append(out, attentionItem{
			ID:    "email-no-transport",
			Title: "Email sign-in has no mail server",
			Text:  "Sign-in codes are sent by email, but no mail server (SMTP) is set, so nobody receives them.",
			Href:  "/server-settings?section=sign-in#signin",
			Key:   "TELESRV_SMTP_HOST",
		})
	}
	if in.Monetization && in.PremiumPlansOnSale > 0 && in.PaymentsAvailable != nil && !*in.PaymentsAvailable {
		out = append(out, attentionItem{
			ID:    "premium-no-payments",
			Title: "Premium is on sale but payments are off",
			Text:  "Premium plans are offered to users, but no payment method is turned on, so nobody can buy Stars to pay for them.",
			Href:  "/payments",
		})
	}
	return out
}

func envBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func (s *server) attentionInputs(ctx context.Context) attentionInputs {
	// .env as it reads now, like the Sign-in method page, so a fix clears the
	// item as soon as it is saved.
	in := attentionInputs{Monetization: s.cfg.MonetizationEnabled, EmailSignup: s.accountIdentity() == "email"}
	if s.serverCtl != nil {
		in.LoginEmail = envBool(s.serverCtl.EnvValue("TELESRV_LOGIN_EMAIL_ENABLE"))
		in.PhoneDelivery = s.serverCtl.EnvValue("TELESRV_PHONE_CODE_DELIVERY_PROVIDER")
		in.EmailDelivery = s.serverCtl.EnvValue("TELESRV_EMAIL_CODE_DELIVERY_PROVIDER")
		in.SMTPHost = s.serverCtl.EnvValue("TELESRV_SMTP_HOST")
	}
	if in.Monetization && s.read != nil {
		if plans, err := s.read.premiumPlans(ctx); err == nil {
			for _, p := range plans {
				if p.Enabled {
					in.PremiumPlansOnSale++
				}
			}
		}
		if in.PremiumPlansOnSale > 0 && s.cfg.AdminAPIURL != "" {
			var overview struct {
				Available bool `json:"available"`
			}
			callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if err := s.callAdminAPIGet(callCtx, "/v1/payments", &overview); err == nil {
				in.PaymentsAvailable = &overview.Available
			}
			cancel()
		}
	}
	return in
}

func (s *server) handleAttentionAPI(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": attentionItems(s.attentionInputs(r.Context()))})
}
