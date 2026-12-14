package nowpayments_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"telesrv/internal/app/cryptopay/nowpayments"
)

// A test-only secret; never a real one.
const testSecret = "np-test-secret-0001"

// ipnBody is a payment IPN as NOWPayments documents it (unsorted, with
// whitespace, nested fee and an array), the order its fields arrive in.
const ipnBody = `{
  "payment_id": 5524759814,
  "parent_payment_id": null,
  "invoice_id": 4522625843,
  "payment_status": "finished",
  "price_amount": 4.99,
  "price_currency": "usd",
  "actually_paid": 0.0012,
  "pay_currency": "btc",
  "order_id": "owpg-17",
  "order_description": "Stars \"100\"",
  "outcome_amount": 4.8,
  "outcome_currency": "usdttrc20",
  "payment_extra_ids": [1, 2],
  "fee": {"withdrawalFee": 0, "serviceFee": 0.0005, "depositFee": 0, "currency": "btc"}
}`

// The expected signatures were computed outside this package (Python's
// hmac/hashlib over the strings below), not with the code under test:
//
//	deep (official SDK: sortObjectDeep; = Python json.dumps(sort_keys=True,
//	separators=(',', ':'))):
//	{"actually_paid":0.0012,"fee":{"currency":"btc","depositFee":0,"serviceFee":0.0005,"withdrawalFee":0},"invoice_id":4522625843,"order_description":"Stars \"100\"","order_id":"owpg-17","outcome_amount":4.8,"outcome_currency":"usdttrc20","parent_payment_id":null,"pay_currency":"btc","payment_extra_ids":[1,2],"payment_id":5524759814,"payment_status":"finished","price_amount":4.99,"price_currency":"usd"}
//	array-object (API docs' Node sortObject): the same with "payment_extra_ids":{"0":1,"1":2}
//	replacer (sandbox docs, JSON.stringify(params, Object.keys(params).sort())): the same with "fee":{}
const (
	wantCanonical = `{"actually_paid":0.0012,"fee":{"currency":"btc","depositFee":0,"serviceFee":0.0005,"withdrawalFee":0},"invoice_id":4522625843,"order_description":"Stars \"100\"","order_id":"owpg-17","outcome_amount":4.8,"outcome_currency":"usdttrc20","parent_payment_id":null,"pay_currency":"btc","payment_extra_ids":[1,2],"payment_id":5524759814,"payment_status":"finished","price_amount":4.99,"price_currency":"usd"}`
	sigDeep       = "e89235ef1ac080566c7ce15c7eaaf5bcf5e1f4172c8563d4d93fbf9ed68328d6c17b14af216f7b5899bbcb4cda6f6c42fdd6e5a9aff9add306775ec755025111"
	sigArray      = "5401b263e9fd5fefa1db1436c5a60e857a4d542e4c2dd48ce86ca10736b1221c0107f956ebdb7026a0daa057300e6d6d9aea3dfa784adf17115c7eb4fa7c3982"
	sigReplacer   = "3868c4940762ef2178fd871d0c187b1a27d998e997c9b84cd857b5060a77dedbff47513a188e20ff402040856e7d21c111f3a54b92bbbc289f2076a8a7a506a7"
)

func TestCanonicalMatchesSDK(t *testing.T) {
	got, err := nowpayments.Canonical([]byte(ipnBody))
	if err != nil {
		t.Fatal(err)
	}
	if got != wantCanonical {
		t.Fatalf("canonical:\n got %s\nwant %s", got, wantCanonical)
	}
	sig, err := nowpayments.Sign([]byte(ipnBody), testSecret)
	if err != nil || sig != sigDeep {
		t.Fatalf("Sign = %s, %v; want %s", sig, err, sigDeep)
	}
}

func TestVerifyKnownVectors(t *testing.T) {
	body := []byte(ipnBody)
	for name, sig := range map[string]string{"deep": sigDeep, "array-object": sigArray, "replacer": sigReplacer,
		"upper-case hex": strings.ToUpper(sigDeep), "secret with spaces": sigDeep} {
		secret := testSecret
		if name == "secret with spaces" {
			secret = "  " + testSecret + "\n"
		}
		if err := nowpayments.Verify(body, sig, secret); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"empty":           "",
		"not hex":         "zz" + sigDeep[2:],
		"short":           sigDeep[:64],
		"one bit off":     "f" + sigDeep[1:],
		"other secret":    "",
		"tampered amount": sigDeep,
	}
	for name, sig := range bad {
		b, secret := body, testSecret
		switch name {
		case "other secret":
			sig, _ = nowpayments.Sign(body, "another-secret")
		case "tampered amount":
			b = []byte(strings.Replace(ipnBody, `"price_amount": 4.99`, `"price_amount": 499`, 1))
		}
		if err := nowpayments.Verify(b, sig, secret); !errors.Is(err, nowpayments.ErrBadSignature) {
			t.Errorf("%s: err = %v, want ErrBadSignature", name, err)
		}
	}
	if err := nowpayments.Verify(body, sigDeep, ""); err == nil {
		t.Fatal("no secret must not verify")
	}
	for _, b := range []string{`[1,2]`, `not json`, `{"a":1} {"b":2}`} {
		if err := nowpayments.Verify([]byte(b), sigDeep, testSecret); !errors.Is(err, nowpayments.ErrBadSignature) {
			t.Errorf("body %q: err = %v", b, err)
		}
	}
}

func TestCanonicalEscapingLikeJSONStringify(t *testing.T) {
	// JSON.stringify keeps non-ASCII, "<", ">" and "&" as they are and escapes
	// control characters.
	got, err := nowpayments.Canonical([]byte(`{"b":"<a&b> é \u0001 \n","a":[{"z":1,"y":true}],"c":-0.5e-7}`))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":[{"y":true,"z":1}],"b":"<a&b> é \u0001 \n","c":-0.5e-7}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestParsePayment(t *testing.T) {
	p, err := nowpayments.ParsePayment([]byte(ipnBody))
	if err != nil {
		t.Fatal(err)
	}
	if p.PaymentID != "5524759814" || p.InvoiceID != "4522625843" || p.ParentPaymentID != "" || p.PriceAmount != "4.99" ||
		p.OrderID != "owpg-17" || p.PaymentStatus != nowpayments.StatusFinished || p.OutcomeAmount != "4.8" {
		t.Fatalf("parsed %+v", p)
	}
	if _, err := nowpayments.ParsePayment([]byte(`{"invoice_id":1}`)); err == nil {
		t.Fatal("a body without payment_id/payment_status must not parse as a payment")
	}
}

func TestStatusStages(t *testing.T) {
	cases := []struct {
		status string
		stage  nowpayments.Stage
		final  bool
	}{
		{"waiting", nowpayments.StageWaiting, false},
		{"confirming", nowpayments.StageInProgress, false},
		{"confirmed", nowpayments.StageInProgress, false},
		{"sending", nowpayments.StageInProgress, false},
		{"partially_paid", nowpayments.StagePartial, false},
		{"finished", nowpayments.StageFinished, true},
		{"FINISHED ", nowpayments.StageFinished, true},
		{"failed", nowpayments.StageFailed, true},
		{"refunded", nowpayments.StageFailed, true},
		{"expired", nowpayments.StageFailed, true},
		{"something_new", nowpayments.StageUnknown, false},
		{"", nowpayments.StageUnknown, false},
	}
	for _, c := range cases {
		if got := nowpayments.StageOf(c.status); got != c.stage {
			t.Errorf("StageOf(%q) = %v, want %v", c.status, got, c.stage)
		}
		if got := nowpayments.Final(c.status); got != c.final {
			t.Errorf("Final(%q) = %v, want %v", c.status, got, c.final)
		}
	}
}

// fakeAPI is an httptest NOWPayments API (shapes from the official API
// documentation's examples).
func fakeAPI(t *testing.T, key string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/status" && r.Header.Get("x-api-key") != key {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"status":false,"statusCode":403,"code":"INVALID_API_KEY","message":"Invalid api key"}`)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/status":
			_, _ = io.WriteString(w, `{"message":"OK"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/merchant/coins":
			_, _ = io.WriteString(w, `{"currencies":["btc","eth","usdttrc20"]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoice":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["price_amount"] != 4.99 || req["price_currency"] != "usd" || req["order_id"] != "owpg-9" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"message":"bad request"}`)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"id":"4522625843","order_id":"owpg-9","order_description":"x","price_amount":"4.99","price_currency":"usd","pay_currency":null,"ipn_callback_url":"https://example.test/ipn","invoice_url":"https://nowpayments.io/payment/?iid=4522625843","success_url":"https://example.test","cancel_url":"https://example.test","created_at":"2020-12-22T15:05:58.290Z","updated_at":"2020-12-22T15:05:58.290Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/payment/5524759814":
			_, _ = io.WriteString(w, `{"payment_id":5524759814,"invoice_id":4522625843,"payment_status":"waiting","pay_address":"addr","price_amount":4.99,"price_currency":"usd","pay_amount":0.0001,"actually_paid":0,"pay_currency":"btc","order_id":"owpg-9","order_description":"x","purchase_id":"4944856743","outcome_amount":4.8,"outcome_currency":"usdttrc20"}`)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/payment/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"Payment not found"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestClientAgainstFakeAPI(t *testing.T) {
	const key = "test-api-key-0001"
	srv := fakeAPI(t, key)
	ctx := context.Background()
	c := nowpayments.NewClient(srv.URL+"/", key, srv.Client())
	if err := c.Status(ctx); err != nil {
		t.Fatal(err)
	}
	coins, err := c.MerchantCoins(ctx)
	if err != nil || len(coins) != 3 {
		t.Fatalf("coins = %v, %v", coins, err)
	}
	inv, err := c.CreateInvoice(ctx, nowpayments.InvoiceRequest{PriceAmount: "4.99", PriceCurrency: "usd", OrderID: "owpg-9"})
	if err != nil || inv.ID != "4522625843" || inv.InvoiceURL != "https://nowpayments.io/payment/?iid=4522625843" {
		t.Fatalf("invoice = %+v, %v", inv, err)
	}
	p, err := c.GetPayment(ctx, "5524759814")
	if err != nil || p.PaymentID != "5524759814" || p.PaymentStatus != "waiting" || p.ActuallyPaid != "0" || p.InvoiceID != "4522625843" {
		t.Fatalf("payment = %+v, %v", p, err)
	}
	_, err = c.GetPayment(ctx, "1")
	var apiErr *nowpayments.APIError
	if !errors.As(err, &apiErr) || !apiErr.NotFound() || apiErr.Message != "Payment not found" {
		t.Fatalf("unknown payment: %v", err)
	}
	if _, err := c.GetPayment(ctx, "../v1/status"); err == nil {
		t.Fatal("a payment id with a path must be refused")
	}
	bad := nowpayments.NewClient(srv.URL, "wrong-key", srv.Client())
	if err := bad.Status(ctx); err != nil {
		t.Fatalf("status needs no key: %v", err)
	}
	_, err = bad.MerchantCoins(ctx)
	if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusForbidden || strings.Contains(err.Error(), "wrong-key") {
		t.Fatalf("bad key: %v", err)
	}
	if _, err := nowpayments.NewClient(srv.URL, "", srv.Client()).MerchantCoins(ctx); err == nil {
		t.Fatal("no key must not call the API")
	}
}

// GET /v1/min-amount asks for the coin against the account's payout
// currency (no currency_to) with the USD equivalent, with the API key; a
// below-minimum refusal is recognized by its code or its message.
func TestMinAmountAndBelowMinimum(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/min-amount" {
			q := r.URL.Query()
			if r.Header.Get("x-api-key") != "k" || q.Get("currency_from") != "ltc" || q.Get("fiat_equivalent") != "usd" || q.Has("currency_to") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"message":"bad request"}`)
				return
			}
			_, _ = io.WriteString(w, `{"currency_from":"ltc","currency_to":"usdttrc20","min_amount":0.0251,"fiat_equivalent":2.1834}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"statusCode":400,"code":"AMOUNT_MINIMAL_ERROR","message":"Crypto amount 0.0012 is less than minimal"}`)
	}))
	defer srv.Close()
	c := nowpayments.NewClient(srv.URL, "k", srv.Client())
	m, err := c.MinAmount(context.Background(), " LTC ")
	if err != nil || m.FiatEquivalent != "2.1834" || m.CurrencyTo != "usdttrc20" || m.MinAmount != "0.0251" {
		t.Fatalf("min amount = %+v, %v", m, err)
	}
	if _, err := c.MinAmount(context.Background(), "a&b=c"); err == nil {
		t.Fatal("a bad currency was sent")
	}
	_, err = c.CreateInvoice(context.Background(), nowpayments.InvoiceRequest{PriceAmount: "0.51", PriceCurrency: "usd"})
	if !nowpayments.IsBelowMinimum(err) {
		t.Fatalf("below minimum not recognized: %v", err)
	}
	for _, e := range []error{
		nil, errors.New("less than minimal"),
		&nowpayments.APIError{HTTPStatus: 400, Code: "INVALID_REQUEST_PARAMS", Message: "price_amount must be a number"},
	} {
		if nowpayments.IsBelowMinimum(e) {
			t.Fatalf("%v taken for a below-minimum refusal", e)
		}
	}
	if !nowpayments.IsBelowMinimum(&nowpayments.APIError{HTTPStatus: 400, Message: "Crypto amount 10 is less than minimal"}) {
		t.Fatal("the message alone is not recognized")
	}
}

// TestMerchantCoinsFieldNames: the Postman docs name the list
// "selectedCurrencies", the Node SDK "currencies"; both are read, and an
// answer with neither is an error rather than "no coins enabled".
func TestMerchantCoinsFieldNames(t *testing.T) {
	cases := []struct {
		body    string
		want    int
		wantErr bool
	}{
		{`{"selectedCurrencies":["BTC","ETH","TRX"]}`, 3, false},
		{`{"currencies":["btc","usdttrc20"]}`, 2, false},
		{`{"selectedCurrencies":["BTC"],"currencies":["btc","ltc"]}`, 2, false},
		{`{"selectedCurrencies":[]}`, 0, false},
		{`{"somethingElse":["btc"]}`, 0, true},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, tc.body)
		}))
		c := nowpayments.NewClient(srv.URL+"/", "k", srv.Client())
		coins, err := c.MerchantCoins(context.Background())
		srv.Close()
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "somethingElse") {
				t.Fatalf("%s: err = %v, want an error naming the keys", tc.body, err)
			}
			continue
		}
		if err != nil || len(coins) != tc.want {
			t.Fatalf("%s: coins = %v, %v; want %d", tc.body, coins, err, tc.want)
		}
	}
}

// TestMinAmountToAndNotConvertible: the payout currency goes into the query
// only when named, and "not convertable" is recognised as "cannot pay".
func TestMinAmountToAndNotConvertible(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("currency_to") == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"status":false,"statusCode":400,"code":"BAD_REQUEST","message":"Currency btc is not convertable to false now"}`)
			return
		}
		_, _ = io.WriteString(w, `{"currency_from":"btc","currency_to":"usdttrc20","min_amount":0.0001,"fiat_equivalent":"9.5"}`)
	}))
	defer srv.Close()
	c := nowpayments.NewClient(srv.URL+"/", "k", srv.Client())
	_, err := c.MinAmount(context.Background(), "btc")
	if !nowpayments.IsNotConvertible(err) {
		t.Fatalf("err = %v, want not convertible", err)
	}
	m, err := c.MinAmountTo(context.Background(), "btc", "usdttrc20")
	if err != nil || m.FiatEquivalent.String() != "9.5" {
		t.Fatalf("MinAmountTo = %+v, %v", m, err)
	}
	if nowpayments.IsNotConvertible(errors.New("Currency btc is not convertable")) {
		t.Fatal("a plain error is not an API answer")
	}
}

// TestFeePaidByUser: the invoice and the minimum query carry
// is_fee_paid_by_user only when the buyer pays the fees.
func TestFeePaidByUser(t *testing.T) {
	var invoices []map[string]any
	var minQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/invoice":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			invoices = append(invoices, req)
			_, _ = io.WriteString(w, `{"id":"1","invoice_url":"https://nowpayments.example/payment/?iid=1"}`)
		case "/v1/min-amount":
			minQueries = append(minQueries, r.URL.RawQuery)
			_, _ = io.WriteString(w, `{"currency_from":"btc","currency_to":"usdtsol","min_amount":0.0001,"fiat_equivalent":"9.5"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := nowpayments.NewClient(srv.URL, "k", srv.Client())
	ctx := context.Background()
	for _, fee := range []bool{true, false} {
		if _, err := c.CreateInvoice(ctx, nowpayments.InvoiceRequest{PriceAmount: "4.99", PriceCurrency: "usd", IsFeePaidByUser: fee}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.MinAmountFor(ctx, "btc", "usdtsol", fee); err != nil {
			t.Fatal(err)
		}
	}
	if len(invoices) != 2 || invoices[0]["is_fee_paid_by_user"] != true {
		t.Fatalf("invoice with the fee paid by the buyer: %v", invoices)
	}
	if _, ok := invoices[1]["is_fee_paid_by_user"]; ok {
		t.Fatalf("invoice with the fee paid by the merchant: %v", invoices[1])
	}
	if len(minQueries) != 2 || !strings.Contains(minQueries[0], "is_fee_paid_by_user=true") || !strings.Contains(minQueries[0], "currency_to=usdtsol") ||
		strings.Contains(minQueries[1], "is_fee_paid_by_user") {
		t.Fatalf("min-amount queries: %q", minQueries)
	}
}
