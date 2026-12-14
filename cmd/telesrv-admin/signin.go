package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// Sign-in method: how people create accounts and sign in on this server.
//
// The panel's Sign-in method page (web/src/components/SignInMethod.tsx) is a
// thin layer of presets over the .env keys that already decide this -- it
// saves them through the ordinary update-server-env action, so nothing here
// writes configuration. The one key that says which identity accounts use is
// TELESRV_EMAIL_SIGNUP_ENABLE: true makes this an email server (the server's
// app config owpengram_identity is derived from the same key), false a
// phone-number server. There is deliberately no second "preset" flag that
// could disagree with it.
const emailSignupEnvKey = "TELESRV_EMAIL_SIGNUP_ENABLE"

// accountIdentity reports "email" or "phone": what accounts on this server
// sign in with, as the .env reads now (so a change shows here as soon as it is
// saved, ahead of the restart that applies it), falling back to what this
// process loaded at start when .env does not set the key.
func (s *server) accountIdentity() string {
	enabled := s.cfg.EmailSignupEnabled
	if s.serverCtl != nil {
		if raw := strings.TrimSpace(s.serverCtl.EnvValue(emailSignupEnvKey)); raw != "" {
			if v, err := strconv.ParseBool(raw); err == nil {
				enabled = v
			}
		}
	}
	if enabled {
		return "email"
	}
	return "phone"
}

// SignInAccountCounts splits the live accounts by how they sign in, for the
// warning shown before the sign-in method changes.
type SignInAccountCounts struct {
	// Accounts is every live, non-bot, non-system account.
	Accounts int64 `json:"accounts"`
	// EmailSignup registered with an email (users.signup_email); their phone
	// is a stand-in number.
	EmailSignup int64 `json:"email_signup"`
	// PhoneWithEmail are phone accounts with a login email bound: codes go to
	// that email, so they keep signing in on an email server.
	PhoneWithEmail int64 `json:"phone_with_email"`
	// PhoneOnly are phone accounts without a login email: on an email server
	// they can sign in on a new device only through real SMS codes.
	PhoneOnly int64 `json:"phone_only"`
}

func (s *readStore) SignInAccountCounts(ctx context.Context) (SignInAccountCounts, error) {
	var c SignInAccountCounts
	err := s.pool.QueryRow(ctx, `
SELECT
	count(*),
	count(*) FILTER (WHERE COALESCE(u.signup_email, '') <> ''),
	count(*) FILTER (WHERE COALESCE(u.signup_email, '') = '' AND COALESCE(ap.login_email, '') <> ''),
	count(*) FILTER (WHERE COALESCE(u.signup_email, '') = '' AND COALESCE(ap.login_email, '') = '')
FROM users u
LEFT JOIN account_passwords ap ON ap.user_id = u.id
WHERE NOT u.is_bot AND u.deleted_at IS NULL AND NOT (u.id = ANY($1::bigint[]))`, domain.SystemUserIDs()).Scan(
		&c.Accounts, &c.EmailSignup, &c.PhoneWithEmail, &c.PhoneOnly)
	if err != nil {
		return SignInAccountCounts{}, fmt.Errorf("count accounts by sign-in: %w", err)
	}
	return c, nil
}

// AccountSignupEmail returns the account's signup email ("" for a phone
// account); found is false when there is no such account.
func (s *readStore) AccountSignupEmail(ctx context.Context, userID int64) (string, bool, error) {
	var email string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(signup_email, '') FROM users WHERE id = $1`, userID).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get account signup email: %w", err)
	}
	return email, true, nil
}

// handleSignInOverviewAPI backs the Sign-in method page: the identity in
// effect and how many accounts each kind of change would affect.
func (s *server) handleSignInOverviewAPI(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"identity": s.accountIdentity()}
	if s.read != nil {
		counts, err := s.read.SignInAccountCounts(r.Context())
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out["accounts"] = counts
	}
	writeJSON(w, http.StatusOK, out)
}

// refuseEmailSignupAccount answers 422 and returns true when userID is an
// email-signup account. Its phone is a stand-in number that identifies
// nothing, and its sign-in email lives in users.signup_email, which the panel
// does not edit: the account changes it from the app, which re-verifies the
// new address. Setting a phone or only the login email here would leave the
// two emails disagreeing.
func (s *server) refuseEmailSignupAccount(w http.ResponseWriter, ctx context.Context, userID int64, what string) bool {
	if s.read == nil || userID <= 0 {
		return false
	}
	email, found, err := s.read.AccountSignupEmail(ctx, userID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return true
	}
	if !found || email == "" {
		return false
	}
	writeAPIError(w, http.StatusUnprocessableEntity, fmt.Sprintf("this account signs in with its email (%s), so its %s cannot be changed here; the account changes its email in the app", email, what))
	return true
}
