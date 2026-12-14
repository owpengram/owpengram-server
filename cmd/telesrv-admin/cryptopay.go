package main

// Crypto payments (app/cryptopay): the invoice list is read straight from
// the database; the manual credit/resolve actions go through the admin API
// command log like every other write.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/admin"
	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/wallet"
)

const (
	cryptoPayListDefaultLimit = 50
	cryptoPayListMaxLimit     = 200
)

// CryptoInvoiceRow is one invoice with its latest transfer, for the list.
// Amounts are decimal strings in whole coins (already scaled by decimals).
type CryptoInvoiceRow struct {
	ID              int64 `json:"ID,string"`
	UserID          int64 `json:"UserID,string"`
	Username        string
	FirstName       string
	Deleted         bool
	Chain           string
	Asset           string
	Stars           int64 `json:"Stars,string"`
	USDCents        int64 `json:"USDCents,string"`
	Rate            string
	Address         string
	Amount          string
	Received        string
	Confirmed       string
	Surplus         string
	SurplusResolved bool
	Status          string
	Late            bool
	Confirmations   int
	TxHash          string
	TxConfirmations int64 `json:"TxConfirmations,string"`
	TxURL           string
	AddressURL      string
	StarsCredited   int64 `json:"StarsCredited,string"`
	CreditedBy      string
	Note            string
	CreatedAt       time.Time
	ExpiresAt       time.Time
	CreditedAt      *time.Time
	// Hosted provider invoices (NOWPayments): "" for the server wallet.
	Provider          string
	ProviderInvoiceID string
	ProviderURL       string
	ProviderSandbox   bool
	ProviderPaymentID string
	ProviderStatus    string
	PayCurrency       string
	ActuallyPaid      string
	OutcomeAmount     string
	OutcomeCurrency   string
	// Extra: provider payments beyond the one the invoice was settled by
	// (the buyer paid twice), never credited automatically. An undecided
	// one (Resolution "") needs the operator: Credit or Resolve.
	Extra []CryptoExtraPaymentRow
}

// CryptoExtraPaymentRow is one extra provider payment of an invoice.
type CryptoExtraPaymentRow struct {
	PaymentID     string
	Status        string
	PayCurrency   string
	PayAmount     string
	ActuallyPaid  string
	Resolution    string
	ResolvedBy    string
	StarsCredited int64 `json:"StarsCredited,string"`
	Note          string
	CreatedAt     time.Time
}

// cryptoExtraPaymentSQL matches domain.CryptoProviderPaymentIsExtra (and
// postgres.cryptoExtraPaymentSQL) for payment pp of invoice i, minus the
// "no decision yet" part: decided extras stay listed on the row.
const cryptoExtraPaymentSQL = `(pp.status IN ('finished','partially_paid')
	AND i.provider <> '' AND i.status IN ('credited','overpaid')
	AND ((i.stars_credited > 0 AND pp.payment_id <> i.credit_tx_hash)
		OR (i.stars_credited = 0 AND pp.created_at > i.credited_at)))`

// cryptoOpenExtraSQL: invoice i has an undecided extra payment.
const cryptoOpenExtraSQL = `EXISTS (SELECT 1 FROM cryptopay_provider_payments pp
	WHERE pp.invoice_id = i.id AND pp.resolution = '' AND ` + cryptoExtraPaymentSQL + `)`

// CryptoPayTotals is the strip above the list.
type CryptoPayTotals struct {
	Invoices       int64 `json:"Invoices,string"`
	Credited       int64 `json:"Credited,string"`
	StarsCredited  int64 `json:"StarsCredited,string"`
	USDCredited    int64 `json:"USDCredited,string"` // cents
	NeedsAttention int64 `json:"NeedsAttention,string"`
}

func cryptoScale(raw string, decimals int) string {
	n, ok := new(big.Int).SetString(strings.TrimSpace(raw), 10)
	if !ok {
		return "0"
	}
	s := n.String()
	if decimals <= 0 {
		return s
	}
	if len(s) <= decimals {
		s = strings.Repeat("0", decimals-len(s)+1) + s
	}
	whole, frac := s[:len(s)-decimals], strings.TrimRight(s[len(s)-decimals:], "0")
	if frac == "" {
		return whole
	}
	return whole + "." + frac
}

// cryptoPayStatusFilters maps the UI filter to SQL status sets.
var cryptoPayStatusFilters = map[string][]string{
	"open":      {"pending", "seen", "underpaid"},
	"paid":      {"paid"},
	"credited":  {"credited"},
	"overpaid":  {"overpaid"},
	"expired":   {"expired"},
	"attention": {"paid", "overpaid", "underpaid"},
}

// ListCryptoInvoices pages invoices newest first (keyset on id). status is
// "" (all) or a cryptoPayStatusFilters key; q matches the invoice id, the
// user id, the deposit address, a transaction hash, or a NOWPayments
// payment / invoice id.
func (s *readStore) ListCryptoInvoices(ctx context.Context, beforeID int64, limit int, status, q string) ([]CryptoInvoiceRow, bool, error) {
	if limit <= 0 {
		limit = cryptoPayListDefaultLimit
	}
	if limit > cryptoPayListMaxLimit {
		limit = cryptoPayListMaxLimit
	}
	var statuses []string
	attention := status == "attention"
	if status != "" {
		var ok bool
		if statuses, ok = cryptoPayStatusFilters[status]; !ok {
			return nil, false, fmt.Errorf("unknown status filter %q", status)
		}
	}
	q = strings.ToLower(strings.TrimSpace(q))
	qID := int64(0)
	if n, err := strconv.ParseInt(strings.TrimPrefix(q, "#"), 10, 64); err == nil && n > 0 {
		qID = n
	}
	rows, err := s.pool.Query(ctx, `
SELECT i.id, i.user_id, COALESCE(u.username, ''), COALESCE(u.first_name, ''), COALESCE(u.deleted_at IS NOT NULL, false),
	i.chain, i.asset, i.decimals, i.stars, i.usd_cents, i.rate_usd, i.address,
	i.amount_raw::text, i.received_raw::text, i.confirmed_raw::text, i.surplus_raw::text,
	i.surplus_resolved_raw >= i.surplus_raw, i.status, i.late, i.confirmations,
	COALESCE(NULLIF(i.credit_tx_hash, ''), lp.tx_hash, ''), COALESCE(lp.confirmations, 0),
	i.tx_url_template, i.address_url_template, i.stars_credited, i.credited_by, i.note,
	i.created_at, i.expires_at, i.credited_at,
	i.provider, i.provider_invoice_id, i.provider_url, i.provider_sandbox, i.provider_payment_id, i.provider_status,
	i.pay_currency, i.actually_paid, i.outcome_amount, i.outcome_currency, ex.extra
FROM cryptopay_invoices i
LEFT JOIN users u ON u.id = i.user_id AND i.user_id <> 0
LEFT JOIN LATERAL (
	SELECT p.tx_hash, p.confirmations FROM cryptopay_payments p
	WHERE p.invoice_id = i.id AND p.status IN ('seen','confirmed')
	ORDER BY p.first_seen_at DESC, p.id DESC LIMIT 1
) lp ON true
LEFT JOIN LATERAL (
	SELECT json_agg(json_build_object('PaymentID', pp.payment_id, 'Status', pp.status, 'PayCurrency', pp.pay_currency,
		'PayAmount', pp.pay_amount, 'ActuallyPaid', pp.actually_paid, 'Resolution', pp.resolution,
		'ResolvedBy', pp.resolved_by, 'StarsCredited', pp.stars_credited::text, 'Note', pp.note,
		'CreatedAt', pp.created_at) ORDER BY pp.created_at, pp.payment_id) AS extra
	FROM cryptopay_provider_payments pp
	WHERE pp.invoice_id = i.id AND `+cryptoExtraPaymentSQL+`
) ex ON true
WHERE ($1::bigint = 0 OR i.id < $1)
	AND (COALESCE(cardinality($2::text[]), 0) = 0 OR i.status = ANY($2) OR ($6::boolean AND `+cryptoOpenExtraSQL+`))
	AND ($3::text = '' OR ($4::bigint <> 0 AND (i.id = $4 OR i.user_id = $4))
		OR lower(i.address) = $3
		OR EXISTS (SELECT 1 FROM cryptopay_payments p2 WHERE p2.invoice_id = i.id AND lower(p2.tx_hash) = $3)
		OR (i.provider <> '' AND (i.provider_invoice_id = $3
			OR EXISTS (SELECT 1 FROM cryptopay_provider_payments pp WHERE pp.invoice_id = i.id AND pp.payment_id = $3))))
ORDER BY i.id DESC
LIMIT $5`, beforeID, statuses, q, qID, limit+1, attention)
	if err != nil {
		return nil, false, fmt.Errorf("list crypto invoices: %w", err)
	}
	defer rows.Close()
	out := make([]CryptoInvoiceRow, 0, limit+1)
	for rows.Next() {
		var r CryptoInvoiceRow
		var decimals int
		var amount, received, confirmed, surplus, txTemplate, addrTemplate string
		var extra []byte
		if err := rows.Scan(&r.ID, &r.UserID, &r.Username, &r.FirstName, &r.Deleted,
			&r.Chain, &r.Asset, &decimals, &r.Stars, &r.USDCents, &r.Rate, &r.Address,
			&amount, &received, &confirmed, &surplus,
			&r.SurplusResolved, &r.Status, &r.Late, &r.Confirmations,
			&r.TxHash, &r.TxConfirmations,
			&txTemplate, &addrTemplate, &r.StarsCredited, &r.CreditedBy, &r.Note,
			&r.CreatedAt, &r.ExpiresAt, &r.CreditedAt,
			&r.Provider, &r.ProviderInvoiceID, &r.ProviderURL, &r.ProviderSandbox, &r.ProviderPaymentID, &r.ProviderStatus,
			&r.PayCurrency, &r.ActuallyPaid, &r.OutcomeAmount, &r.OutcomeCurrency, &extra); err != nil {
			return nil, false, err
		}
		if len(extra) > 0 {
			if err := json.Unmarshal(extra, &r.Extra); err != nil {
				return nil, false, fmt.Errorf("crypto invoice %d extra payments: %w", r.ID, err)
			}
		}
		r.Amount, r.Received = cryptoScale(amount, decimals), cryptoScale(received, decimals)
		r.Confirmed, r.Surplus = cryptoScale(confirmed, decimals), cryptoScale(surplus, decimals)
		if r.Provider != "" && r.TxHash == "" {
			r.TxHash = r.ProviderPaymentID
		}
		if r.TxHash != "" && txTemplate != "" {
			r.TxURL = strings.ReplaceAll(txTemplate, "{tx}", r.TxHash)
		}
		if addrTemplate != "" {
			r.AddressURL = strings.ReplaceAll(addrTemplate, "{address}", r.Address)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// CryptoPayTotals sums the invoices for the header strip.
func (s *readStore) CryptoPayTotals(ctx context.Context) (CryptoPayTotals, error) {
	var out CryptoPayTotals
	err := s.pool.QueryRow(ctx, `
SELECT count(*),
	count(*) FILTER (WHERE i.status IN ('credited','overpaid')),
	COALESCE(sum(i.stars_credited), 0)::bigint,
	COALESCE(sum(i.usd_cents) FILTER (WHERE i.stars_credited > 0), 0)::bigint,
	count(*) FILTER (WHERE i.status = 'paid' OR (i.status = 'overpaid' AND i.surplus_resolved_raw < i.surplus_raw)
		OR (i.status = 'underpaid' AND i.provider <> '') OR `+cryptoOpenExtraSQL+`)
FROM cryptopay_invoices i`).Scan(&out.Invoices, &out.Credited, &out.StarsCredited, &out.USDCredited, &out.NeedsAttention)
	if err != nil {
		return CryptoPayTotals{}, fmt.Errorf("crypto payment totals: %w", err)
	}
	return out, nil
}

func (s *server) handleCryptoInvoicesAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	query := r.URL.Query()
	beforeID, err := parseInt64(query.Get("before_id"))
	if err != nil || beforeID < 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid before_id")
		return
	}
	limit, err := parseInt(query.Get("limit"))
	if err != nil || limit < 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	status := strings.TrimSpace(query.Get("status"))
	if _, ok := cryptoPayStatusFilters[status]; status != "" && !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid status")
		return
	}
	rows, hasMore, err := s.read.ListCryptoInvoices(r.Context(), beforeID, limit, status, query.Get("q"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	nextBeforeID := ""
	if hasMore && len(rows) > 0 {
		nextBeforeID = strconv.FormatInt(rows[len(rows)-1].ID, 10)
	}
	out := map[string]any{"rows": rows, "has_more": hasMore, "next_before_id": nextBeforeID}
	if beforeID == 0 {
		if totals, err := s.read.CryptoPayTotals(r.Context()); err == nil {
			out["totals"] = totals
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type cryptoInvoiceActionAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	InvoiceID int64  `json:"invoice_id"`
}

func (s *server) cryptoInvoiceAction(w http.ResponseWriter, r *http.Request, path, prefix string) {
	var body cryptoInvoiceActionAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	if body.InvoiceID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invoice_id is required")
		return
	}
	req := admin.CryptoPayInvoiceRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, prefix),
		InvoiceID:   body.InvoiceID,
	}
	result, err := s.callAdminAPI(r.Context(), path, req)
	writeCommandResultAPI(w, result, err)
}

func (s *server) handleCryptoCreditAPI(w http.ResponseWriter, r *http.Request) {
	s.cryptoInvoiceAction(w, r, "/v1/cryptopay/credit", "cryptopay-credit")
}

func (s *server) handleCryptoResolveAPI(w http.ResponseWriter, r *http.Request) {
	s.cryptoInvoiceAction(w, r, "/v1/cryptopay/resolve", "cryptopay-resolve")
}

// --- admin wallet ------------------------------------------------------------
//
// "Enable crypto payments", runtime receiver settings, balances,
// withdrawals and the recovery phrase: all live in owpengram-server (it
// holds the server wallet, the RPC connections and applies the settings);
// this panel only proxies. The recovery phrase passes through only in the
// answer to a confirmed "Show recovery phrase" (no-store, never logged).

func (s *server) handleCryptoPaySettingsAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/cryptopay/settings", 1<<20)
}

func (s *server) handleCryptoWalletAPI(w http.ResponseWriter, r *http.Request) {
	path := "/v1/cryptopay/wallet"
	if r.URL.Query().Get("refresh") == "1" {
		path += "?refresh=1"
	}
	s.proxyAdminJSONNoStore(w, r, path, 16<<20)
}

type cryptoPaySettingsAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	cryptopay.SettingsChange
}

func (s *server) handleCryptoPaySettingsActionAPI(w http.ResponseWriter, r *http.Request) {
	var body cryptoPaySettingsAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.CryptoPaySettingsRequest{
		CommandMeta:    s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "cryptopay-settings"),
		SettingsChange: body.SettingsChange,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/cryptopay/settings/set", req)
	writeCommandResultAPI(w, result, err)
}

type cryptoPayEnableAPIRequest struct {
	CommandID       string `json:"command_id"`
	Reason          string `json:"reason"`
	Confirm         bool   `json:"confirm"`
	ExpectedVersion int64  `json:"expected_version"`
}

func (s *server) handleCryptoPayEnableAPI(w http.ResponseWriter, r *http.Request) {
	var body cryptoPayEnableAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.CryptoPayEnableRequest{
		CommandMeta:     s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "cryptopay-enable"),
		ExpectedVersion: body.ExpectedVersion,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/cryptopay/enable", req)
	writeCommandResultAPI(w, result, err)
}

type cryptoWithdrawAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	wallet.HotWithdrawRequest
}

func (s *server) handleCryptoWithdrawAPI(w http.ResponseWriter, r *http.Request) {
	var body cryptoWithdrawAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.CryptoWithdrawRequest{
		CommandMeta:        s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "cryptopay-withdraw"),
		HotWithdrawRequest: body.HotWithdrawRequest,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/cryptopay/withdraw", req)
	writeCommandResultAPI(w, result, err)
}

type cryptoRecoveryPhraseAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
}

// handleCryptoRecoveryPhraseAPI is "Show recovery phrase" (reason, dry run,
// confirm, audited by owpengram-server). The phrase comes back in the
// result's details only for the confirmed command that ran now.
func (s *server) handleCryptoRecoveryPhraseAPI(w http.ResponseWriter, r *http.Request) {
	var body cryptoRecoveryPhraseAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	meta := s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "cryptopay-recovery-phrase")
	payload, err := json.Marshal(meta)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.cfg.AdminAPIURL+"/v1/cryptopay/recovery-phrase", bytes.NewReader(payload))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.AdminAPIToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, "invalid admin api response")
		return
	}
	var out struct {
		Result         admin.CommandResult `json:"result"`
		RecoveryPhrase string              `json:"recovery_phrase"`
		Error          string              `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		writeAPIError(w, http.StatusBadGateway, fmt.Sprintf("admin api: status=%d", resp.StatusCode))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if out.Result.Error == "" {
			out.Result.Error = out.Error
		}
		if out.Result.Error == "" {
			out.Result.Error = resp.Status
		}
		writeCommandResultAPI(w, out.Result, errors.New(out.Result.Error))
		return
	}
	if out.RecoveryPhrase != "" {
		if out.Result.Details == nil {
			out.Result.Details = map[string]any{}
		}
		out.Result.Details["recovery_phrase"] = out.RecoveryPhrase
	}
	writeCommandResultAPI(w, out.Result, nil)
}

// --- hosted payment provider (NOWPayments) ------------------------------------
//
// Proxies to owpengram-server, which keeps the credentials sealed and talks
// to NOWPayments. The API key and IPN secret pass through these requests
// only on their way in; nothing here logs or returns them.

func (s *server) handleCryptoPayProviderAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/cryptopay/provider", 1<<20)
}

type cryptoPayProviderAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	cryptopay.ProviderChange
}

func (s *server) handleCryptoPayProviderActionAPI(w http.ResponseWriter, r *http.Request) {
	var body cryptoPayProviderAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.CryptoPayProviderRequest{
		CommandMeta:    s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "cryptopay-provider"),
		ProviderChange: body.ProviderChange,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/cryptopay/provider/set", req)
	w.Header().Set("Cache-Control", "no-store")
	writeCommandResultAPI(w, result, err)
}

// handleCryptoPayProviderTestAPI is "Test connection" (changes nothing).
func (s *server) handleCryptoPayProviderTestAPI(w http.ResponseWriter, r *http.Request) {
	var body admin.CryptoPayProviderTestRequest
	if !decodeAction(w, r, &body) {
		return
	}
	payload, err := json.Marshal(body)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.cfg.AdminAPIURL+"/v1/cryptopay/provider/test", bytes.NewReader(payload))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.AdminAPIToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, "invalid admin api response")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

type cryptoPayProviderPaymentAPIRequest struct {
	CommandID   string `json:"command_id"`
	Reason      string `json:"reason"`
	Confirm     bool   `json:"confirm"`
	InvoiceID   int64  `json:"invoice_id"`
	PaymentID   string `json:"payment_id,omitempty"`
	Case        string `json:"case,omitempty"`
	PayCurrency string `json:"pay_currency,omitempty"`
}

func (s *server) cryptoProviderPaymentAction(w http.ResponseWriter, r *http.Request, path, prefix string) {
	var body cryptoPayProviderPaymentAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	if body.InvoiceID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invoice_id is required")
		return
	}
	req := admin.CryptoPayProviderPaymentRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, prefix),
		InvoiceID:   body.InvoiceID,
		PaymentID:   strings.TrimSpace(body.PaymentID),
		Case:        strings.TrimSpace(body.Case),
		PayCurrency: strings.TrimSpace(body.PayCurrency),
	}
	result, err := s.callAdminAPI(r.Context(), path, req)
	writeCommandResultAPI(w, result, err)
}

func (s *server) handleCryptoPayProviderReconcileAPI(w http.ResponseWriter, r *http.Request) {
	s.cryptoProviderPaymentAction(w, r, "/v1/cryptopay/provider/reconcile", "cryptopay-provider-reconcile")
}

func (s *server) handleCryptoPaySandboxPayAPI(w http.ResponseWriter, r *http.Request) {
	s.cryptoProviderPaymentAction(w, r, "/v1/cryptopay/provider/sandbox-pay", "cryptopay-sandbox-pay")
}

type cryptoPayProviderExtraAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	InvoiceID int64  `json:"invoice_id"`
	PaymentID string `json:"payment_id"`
	Action    string `json:"action"` // credit | resolve
}

func (s *server) handleCryptoPayProviderExtraAPI(w http.ResponseWriter, r *http.Request) {
	var body cryptoPayProviderExtraAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	if body.InvoiceID <= 0 || strings.TrimSpace(body.PaymentID) == "" {
		writeAPIError(w, http.StatusBadRequest, "invoice_id and payment_id are required")
		return
	}
	if body.Action != "credit" && body.Action != "resolve" {
		writeAPIError(w, http.StatusBadRequest, "action must be credit or resolve")
		return
	}
	req := admin.CryptoPayProviderExtraRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "cryptopay-provider-extra"),
		InvoiceID:   body.InvoiceID,
		PaymentID:   strings.TrimSpace(body.PaymentID),
		Action:      body.Action,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/cryptopay/provider/extra", req)
	writeCommandResultAPI(w, result, err)
}
