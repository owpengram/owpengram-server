package rpc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/app/cryptopay"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type fakeCryptoTopup struct {
	enabled bool
	opened  []cryptopay.CheckoutRequest
	paid    map[string]bool
}

func (f *fakeCryptoTopup) Enabled() bool { return f.enabled }
func (f *fakeCryptoTopup) Testnet() bool { return true }
func (f *fakeCryptoTopup) Packages() []cryptopay.Package {
	return []cryptopay.Package{{Stars: 100, USDCents: 199}, {Stars: 500, USDCents: 899}}
}
func (f *fakeCryptoTopup) OpenCheckout(_ context.Context, req cryptopay.CheckoutRequest) (string, domain.CryptoCheckout, error) {
	if !f.enabled {
		return "", domain.CryptoCheckout{}, cryptopay.ErrDisabled
	}
	f.opened = append(f.opened, req)
	token := strings.Repeat(string(rune('A'+len(f.opened))), 43)
	return token, domain.CryptoCheckout{UserID: req.UserID, RecipientUserID: req.RecipientUserID, Stars: req.Stars, FormID: req.FormID}, nil
}
func (f *fakeCryptoTopup) PaidCheckout(_ context.Context, token string, userID, formID int64) (cryptopay.CheckoutReceipt, error) {
	for i, req := range f.opened {
		if strings.Repeat(string(rune('A'+i+1)), 43) != token {
			continue
		}
		if req.UserID != userID || req.FormID != formID {
			return cryptopay.CheckoutReceipt{}, domain.ErrCryptoCheckoutNotFound
		}
		c := domain.CryptoCheckout{UserID: req.UserID, RecipientUserID: req.RecipientUserID, Stars: req.Stars, FormID: req.FormID}
		for _, p := range f.Packages() {
			if p.Stars == req.Stars {
				c.USDCents = p.USDCents
			}
		}
		if !f.paid[token] {
			return cryptopay.CheckoutReceipt{Checkout: c}, cryptopay.ErrCheckoutNotPaid
		}
		return cryptopay.CheckoutReceipt{Checkout: c}, nil
	}
	return cryptopay.CheckoutReceipt{}, domain.ErrCryptoCheckoutNotFound
}

type fixedStarsBalance struct{ StarsService }

func (fixedStarsBalance) GetBalance(context.Context, int64) (domain.StarsBalance, error) {
	return domain.StarsBalance{Balance: 1234}, nil
}

func encodeAtEveryLayer(t *testing.T, name string, obj bin.Object) {
	t.Helper()
	for layer := 225; layer <= int(tlprofile.ProfileCanonical); layer++ {
		profile, ok := tlprofile.ResolveProfile(layer)
		if !ok {
			continue
		}
		var buf bin.Buffer
		if err := tlprofile.EncodeObject(profile, obj, &buf); err != nil {
			t.Fatalf("%s at layer %d: %v", name, layer, err)
		}
	}
}

func tgErrType(err error) string {
	if e, ok := tgerr.As(err); ok {
		return e.Type
	}
	return ""
}

func TestCryptoTopupFormAndSubmit(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	buyer, err := userStore.Create(ctx, domain.User{AccessHash: 41, Phone: "15550007741", FirstName: "Buyer"})
	if err != nil {
		t.Fatal(err)
	}
	friend, err := userStore.Create(ctx, domain.User{AccessHash: 42, Phone: "15550007742", FirstName: "Friend"})
	if err != nil {
		t.Fatal(err)
	}
	crypto := &fakeCryptoTopup{enabled: true, paid: map[string]bool{}}
	router := New(Config{PublicBaseURL: "https://me.example.test"}, Deps{
		Users:     appusers.NewService(userStore),
		Stars:     fixedStarsBalance{},
		CryptoPay: crypto,
	}, zaptest.NewLogger(t), clock.System)
	uctx := WithUserID(ctx, buyer.ID)

	topups, err := router.onPaymentsGetStarsTopupOptions(uctx)
	if err != nil || len(topups) != 2 || topups[1] != (tg.StarsTopupOption{Stars: 500, Currency: "USD", Amount: 899}) {
		t.Fatalf("topup options: %+v %v", topups, err)
	}
	for _, o := range topups {
		encodeAtEveryLayer(t, "starsTopupOption", &o)
	}
	gifts, err := router.onPaymentsGetStarsGiftOptions(uctx, &tg.PaymentsGetStarsGiftOptionsRequest{})
	if err != nil || len(gifts) != 2 || gifts[0].StoreProduct != "" {
		t.Fatalf("gift options: %+v %v", gifts, err)
	}
	for _, o := range gifts {
		encodeAtEveryLayer(t, "starsGiftOption", &o)
	}

	// A package that is not offered is refused before any checkout opens.
	_, err = router.onPaymentsGetPaymentForm(uctx, &tg.PaymentsGetPaymentFormRequest{Invoice: &tg.InputInvoiceStars{
		Purpose: &tg.InputStorePaymentStarsTopup{Stars: 100, Currency: "USD", Amount: 99}}})
	if err == nil || len(crypto.opened) != 0 {
		t.Fatalf("wrong price accepted: %v", err)
	}

	topup := &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 100, Currency: "USD", Amount: 199}}
	formClass, err := router.onPaymentsGetPaymentForm(uctx, &tg.PaymentsGetPaymentFormRequest{Invoice: topup})
	if err != nil {
		t.Fatal(err)
	}
	form, ok := formClass.(*tg.PaymentsPaymentForm)
	if !ok {
		t.Fatalf("form type %T", formClass)
	}
	token := strings.Repeat("B", 43)
	if form.FormID == 0 || form.BotID != domain.PremiumBotUserID || form.ProviderID != domain.PremiumBotUserID ||
		form.URL != "https://me.example.test/pay/"+token || form.Invoice.Currency != "USD" ||
		len(form.Invoice.Prices) != 1 || form.Invoice.Prices[0].Amount != 199 || !form.Invoice.Test ||
		form.Title == "" || form.Description == "" || form.NativeProvider != "" || form.CanSaveCredentials || form.PasswordMissing {
		t.Fatalf("form: %+v", form)
	}
	if len(form.Users) == 0 {
		t.Fatal("form must carry the bot user")
	}
	if got := crypto.opened[0]; got.UserID != buyer.ID || got.Stars != 100 || got.FormID != form.FormID || got.RecipientUserID != 0 {
		t.Fatalf("checkout: %+v", got)
	}
	encodeAtEveryLayer(t, "payments.paymentForm", form)

	info, err := router.onPaymentsValidateRequestedInfo(uctx, &tg.PaymentsValidateRequestedInfoRequest{Invoice: topup})
	if err != nil || info == nil {
		t.Fatalf("validateRequestedInfo: %v", err)
	}

	creds := func(tok string) tg.InputPaymentCredentialsClass {
		data, _ := json.Marshal(map[string]string{"type": CryptoCredentialsType, "checkout": tok})
		return &tg.InputPaymentCredentials{Data: tg.DataJSON{Data: string(data)}}
	}
	send := func(formID int64, inv tg.InputInvoiceClass, c tg.InputPaymentCredentialsClass) (tg.PaymentsPaymentResultClass, error) {
		return router.onPaymentsSendPaymentFormDispatch(uctx, &tg.PaymentsSendPaymentFormRequest{FormID: formID, Invoice: inv, Credentials: c})
	}
	if _, err := send(form.FormID, topup, creds(token)); tgErrType(err) != "PAYMENT_FAILED" {
		t.Fatalf("unpaid submit: %v", err)
	}
	crypto.paid[token] = true
	if _, err := send(form.FormID+1, topup, creds(token)); tgErrType(err) != "PAYMENT_CREDENTIALS_INVALID" {
		t.Fatalf("other form: %v", err)
	}
	if _, err := send(form.FormID, topup, creds(strings.Repeat("Z", 43))); tgErrType(err) != "PAYMENT_CREDENTIALS_INVALID" {
		t.Fatalf("unknown token: %v", err)
	}
	if _, err := send(form.FormID, topup, &tg.InputPaymentCredentials{Data: tg.DataJSON{Data: `{"type":"telesrv_dev","form_id":"1"}`}}); tgErrType(err) != "PAYMENT_CREDENTIALS_INVALID" {
		t.Fatalf("dev credentials: %v", err)
	}
	other := &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 500, Currency: "USD", Amount: 899}}
	if _, err := send(form.FormID, other, creds(token)); err == nil {
		t.Fatal("a different package was accepted for the checkout")
	}
	for i := 0; i < 2; i++ { // a repeated submit answers the same
		res, err := send(form.FormID, topup, creds(token))
		if err != nil {
			t.Fatal(err)
		}
		result, ok := res.(*tg.PaymentsPaymentResult)
		if !ok {
			t.Fatalf("result %T", res)
		}
		updates, ok := result.Updates.(*tg.Updates)
		if !ok || len(updates.Updates) != 1 {
			t.Fatalf("updates: %+v", result.Updates)
		}
		if bal, ok := updates.Updates[0].(*tg.UpdateStarsBalance); !ok || bal.Balance.(*tg.StarsAmount).Amount != 1234 {
			t.Fatalf("balance update: %+v", updates.Updates[0])
		}
		encodeAtEveryLayer(t, "payments.paymentResult", result)
	}

	// Gift: the recipient rides in the checkout and in the form's users.
	gift := &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsGift{
		UserID: &tg.InputUser{UserID: friend.ID, AccessHash: friend.AccessHash}, Stars: 500, Currency: "USD", Amount: 899}}
	formClass, err = router.onPaymentsGetPaymentForm(uctx, &tg.PaymentsGetPaymentFormRequest{Invoice: gift})
	if err != nil {
		t.Fatal(err)
	}
	giftForm := formClass.(*tg.PaymentsPaymentForm)
	if got := crypto.opened[1]; got.RecipientUserID != friend.ID || got.Stars != 500 {
		t.Fatalf("gift checkout: %+v", got)
	}
	if len(giftForm.Users) != 2 || !strings.Contains(giftForm.Description, "Friend") {
		t.Fatalf("gift form: %+v", giftForm)
	}
	encodeAtEveryLayer(t, "payments.paymentForm gift", giftForm)
	giftToken := strings.Repeat("C", 43)
	crypto.paid[giftToken] = true
	if _, err := send(giftForm.FormID, gift, creds(giftToken)); err != nil {
		t.Fatalf("gift submit: %v", err)
	}
	// The same checkout cannot be claimed as a top-up.
	asTopup := &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 500, Currency: "USD", Amount: 899}}
	if _, err := send(giftForm.FormID, asTopup, creds(giftToken)); err == nil {
		t.Fatal("gift checkout accepted as a top-up")
	}

	// Crypto off: no options, and the form is refused.
	crypto.enabled = false
	if opts, err := router.onPaymentsGetStarsTopupOptions(uctx); err != nil || len(opts) != 0 {
		t.Fatalf("disabled options: %+v %v", opts, err)
	}
	if _, err := router.onPaymentsGetPaymentForm(uctx, &tg.PaymentsGetPaymentFormRequest{Invoice: topup}); tgErrType(err) != "PAYMENT_UNSUPPORTED" {
		t.Fatalf("disabled form: %v", err)
	}
}

// A crypto top-up (stored before or after the change) never claims
// Fragment or a store: it renders as the Premium bot's top-up everywhere.
func TestCryptoPurchaseStarsTransactionPeerIsPremiumBot(t *testing.T) {
	for _, peer := range []domain.Peer{{}, {Type: domain.PeerTypeUser, ID: 42}} {
		got := tgStarsTransactionPeer(domain.StarsTransaction{Reason: domain.StarsReasonCryptoPurchase, Amount: 100, Peer: peer})
		if _, ok := got.(*tg.StarsTransactionPeerPremiumBot); !ok {
			t.Fatalf("crypto purchase (peer %+v) rendered as %T", peer, got)
		}
	}
	// Server-issued Stars come from the service account, never "Fragment"
	// (Fragment exists only on Telegram's servers), and the service user is
	// listed so clients can render the row.
	for _, reason := range []domain.StarsTransactionReason{domain.StarsReasonGrant, domain.StarsReasonTopup, domain.StarsReasonMonthlyClaim, domain.StarsReasonDonationDeposit} {
		txn := domain.StarsTransaction{Reason: reason, Amount: 1000}
		got, ok := tgStarsTransactionPeer(txn).(*tg.StarsTransactionPeer)
		if !ok {
			t.Fatalf("%s rendered as %T, want the service account peer", reason, tgStarsTransactionPeer(txn))
		}
		if u, ok := got.Peer.(*tg.PeerUser); !ok || u.UserID != domain.OfficialSystemUserID {
			t.Fatalf("%s peer = %+v, want user %d", reason, got.Peer, domain.OfficialSystemUserID)
		}
		if ids := starsTransactionUserIDs([]domain.StarsTransaction{txn}); len(ids) != 1 || ids[0] != domain.OfficialSystemUserID {
			t.Fatalf("%s user ids = %v, want [%d]", reason, ids, domain.OfficialSystemUserID)
		}
	}
}

// fakeProviderTopup is a receiver whose checkouts are paid on NOWPayments.
type fakeProviderTopup struct {
	fakeCryptoTopup
	invoices map[string]domain.CryptoInvoice
}

func (f *fakeProviderTopup) CheckoutProvider() string { return cryptopay.ProviderNowPayments }
func (f *fakeProviderTopup) CheckoutInvoice(_ context.Context, token, coin string) (domain.CryptoInvoice, error) {
	if coin != cryptopay.CheckoutCoinNowPayments {
		return domain.CryptoInvoice{}, cryptopay.ErrUnknownCoin
	}
	inv, ok := f.invoices[token]
	if !ok {
		inv = domain.CryptoInvoice{ID: int64(len(f.invoices) + 1), Provider: "nowpayments", Status: domain.CryptoInvoicePending,
			ProviderURL: "https://nowpayments.example/payment/?iid=" + token[:4]}
		f.invoices[token] = inv
	}
	return inv, nil
}

type receiptMessages struct {
	MessagesService
	sent []domain.SendPrivateTextRequest
}

func (m *receiptMessages) SendPrivateText(_ context.Context, userID int64, req domain.SendPrivateTextRequest) (domain.SendPrivateTextResult, error) {
	m.sent = append(m.sent, req)
	return domain.SendPrivateTextResult{}, nil
}

// With NOWPayments the unpaid submit opens NOWPayments' page as the payment
// verification page; the credit posts the buyer's payment receipt
// (messageActionPaymentSent from the form's bot), which closes it on Android.
func TestCryptoTopupNowPaymentsVerificationAndReceipt(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	buyer, err := userStore.Create(ctx, domain.User{AccessHash: 43, Phone: "15550007743", FirstName: "Buyer"})
	if err != nil {
		t.Fatal(err)
	}
	crypto := &fakeProviderTopup{fakeCryptoTopup: fakeCryptoTopup{enabled: true, paid: map[string]bool{}}, invoices: map[string]domain.CryptoInvoice{}}
	msgs := &receiptMessages{}
	router := New(Config{PublicBaseURL: "https://me.example.test"}, Deps{
		Users:     appusers.NewService(userStore),
		Stars:     fixedStarsBalance{},
		CryptoPay: crypto,
		Messages:  msgs,
	}, zaptest.NewLogger(t), clock.System)
	uctx := WithUserID(ctx, buyer.ID)
	topup := &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 100, Currency: "USD", Amount: 199}}
	formClass, err := router.onPaymentsGetPaymentForm(uctx, &tg.PaymentsGetPaymentFormRequest{Invoice: topup})
	if err != nil {
		t.Fatal(err)
	}
	form := formClass.(*tg.PaymentsPaymentForm)
	token := strings.Repeat("B", 43)
	data, _ := json.Marshal(map[string]string{"type": CryptoCredentialsType, "checkout": token})
	send := func(inv tg.InputInvoiceClass) (tg.PaymentsPaymentResultClass, error) {
		return router.onPaymentsSendPaymentFormDispatch(uctx, &tg.PaymentsSendPaymentFormRequest{FormID: form.FormID, Invoice: inv,
			Credentials: &tg.InputPaymentCredentials{Data: tg.DataJSON{Data: string(data)}}})
	}
	other := &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 500, Currency: "USD", Amount: 899}}
	if _, err := send(other); err == nil || len(crypto.invoices) != 0 {
		t.Fatalf("another package got a NOWPayments page: %v", err)
	}
	for i := 0; i < 2; i++ { // a retry reuses the invoice
		res, err := send(topup)
		if err != nil {
			t.Fatal(err)
		}
		v, ok := res.(*tg.PaymentsPaymentVerificationNeeded)
		if !ok || v.URL != "https://nowpayments.example/payment/?iid=BBBB" || len(crypto.invoices) != 1 {
			t.Fatalf("unpaid submit: %T %+v", res, res)
		}
		encodeAtEveryLayer(t, "payments.paymentVerificationNeeded", v)
	}
	crypto.paid[token] = true
	if res, err := send(topup); err != nil {
		t.Fatal(err)
	} else if _, ok := res.(*tg.PaymentsPaymentResult); !ok {
		t.Fatalf("paid submit: %T", res)
	}

	// The credit of a NOWPayments invoice posts the receipt into the
	// buyer's chat with @premiumbot; a server-wallet invoice does not.
	router.CryptoInvoiceCredited(ctx, domain.CryptoInvoice{ID: 5, UserID: buyer.ID, Stars: 100, USDCents: 199, Status: domain.CryptoInvoiceCredited})
	if len(msgs.sent) != 0 {
		t.Fatalf("receipt for a wallet invoice: %+v", msgs.sent)
	}
	inv := domain.CryptoInvoice{ID: 6, UserID: buyer.ID, Stars: 100, USDCents: 199, Status: domain.CryptoInvoiceCredited,
		Provider: "nowpayments", CreditTxHash: "5001"}
	router.CryptoInvoiceCredited(ctx, inv)
	router.CryptoInvoiceCredited(ctx, inv)
	if len(msgs.sent) != 2 {
		t.Fatalf("receipts: %d", len(msgs.sent))
	}
	req := msgs.sent[0]
	if req.SenderUserID != buyer.ID || req.RecipientUserID != domain.PremiumBotUserID || req.RandomID == 0 || req.RandomID != msgs.sent[1].RandomID ||
		req.Media == nil || req.Media.ServiceAction == nil || req.Media.ServiceAction.Kind != domain.MessageServiceActionPayment ||
		req.Media.ServiceAction.Payment.TotalAmount != 199 || req.Media.ServiceAction.Payment.Currency != "USD" {
		t.Fatalf("receipt request: %+v", req)
	}
	// The buyer sees messageActionPaymentSent, the bot its own copy.
	msg := domain.Message{Out: true, Media: req.Media}
	if a, ok := tgMessageServiceAction(msg).(*tg.MessageActionPaymentSent); !ok || a.TotalAmount != 199 || a.Currency != "USD" {
		t.Fatalf("payer action: %T", tgMessageServiceAction(msg))
	}
	msg.Out = false
	if _, ok := tgMessageServiceAction(msg).(*tg.MessageActionPaymentSentMe); !ok {
		t.Fatalf("bot action: %T", tgMessageServiceAction(msg))
	}
}

// fakeMethodsTopup offers two payment methods and records the one each
// submit asked for; "card" is switched off between the page and Pay.
type fakeMethodsTopup struct {
	fakeProviderTopup
	asked []string
}

func (f *fakeMethodsTopup) CheckoutMethods() []cryptopay.CheckoutMethod {
	return []cryptopay.CheckoutMethod{
		{ID: cryptopay.ProviderNowPayments, Title: "Crypto", Hint: "BTC, ETH and more", Kind: cryptopay.ProviderKindCrypto, Provider: "NOWPayments"},
		{ID: "card", Title: "Card", Kind: cryptopay.ProviderKindCard, Provider: "Some card processor"},
	}
}

func (f *fakeMethodsTopup) CheckoutInvoice(ctx context.Context, token, coin string) (domain.CryptoInvoice, error) {
	f.asked = append(f.asked, coin)
	if coin == "card" {
		return domain.CryptoInvoice{}, cryptopay.ErrMethodUnavailable
	}
	return f.fakeProviderTopup.CheckoutInvoice(ctx, token, coin)
}

// The form names the ways to pay, never a company; the submit pays with the
// method the buyer chose on the page (the default one when the page names
// none), and a method switched off meanwhile says so.
func TestCryptoTopupPaysWithTheChosenMethod(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	buyer, err := userStore.Create(ctx, domain.User{AccessHash: 44, Phone: "15550007744", FirstName: "Buyer"})
	if err != nil {
		t.Fatal(err)
	}
	crypto := &fakeMethodsTopup{fakeProviderTopup: fakeProviderTopup{fakeCryptoTopup: fakeCryptoTopup{enabled: true, paid: map[string]bool{}},
		invoices: map[string]domain.CryptoInvoice{}}}
	router := New(Config{PublicBaseURL: "https://me.example.test"}, Deps{
		Users: appusers.NewService(userStore), Stars: fixedStarsBalance{}, CryptoPay: crypto, Messages: &receiptMessages{},
	}, zaptest.NewLogger(t), clock.System)
	uctx := WithUserID(ctx, buyer.ID)
	topup := &tg.InputInvoiceStars{Purpose: &tg.InputStorePaymentStarsTopup{Stars: 100, Currency: "USD", Amount: 199}}
	formClass, err := router.onPaymentsGetPaymentForm(uctx, &tg.PaymentsGetPaymentFormRequest{Invoice: topup})
	if err != nil {
		t.Fatal(err)
	}
	form := formClass.(*tg.PaymentsPaymentForm)
	if !strings.Contains(form.Description, "crypto or card") || strings.Contains(form.Description, "NOWPayments") {
		t.Fatalf("description %q", form.Description)
	}
	token := strings.Repeat("B", 43)
	send := func(method string) (tg.PaymentsPaymentResultClass, error) {
		creds := map[string]string{"type": CryptoCredentialsType, "checkout": token}
		if method != "" {
			creds["method"] = method
		}
		data, _ := json.Marshal(creds)
		return router.onPaymentsSendPaymentFormDispatch(uctx, &tg.PaymentsSendPaymentFormRequest{FormID: form.FormID, Invoice: topup,
			Credentials: &tg.InputPaymentCredentials{Data: tg.DataJSON{Data: string(data)}}})
	}
	if _, err := send("card"); tgErrType(err) != "PAYMENT_METHOD_NOT_AVAILABLE_CLOSE_AND_TRY_AGAIN" {
		t.Fatalf("switched-off method: %v", err)
	}
	if res, err := send(""); err != nil {
		t.Fatal(err)
	} else if _, ok := res.(*tg.PaymentsPaymentVerificationNeeded); !ok {
		t.Fatalf("default method: %T", res)
	}
	if res, err := send(cryptopay.ProviderNowPayments); err != nil {
		t.Fatal(err)
	} else if _, ok := res.(*tg.PaymentsPaymentVerificationNeeded); !ok {
		t.Fatalf("chosen method: %T", res)
	}
	if strings.Join(crypto.asked, ",") != "card,nowpayments,nowpayments" {
		t.Fatalf("methods asked: %v", crypto.asked)
	}
}
