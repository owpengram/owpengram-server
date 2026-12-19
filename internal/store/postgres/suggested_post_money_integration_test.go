package postgres

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"telesrv/internal/domain"
)

// suggested-money: Stars escrow, payout and refund of paid suggested posts
// against real PostgreSQL. Gated by TELESRV_TEST_POSTGRES_DSN.

type suggestedMoneyFixture struct {
	t          *testing.T
	ctx        context.Context
	pool       *pgxpool.Pool
	channels   *ChannelStore
	stars      *StarsStore
	wallets    *StarGiftLifecycleStore
	owner      domain.User
	subscriber domain.User
	channelID  int64
	monoID     int64
	saved      domain.Peer
	nextRandom int64
}

func newSuggestedMoneyFixture(t *testing.T, phonePrefix string, credit int64) *suggestedMoneyFixture {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 301, Phone: phonePrefix + suffix + "01", FirstName: "MoneyOwner"})
	if err != nil {
		t.Fatal(err)
	}
	subscriber, err := users.Create(ctx, domain.User{AccessHash: 302, Phone: phonePrefix + suffix + "02", FirstName: "MoneyPayer"})
	if err != nil {
		t.Fatal(err)
	}
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "Paid posts " + suffix, Broadcast: true, Date: 1_700_000_000})
	if err != nil {
		t.Fatal(err)
	}
	enabled, err := channels.SetPaidMessagesPrice(ctx, owner.ID, created.Channel.ID, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	f := &suggestedMoneyFixture{
		t: t, ctx: ctx, pool: pool, channels: channels, stars: NewStarsStore(pool),
		wallets: NewStarGiftLifecycleStore(pool, NewMessageStore(pool), 0),
		owner:   owner, subscriber: subscriber, channelID: created.Channel.ID, monoID: enabled.Channel.LinkedMonoforumID,
		saved: domain.Peer{Type: domain.PeerTypeUser, ID: subscriber.ID}, nextRandom: 500,
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM suggested_post_lifecycle_wakeups WHERE monoforum_id=$1`, f.monoID)
		_, _ = pool.Exec(ctx, `DELETE FROM suggested_post_approvals WHERE monoforum_id=$1`, f.monoID)
		_, _ = pool.Exec(ctx, `DELETE FROM stars_transactions WHERE user_id=ANY($1::bigint[])`, []int64{owner.ID, subscriber.ID})
		_, _ = pool.Exec(ctx, `DELETE FROM stars_balances WHERE user_id=ANY($1::bigint[])`, []int64{owner.ID, subscriber.ID})
		_, _ = pool.Exec(ctx, `DELETE FROM channel_stars_transactions WHERE channel_id=$1`, f.channelID)
		_, _ = pool.Exec(ctx, `DELETE FROM channel_stars_balances WHERE channel_id=$1`, f.channelID)
		_, _ = pool.Exec(ctx, `DELETE FROM channels WHERE id=ANY($1::bigint[])`, []int64{f.monoID, f.channelID})
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=ANY($1::bigint[])`, []int64{owner.ID, subscriber.ID})
	})
	if credit > 0 {
		f.credit(credit, domain.StarsReasonTopup)
	}
	return f
}

func (f *suggestedMoneyFixture) credit(amount int64, reason domain.StarsTransactionReason) {
	f.t.Helper()
	if _, err := f.stars.Credit(f.ctx, f.subscriber.ID, amount, reason, domain.Peer{}, 1_700_000_001, "", ""); err != nil {
		f.t.Fatal(err)
	}
}

func (f *suggestedMoneyFixture) balance() int64 {
	f.t.Helper()
	b, err := f.stars.GetBalance(f.ctx, f.subscriber.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return b.Balance
}

func (f *suggestedMoneyFixture) suggest(price int64, date int) domain.ChannelMessage {
	f.t.Helper()
	f.nextRandom++
	post := &domain.SuggestedPost{}
	if price > 0 {
		post.Price = &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: price}
	}
	res, err := f.channels.SendMonoforumMessage(f.ctx, domain.SendMonoforumMessageRequest{MonoforumID: f.monoID, SenderUserID: f.subscriber.ID, SavedPeer: f.saved, RandomID: f.nextRandom, Message: "paid suggestion", SuggestedPost: post, Date: date})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Message
}

func (f *suggestedMoneyFixture) approve(msgID, scheduleDate, date int) domain.ToggleSuggestedPostApprovalResult {
	f.t.Helper()
	res, err := f.channels.ToggleSuggestedPostApproval(f.ctx, domain.ToggleSuggestedPostApprovalRequest{UserID: f.owner.ID, MonoforumID: f.monoID, MessageID: msgID, ScheduleDate: scheduleDate, Date: date})
	if err != nil {
		f.t.Fatalf("approve %d: %v", msgID, err)
	}
	return res
}

func (f *suggestedMoneyFixture) lifecycle(now int) []domain.ToggleSuggestedPostApprovalResult {
	f.t.Helper()
	res, err := f.channels.ProcessSuggestedPostLifecycle(f.ctx, domain.SuggestedPostLifecycleRequest{Now: now, Limit: 100})
	if err != nil {
		f.t.Fatalf("lifecycle at %d: %v", now, err)
	}
	return res
}

func (f *suggestedMoneyFixture) ledgerRows(msgID int, step string) int {
	f.t.Helper()
	key := domain.SuggestedPostLedgerKey(f.monoID, msgID, step)
	var n int
	if err := f.pool.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM stars_transactions WHERE idempotency_key=$1)+(SELECT count(*) FROM channel_stars_transactions WHERE idempotency_key=$1)`, key).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *suggestedMoneyFixture) wallet(now int) domain.StarsWalletStatus {
	f.t.Helper()
	status, err := f.wallets.ChannelStarsWalletStatus(f.ctx, f.channelID, now)
	if err != nil {
		f.t.Fatal(err)
	}
	return status
}

func (f *suggestedMoneyFixture) deleteBroadcast(id, date int) {
	f.t.Helper()
	if _, err := f.channels.DeleteChannelMessages(f.ctx, domain.DeleteChannelMessagesRequest{UserID: f.owner.ID, ChannelID: f.channelID, IDs: []int{id}, Date: date}); err != nil {
		f.t.Fatal(err)
	}
}

// deleteSuggestionAs tombstones the suggestion through the shared delete
// path with actor as the deleter, as a monoforum delete would.
func (f *suggestedMoneyFixture) deleteSuggestionAs(actor int64, id, date int) {
	f.t.Helper()
	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	mono, err := getChannelByID(f.ctx, tx, f.monoID)
	if err != nil {
		f.t.Fatal(err)
	}
	member := domain.ChannelMember{ChannelID: f.monoID, UserID: actor, Role: domain.ChannelRoleCreator, Status: domain.ChannelMemberActive}
	if _, _, _, err := f.channels.deleteChannelMessagesTx(f.ctx, tx, mono, member, []int{id}, actor, date); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func TestSuggestedPostEscrowDoubleApproveAndRacePostgres(t *testing.T) {
	f := newSuggestedMoneyFixture(t, "+1871", 100)
	const now = 1_700_100_000
	msg := f.suggest(30, now)
	first := f.approve(msg.ID, now+3600, now+1)
	if first.State != domain.SuggestedPostStateScheduled || first.PayerStarsBalance == nil || *first.PayerStarsBalance != 70 {
		t.Fatalf("first approval state=%s balance=%v", first.State, first.PayerStarsBalance)
	}
	second := f.approve(msg.ID, now+3600, now+2)
	if !second.Duplicate || second.PayerStarsBalance != nil {
		t.Fatalf("second approval duplicate=%v balance=%v", second.Duplicate, second.PayerStarsBalance)
	}
	if f.balance() != 70 || f.ledgerRows(msg.ID, "escrow") != 1 {
		t.Fatalf("double approve balance=%d escrow rows=%d", f.balance(), f.ledgerRows(msg.ID, "escrow"))
	}
	var escrow int64
	var title string
	var peerID int64
	if err := f.pool.QueryRow(f.ctx, `SELECT a.escrow_stars, t.title, t.peer_id FROM suggested_post_approvals a
JOIN stars_transactions t ON t.idempotency_key=$3
WHERE a.monoforum_id=$1 AND a.suggestion_message_id=$2 AND t.amount=-30 AND t.reason='suggested_post'`,
		f.monoID, msg.ID, domain.SuggestedPostLedgerKey(f.monoID, msg.ID, "escrow")).Scan(&escrow, &title, &peerID); err != nil {
		t.Fatal(err)
	}
	if escrow != 30 || title != domain.SuggestedPostStarsTitle || peerID != f.channelID {
		t.Fatalf("escrow row escrow=%d title=%q peer=%d", escrow, title, peerID)
	}

	// The same suggestion approved by two admins at once: one reservation.
	race := f.suggest(20, now+10)
	var wg sync.WaitGroup
	results := make([]domain.ToggleSuggestedPostApprovalResult, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.channels.ToggleSuggestedPostApproval(f.ctx, domain.ToggleSuggestedPostApprovalRequest{UserID: f.owner.ID, MonoforumID: f.monoID, MessageID: race.ID, ScheduleDate: now + 7200, Date: now + 11})
		}(i)
	}
	wg.Wait()
	fresh := 0
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("race approval %d: %v", i, errs[i])
		}
		if !results[i].Duplicate {
			fresh++
		}
	}
	if fresh != 1 || f.balance() != 50 || f.ledgerRows(race.ID, "escrow") != 1 {
		t.Fatalf("race fresh=%d balance=%d escrow rows=%d", fresh, f.balance(), f.ledgerRows(race.ID, "escrow"))
	}

	// Two suggestions racing for the last 50 Stars: one wins, one fails.
	a, b := f.suggest(40, now+20), f.suggest(40, now+21)
	for i, id := range []int{a.ID, b.ID} {
		wg.Add(1)
		go func(i, id int) {
			defer wg.Done()
			results[i], errs[i] = f.channels.ToggleSuggestedPostApproval(f.ctx, domain.ToggleSuggestedPostApprovalRequest{UserID: f.owner.ID, MonoforumID: f.monoID, MessageID: id, ScheduleDate: now + 7200, Date: now + 22})
		}(i, id)
	}
	wg.Wait()
	states := map[domain.SuggestedPostLifecycleState]int{}
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("competing approval %d: %v", i, errs[i])
		}
		states[results[i].State]++
	}
	if states[domain.SuggestedPostStateScheduled] != 1 || states[domain.SuggestedPostStateBalanceLow] != 1 || f.balance() != 10 {
		t.Fatalf("competing approvals states=%v balance=%d", states, f.balance())
	}
}

func TestSuggestedPostEscrowBalanceTooLowPostgres(t *testing.T) {
	f := newSuggestedMoneyFixture(t, "+1872", 10)
	const now = 1_700_200_000
	msg := f.suggest(30, now)
	low := f.approve(msg.ID, 0, now+1)
	if low.State != domain.SuggestedPostStateBalanceLow || low.Published != nil || low.ServiceMessage.Action == nil ||
		!low.ServiceMessage.Action.SuggestedPostBalanceTooLow || low.ServiceMessage.Action.SuggestedPostPrice == nil ||
		low.ServiceMessage.Action.SuggestedPostPrice.Amount != 30 || low.PayerStarsBalance != nil {
		t.Fatalf("balance low result=%+v", low)
	}
	if low.OriginalMessage.SuggestedPost != nil && low.OriginalMessage.SuggestedPost.Accepted {
		t.Fatalf("a failed approval accepted the suggestion")
	}
	if f.balance() != 10 || f.ledgerRows(msg.ID, "escrow") != 0 {
		t.Fatalf("balance low moved stars: balance=%d rows=%d", f.balance(), f.ledgerRows(msg.ID, "escrow"))
	}
	// Still short: the same failure answers again, nothing new is written.
	again := f.approve(msg.ID, 0, now+2)
	if !again.Duplicate || again.State != domain.SuggestedPostStateBalanceLow || again.ServiceMessage.ID != low.ServiceMessage.ID {
		t.Fatalf("repeated short approval=%+v", again)
	}
	// After a top-up the admin approves again and the post goes out.
	f.credit(25, domain.StarsReasonTopup)
	ok := f.approve(msg.ID, 0, now+3)
	if ok.Duplicate || ok.State != domain.SuggestedPostStatePublished || ok.Published == nil || f.balance() != 5 {
		t.Fatalf("approval after top-up=%+v balance=%d", ok, f.balance())
	}
	if !ok.Published.Message.Post || ok.Published.Message.SuggestedPost == nil || !ok.Published.Message.SuggestedPost.Accepted {
		t.Fatalf("published post lost its paid marker: %+v", ok.Published.Message.SuggestedPost)
	}

	// A TON price can never be covered on this server.
	ton, err := f.channels.SendMonoforumMessage(f.ctx, domain.SendMonoforumMessageRequest{MonoforumID: f.monoID, SenderUserID: f.subscriber.ID, SavedPeer: f.saved, RandomID: 991, Message: "ton", SuggestedPost: &domain.SuggestedPost{Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceTON, Amount: 10_000_000}}, Date: now + 4})
	if err != nil {
		t.Fatal(err)
	}
	if res := f.approve(ton.Message.ID, 0, now+5); res.State != domain.SuggestedPostStateBalanceLow || res.Published != nil {
		t.Fatalf("TON approval=%+v", res)
	}
}

func TestSuggestedPostEscrowPurchasedOnlyPostgres(t *testing.T) {
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{PaidOnlyBotPayments: true})
	f := newSuggestedMoneyFixture(t, "+1873", 100) // free Stars only
	const now = 1_700_300_000
	msg := f.suggest(30, now)
	if res := f.approve(msg.ID, 0, now+1); res.State != domain.SuggestedPostStateBalanceLow {
		t.Fatalf("free Stars paid a suggested post: %+v", res.State)
	}
	if f.balance() != 100 {
		t.Fatalf("refused approval moved stars: %d", f.balance())
	}
	f.credit(50, domain.StarsReasonCryptoPurchase)
	if res := f.approve(msg.ID, 0, now+2); res.State != domain.SuggestedPostStatePublished {
		t.Fatalf("approval with bought Stars: %s", res.State)
	}
	if got, _ := f.stars.PaidStarsAvailable(f.ctx, f.subscriber.ID); got != 20 {
		t.Fatalf("purchased budget after escrow = %d, want 20", got)
	}
	// The refund gives the purchased budget back.
	published := f.approvedPublishedID(msg.ID)
	f.deleteBroadcast(published, now+100)
	f.lifecycle(now + 101)
	if got, _ := f.stars.PaidStarsAvailable(f.ctx, f.subscriber.ID); got != 50 || f.balance() != 150 {
		t.Fatalf("purchased budget after refund = %d (balance %d), want 50/150", got, f.balance())
	}
}

func (f *suggestedMoneyFixture) approvedPublishedID(msgID int) int {
	f.t.Helper()
	var id int
	if err := f.pool.QueryRow(f.ctx, `SELECT published_message_id FROM suggested_post_approvals WHERE monoforum_id=$1 AND suggestion_message_id=$2`, f.monoID, msgID).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func TestSuggestedPostPayoutAfterAgeWithHoldPostgres(t *testing.T) {
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newSuggestedMoneyFixture(t, "+1874", 100)
	const now = 1_700_400_000
	msg := f.suggest(30, now)
	scheduledAt := now + 3600
	approved := f.approve(msg.ID, scheduledAt, now+1)
	if approved.State != domain.SuggestedPostStateScheduled || approved.Published != nil || f.balance() != 70 {
		t.Fatalf("scheduled approval=%s balance=%d", approved.State, f.balance())
	}
	if res := f.lifecycle(scheduledAt - 1); len(res) != 0 {
		t.Fatalf("published early: %+v", res)
	}
	published := f.lifecycle(scheduledAt)
	if len(published) != 1 || published[0].Published == nil || published[0].State != domain.SuggestedPostStatePublished || published[0].ServiceMessage.ID != 0 {
		t.Fatalf("publication=%+v", published)
	}
	// The age counts from publication, not from approval.
	due := scheduledAt + domain.SuggestedPostAgeMin
	if res := f.lifecycle(due - 1); len(res) != 0 || f.wallet(due-1).Balance != 0 {
		t.Fatalf("paid before the age: %+v", res)
	}
	// Two dispatchers at the due second: one payout.
	var wg sync.WaitGroup
	outs := make([][]domain.ToggleSuggestedPostApprovalResult, 3)
	errs := make([]error, 3)
	for i := range outs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			outs[i], errs[i] = f.channels.ProcessSuggestedPostLifecycle(f.ctx, domain.SuggestedPostLifecycleRequest{Now: due, Limit: 100})
		}(i)
	}
	wg.Wait()
	var paid []domain.ToggleSuggestedPostApprovalResult
	for i := range outs {
		if errs[i] != nil {
			t.Fatalf("dispatcher %d: %v", i, errs[i])
		}
		paid = append(paid, outs[i]...)
	}
	if len(paid) != 1 || paid[0].State != domain.SuggestedPostStateCompleted {
		t.Fatalf("payout results=%+v", paid)
	}
	action := paid[0].ServiceMessage.Action
	if action == nil || action.Type != domain.ChannelActionSuggestedPostSuccess || action.SuggestedPostPrice == nil || action.SuggestedPostPrice.Amount != 25 {
		t.Fatalf("success action=%+v", action)
	}
	if paid[0].ServiceMessage.ReplyTo == nil || paid[0].ServiceMessage.ReplyTo.MessageID != msg.ID || paid[0].ServiceMessage.From.Type != domain.PeerTypeChannel {
		t.Fatalf("success message reply/from=%+v/%+v", paid[0].ServiceMessage.ReplyTo, paid[0].ServiceMessage.From)
	}
	// Running the step again, even bypassing the claim, pays nothing more.
	if _, changed, err := f.channels.processSuggestedPostLifecycleOne(f.ctx, f.monoID, msg.ID, due+5); err != nil || changed {
		t.Fatalf("second run changed=%v err=%v", changed, err)
	}
	if res := f.lifecycle(due + 10); len(res) != 0 {
		t.Fatalf("revisited a completed post: %+v", res)
	}
	if f.ledgerRows(msg.ID, "payout") != 1 || f.ledgerRows(msg.ID, "refund") != 0 || f.balance() != 70 {
		t.Fatalf("payout rows=%d refund rows=%d payer=%d", f.ledgerRows(msg.ID, "payout"), f.ledgerRows(msg.ID, "refund"), f.balance())
	}
	var peerType string
	var peerID int64
	var holdUntil int
	if err := f.pool.QueryRow(f.ctx, `SELECT peer_type,peer_id,hold_until FROM channel_stars_transactions WHERE idempotency_key=$1 AND amount=25 AND reason='suggested_post'`,
		domain.SuggestedPostLedgerKey(f.monoID, msg.ID, "payout")).Scan(&peerType, &peerID, &holdUntil); err != nil {
		t.Fatal(err)
	}
	if peerType != "user" || peerID != f.subscriber.ID || holdUntil != due+21*86400 {
		t.Fatalf("channel row peer=%s/%d hold=%d", peerType, peerID, holdUntil)
	}
	// Pending for the hold, then available.
	if w := f.wallet(due + 1); w.Balance != 25 || w.Pending != 25 || w.Available != 0 {
		t.Fatalf("wallet during hold=%+v", w)
	}
	if w := f.wallet(due + 21*86400); w.Balance != 25 || w.Pending != 0 || w.Available != 25 {
		t.Fatalf("wallet after hold=%+v", w)
	}
	// Deleting the post after the age refunds nothing.
	f.deleteBroadcast(published[0].Published.Message.ID, due+100)
	if res := f.lifecycle(due + 101); len(res) != 0 || f.balance() != 70 || f.wallet(due+101).Balance != 25 {
		t.Fatalf("late delete res=%+v payer=%d", res, f.balance())
	}
}

func TestSuggestedPostRefundBeforeAgePostgres(t *testing.T) {
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newSuggestedMoneyFixture(t, "+1875", 100)
	const now = 1_700_500_000

	// An earlier post was paid out and is still pending in the channel wallet.
	earlier := f.suggest(40, now)
	f.approve(earlier.ID, 0, now+1)
	f.lifecycle(now + 1 + domain.SuggestedPostAgeMin)
	if w := f.wallet(now + 2 + domain.SuggestedPostAgeMin); w.Pending != 34 || f.balance() != 60 {
		t.Fatalf("earlier payout wallet=%+v payer=%d", w, f.balance())
	}

	// The next post is deleted by an admin before its age: exact refund, the
	// channel's pending earnings stay as they are.
	start := now + 2*domain.SuggestedPostAgeMin
	msg := f.suggest(30, start)
	approved := f.approve(msg.ID, 0, start+1)
	if approved.State != domain.SuggestedPostStatePublished || f.balance() != 30 {
		t.Fatalf("approval=%s payer=%d", approved.State, f.balance())
	}
	f.deleteBroadcast(approved.Published.Message.ID, start+100)
	// The deletion wakes the worker long before the settlement date.
	res := f.lifecycle(start + 101)
	if len(res) != 1 || res[0].State != domain.SuggestedPostStateRefunded || res[0].PayerStarsBalance == nil || *res[0].PayerStarsBalance != 60 {
		t.Fatalf("refund=%+v", res)
	}
	action := res[0].ServiceMessage.Action
	if action == nil || action.Type != domain.ChannelActionSuggestedPostRefund || action.SuggestedPostPayerInitiated {
		t.Fatalf("refund action=%+v", action)
	}
	if res[0].ServiceMessage.ReplyTo == nil || res[0].ServiceMessage.ReplyTo.MessageID != msg.ID {
		t.Fatalf("refund must reply to the live suggestion: %+v", res[0].ServiceMessage.ReplyTo)
	}
	if w := f.wallet(start + 102); w.Balance != 34 || w.Pending != 34 {
		t.Fatalf("refund touched the channel wallet: %+v", w)
	}
	if f.balance() != 60 || f.ledgerRows(msg.ID, "refund") != 1 || f.ledgerRows(msg.ID, "payout") != 0 {
		t.Fatalf("payer=%d refund rows=%d payout rows=%d", f.balance(), f.ledgerRows(msg.ID, "refund"), f.ledgerRows(msg.ID, "payout"))
	}
	if again := f.lifecycle(start + domain.SuggestedPostAgeMin + 10); len(again) != 0 || f.balance() != 60 {
		t.Fatalf("refunded post revisited: %+v payer=%d", again, f.balance())
	}
	var refundTitle string
	if err := f.pool.QueryRow(f.ctx, `SELECT title FROM stars_transactions WHERE idempotency_key=$1 AND amount=30`, domain.SuggestedPostLedgerKey(f.monoID, msg.ID, "refund")).Scan(&refundTitle); err != nil || refundTitle != domain.SuggestedPostStarsRefundTitle {
		t.Fatalf("refund row title=%q err=%v", refundTitle, err)
	}
}

func TestSuggestedPostRefundWhenCancelledBeforePublicationPostgres(t *testing.T) {
	f := newSuggestedMoneyFixture(t, "+1876", 100)
	const now = 1_700_600_000

	// The payer deletes their approved suggestion: payer-initiated refund.
	mine := f.suggest(30, now)
	f.approve(mine.ID, now+3600, now+1)
	f.deleteSuggestionAs(f.subscriber.ID, mine.ID, now+10)
	res := f.lifecycle(now + 11)
	if len(res) != 1 || res[0].State != domain.SuggestedPostStateRefunded || res[0].Published != nil {
		t.Fatalf("payer cancel=%+v", res)
	}
	if a := res[0].ServiceMessage.Action; a == nil || a.Type != domain.ChannelActionSuggestedPostRefund || !a.SuggestedPostPayerInitiated || res[0].ServiceMessage.ReplyTo != nil {
		t.Fatalf("payer cancel action=%+v reply=%+v", a, res[0].ServiceMessage.ReplyTo)
	}
	if f.balance() != 100 {
		t.Fatalf("payer cancel balance=%d", f.balance())
	}
	// Removed by someone else (moderation): not payer-initiated.
	other := f.suggest(20, now+20)
	f.approve(other.ID, now+3600, now+21)
	if _, err := f.channels.ModerationDeleteChannelMessages(f.ctx, f.monoID, []int{other.ID}, now+30); err != nil {
		t.Fatal(err)
	}
	res = f.lifecycle(now + 31)
	if len(res) != 1 || res[0].ServiceMessage.Action == nil || res[0].ServiceMessage.Action.SuggestedPostPayerInitiated || f.balance() != 100 {
		t.Fatalf("moderation cancel=%+v balance=%d", res, f.balance())
	}
	// Nothing is published at the old schedule date.
	if res := f.lifecycle(now + 3600); len(res) != 0 {
		t.Fatalf("cancelled post published: %+v", res)
	}
}

// Rows approved before escrow existed (escrow_stars=0) never move Stars.
func TestSuggestedPostLegacyApprovalMovesNoStarsPostgres(t *testing.T) {
	f := newSuggestedMoneyFixture(t, "+1877", 100)
	const now = 1_700_700_000
	msg := f.suggest(30, now)
	f.approve(msg.ID, now+3600, now+1)
	// Simulate a pre-migration approval: no reservation was ever taken.
	if _, err := f.pool.Exec(f.ctx, `UPDATE suggested_post_approvals SET escrow_stars=0 WHERE monoforum_id=$1 AND suggestion_message_id=$2`, f.monoID, msg.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE stars_balances SET balance=100 WHERE user_id=$1`, f.subscriber.ID); err != nil {
		t.Fatal(err)
	}
	res := f.lifecycle(now + 3600)
	if len(res) != 1 || res[0].State != domain.SuggestedPostStateCompleted {
		t.Fatalf("legacy publication=%+v", res)
	}
	if f.balance() != 100 || f.wallet(now+3601).Balance != 0 || f.ledgerRows(msg.ID, "payout") != 0 {
		t.Fatalf("legacy row moved stars: payer=%d", f.balance())
	}
}
