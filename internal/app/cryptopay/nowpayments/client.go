// Package nowpayments is a small client of the NOWPayments API
// (https://nowpayments.io): the hosted invoice the buyer pays on, the
// payment status the server polls, and the signed IPN callback it receives.
//
// Sources: the official API documentation (Postman collection "NOWPayments
// API", documenter.getpostman.com/view/7907941/2s93JusNJt), its sandbox
// collection ("NOWPayments API Sandbox", base https://api-sandbox.nowpayments.io)
// and the official Node SDK (github.com/NowPaymentsIO/nowpayments-sdk-nodejs,
// src/ipn.js, src/client.js). Field names follow those exactly. Numbers and
// ids are sometimes JSON numbers and sometimes strings there, so every field
// is read as Text.
package nowpayments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Base URLs (production: the collection's api-host; sandbox: the sandbox
// collection's api-host).
const (
	ProductionBaseURL = "https://api.nowpayments.io"
	SandboxBaseURL    = "https://api-sandbox.nowpayments.io"
)

// maxResponse bounds a response body.
const maxResponse = 1 << 20

// Text is a JSON value read as text: a string as is, a number as its literal
// digits (never through a float), null/absent as "".
type Text string

// UnmarshalJSON implements json.Unmarshaler.
func (t *Text) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || string(b) == "null":
		*t = ""
	case b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = Text(s)
	case b[0] == '{' || b[0] == '[':
		*t = "" // not a scalar (never expected for the fields read here)
	default:
		*t = Text(b) // number or boolean literal
	}
	return nil
}

// String returns the text.
func (t Text) String() string { return string(t) }

// Client calls the API with one API key.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// NewClient builds a client. baseURL is ProductionBaseURL or SandboxBaseURL
// (or a test server); hc nil = a client with a 20 s timeout.
func NewClient(baseURL, apiKey string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"), apiKey: strings.TrimSpace(apiKey), http: hc}
}

// BaseURL is the API base the client calls.
func (c *Client) BaseURL() string { return c.baseURL }

// APIError is a non-2xx answer. Message is the API's "message" field when it
// has one (never the request, which carries the API key in a header only).
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.HTTPStatus)
	}
	if e.Code != "" {
		return fmt.Sprintf("NOWPayments API: HTTP %d %s: %s", e.HTTPStatus, e.Code, msg)
	}
	return fmt.Sprintf("NOWPayments API: HTTP %d: %s", e.HTTPStatus, msg)
}

// NotFound reports whether the API answered 404 (e.g. "Payment not found").
func (e *APIError) NotFound() bool { return e.HTTPStatus == http.StatusNotFound }

func (c *Client) do(ctx context.Context, method, path string, withKey bool, body, out any) error {
	if c == nil || c.baseURL == "" {
		return errors.New("NOWPayments: no API base URL")
	}
	if withKey && c.apiKey == "" {
		return errors.New("NOWPayments: no API key")
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withKey {
		req.Header.Set("x-api-key", c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The URL holds no secret; the error text is safe to log.
		return fmt.Errorf("NOWPayments API %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("NOWPayments API %s %s: read: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Code    Text `json:"code"`
			Message Text `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := e.Message.String()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return &APIError{HTTPStatus: resp.StatusCode, Code: e.Code.String(), Message: msg}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("NOWPayments API %s %s: unexpected answer: %w", method, path, err)
	}
	return nil
}

// Status is GET /v1/status (no API key): nil when the API answers
// {"message":"OK"}.
func (c *Client) Status(ctx context.Context) error {
	var out struct {
		Message Text `json:"message"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/status", false, nil, &out); err != nil {
		return err
	}
	if !strings.EqualFold(out.Message.String(), "OK") {
		return fmt.Errorf("NOWPayments API status: %q", out.Message.String())
	}
	return nil
}

// MerchantCoins is GET /v1/merchant/coins: the coins enabled in the
// account's coin settings (an authenticated call, so it checks the key).
//
// The official Postman collection documents the list as "selectedCurrencies";
// the official Node SDK reads "currencies". Both are accepted. A body with
// neither list is an error naming the keys it did have (never their values),
// so a changed format shows up instead of reading as "no coins enabled".
func (c *Client) MerchantCoins(ctx context.Context) ([]string, error) {
	var out map[string]json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/v1/merchant/coins", true, nil, &out); err != nil {
		return nil, err
	}
	found := false
	var coins []string
	seen := map[string]bool{}
	for _, field := range []string{"selectedCurrencies", "currencies"} {
		raw, ok := out[field]
		if !ok {
			continue
		}
		found = true
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("NOWPayments API: merchant coins %q is not a list of strings", field)
		}
		for _, coin := range list {
			key := strings.ToLower(strings.TrimSpace(coin))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			coins = append(coins, coin)
		}
	}
	if !found {
		keys := make([]string, 0, len(out))
		for k := range out {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return nil, fmt.Errorf("NOWPayments API: merchant coins answer has no coin list (keys: %s)", strings.Join(keys, ", "))
	}
	return coins, nil
}

// MinAmount is the answer of GET /v1/min-amount: the smallest payment in
// CurrencyFrom that NOWPayments accepts for the account's payout
// (CurrencyTo), and its USD value (FiatEquivalent).
type MinAmount struct {
	CurrencyFrom   Text `json:"currency_from"`
	CurrencyTo     Text `json:"currency_to"`
	MinAmount      Text `json:"min_amount"`
	FiatEquivalent Text `json:"fiat_equivalent"`
}

// MinAmount is GET /v1/min-amount?currency_from=<coin>&fiat_equivalent=usd
// without currency_to. The docs say NOWPayments then uses the account's
// payout currency, but the live API answers most coins with "Currency X is
// not convertable to false now"; MinAmountTo names the payout currency.
func (c *Client) MinAmount(ctx context.Context, currencyFrom string) (MinAmount, error) {
	return c.MinAmountTo(ctx, currencyFrom, "")
}

// MinAmountTo is GET /v1/min-amount for paying in currencyFrom with the
// payout in currencyTo (empty = left out).
func (c *Client) MinAmountTo(ctx context.Context, currencyFrom, currencyTo string) (MinAmount, error) {
	return c.MinAmountFor(ctx, currencyFrom, currencyTo, false)
}

// MinAmountFor is MinAmountTo for invoices whose network and service fees
// the buyer pays (feePaidByUser: is_fee_paid_by_user=true, the same switch
// as InvoiceRequest.IsFeePaidByUser), so the minimum is the one those
// invoices get.
func (c *Client) MinAmountFor(ctx context.Context, currencyFrom, currencyTo string, feePaidByUser bool) (MinAmount, error) {
	currencyFrom = strings.ToLower(strings.TrimSpace(currencyFrom))
	currencyTo = strings.ToLower(strings.TrimSpace(currencyTo))
	if currencyFrom == "" || strings.ContainsAny(currencyFrom, "/?#&= ") || strings.ContainsAny(currencyTo, "/?#&= ") {
		return MinAmount{}, errors.New("NOWPayments: bad currency")
	}
	q := url.Values{"currency_from": {currencyFrom}, "fiat_equivalent": {"usd"}}
	if currencyTo != "" {
		q.Set("currency_to", currencyTo)
	}
	if feePaidByUser {
		q.Set("is_fee_paid_by_user", "true")
	}
	var out MinAmount
	if err := c.do(ctx, http.MethodGet, "/v1/min-amount?"+q.Encode(), true, nil, &out); err != nil {
		return MinAmount{}, err
	}
	if out.FiatEquivalent == "" {
		return MinAmount{}, errors.New("NOWPayments API: the min-amount answer has no fiat_equivalent")
	}
	return out, nil
}

// IsNotConvertible reports whether err is NOWPayments saying a coin cannot
// be converted to the payout currency right now ("Currency X is not
// convertable to Y now"): the coin cannot pay, which is not a failure to
// measure it.
func IsNotConvertible(err error) bool {
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	m := strings.ToLower(e.Message)
	return strings.Contains(m, "not convertable") || strings.Contains(m, "not convertible")
}

// IsBelowMinimum reports whether err is NOWPayments refusing a payment for
// being below the coin's minimum (HTTP 400 AMOUNT_MINIMAL_ERROR, "Crypto
// amount ... is less than minimal"; the hosted invoice page checks the same
// message).
func IsBelowMinimum(err error) bool {
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	return strings.EqualFold(e.Code, "AMOUNT_MINIMAL_ERROR") || strings.Contains(strings.ToLower(e.Message), "less than minimal")
}

// InvoiceRequest is POST /v1/invoice. PriceAmount is a decimal number
// ("4.99"); no pay_currency, so the buyer picks the coin on the invoice page.
type InvoiceRequest struct {
	PriceAmount      json.Number `json:"price_amount"`
	PriceCurrency    string      `json:"price_currency"`
	OrderID          string      `json:"order_id,omitempty"`
	OrderDescription string      `json:"order_description,omitempty"`
	IPNCallbackURL   string      `json:"ipn_callback_url,omitempty"`
	SuccessURL       string      `json:"success_url,omitempty"`
	CancelURL        string      `json:"cancel_url,omitempty"`
	PartiallyPaidURL string      `json:"partially_paid_url,omitempty"`
	// IsFeePaidByUser: the buyer pays NOWPayments' network and service fees
	// on top of the price, so the payout is the price less nothing but the
	// conversion.
	IsFeePaidByUser bool `json:"is_fee_paid_by_user,omitempty"`
}

// Invoice is the answer of POST /v1/invoice.
type Invoice struct {
	ID            Text `json:"id"`
	OrderID       Text `json:"order_id"`
	PriceAmount   Text `json:"price_amount"`
	PriceCurrency Text `json:"price_currency"`
	InvoiceURL    Text `json:"invoice_url"`
}

// CreateInvoice is POST /v1/invoice (the hosted payment page).
func (c *Client) CreateInvoice(ctx context.Context, req InvoiceRequest) (Invoice, error) {
	var out Invoice
	if err := c.do(ctx, http.MethodPost, "/v1/invoice", true, req, &out); err != nil {
		return Invoice{}, err
	}
	if out.ID == "" || out.InvoiceURL == "" {
		return Invoice{}, errors.New("NOWPayments API: the invoice answer has no id or invoice_url")
	}
	if u, err := url.Parse(out.InvoiceURL.String()); err != nil || u.Scheme != "https" || u.Host == "" {
		return Invoice{}, errors.New("NOWPayments API: the invoice_url is not an https URL")
	}
	return out, nil
}

// Payment is one payment: the answer of GET /v1/payment/{id}, and the body
// of a payment IPN ("similar to a get payment status response body").
type Payment struct {
	PaymentID          Text `json:"payment_id"`
	ParentPaymentID    Text `json:"parent_payment_id"`
	InvoiceID          Text `json:"invoice_id"`
	PaymentStatus      Text `json:"payment_status"`
	PayAddress         Text `json:"pay_address"`
	PriceAmount        Text `json:"price_amount"`
	PriceCurrency      Text `json:"price_currency"`
	PayAmount          Text `json:"pay_amount"`
	ActuallyPaid       Text `json:"actually_paid"`
	ActuallyPaidAtFiat Text `json:"actually_paid_at_fiat"`
	PayCurrency        Text `json:"pay_currency"`
	OrderID            Text `json:"order_id"`
	OrderDescription   Text `json:"order_description"`
	PurchaseID         Text `json:"purchase_id"`
	OutcomeAmount      Text `json:"outcome_amount"`
	OutcomeCurrency    Text `json:"outcome_currency"`
	UpdatedAt          Text `json:"updated_at"`
}

// GetPayment is GET /v1/payment/{payment_id} (with the API key that created
// the invoice).
func (c *Client) GetPayment(ctx context.Context, paymentID string) (Payment, error) {
	paymentID = strings.TrimSpace(paymentID)
	if paymentID == "" || strings.ContainsAny(paymentID, "/?#") {
		return Payment{}, errors.New("NOWPayments: bad payment id")
	}
	var out Payment
	if err := c.do(ctx, http.MethodGet, "/v1/payment/"+url.PathEscape(paymentID), true, nil, &out); err != nil {
		return Payment{}, err
	}
	if out.PaymentID == "" {
		return Payment{}, errors.New("NOWPayments API: the payment answer has no payment_id")
	}
	return out, nil
}

// InvoicePaymentRequest is POST /v1/invoice-payment ("Create payment by
// invoice"). Case is the sandbox's simulated outcome ("success",
// "partially_paid", "failed", "common"); the sandbox only.
type InvoicePaymentRequest struct {
	IID         json.Number `json:"iid"`
	PayCurrency string      `json:"pay_currency"`
	Case        string      `json:"case,omitempty"`
}

// CreateInvoicePayment is POST /v1/invoice-payment: a payment of the
// invoice in one coin. The server uses it only to simulate a buyer on the
// sandbox.
func (c *Client) CreateInvoicePayment(ctx context.Context, req InvoicePaymentRequest) (Payment, error) {
	var out Payment
	if err := c.do(ctx, http.MethodPost, "/v1/invoice-payment", true, req, &out); err != nil {
		return Payment{}, err
	}
	if out.PaymentID == "" {
		return Payment{}, errors.New("NOWPayments API: the payment answer has no payment_id")
	}
	return out, nil
}
