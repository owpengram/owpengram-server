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
func (f *fakeCryptoTopup) Coins() []cryptopay.Coin {
	return []cryptopay.Coin{{Asset: cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18},
		Chain: cryptopay.ChainConfig{Key: "sepolia", Name: "Sepolia", Testnet: true}}}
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
