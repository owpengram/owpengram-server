package bots

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// botTestChain is a minimal cryptopay.Driver: transfers to watched addresses
// appear at a height; head moves by hand.
type botTestChain struct {
	mu        sync.Mutex
	cfg       cryptopay.ChainConfig
	head      int64
	transfers []cryptopay.Transfer
}

func (c *botTestChain) Chain() cryptopay.ChainConfig { return c.cfg }
func (c *botTestChain) DeriveAddress(i uint32) (string, error) {
	return fmt.Sprintf("0x%040X", uint64(i)+0xBEEF), nil
}
func (c *botTestChain) NormalizeAddress(a string) string { return strings.ToLower(a) }
func (c *botTestChain) Head(context.Context) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.head, nil
}
func (c *botTestChain) Scan(_ context.Context, _ []byte, ws []cryptopay.Watch) (cryptopay.ScanResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cryptopay.ScanResult{Cursor: []byte("x"), Head: c.head, ScannedTo: c.head, Transfers: append([]cryptopay.Transfer(nil), c.transfers...)}, nil
}
func (c *botTestChain) Check(_ context.Context, head int64, refs []cryptopay.TransferRef) ([]cryptopay.TransferState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]cryptopay.TransferState, len(refs))
	for i, r := range refs {
		for _, t := range c.transfers {
			if t.TxHash == r.TxHash {
				out[i] = cryptopay.TransferState{Found: true, Height: t.Height, Confirmations: head - t.Height + 1, Amount: t.Amount}
			}
		}
	}
	return out, nil
}
func (c *botTestChain) PaymentURI(_ cryptopay.Asset, addr string, amount *big.Int) string {
	return fmt.Sprintf("ethereum:%s@%d?value=%s", addr, c.cfg.NetworkID, amount)
}

type fakeQRPhotos struct{ n int }

func (f *fakeQRPhotos) CreatePhotoFromBytes(_ context.Context, data []byte) (domain.Photo, error) {
	if len(data) < 100 || data[0] != 0xFF || data[1] != 0xD8 {
		return domain.Photo{}, fmt.Errorf("not a jpeg")
	}
	f.n++
	return domain.Photo{ID: int64(9000 + f.n), AccessHash: 1, Date: 1}, nil
}

type cryptoBotFixture struct {
	*premiumBotFixture
	cp     *cryptopay.Service
	chain  *botTestChain
	ledger *memory.StarsStore
	photos *fakeQRPhotos
}

func newCryptoBotFixture(t *testing.T, withPhotos bool, opts ...cryptopay.Option) *cryptoBotFixture {
	t.Helper()
	f := &cryptoBotFixture{premiumBotFixture: newPremiumBotFixture(t), ledger: memory.NewStarsStore()}
	native := cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18}
	cfg := cryptopay.ChainConfig{Key: "sepolia", Kind: "evm", Name: "Sepolia", NetworkID: 11155111, Testnet: true,
		Confirmations: 3, ExplorerURL: "https://sepolia.etherscan.io", Native: native}
	f.chain = &botTestChain{cfg: cfg, head: 500}
	settings := cryptopay.Settings{
		Enabled: true, Chains: []cryptopay.ChainConfig{cfg}, KeyID: "evm:test",
		Packages:   []cryptopay.Package{{Stars: 100, USDCents: 199}, {Stars: 500, USDCents: 899}},
		Coins:      []cryptopay.Coin{{Asset: native, Chain: cfg, RateUSD: big.NewRat(3000, 1)}},
		InvoiceTTL: time.Hour, PollInterval: time.Second, LateWindow: 72 * time.Hour,
	}
	cp, err := cryptopay.NewService(settings, memory.NewCryptoPayStore(f.ledger), []cryptopay.Driver{f.chain},
		append([]cryptopay.Option{cryptopay.WithClock(func() time.Time { return f.now })}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	f.cp = cp
	cp.SetNotifier(f.svc)
	if withPhotos {
		f.photos = &fakeQRPhotos{}
		f.svc.SetCryptoPay(cp, f.photos)
	} else {
		f.svc.SetCryptoPay(cp, nil)
	}
	return f
}

func entityTexts(msg domain.Message, typ domain.MessageEntityType) []string {
	u := utf16Units(msg.Body)
	var out []string
	for _, e := range msg.Entities {
		if e.Type == typ && e.Offset+e.Length <= len(u) {
			out = append(out, utf16String(u[e.Offset:e.Offset+e.Length]))
		}
	}
	return out
}

func utf16Units(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

func utf16String(u []uint16) string {
	var b strings.Builder
	for i := 0; i < len(u); i++ {
		r := rune(u[i])
		if r >= 0xD800 && r < 0xDC00 && i+1 < len(u) {
			r = (r-0xD800)<<10 + (rune(u[i+1]) - 0xDC00) + 0x10000
			i++
		}
		b.WriteRune(r)
	}
	return b.String()
}

func TestPremiumBotStarsPageHidesCryptoWhenUnwired(t *testing.T) {
	f := newPremiumBotFixture(t)
	menu := f.send(t, "/start")
	_, stars := f.press(t, menu, "Stars")
	if _, ok := premiumFindButton(stars, "Buy Stars"); ok {
		t.Fatalf("Buy Stars shown without crypto payments: %+v", rowTexts(stars))
	}
	// A disabled receiver is the same as none.
	off, err := cryptopay.NewService(cryptopay.Settings{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.SetCryptoPay(off, nil)
	_, stars = f.press(t, stars, "Back")
	_, stars = f.press(t, stars, "Stars")
	if _, ok := premiumFindButton(stars, "Buy Stars"); ok {
		t.Fatal("Buy Stars shown while disabled")
	}
}

func TestPremiumBotBuyStarsWithCryptoFlow(t *testing.T) {
	f := newCryptoBotFixture(t, false)
	ctx := context.Background()
	menu := f.send(t, "/start")
	_, page := f.press(t, menu, "Stars")
	assertPremiumKeyboard(t, page)
	_, page = f.press(t, page, "Buy Stars")
	assertPremiumKeyboard(t, page)
	if !strings.Contains(page.Body, "Testnet") || len(rowTexts(page)) != 3 {
		t.Fatalf("packages page: %q %q", page.Body, rowTexts(page))
	}
	_, page = f.press(t, page, "500 Stars · $8.99")
	assertPremiumKeyboard(t, page)
	if !strings.Contains(page.Body, "0.002997 ETH") {
		t.Fatalf("coin page lacks the quote: %q", page.Body)
	}
	answer, _ := f.press(t, page, "ETH · Sepolia")
	if answer.Message != premiumInvoiceSentText {
		t.Fatalf("answer = %+v", answer)
	}
	msgs := f.botMessages(t)
	invMsg := msgs[len(msgs)-1]
	assertPremiumKeyboard(t, invMsg)
	codes := entityTexts(invMsg, domain.MessageEntityCode)
	if len(codes) < 2 || codes[0] != "0.002997 ETH" || !strings.HasPrefix(codes[1], "0x") || len(codes[1]) != 42 {
		t.Fatalf("code entities = %q in %q", codes, invMsg.Body)
	}
	for _, want := range []string{"Invoice #1", "TESTNET", "500 Stars for $8.99", "Waiting for payment", "1 hour"} {
		if !strings.Contains(invMsg.Body, want) {
			t.Fatalf("invoice lacks %q: %q", want, invMsg.Body)
		}
	}
	wallet, ok := premiumFindButton(invMsg, "Open in wallet")
	if !ok || wallet.Type != domain.MarkupButtonURL || !strings.HasPrefix(wallet.URL, "ethereum:"+codes[1]+"@11155111?value=2997000000000000") {
		t.Fatalf("wallet button = %+v", wallet)
	}
	if b, ok := premiumFindButton(invMsg, "Copy address"); !ok || b.CopyText != codes[1] {
		t.Fatalf("copy address = %+v", b)
	}
	inv, _, _ := f.cp.Invoice(ctx, 1)
	if inv.BotMessageID != invMsg.ID {
		t.Fatalf("invoice message id %d, want %d", inv.BotMessageID, invMsg.ID)
	}

	// Nothing paid yet: "Check payment" says so.
	answer, _ = f.press(t, invMsg, "Check payment")
	if !strings.Contains(answer.Message, "No payment yet") {
		t.Fatalf("check answer = %+v", answer)
	}

	// Paid, one confirmation: the check edits the invoice to "seen".
	f.chain.mu.Lock()
	f.chain.transfers = append(f.chain.transfers, cryptopay.Transfer{Address: strings.ToLower(inv.Address), Asset: inv2asset(inv),
		TxHash: "0xfeed", Amount: big.NewInt(2997000000000000), Height: 501})
	f.chain.head = 501
	f.chain.mu.Unlock()
	f.now = f.now.Add(3 * time.Second)
	answer, invMsg = f.press(t, invMsg, "Check payment")
	if !strings.Contains(answer.Message, "1/3") || !strings.Contains(invMsg.Body, "Payment seen, waiting for 3 confirmations (1/3)") {
		t.Fatalf("seen: answer %+v body %q", answer, invMsg.Body)
	}
	if !invMsg.Media.IsZero() {
		t.Fatal("text invoice grew media")
	}

	// Deep enough: the watcher credits and the notifier edits + notifies.
	before := len(f.botMessages(t))
	f.chain.mu.Lock()
	f.chain.head = 503
	f.chain.mu.Unlock()
	f.now = f.now.Add(10 * time.Second)
	if err := f.cp.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
	invMsg = f.reload(t, invMsg)
	if !strings.Contains(invMsg.Body, "✅ 500 Stars credited") || !strings.Contains(invMsg.Body, "0xfeed") {
		t.Fatalf("credited invoice: %q", invMsg.Body)
	}
	if _, ok := premiumFindButton(invMsg, "Check payment"); ok {
		t.Fatal("credited invoice still offers Check payment")
	}
	if tx, ok := premiumFindButton(invMsg, "View transaction"); !ok || tx.URL != "https://sepolia.etherscan.io/tx/0xfeed" {
		t.Fatalf("tx button = %+v", tx)
	}
	msgs = f.botMessages(t)
	if len(msgs) != before+1 || !strings.Contains(msgs[len(msgs)-1].Body, "500 Stars credited") {
		t.Fatalf("no credit notification: %d -> %d", before, len(msgs))
	}
	bal, _ := f.ledger.GetBalance(ctx, f.userID)
	if bal.Balance != 500 {
		t.Fatalf("ledger balance = %d", bal.Balance)
	}
	// The user's copy shows the same edit.
	if view := f.userView(t, invMsg); !strings.Contains(view.Body, "credited") {
		t.Fatalf("user copy not edited: %q", view.Body)
	}
}

func inv2asset(inv domain.CryptoInvoice) cryptopay.Asset {
	return cryptopay.Asset{Chain: inv.Chain, Symbol: inv.Asset, Decimals: inv.Decimals, Contract: inv.AssetContract}
}

func TestPremiumBotCryptoInvoiceWithQRPhoto(t *testing.T) {
	f := newCryptoBotFixture(t, true)
	page := f.send(t, "/start")
	_, page = f.press(t, page, "Stars")
	_, page = f.press(t, page, "Buy Stars")
	_, page = f.press(t, page, "100 Stars")
	f.press(t, page, "ETH · Sepolia")
	msgs := f.botMessages(t)
	invMsg := msgs[len(msgs)-1]
	if invMsg.Media == nil || invMsg.Media.Kind != domain.MessageMediaKindPhoto || f.photos.n != 1 {
		t.Fatalf("invoice media = %+v", invMsg.Media)
	}
	if !strings.Contains(invMsg.Body, "Invoice #1") {
		t.Fatalf("caption = %q", invMsg.Body)
	}
	// Status edits keep the photo.
	answer, edited := f.press(t, invMsg, "Check payment")
	if answer.Message == "" || edited.Media == nil || edited.Media.Kind != domain.MessageMediaKindPhoto {
		t.Fatalf("after check: %+v media %+v", answer, edited.Media)
	}
}

func TestPremiumBotCryptoRejectsOthersInvoice(t *testing.T) {
	f := newCryptoBotFixture(t, false)
	inv, err := f.cp.CreateInvoice(context.Background(), f.userID+1000, 100, "sepolia:ETH")
	if err != nil {
		t.Fatal(err)
	}
	menu := f.send(t, "/start")
	answer := f.pressData(t, menu, premiumCBCryptoCheck+fmt.Sprint(inv.ID))
	if !strings.Contains(answer.Message, "no longer available") {
		t.Fatalf("answer = %+v", answer)
	}
}

func TestPremiumBotCryptoOpenInvoiceLimit(t *testing.T) {
	f := newCryptoBotFixture(t, false)
	for i := 0; i < cryptopay.MaxOpenInvoicesPerUser; i++ {
		if _, err := f.cp.CreateInvoice(context.Background(), f.userID, 100, "sepolia:ETH"); err != nil {
			t.Fatal(err)
		}
	}
	menu := f.send(t, "/start")
	answer := f.pressData(t, menu, premiumCBCryptoCoin+"100:sepolia:ETH")
	if !answer.Alert || !strings.Contains(answer.Message, "unpaid invoices") {
		t.Fatalf("answer = %+v", answer)
	}
}
