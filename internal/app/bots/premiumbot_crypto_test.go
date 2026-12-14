package bots

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type cryptoBotFixture struct {
	*premiumBotFixture
	cp     *cryptopay.Service
	store  *memory.CryptoPayStore
	ledger *memory.StarsStore
}

// newCryptoBotFixture wires @premiumbot to a crypto payment service that is
// off until a test turns NOWPayments on (newNPBotFixture).
func newCryptoBotFixture(t *testing.T, opts ...cryptopay.Option) *cryptoBotFixture {
	t.Helper()
	f := &cryptoBotFixture{premiumBotFixture: newPremiumBotFixture(t), ledger: memory.NewStarsStore()}
	f.store = memory.NewCryptoPayStore(f.ledger)
	f.cp = cryptopay.NewService(f.store, append([]cryptopay.Option{cryptopay.WithClock(func() time.Time { return f.now })}, opts...)...)
	f.cp.SetNotifier(f.svc)
	f.svc.SetCryptoPay(f.cp)
	return f
}

func TestPremiumBotStarsPageHidesCryptoWhenUnwired(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/start")
	_, stars := f.press(t, menu, "Stars")
	if _, ok := premiumFindButton(stars, "Buy Stars"); ok {
		t.Fatalf("Buy Stars shown without crypto payments: %+v", rowTexts(stars))
	}
	// Crypto payments turned off are the same as none.
	f.svc.SetCryptoPay(cryptopay.NewService(memory.NewCryptoPayStore(memory.NewStarsStore())))
	_, stars = f.press(t, stars, "Back")
	_, stars = f.press(t, stars, "Stars")
	if _, ok := premiumFindButton(stars, "Buy Stars"); ok {
		t.Fatal("Buy Stars shown while disabled")
	}
}

// legacyInvoice stores an invoice of the removed server wallet.
func (f *cryptoBotFixture) legacyInvoice(t *testing.T, userID int64, status domain.CryptoInvoiceStatus) domain.CryptoInvoice {
	t.Helper()
	inv, err := f.store.CreateInvoice(context.Background(), domain.CryptoInvoice{UserID: userID, Chain: "sepolia", Asset: "ETH", Decimals: 18,
		KeyID: "evm:test", DerivationIndex: int64(userID), Address: "0x000000000000000000000000000000000000bEEF", Stars: 500, USDCents: 899,
		RateUSD: "3000", AmountRaw: "2997000000000000", ReceivedRaw: "2997000000000000", Confirmations: 3, Status: status,
		TxURLTemplate: "https://sepolia.etherscan.io/tx/{tx}", CreatedAt: f.now, ExpiresAt: f.now.Add(time.Hour), UpdatedAt: f.now})
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// An invoice of the removed server wallet renders as closed (no address to
// pay, no Check button) or, once credited, as paid with its transaction.
func TestPremiumBotLegacyWalletInvoice(t *testing.T) {
	f := newCryptoBotFixture(t)
	ctx := context.Background()
	open := f.legacyInvoice(t, f.userID, domain.CryptoInvoicePending)
	v, err := f.cp.View(ctx, open)
	if err != nil || !v.Legacy() {
		t.Fatalf("view %+v %v", v, err)
	}
	reply := f.svc.cryptoInvoiceReply(v)
	if !strings.Contains(reply.Text, "Invoice #1") || !strings.Contains(reply.Text, "closed") || strings.Contains(reply.Text, "0x0000") ||
		reply.ReplyMarkup != nil {
		t.Fatalf("open legacy invoice: %q %+v", reply.Text, reply.ReplyMarkup)
	}
	if got := cryptoCheckAnswer(v); got != "This invoice is closed." {
		t.Fatalf("check answer = %q", got)
	}

	// Credited by the operator (works while crypto payments are off).
	res, err := f.cp.AdminCredit(ctx, open.ID, "ops", "paid before the switch")
	if err != nil || !res.Credited {
		t.Fatalf("admin credit: %+v %v", res, err)
	}
	if bal, _ := f.ledger.GetBalance(ctx, f.userID); bal.Balance != 500 {
		t.Fatalf("balance = %d", bal.Balance)
	}
	inv := res.Invoice
	inv.CreditTxHash = "0xfeed"
	v, _ = f.cp.View(ctx, inv)
	reply = f.svc.cryptoInvoiceReply(v)
	if !strings.Contains(reply.Text, "✅ 500 Stars credited") || reply.ReplyMarkup == nil {
		t.Fatalf("credited legacy invoice: %q", reply.Text)
	}
	msg := domain.Message{Body: reply.Text, ReplyMarkup: reply.ReplyMarkup}
	if tx, ok := premiumFindButton(msg, "View transaction"); !ok || tx.URL != "https://sepolia.etherscan.io/tx/0xfeed" {
		t.Fatalf("tx button = %+v", tx)
	}
}

func TestPremiumBotCryptoRejectsOthersInvoice(t *testing.T) {
	f, _ := newNPBotFixture(t)
	inv := f.legacyInvoice(t, f.userID+1000, domain.CryptoInvoicePending)
	menu := f.send(t, "/start")
	answer := f.pressData(t, menu, premiumCBCryptoCheck+fmt.Sprint(inv.ID))
	if !strings.Contains(answer.Message, "no longer available") {
		t.Fatalf("answer = %+v", answer)
	}
}
