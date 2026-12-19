package postgres

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"telesrv/internal/domain"
)

// wave3-money phase 0: earnings hold, purchased-only bot payments, keyed
// movements.

func withStarsMoneyPolicy(t *testing.T, p domain.StarsMoneyPolicy) {
	t.Helper()
	prev := currentStarsMoneyPolicy()
	SetStarsMoneyPolicy(p)
	t.Cleanup(func() { SetStarsMoneyPolicy(prev) })
}

func botSpendTx(t *testing.T, ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}, botID, amount int64, date int) error {
	t.Helper()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := debitBotStarsWallet(ctx, tx, botID, amount, domain.StarsReasonBotSpend, domain.Peer{}, date); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func TestStarsEarningsHoldSplitsBotWalletPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	payer := createTestUser(t, ctx, users, "+1893"+suffix+"01", "HoldPayer", "")
	bot := createTestUser(t, ctx, users, "+1893"+suffix+"02", "HoldBot", "")
	lifecycle := NewStarGiftLifecycleStore(pool, NewMessageStore(pool), 1_000_000)
	now := int(time.Now().Unix())
	old := now - 30*86400

	credit := func(key string, amount int64, date int) {
		t.Helper()
		if _, ok, err := lifecycle.CreditBotStarsWallet(ctx, domain.BotStarsCredit{BotUserID: bot.ID, PayerUserID: payer.ID,
			Amount: amount, Reason: domain.StarsReasonBotInvoice, InvoiceKey: key, Date: date}); err != nil || !ok {
			t.Fatalf("credit %s: ok=%v err=%v", key, ok, err)
		}
	}
	refund := func(key string, amount int64) error {
		_, _, err := lifecycle.CreditBotStarsWallet(ctx, domain.BotStarsCredit{BotUserID: bot.ID, PayerUserID: payer.ID,
			Amount: -amount, Reason: domain.StarsReasonBotRefund, InvoiceKey: key + "-refund", Date: now, ReversesKey: key})
		return err
	}
	status := func() domain.StarsWalletStatus {
		t.Helper()
		st, err := lifecycle.BotStarsWalletStatus(ctx, bot.ID, now)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		return st
	}

	// Two payments that cleared the hold, one still pending.
	credit("a1-"+suffix, 60, old)
	credit("a2-"+suffix, 40, old)
	credit("b-"+suffix, 50, now)
	if st := status(); st.Balance != 150 || st.Available != 100 || st.Pending != 50 || st.NextReleaseAt != now+21*86400 {
		t.Fatalf("status = %+v, want balance 150 available 100 pending 50", st)
	}
	// A spend may only use the available part.
	if err := botSpendTx(t, ctx, pool, bot.ID, 101, now); !errors.Is(err, domain.ErrStarsInsufficient) {
		t.Fatalf("spend over available = %v, want ErrStarsInsufficient", err)
	}
	if err := botSpendTx(t, ctx, pool, bot.ID, 70, now); err != nil {
		t.Fatalf("spend 70: %v", err)
	}
	if st := status(); st.Balance != 80 || st.Available != 30 || st.Pending != 50 {
		t.Fatalf("after spend = %+v, want 80/30/50", st)
	}
	// Refund after the funds became available, partly covered by pending.
	if err := refund("a1-"+suffix, 60); err != nil {
		t.Fatalf("refund released payment: %v", err)
	}
	if st := status(); st.Balance != 20 || st.Available != 0 || st.Pending != 20 {
		t.Fatalf("after refund = %+v, want 20/0/20", st)
	}
	// When the hold ends nothing is counted twice.
	later, err := lifecycle.BotStarsWalletStatus(ctx, bot.ID, now+22*86400)
	if err != nil || later.Available != 20 || later.Pending != 0 {
		t.Fatalf("after hold = %+v, %v; want available 20", later, err)
	}
	// Refund while still pending releases that payment's hold.
	credit("c-"+suffix, 30, now)
	if err := refund("c-"+suffix, 30); err != nil {
		t.Fatalf("refund pending payment: %v", err)
	}
	if st := status(); st.Balance != 20 || st.Pending != 20 {
		t.Fatalf("after pending refund = %+v, want 20 balance, 20 pending (payment b)", st)
	}
	// A refund the wallet cannot cover fails without moving anything.
	if err := refund("a2-"+suffix, 40); !errors.Is(err, domain.ErrStarsInsufficient) {
		t.Fatalf("uncovered refund = %v, want ErrStarsInsufficient", err)
	}
	// A key can be used only once.
	if _, err := pool.Exec(ctx, `INSERT INTO bot_stars_transactions(bot_user_id,actor_user_id,amount,reason,invoice_key,date)
VALUES($1,$2,1,'bot_invoice',$3,$4)`, bot.ID, payer.ID, "b-"+suffix, now); err == nil {
		t.Fatal("duplicate invoice_key accepted")
	}
}

func TestStarsEarningsHoldZeroDaysIsAvailablePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{})
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	payer := createTestUser(t, ctx, users, "+1894"+suffix+"01", "NoHoldPayer", "")
	bot := createTestUser(t, ctx, users, "+1894"+suffix+"02", "NoHoldBot", "")
	lifecycle := NewStarGiftLifecycleStore(pool, NewMessageStore(pool), 1_000_000)
	now := int(time.Now().Unix())
	if _, _, err := lifecycle.CreditBotStarsWallet(ctx, domain.BotStarsCredit{BotUserID: bot.ID, PayerUserID: payer.ID,
		Amount: 25, Reason: domain.StarsReasonBotInvoice, InvoiceKey: "z-" + suffix, Date: now}); err != nil {
		t.Fatal(err)
	}
	st, err := lifecycle.BotStarsWalletStatus(ctx, bot.ID, now)
	if err != nil || st.Available != 25 || st.Pending != 0 {
		t.Fatalf("status = %+v, %v; want everything available", st, err)
	}
}

func TestChannelWalletKeyedCreditAndRefundPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	payer := createTestUser(t, ctx, users, "+1895"+suffix+"01", "ChanPayer", "")
	channelID := 900000000 + time.Now().UnixNano()%100000000
	lifecycle := NewStarGiftLifecycleStore(pool, NewMessageStore(pool), 1_000_000)
	now := int(time.Now().Unix())
	run := func(fn func(tx pgx.Tx) error) error {
		return withTx(ctx, pool, "test", fn)
	}
	for i := 0; i < 2; i++ { // the replay credits nothing
		if err := run(func(tx pgx.Tx) error {
			_, credited, err := creditChannelStarsWalletTx(ctx, tx, channelID, payer.ID, 80, domain.StarsReasonChannelSubscription, "sub-"+suffix, now)
			if err == nil && credited != (i == 0) {
				t.Fatalf("pass %d credited=%v", i, credited)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	st, err := lifecycle.ChannelStarsWalletStatus(ctx, channelID, now)
	if err != nil || st.Balance != 80 || st.Pending != 80 || st.Available != 0 {
		t.Fatalf("channel status = %+v, %v", st, err)
	}
	if err := run(func(tx pgx.Tx) error {
		_, err := debitChannelStarsWalletTx(ctx, tx, channelID, payer.ID, 80, domain.StarsReasonBotRefund, "sub-"+suffix+"-refund", "sub-"+suffix, now)
		return err
	}); err != nil {
		t.Fatalf("refund from pending: %v", err)
	}
	st, err = lifecycle.ChannelStarsWalletStatus(ctx, channelID, now)
	if err != nil || st.Balance != 0 || st.Pending != 0 || st.OverallRevenue != 80 {
		t.Fatalf("after refund = %+v, %v", st, err)
	}
}

// Purchased-only applies to every bot invoice when the policy says so, the
// budget is shared, refunds give it back, and two concurrent payments cannot
// both spend the same purchased Stars.
func TestPaidOnlyBotPaymentsPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{PaidOnlyBotPayments: true, EarningsHoldDays: 21})
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	stars := NewStarsStore(pool)
	msgs := NewMessageStore(pool)
	payer := createTestUser(t, ctx, users, "+1896"+suffix+"01", "PaidOnlyPayer", "")
	bot := createTestUser(t, ctx, users, "+1896"+suffix+"02", "PaidOnlyBot", "")
	registerTestBot(t, ctx, pool, bot.ID, payer.ID)
	if _, _, err := stars.EnsureGrant(ctx, payer.ID, 5000, 1700000000); err != nil {
		t.Fatal(err)
	}
	now := int(time.Now().Unix())
	newInvoice := func(n int, amount int64) int64 {
		t.Helper()
		res, err := msgs.CreateBotInvoiceMessage(ctx, domain.BotInvoice{BotUserID: bot.ID, ChatID: payer.ID, Title: "Item",
			Description: "d", Amount: amount, Currency: domain.PremiumCurrencyStars, Payload: "p", Date: now},
			domain.SendPrivateTextRequest{SenderUserID: bot.ID, RecipientUserID: payer.ID, RandomID: int64(n) + time.Now().UnixNano()%1000000000*10,
				Media: &domain.MessageMedia{Kind: domain.MessageMediaKindInvoice, ProductInvoice: &domain.Invoice{Title: "Item", Description: "d", AmountStars: amount}}, Date: now})
		if err != nil {
			t.Fatalf("create invoice: %v", err)
		}
		inv, found, err := NewBotStore(pool).BotInvoiceByMessage(ctx, bot.ID, payer.ID, res.RecipientMessage.ID)
		if err != nil || !found {
			t.Fatalf("invoice lookup: %v %v", found, err)
		}
		return inv.ID
	}
	first := newInvoice(1, 100)
	_, err := msgs.PayBotInvoice(ctx, first, payer.ID, now)
	var paidOnly *domain.StarsPaidOnlyError
	if !errors.As(err, &paidOnly) || paidOnly.Price != 100 || paidOnly.Purchased != 0 {
		t.Fatalf("free-stars payment = %v, want StarsPaidOnlyError{100,0}", err)
	}
	if _, err := stars.Credit(ctx, payer.ID, 150, domain.StarsReasonCryptoPurchase, domain.Peer{}, now, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := msgs.PayBotInvoice(ctx, first, payer.ID, now); err != nil {
		t.Fatalf("bought-stars payment: %v", err)
	}
	if got, _ := stars.PaidStarsAvailable(ctx, payer.ID); got != 50 {
		t.Fatalf("budget after payment = %d, want 50", got)
	}
	// Two invoices of 40 each, paid concurrently, with 50 purchased: one wins.
	second, third := newInvoice(2, 40), newInvoice(3, 40)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []int64{second, third} {
		wg.Add(1)
		go func(i int, id int64) {
			defer wg.Done()
			_, errs[i] = msgs.PayBotInvoice(ctx, id, payer.ID, now)
		}(i, id)
	}
	wg.Wait()
	okCount := 0
	for _, err := range errs {
		if err == nil {
			okCount++
		} else if !errors.Is(err, domain.ErrStarsPaidOnly) {
			t.Fatalf("concurrent payment error = %v", err)
		}
	}
	if okCount != 1 {
		t.Fatalf("concurrent payments succeeded %d times, want 1 (%v)", okCount, errs)
	}
	// The refund returns the purchased budget, keyed once.
	if err := msgs.RefundBotInvoice(ctx, bot.ID, payer.ID, "botinv-"+itoa64(first), now); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if err := msgs.RefundBotInvoice(ctx, bot.ID, payer.ID, "botinv-"+itoa64(first), now); err != nil {
		t.Fatalf("repeated refund: %v", err)
	}
	if got, _ := stars.PaidStarsAvailable(ctx, payer.ID); got != 110 {
		t.Fatalf("budget after refund = %d, want 110", got)
	}
	var keyed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM stars_transactions WHERE user_id=$1 AND idempotency_key IS NOT NULL`, payer.ID).Scan(&keyed); err != nil || keyed != 3 {
		t.Fatalf("keyed payer rows = %d, %v; want 3 (two payments, one refund)", keyed, err)
	}
	// The bot's earnings are pending, the refund came out of pending.
	st, err := NewStarGiftLifecycleStore(pool, msgs, 1_000_000).BotStarsWalletStatus(ctx, bot.ID, now)
	if err != nil || st.Balance != 40 || st.Pending != 40 || st.Available != 0 {
		t.Fatalf("bot wallet = %+v, %v; want 40 pending", st, err)
	}
}

func itoa64(v int64) string {
	return strconv.FormatInt(v, 10)
}

// registerTestBot gives a test user the bots row the Bot API update queue
// references.
func registerTestBot(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, botID, ownerID int64) {
	t.Helper()
	if _, err := pool.Exec(ctx, `UPDATE users SET is_bot=true WHERE id=$1`, botID); err != nil {
		t.Fatalf("mark bot: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO bots (bot_user_id, owner_user_id, token_secret) VALUES ($1, $2, 'money-secret') ON CONFLICT DO NOTHING`, botID, ownerID); err != nil {
		t.Fatalf("register bot: %v", err)
	}
}
