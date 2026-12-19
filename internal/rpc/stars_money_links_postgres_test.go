package rpc

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appmessages "telesrv/internal/app/messages"
	appgifts "telesrv/internal/app/stargifts"
	appstars "telesrv/internal/app/stars"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// wave3-money: the invoice-link flow end to end on Postgres.

type moneyPgFixture struct {
	r      *Router
	pool   interface{ Close() }
	msgs   *postgres.MessageStore
	stars  *appstars.Service
	gifts  *postgres.StarGiftLifecycleStore
	buyer  domain.User
	bot    domain.User
	suffix int64
}

func newMoneyPgFixture(t *testing.T) *moneyPgFixture {
	t.Helper()
	dsn := os.Getenv("TELESRV_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TELESRV_TEST_POSTGRES_DSN to run")
	}
	ctx := context.Background()
	if err := postgres.Migrate(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pool.Close)
	postgres.SetStarsMoneyPolicy(domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	t.Cleanup(func() { postgres.SetStarsMoneyPolicy(domain.StarsMoneyPolicy{}) })
	users := postgres.NewUserStore(pool)
	msgStore := postgres.NewMessageStore(pool)
	bots := appbots.NewService(users, postgres.NewBotStore(pool), msgStore)
	suffix := time.Now().UnixNano() % 100000000
	buyer, err := users.Create(ctx, domain.User{AccessHash: 91001 + suffix, Phone: fmt.Sprintf("1557%08d", suffix), FirstName: "Link Buyer"})
	if err != nil {
		t.Fatalf("create buyer: %v", err)
	}
	bot, _, err := bots.CreateBot(ctx, buyer.ID, "Link Bot", fmt.Sprintf("link%d_bot", suffix))
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	stars := appstars.NewService(postgres.NewStarsStore(pool), appstars.WithStartingGrant(500))
	gifts := postgres.NewStarGiftLifecycleStore(pool, msgStore, 0)
	r := New(Config{PublicBaseURL: "https://owpen.test"}, Deps{
		Users:         appusers.NewService(users),
		Bots:          bots,
		Messages:      appmessages.NewService(msgStore, postgres.NewDialogStore(pool)),
		Stars:         stars,
		Gifts:         appgifts.NewService(postgres.NewStarGiftStore(pool), nil, 2, appgifts.WithLifecycleStore(gifts)),
		BotAPIUpdates: postgres.NewBotAPIUpdateStore(pool),
	}, zaptest.NewLogger(t), clock.System)
	return &moneyPgFixture{r: r, pool: pool, msgs: msgStore, stars: stars, gifts: gifts, buyer: buyer, bot: bot, suffix: suffix}
}

func (f *moneyPgFixture) dispatch(t *testing.T, userID int64, req bin.Encoder) (any, error) {
	t.Helper()
	var buf bin.Buffer
	if err := req.Encode(&buf); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return f.r.Dispatch(WithUserID(context.Background(), userID), [8]byte{}, 0, &buf)
}

// approvePreCheckouts answers every pending pre_checkout_query as the bot.
func (f *moneyPgFixture) approvePreCheckouts(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		for _, id := range f.r.preCheckouts.pendingSnapshot() {
			req := &tg.MessagesSetBotPrecheckoutResultsRequest{QueryID: id}
			req.SetSuccess(true)
			_, _ = f.r.onMessagesSetBotPrecheckoutResults(WithUserID(context.Background(), f.bot.ID), req)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestStarsInvoiceLinkFlowPostgres(t *testing.T) {
	f := newMoneyPgFixture(t)
	ctx := context.Background()

	// Fiat and bad periods are refused; an XTR link is created on our host.
	if _, err := f.r.BotAPICreateInvoiceLink(ctx, f.bot.ID, domain.BotInvoiceLink{Title: "X", Amount: 10, SubscriptionPeriod: 3600}); err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_PERIOD_INVALID") {
		t.Fatalf("bad period = %v", err)
	}
	if _, err := f.r.BotAPICreateInvoiceLink(ctx, f.bot.ID, domain.BotInvoiceLink{Title: "", Amount: 10}); err == nil || !strings.Contains(err.Error(), "TITLE_INVALID") {
		t.Fatalf("empty title = %v", err)
	}
	link, err := f.r.BotAPICreateInvoiceLink(ctx, f.bot.ID, domain.BotInvoiceLink{Title: "Coffee", Description: "One cup",
		Payload: "cup-1", Amount: 25, PhotoURL: "https://img.example/cup.jpg", PhotoWidth: 64, PhotoHeight: 64})
	if err != nil {
		t.Fatalf("createInvoiceLink: %v", err)
	}
	if !strings.HasPrefix(link, "https://owpen.test/$") {
		t.Fatalf("link = %q", link)
	}
	slug := strings.TrimPrefix(link, "https://owpen.test/$")
	invoice := &tg.InputInvoiceSlug{Slug: slug}

	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: &tg.InputInvoiceSlug{Slug: "nope"}}); err == nil {
		t.Fatalf("unknown slug resolved")
	}
	got, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice})
	if err != nil {
		t.Fatalf("getPaymentForm: %v", err)
	}
	form, ok := got.(*tg.PaymentsPaymentFormStars)
	if !ok || form.BotID != f.bot.ID || form.Title != "Coffee" || len(form.Invoice.Prices) != 1 || form.Invoice.Prices[0].Amount != 25 {
		t.Fatalf("form = %#v", got)
	}
	if _, ok := form.GetPhoto(); !ok {
		t.Fatalf("form has no photo")
	}
	before, _ := f.stars.GetBalance(ctx, f.buyer.ID)

	stop := make(chan struct{})
	go f.approvePreCheckouts(stop)
	defer close(stop)
	res, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: form.FormID, Invoice: invoice})
	if err != nil {
		t.Fatalf("sendStarsForm: %v", err)
	}
	if _, ok := res.(*tg.PaymentsPaymentResult); !ok {
		t.Fatalf("result = %T", res)
	}
	assertPaymentResultStarsBalance(t, res, before.Balance-25) // money-screens
	// Double submit of the same form: answered, not charged again.
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: form.FormID, Invoice: invoice}); err != nil {
		t.Fatalf("resubmit: %v", err)
	}
	after, _ := f.stars.GetBalance(ctx, f.buyer.ID)
	if after.Balance != before.Balance-25 {
		t.Fatalf("balance %d -> %d, want -25 once", before.Balance, after.Balance)
	}
	if bal, _ := f.gifts.BotStarsBalance(ctx, f.bot.ID); bal != 25 {
		t.Fatalf("bot wallet = %d, want 25", bal)
	}
	// Bot API getMyStarBalance reports only the available part.
	if bal, err := f.r.BotAPIGetMyStarBalance(ctx, f.bot.ID); err != nil || bal != 0 {
		t.Fatalf("getMyStarBalance = %d %v, want 0 while pending", bal, err)
	}

	// The payer's copy of the service message carries the slug, and the
	// receipt resolves from it.
	list, err := f.msgs.GetByIDs(ctx, f.buyer.ID, []int{1, 2, 3, 4, 5})
	if err != nil {
		t.Fatal(err)
	}
	msgID, chargeID := 0, ""
	for _, m := range list.Messages {
		if m.Media != nil && m.Media.ServiceAction != nil && m.Media.ServiceAction.Payment != nil {
			msgID, chargeID = m.ID, m.Media.ServiceAction.Payment.ChargeID
			if m.Media.ServiceAction.Payment.InvoiceSlug != slug {
				t.Fatalf("payment slug = %q", m.Media.ServiceAction.Payment.InvoiceSlug)
			}
		}
	}
	if msgID == 0 {
		t.Fatalf("no payment service message in the buyer box")
	}
	rec, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsGetPaymentReceiptRequest{Peer: &tg.InputPeerUser{UserID: f.bot.ID}, MsgID: msgID})
	if err != nil {
		t.Fatalf("getPaymentReceipt: %v", err)
	}
	receipt, ok := rec.(*tg.PaymentsPaymentReceiptStars)
	if !ok || receipt.TotalAmount != 25 || receipt.TransactionID != chargeID || receipt.BotID != f.bot.ID {
		t.Fatalf("receipt = %#v", rec)
	}

	// refundStarPayment: only the payer named on the charge, exactly once.
	if _, err := f.r.BotAPIRefundStarPayment(ctx, f.bot.ID, f.bot.ID, chargeID); err == nil {
		t.Fatalf("refund to the wrong user succeeded")
	}
	if ok, err := f.r.BotAPIRefundStarPayment(ctx, f.bot.ID, f.buyer.ID, chargeID); err != nil || !ok {
		t.Fatalf("refund = %v %v", ok, err)
	}
	if _, err := f.r.BotAPIRefundStarPayment(ctx, f.bot.ID, f.buyer.ID, chargeID); err == nil || !strings.Contains(err.Error(), "CHARGE_ALREADY_REFUNDED") {
		t.Fatalf("second refund = %v", err)
	}
	if refunded, _ := f.stars.GetBalance(ctx, f.buyer.ID); refunded.Balance != before.Balance {
		t.Fatalf("balance after refund = %d, want %d", refunded.Balance, before.Balance)
	}
}
