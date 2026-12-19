package postgres

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"telesrv/internal/domain"
)

// wave3-affiliate: programs, connections, referrals and the commission split
// on Postgres.

type starRefFixture struct {
	pool      *pgxpool.Pool
	msgs      *MessageStore
	lifecycle *StarGiftLifecycleStore
	users     *UserStore
	suffix    string
	now       int
	seq       int
}

func newStarRefFixture(t *testing.T) *starRefFixture {
	t.Helper()
	pool := testPool(t)
	msgs := NewMessageStore(pool)
	return &starRefFixture{
		pool: pool, msgs: msgs, lifecycle: NewStarGiftLifecycleStore(pool, msgs, 1_000_000),
		users: NewUserStore(pool), suffix: randomSuffix(t), now: int(time.Now().Unix()),
	}
}

func (f *starRefFixture) user(t *testing.T, name string, stars int64) domain.User {
	t.Helper()
	f.seq++
	u := createTestUser(t, context.Background(), f.users, fmt.Sprintf("+1895%s%02d", f.suffix, f.seq), name, "")
	if stars > 0 {
		if _, err := f.pool.Exec(context.Background(), `INSERT INTO stars_balances(user_id,balance,granted) VALUES($1,$2,true)
ON CONFLICT(user_id) DO UPDATE SET balance=EXCLUDED.balance`, u.ID, stars); err != nil {
			t.Fatalf("seed stars: %v", err)
		}
	}
	return u
}

func (f *starRefFixture) userBalance(t *testing.T, userID int64) int64 {
	t.Helper()
	var balance int64
	if err := f.pool.QueryRow(context.Background(), `SELECT COALESCE((SELECT balance FROM stars_balances WHERE user_id=$1),0)`, userID).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	return balance
}

func (f *starRefFixture) botStatus(t *testing.T, botID int64, at int) domain.StarsWalletStatus {
	t.Helper()
	st, err := f.lifecycle.BotStarsWalletStatus(context.Background(), botID, at)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// pay settles a bot charge the way invoice links, renewals and paid media do.
func (f *starRefFixture) pay(ctx context.Context, payerID, botID, amount int64, chargeID string, date int) error {
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := settleBotChargeTx(ctx, tx, domain.StarsCharge{
		ChargeID: chargeID, PayerUserID: payerID, Payee: domain.Peer{Type: domain.PeerTypeUser, ID: botID},
		Amount: amount, Reason: domain.StarsReasonBotInvoice, Title: "Thing", PaidAt: date,
	}, domain.StarsReasonBotInvoice); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (f *starRefFixture) commission(t *testing.T, chargeID string) domain.StarRefLedgerInfo {
	t.Helper()
	infos, err := f.msgs.StarRefLedgerInfo(context.Background(), []string{chargeID})
	if err != nil {
		t.Fatal(err)
	}
	return infos[chargeID]
}

func TestStarRefProgramLifecyclePostgres(t *testing.T) {
	f := newStarRefFixture(t)
	ctx := context.Background()
	bot := f.user(t, "RefBot", 0)
	now := f.now

	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 0, 0, now); !errors.Is(err, domain.ErrStarRefNoProgram) {
		t.Fatalf("end without program = %v", err)
	}
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 901, 0, now); !errors.Is(err, domain.ErrStarRefPermilleInvalid) {
		t.Fatalf("901 permille = %v", err)
	}
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 100, 37, now); !errors.Is(err, domain.ErrStarRefDurationInvalid) {
		t.Fatalf("37 months = %v", err)
	}
	p, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 100, 6, now)
	if err != nil || !p.Open() || p.CommissionPermille != 100 || p.DurationMonths != 6 {
		t.Fatalf("create = %+v, %v", p, err)
	}
	// Running programs can only be raised.
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 50, 6, now); !errors.Is(err, domain.ErrStarRefPermilleTooLow) {
		t.Fatalf("lower commission = %v", err)
	}
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 100, 3, now); !errors.Is(err, domain.ErrStarRefDurationTooShort) {
		t.Fatalf("shorter duration = %v", err)
	}
	raised, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 150, 0, now)
	if err != nil || raised.ID != p.ID || raised.CommissionPermille != 150 || raised.DurationMonths != 0 {
		t.Fatalf("raise to forever = %+v, %v", raised, err)
	}
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 150, 36, now); !errors.Is(err, domain.ErrStarRefDurationTooShort) {
		t.Fatalf("forever -> 36 months = %v", err)
	}
	// Ending: visible for 24 hours, no changes meanwhile.
	ended, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 0, 0, now)
	if err != nil || ended.EndDate != now+domain.StarRefEndDelay || ended.Open() || !ended.Visible(now) {
		t.Fatalf("end = %+v, %v", ended, err)
	}
	if again, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 0, 0, now+10); err != nil || again.EndDate != ended.EndDate {
		t.Fatalf("end twice = %+v, %v", again, err)
	}
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 200, 0, now+10); !errors.Is(err, domain.ErrStarRefAwaitingEnd) {
		t.Fatalf("update while ending = %v", err)
	}
	// After the end date a new program starts, with lower terms if wanted.
	fresh, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 20, 1, now+domain.StarRefEndDelay+1)
	if err != nil || fresh.ID == p.ID || fresh.CommissionPermille != 20 || !fresh.Open() {
		t.Fatalf("new program = %+v, %v", fresh, err)
	}
	if got, found, err := f.msgs.StarRefProgram(ctx, bot.ID); err != nil || !found || got.ID != fresh.ID {
		t.Fatalf("latest = %+v %v %v", got, found, err)
	}
	if byBot, err := f.msgs.StarRefPrograms(ctx, []int64{bot.ID, bot.ID + 1_000_000_000}); err != nil || len(byBot) != 1 || byBot[bot.ID].ID != fresh.ID {
		t.Fatalf("programs = %+v %v", byBot, err)
	}
}

func TestStarRefConnectionsAndReferralsPostgres(t *testing.T) {
	f := newStarRefFixture(t)
	ctx := context.Background()
	now := f.now
	bot := f.user(t, "ConnBot", 0)
	affiliate := f.user(t, "Affiliate", 0)
	other := f.user(t, "OtherAffiliate", 0)
	newcomer := f.user(t, "Newcomer", 0)
	regular := f.user(t, "Regular", 0)
	aff := domain.StarRefAffiliate{Kind: domain.StarRefAffiliateUser, ID: affiliate.ID}
	otherAff := domain.StarRefAffiliate{Kind: domain.StarRefAffiliateUser, ID: other.ID}

	if _, err := f.msgs.ConnectStarRefBot(ctx, aff, bot.ID, "code1"+f.suffix, now); !errors.Is(err, domain.ErrStarRefNoProgram) {
		t.Fatalf("connect without program = %v", err)
	}
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 200, 0, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.msgs.ConnectStarRefBot(ctx, domain.StarRefAffiliate{Kind: domain.StarRefAffiliateBot, ID: bot.ID}, bot.ID, "self"+f.suffix, now); !errors.Is(err, domain.ErrStarRefAffiliateInvalid) {
		t.Fatalf("bot as its own affiliate = %v", err)
	}
	conn, err := f.msgs.ConnectStarRefBot(ctx, aff, bot.ID, "a"+f.suffix, now)
	if err != nil || conn.Code != "a"+f.suffix || !conn.LinkValid() || conn.Program.CommissionPermille != 200 {
		t.Fatalf("connect = %+v, %v", conn, err)
	}
	// Connecting again answers the same connection.
	if again, err := f.msgs.ConnectStarRefBot(ctx, aff, bot.ID, "b"+f.suffix, now+1); err != nil || again.ID != conn.ID || again.Code != conn.Code {
		t.Fatalf("connect again = %+v, %v", again, err)
	}
	// A suggested list no longer offers a joined program.
	suggested, _, err := f.msgs.SuggestedStarRefPrograms(ctx, aff, domain.StarRefSuggestByDate, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range suggested {
		if p.BotUserID == bot.ID {
			t.Fatalf("joined program suggested")
		}
	}
	suggested, _, err = f.msgs.SuggestedStarRefPrograms(ctx, otherAff, domain.StarRefSuggestByRevenue, 0, 100)
	if err != nil || !containsStarRefBot(suggested, bot.ID) {
		t.Fatalf("other affiliate suggestions = %+v, %v", suggested, err)
	}
	otherConn, err := f.msgs.ConnectStarRefBot(ctx, otherAff, bot.ID, "c"+f.suffix, now)
	if err != nil {
		t.Fatal(err)
	}

	// Binding: bad code, self-referral, first referral wins, existing chats
	// are not new users.
	if _, err := f.msgs.BindStarRefReferral(ctx, bot.ID, "nope"+f.suffix, newcomer.ID, now); !errors.Is(err, domain.ErrStarRefExpired) {
		t.Fatalf("unknown code = %v", err)
	}
	if bound, err := f.msgs.BindStarRefReferral(ctx, bot.ID, conn.Code, affiliate.ID, now); err != nil || bound {
		t.Fatalf("self-referral bound=%v err=%v", bound, err)
	}
	if bound, err := f.msgs.BindStarRefReferral(ctx, bot.ID, conn.Code, newcomer.ID, now); err != nil || !bound {
		t.Fatalf("bind = %v, %v", bound, err)
	}
	if bound, err := f.msgs.BindStarRefReferral(ctx, bot.ID, otherConn.Code, newcomer.ID, now); err != nil || bound {
		t.Fatalf("second referral bound=%v err=%v", bound, err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO dialogs(user_id,peer_type,peer_id) VALUES($1,'user',$2)`, regular.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if bound, err := f.msgs.BindStarRefReferral(ctx, bot.ID, otherConn.Code, regular.ID, now); err != nil || bound {
		t.Fatalf("existing user bound=%v err=%v", bound, err)
	}
	// The code belongs to one bot only.
	if _, err := f.msgs.BindStarRefReferral(ctx, bot.ID+1, conn.Code, regular.ID, now); !errors.Is(err, domain.ErrStarRefExpired) {
		t.Fatalf("code on another bot = %v", err)
	}

	list, count, err := f.msgs.StarRefConnections(ctx, aff, 0, "", 10)
	if err != nil || count != 1 || len(list) != 1 || list[0].Participants != 1 {
		t.Fatalf("connections = %+v count=%d err=%v", list, count, err)
	}
	// Pagination after the only item is empty.
	if page, _, err := f.msgs.StarRefConnections(ctx, aff, list[0].Date, list[0].Code, 10); err != nil || len(page) != 0 {
		t.Fatalf("next page = %+v, %v", page, err)
	}

	// Revoking: the link stops binding; revoking twice is STARREF_HASH_REVOKED.
	if _, err := f.msgs.RevokeStarRefConnection(ctx, otherAff, conn.Code, now); !errors.Is(err, domain.ErrStarRefNotFound) {
		t.Fatalf("revoke someone else's link = %v", err)
	}
	revoked, err := f.msgs.RevokeStarRefConnection(ctx, aff, conn.Code, now)
	if err != nil || !revoked.Revoked {
		t.Fatalf("revoke = %+v, %v", revoked, err)
	}
	if _, err := f.msgs.RevokeStarRefConnection(ctx, aff, conn.Code, now); !errors.Is(err, domain.ErrStarRefHashRevoked) {
		t.Fatalf("revoke twice = %v", err)
	}
	late := f.user(t, "Late", 0)
	if _, err := f.msgs.BindStarRefReferral(ctx, bot.ID, conn.Code, late.ID, now); !errors.Is(err, domain.ErrStarRefExpired) {
		t.Fatalf("revoked link = %v", err)
	}
	// Joining again makes a new link.
	rejoined, err := f.msgs.ConnectStarRefBot(ctx, aff, bot.ID, "d"+f.suffix, now)
	if err != nil || rejoined.ID == conn.ID || rejoined.Code != "d"+f.suffix {
		t.Fatalf("rejoin = %+v, %v", rejoined, err)
	}
	// Ending the program invalidates every link at once.
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 0, 0, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.msgs.BindStarRefReferral(ctx, bot.ID, rejoined.Code, late.ID, now); !errors.Is(err, domain.ErrStarRefExpired) {
		t.Fatalf("link of an ending program = %v", err)
	}
	if _, err := f.msgs.ConnectStarRefBot(ctx, otherAff, bot.ID, "e"+f.suffix, now); !errors.Is(err, domain.ErrStarRefNoProgram) {
		t.Fatalf("connect to an ending program = %v", err)
	}
	third := domain.StarRefAffiliate{Kind: domain.StarRefAffiliateUser, ID: late.ID}
	if _, err := f.msgs.ConnectStarRefBot(ctx, third, bot.ID, "f"+f.suffix, now); !errors.Is(err, domain.ErrStarRefNoProgram) {
		t.Fatalf("join an ending program = %v", err)
	}
}

func containsStarRefBot(list []domain.StarRefProgram, botID int64) bool {
	for _, p := range list {
		if p.BotUserID == botID {
			return true
		}
	}
	return false
}

// TestStarRefSplitRefundAndReleasePostgres: a referred user's payments split
// exactly, refunds while pending and after release reverse both sides, the
// referral expires with the program duration.
func TestStarRefSplitRefundAndReleasePostgres(t *testing.T) {
	f := newStarRefFixture(t)
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	now := f.now
	bot := f.user(t, "SplitBot", 0)
	affiliate := f.user(t, "SplitAffiliate", 0)
	payer := f.user(t, "SplitPayer", 1000)
	aff := domain.StarRefAffiliate{Kind: domain.StarRefAffiliateUser, ID: affiliate.ID}
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 100, 1, now); err != nil {
		t.Fatal(err)
	}
	conn, err := f.msgs.ConnectStarRefBot(ctx, aff, bot.ID, "s"+f.suffix, now)
	if err != nil {
		t.Fatal(err)
	}
	if bound, err := f.msgs.BindStarRefReferral(ctx, bot.ID, conn.Code, payer.ID, now); err != nil || !bound {
		t.Fatalf("bind = %v %v", bound, err)
	}

	// 25 Stars at 10%: the affiliate gets 2 (floor 2.5), the bot 23.
	c1 := "srA" + f.suffix
	if err := f.pay(ctx, payer.ID, bot.ID, 25, c1, now); err != nil {
		t.Fatalf("pay: %v", err)
	}
	// A replay of the same charge moves nothing.
	if err := f.pay(ctx, payer.ID, bot.ID, 25, c1, now); err == nil {
		t.Fatal("replayed charge settled twice")
	}
	if got := f.userBalance(t, payer.ID); got != 975 {
		t.Fatalf("payer = %d, want 975", got)
	}
	if st := f.botStatus(t, bot.ID, now); st.Balance != 23 || st.Pending != 23 {
		t.Fatalf("bot = %+v, want 23 pending", st)
	}
	info := f.commission(t, c1)
	if info.CommissionAmount != 2 || info.GrossAmount != 25 || info.Affiliate != aff || info.Released {
		t.Fatalf("commission = %+v", info)
	}
	if pending, err := f.msgs.StarRefPendingEarnings(ctx, affiliate.ID); err != nil || pending != 2 {
		t.Fatalf("affiliate pending = %d %v", pending, err)
	}
	if got := f.userBalance(t, affiliate.ID); got != 0 {
		t.Fatalf("affiliate balance before release = %d", got)
	}

	// Refund while pending: the payer gets 25, the bot gives 23, the
	// affiliate's pending 2 is cancelled.
	if err := f.msgs.RefundBotStarsCharge(ctx, bot.ID, payer.ID, c1, now+60); err != nil {
		t.Fatalf("refund pending: %v", err)
	}
	if err := f.msgs.RefundBotStarsCharge(ctx, bot.ID, payer.ID, c1, now+61); err != nil {
		t.Fatalf("second refund: %v", err)
	}
	if got := f.userBalance(t, payer.ID); got != 1000 {
		t.Fatalf("payer after refund = %d", got)
	}
	if st := f.botStatus(t, bot.ID, now); st.Balance != 0 || st.Pending != 0 {
		t.Fatalf("bot after refund = %+v", st)
	}
	if info := f.commission(t, c1); !info.Refunded || info.ReversedAmount != 2 {
		t.Fatalf("commission after refund = %+v", info)
	}
	if pending, _ := f.msgs.StarRefPendingEarnings(ctx, affiliate.ID); pending != 0 {
		t.Fatalf("pending after refund = %d", pending)
	}

	// Release after the hold moves the commission into the balance once.
	c2 := "srB" + f.suffix
	if err := f.pay(ctx, payer.ID, bot.ID, 40, c2, now+100); err != nil {
		t.Fatal(err)
	}
	if n, err := f.msgs.ReleaseStarRefEarnings(ctx, now+100, 100); err != nil || n != 0 {
		t.Fatalf("early release = %d %v", n, err)
	}
	after := now + 100 + 21*86400
	if _, err := f.msgs.ReleaseStarRefEarnings(ctx, after, 500); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.msgs.ReleaseStarRefEarnings(ctx, after, 500); n != 0 {
		t.Fatalf("second release moved %d", n)
	}
	if got := f.userBalance(t, affiliate.ID); got != 4 {
		t.Fatalf("affiliate after release = %d, want 4", got)
	}
	var rows int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM stars_transactions WHERE user_id=$1 AND idempotency_key=$2 AND amount=4 AND reason='starref_commission' AND peer_id=$3`,
		affiliate.ID, c2+"-aff", bot.ID).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("affiliate ledger rows = %d %v", rows, err)
	}
	// Earned Stars are not purchased Stars.
	if paid, err := paidStarsAvailable(ctx, f.pool, affiliate.ID, 0); err != nil || paid != 0 {
		t.Fatalf("affiliate purchased budget = %d %v", paid, err)
	}
	// The affiliate spent 3 of its 4; a refund takes the 1 left and the bot
	// covers the rest, so the payer still gets all 40 back.
	if _, err := f.pool.Exec(ctx, `UPDATE stars_balances SET balance=balance-3 WHERE user_id=$1`, affiliate.ID); err != nil {
		t.Fatal(err)
	}
	// Without the Stars to cover the affiliate's shortfall the refund fails
	// and nothing moves.
	if err := f.msgs.RefundBotStarsCharge(ctx, bot.ID, payer.ID, c2, after+10); !errors.Is(err, domain.ErrStarsInsufficient) {
		t.Fatalf("uncovered refund = %v", err)
	}
	if info := f.commission(t, c2); info.Refunded || f.userBalance(t, affiliate.ID) != 1 {
		t.Fatalf("failed refund moved Stars: %+v", info)
	}
	// Another (unreferred) user's payment gives the bot enough.
	other := f.user(t, "Unreferred", 100)
	if err := f.pay(ctx, other.ID, bot.ID, 10, "srX"+f.suffix, now+200); err != nil {
		t.Fatal(err)
	}
	if info := f.commission(t, "srX"+f.suffix); info.ChargeKey != "" {
		t.Fatalf("unreferred payment split: %+v", info)
	}
	if err := f.msgs.RefundBotStarsCharge(ctx, bot.ID, payer.ID, c2, after+10); err != nil {
		t.Fatalf("refund after release: %v", err)
	}
	if got := f.userBalance(t, affiliate.ID); got != 0 {
		t.Fatalf("affiliate after refund = %d", got)
	}
	if got := f.userBalance(t, payer.ID); got != 1000 {
		t.Fatalf("payer after second refund = %d", got)
	}
	if st := f.botStatus(t, bot.ID, after+10); st.Balance != 36+10-39 {
		t.Fatalf("bot after second refund = %+v", st)
	}
	if info := f.commission(t, c2); !info.Refunded || info.ReversedAmount != 1 {
		t.Fatalf("commission c2 = %+v", info)
	}
	// Ledger sums: every movement of c2 nets to zero.
	var botSum, affSum, payerSum int64
	_ = f.pool.QueryRow(ctx, `SELECT COALESCE(sum(amount),0) FROM bot_stars_transactions WHERE invoice_key IN ($1,$1||'-refund')`, c2).Scan(&botSum)
	_ = f.pool.QueryRow(ctx, `SELECT COALESCE(sum(amount),0) FROM stars_transactions WHERE idempotency_key IN ($1||'-aff',$1||'-aff-refund')`, c2).Scan(&affSum)
	_ = f.pool.QueryRow(ctx, `SELECT COALESCE(sum(amount),0) FROM stars_transactions WHERE user_id=$2 AND idempotency_key IN ($1,$1||'-refund')`, c2, payer.ID).Scan(&payerSum)
	if botSum != 36-39 || affSum != 4-1 || payerSum != 0 || botSum+affSum != 0 {
		t.Fatalf("ledger sums bot=%d aff=%d payer=%d", botSum, affSum, payerSum)
	}

	// Stats: revenue is net of refunds.
	list, _, err := f.msgs.StarRefConnections(ctx, aff, 0, "", 10)
	if err != nil || len(list) != 1 || list[0].Participants != 1 || list[0].Revenue != 3 {
		t.Fatalf("stats = %+v %v", list, err)
	}

	// The referral ends after the program's one month.
	expired := int(time.Unix(int64(now), 0).UTC().AddDate(0, 1, 1).Unix())
	c3 := "srC" + f.suffix
	if err := f.pay(ctx, payer.ID, bot.ID, 50, c3, expired); err != nil {
		t.Fatal(err)
	}
	if info := f.commission(t, c3); info.ChargeKey != "" {
		t.Fatalf("expired referral still split: %+v", info)
	}
	if st := f.botStatus(t, bot.ID, expired); st.Balance != 7+50 {
		t.Fatalf("bot after expired referral = %+v", st)
	}
}

// TestStarRefSplitToWalletsAndConcurrencyPostgres: bot and channel
// affiliates are credited as pending in their wallets; a refund after the
// hold takes the commission back from the available part; concurrent
// payments split independently and a raced double submit settles once.
func TestStarRefSplitToWalletsAndConcurrencyPostgres(t *testing.T) {
	f := newStarRefFixture(t)
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	now := f.now
	past := now - 30*86400
	bot := f.user(t, "WalletBot", 0)
	affBot := f.user(t, "AffiliateBot", 0)
	channelID := int64(7_000_000_000) + rand.Int63n(1_000_000_000)
	payerA := f.user(t, "PayerA", 1000)
	payerB := f.user(t, "PayerB", 1000)
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 300, 0, past-10); err != nil {
		t.Fatal(err)
	}
	botAff := domain.StarRefAffiliate{Kind: domain.StarRefAffiliateBot, ID: affBot.ID}
	chanAff := domain.StarRefAffiliate{Kind: domain.StarRefAffiliateChannel, ID: channelID}
	cb, err := f.msgs.ConnectStarRefBot(ctx, botAff, bot.ID, "wb"+f.suffix, past-5)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := f.msgs.ConnectStarRefBot(ctx, chanAff, bot.ID, "wc"+f.suffix, past-5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.msgs.BindStarRefReferral(ctx, bot.ID, cb.Code, payerA.ID, past-1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.msgs.BindStarRefReferral(ctx, bot.ID, cc.Code, payerB.ID, past-1); err != nil {
		t.Fatal(err)
	}

	// Old payments (hold over) and a fresh one (pending).
	if err := f.pay(ctx, payerA.ID, bot.ID, 100, "wA1"+f.suffix, past); err != nil {
		t.Fatal(err)
	}
	if err := f.pay(ctx, payerB.ID, bot.ID, 100, "wB1"+f.suffix, past); err != nil {
		t.Fatal(err)
	}
	if err := f.pay(ctx, payerA.ID, bot.ID, 10, "wA2"+f.suffix, now); err != nil {
		t.Fatal(err)
	}
	if st := f.botStatus(t, affBot.ID, now); st.Balance != 33 || st.Available != 30 || st.Pending != 3 {
		t.Fatalf("affiliate bot = %+v, want 33 = 30 available + 3 pending", st)
	}
	chanStatus, err := f.lifecycle.ChannelStarsWalletStatus(ctx, channelID, now)
	if err != nil || chanStatus.Balance != 30 || chanStatus.Available != 30 {
		t.Fatalf("affiliate channel = %+v %v", chanStatus, err)
	}
	if st := f.botStatus(t, bot.ID, now); st.Balance != 70+70+7 || st.Pending != 7 {
		t.Fatalf("bot = %+v", st)
	}

	// Refund after the funds became available reverses both wallets.
	if err := f.msgs.RefundBotStarsCharge(ctx, bot.ID, payerB.ID, "wB1"+f.suffix, now); err != nil {
		t.Fatalf("refund channel-referred payment: %v", err)
	}
	if chanStatus, _ = f.lifecycle.ChannelStarsWalletStatus(ctx, channelID, now); chanStatus.Balance != 0 {
		t.Fatalf("channel after refund = %+v", chanStatus)
	}
	// Refund of the pending payment releases the affiliate bot's hold.
	if err := f.msgs.RefundBotStarsCharge(ctx, bot.ID, payerA.ID, "wA2"+f.suffix, now); err != nil {
		t.Fatalf("refund pending bot-referred payment: %v", err)
	}
	if st := f.botStatus(t, affBot.ID, now); st.Balance != 30 || st.Pending != 0 {
		t.Fatalf("affiliate bot after refund = %+v", st)
	}
	if got := f.userBalance(t, payerA.ID); got != 900 {
		t.Fatalf("payer A = %d", got)
	}
	if got := f.userBalance(t, payerB.ID); got != 1000 {
		t.Fatalf("payer B = %d", got)
	}

	// Concurrent payments from both referred payers.
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			errs <- f.pay(ctx, payerA.ID, bot.ID, 10, fmt.Sprintf("cA%d-%s", i, f.suffix), now)
		}(i)
		go func(i int) {
			defer wg.Done()
			errs <- f.pay(ctx, payerB.ID, bot.ID, 10, fmt.Sprintf("cB%d-%s", i, f.suffix), now)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent pay: %v", err)
		}
	}
	if st := f.botStatus(t, affBot.ID, now); st.Balance != 30+30 {
		t.Fatalf("affiliate bot after concurrent payments = %+v", st)
	}
	if chanStatus, _ = f.lifecycle.ChannelStarsWalletStatus(ctx, channelID, now); chanStatus.Balance != 30 {
		t.Fatalf("channel after concurrent payments = %+v", chanStatus)
	}

	// A raced double submit of one charge settles exactly once.
	var ok, failed int
	var mu sync.Mutex
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := f.pay(ctx, payerA.ID, bot.ID, 20, "dup"+f.suffix, now)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else {
				failed++
			}
		}()
	}
	wg.Wait()
	if ok != 1 || failed != 3 {
		t.Fatalf("double submit ok=%d failed=%d", ok, failed)
	}
	if st := f.botStatus(t, affBot.ID, now); st.Balance != 66 {
		t.Fatalf("affiliate bot after double submit = %+v, want 66", st)
	}
	if got := f.userBalance(t, payerA.ID); got != 900-100-20 {
		t.Fatalf("payer A after all = %d", got)
	}
}

// TestStarRefSplitHonoursPurchasedOnlyPostgres: with purchased-only bot
// payments on, a referred payer without purchased Stars is refused before
// anything moves.
func TestStarRefSplitHonoursPurchasedOnlyPostgres(t *testing.T) {
	f := newStarRefFixture(t)
	ctx := context.Background()
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21, PaidOnlyBotPayments: true})
	now := f.now
	bot := f.user(t, "PaidOnlyBot", 0)
	affiliate := f.user(t, "PaidOnlyAff", 0)
	payer := f.user(t, "GrantOnly", 500) // seeded balance, nothing purchased
	if _, err := f.msgs.UpdateStarRefProgram(ctx, bot.ID, 500, 0, now); err != nil {
		t.Fatal(err)
	}
	conn, err := f.msgs.ConnectStarRefBot(ctx, domain.StarRefAffiliate{Kind: domain.StarRefAffiliateUser, ID: affiliate.ID}, bot.ID, "po"+f.suffix, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.msgs.BindStarRefReferral(ctx, bot.ID, conn.Code, payer.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := f.pay(ctx, payer.ID, bot.ID, 10, "po1"+f.suffix, now); !errors.Is(err, domain.ErrStarsPaidOnly) {
		t.Fatalf("pay with granted Stars = %v, want ErrStarsPaidOnly", err)
	}
	if info := f.commission(t, "po1"+f.suffix); info.ChargeKey != "" {
		t.Fatalf("refused payment split: %+v", info)
	}
	if pending, _ := f.msgs.StarRefPendingEarnings(ctx, affiliate.ID); pending != 0 {
		t.Fatalf("pending after refusal = %d", pending)
	}
}
