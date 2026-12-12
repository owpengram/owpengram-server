package miniapps

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
)

// @PremiumBot mini app API, under /miniapps/api/premium/:
//
//	GET  state     Premium status, plans, Stars balance, claim, history
//	POST invoice   {months} -- posts that plan's invoice into the chat
//	POST claim     the free monthly Stars claim
//
// Buying goes through the existing invoice path: the server has no invoice
// slugs (payments.exportInvoice), so the app asks the bot to post the same
// invoice /premium posts and the user pays it in the chat.

const premiumHistoryLimit = 20

type apiPlan struct {
	Months int    `json:"months"`
	Days   int    `json:"days"`
	Stars  int64  `json:"stars"`
	Label  string `json:"label"`
}

type apiEntitlement struct {
	Months    int    `json:"months"`
	Days      int    `json:"days"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	StartsAt  int    `json:"starts_at"`
	ExpiresAt int    `json:"expires_at"`
}

type apiPremiumState struct {
	Premium struct {
		Active bool `json:"active"`
		Until  int  `json:"until"`
	} `json:"premium"`
	Plans []apiPlan `json:"plans"`
	Stars struct {
		Available bool  `json:"available"`
		Balance   int64 `json:"balance"`
	} `json:"stars"`
	Claim struct {
		Available    bool  `json:"available"`
		Amount       int64 `json:"amount"`
		CooldownDays int   `json:"cooldown_days"`
	} `json:"claim"`
	History []apiEntitlement `json:"history"`
	// Limits and Features describe what Premium adds on this server, with
	// the numbers taken from its configuration.
	Limits   apiPremiumLimits    `json:"limits"`
	Features []apiPremiumFeature `json:"features"`
}

func (h *Handler) servePremiumAPI(w http.ResponseWriter, r *http.Request, rest string) {
	user, ok := h.authenticate(w, r, domain.PremiumBotUserID)
	if !ok {
		return
	}
	switch strings.Trim(rest, "/") {
	case "state":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		h.premiumState(w, r, user)
	case "invoice":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.premiumInvoice(w, r, user)
	case "claim":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.premiumClaim(w, r, user)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Not found.")
	}
}

func (h *Handler) premiumState(w http.ResponseWriter, r *http.Request, user domain.User) {
	ctx := r.Context()
	var out apiPremiumState
	if until := int64(user.PremiumUntil); until > h.cfg.Now().Unix() {
		out.Premium.Active = true
		out.Premium.Until = user.PremiumUntil
	}
	plans, err := h.cfg.Premium.PremiumPlans(ctx)
	if err != nil {
		h.internalError(w, "premium plans", err)
		return
	}
	out.Plans = make([]apiPlan, 0, len(plans))
	for _, p := range plans {
		out.Plans = append(out.Plans, apiPlan{Months: p.Months, Days: p.DurationDays, Stars: p.AmountStars, Label: strings.TrimSpace(p.Label)})
	}
	if balance, ok, err := h.cfg.Premium.StarsBalance(ctx, user.ID); err != nil {
		h.internalError(w, "stars balance", err)
		return
	} else if ok {
		out.Stars.Available = true
		out.Stars.Balance = balance.Balance
	}
	if amount, cooldown, ok := h.cfg.Premium.StarsClaimConfig(); ok {
		out.Claim.Available = true
		out.Claim.Amount = amount
		out.Claim.CooldownDays = int(cooldown / (24 * time.Hour))
	}
	history, err := h.cfg.Premium.PremiumEntitlements(ctx, user.ID, premiumHistoryLimit)
	if err != nil {
		h.internalError(w, "premium history", err)
		return
	}
	out.History = make([]apiEntitlement, 0, len(history))
	for _, e := range history {
		out.History = append(out.History, apiEntitlement{
			Months: e.Months, Days: e.DurationDays, Source: string(e.Source), Status: string(e.Status),
			StartsAt: e.StartsAt, ExpiresAt: e.ExpiresAt,
		})
	}
	limits := h.cfg.PremiumLimits
	if limits == (premiumtext.Limits{}) {
		limits = premiumtext.Current()
	}
	out.Limits = premiumLimitsJSON(limits)
	out.Features = premiumFeatures(limits)
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) premiumInvoice(w http.ResponseWriter, r *http.Request, user domain.User) {
	var req struct {
		Months int `json:"months"`
	}
	if !decodeBody(w, r, &req) || !h.allowWrite(w, user.ID) {
		return
	}
	err := h.cfg.Premium.SendPremiumInvoice(r.Context(), user.ID, req.Months)
	switch {
	case errors.Is(err, domain.ErrPremiumPlanUnavailable):
		writeError(w, http.StatusBadRequest, "PLAN_UNAVAILABLE", "This plan is not available right now.")
	case err != nil:
		h.internalError(w, "send premium invoice", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"sent": true})
	}
}

func (h *Handler) premiumClaim(w http.ResponseWriter, r *http.Request, user domain.User) {
	if !h.allowWrite(w, user.ID) {
		return
	}
	res, err := h.cfg.Premium.ClaimMonthlyStars(r.Context(), user.ID)
	if err != nil {
		h.internalError(w, "claim monthly stars", err)
		return
	}
	out := map[string]any{"outcome": string(res.Outcome), "amount": res.Amount, "balance": res.Balance}
	if !res.NextAt.IsZero() {
		out["next_at"] = res.NextAt.Unix()
	}
	writeJSON(w, http.StatusOK, out)
}
