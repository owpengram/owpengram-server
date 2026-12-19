package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave4-business: connected business bots on Postgres.

func TestBusinessBotConnectionStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner := createTestUser(t, ctx, users, "+1897"+suffix+"01", "BizOwner", "")
	bot := createTestUser(t, ctx, users, "+1897"+suffix+"02", "BizBot", "")
	bot2 := createTestUser(t, ctx, users, "+1897"+suffix+"03", "BizBot2", "")
	customer := createTestUser(t, ctx, users, "+1897"+suffix+"04", "BizCustomer", "")
	registerTestBot(t, ctx, pool, bot.ID, owner.ID)
	registerTestBot(t, ctx, pool, bot2.ID, owner.ID)
	store := NewPasswordStore(pool)
	now := int(time.Now().Unix())

	conn, err := store.UpsertBusinessBotConnection(ctx, domain.BusinessBotConnection{
		OwnerUserID: owner.ID, BotUserID: bot.ID, Enabled: true, Date: now, UpdatedAt: now,
		Rights: domain.BusinessBotRights{Reply: true, TransferStars: true},
	})
	if err != nil || conn.ID == "" || !conn.Enabled {
		t.Fatalf("upsert = %+v, %v", conn, err)
	}
	// An update keeps the id and the first date.
	again, err := store.UpsertBusinessBotConnection(ctx, domain.BusinessBotConnection{
		OwnerUserID: owner.ID, BotUserID: bot.ID, Enabled: true, Date: now + 50, UpdatedAt: now + 50,
		Rights: domain.BusinessBotRights{Reply: true},
	})
	if err != nil || again.ID != conn.ID || again.Date != now || again.Rights.TransferStars {
		t.Fatalf("second upsert = %+v, %v (first %+v)", again, err, conn)
	}
	got, found, err := store.GetBusinessBotConnection(ctx, conn.ID)
	if err != nil || !found || got.OwnerUserID != owner.ID || got.BotUserID != bot.ID || !got.Rights.Reply {
		t.Fatalf("get = %+v, %v, %v", got, found, err)
	}
	if _, found, err := store.GetBusinessBotConnection(ctx, "bc-missing-"+suffix); err != nil || found {
		t.Fatalf("missing = %v, %v", found, err)
	}
	other, err := store.UpsertBusinessBotConnection(ctx, domain.BusinessBotConnection{
		OwnerUserID: owner.ID, BotUserID: bot2.ID, Enabled: true, Date: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := store.DisableBusinessBotConnections(ctx, owner.ID, bot2.ID, now+60)
	if err != nil || len(disabled) != 1 || disabled[0].ID != conn.ID || disabled[0].Enabled {
		t.Fatalf("disable = %+v, %v", disabled, err)
	}
	if byPair, found, err := store.GetBusinessBotConnectionByPair(ctx, owner.ID, bot2.ID); err != nil || !found || byPair.ID != other.ID || !byPair.Enabled {
		t.Fatalf("by pair = %+v, %v, %v", byPair, found, err)
	}

	// Messages: the sent-by-bot mark survives a later record without it.
	msgs := []domain.BusinessBotMessage{
		{OwnerUserID: owner.ID, MessageID: 11, PeerUserID: customer.ID, BotUserID: bot.ID, ConnectionID: conn.ID, Outgoing: true, SentByBot: true, Date: now},
		{OwnerUserID: owner.ID, MessageID: 12, PeerUserID: customer.ID, BotUserID: bot.ID, ConnectionID: conn.ID, Date: now},
	}
	if err := store.RecordBusinessBotMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	msgs[0].SentByBot = false
	if err := store.RecordBusinessBotMessages(ctx, msgs[:1]); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListBusinessBotMessages(ctx, owner.ID, []int{11, 12, 13})
	if err != nil || len(listed) != 2 {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	for _, m := range listed {
		if m.MessageID == 11 && !m.SentByBot {
			t.Fatalf("sent_by_bot lost: %+v", m)
		}
	}
	// A received message is never recorded as sent by the bot.
	if err := store.RecordBusinessBotMessages(ctx, []domain.BusinessBotMessage{{OwnerUserID: owner.ID, MessageID: 14, PeerUserID: customer.ID, BotUserID: bot.ID, ConnectionID: conn.ID, SentByBot: true, Date: now}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.ListBusinessBotMessages(ctx, owner.ID, []int{14}); len(got) != 1 || got[0].SentByBot {
		t.Fatalf("incoming message = %+v", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO business_bot_messages (owner_user_id, message_id, peer_user_id, bot_user_id, connection_id, outgoing, sent_by_bot, date) VALUES ($1, 15, $2, $3, $4, false, true, $5)`, owner.ID, customer.ID, bot.ID, conn.ID, now); err == nil {
		t.Fatal("the table accepted an incoming message sent by the bot")
	}
	if err := store.DeleteBusinessBotMessages(ctx, owner.ID, []int{11}); err != nil {
		t.Fatal(err)
	}
	if listed, _ := store.ListBusinessBotMessages(ctx, owner.ID, []int{11, 12}); len(listed) != 1 || listed[0].MessageID != 12 {
		t.Fatalf("after delete = %+v", listed)
	}

	// Stories.
	if err := store.RecordBusinessBotStory(ctx, domain.BusinessBotStory{OwnerUserID: owner.ID, StoryID: 3, BotUserID: bot.ID, ConnectionID: conn.ID, Date: now}); err != nil {
		t.Fatal(err)
	}
	if story, found, err := store.GetBusinessBotStory(ctx, owner.ID, 3); err != nil || !found || story.BotUserID != bot.ID {
		t.Fatalf("story = %+v, %v, %v", story, found, err)
	}
	if err := store.DeleteBusinessBotStory(ctx, owner.ID, 3); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.GetBusinessBotStory(ctx, owner.ID, 3); found {
		t.Fatal("story still recorded")
	}
}

// The migration adds the four business kinds to bot_api_updates and keeps
// the kinds that were there.
func TestBusinessBotAPIUpdateKindsPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner := createTestUser(t, ctx, users, "+1898"+suffix+"01", "KindOwner", "")
	bot := createTestUser(t, ctx, users, "+1898"+suffix+"02", "KindBot", "")
	registerTestBot(t, ctx, pool, bot.ID, owner.ID)
	updates := NewBotAPIUpdateStore(pool)
	now := int(time.Now().Unix())
	chat := domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID + 1}
	base := domain.BotAPIBusinessEvent{ConnectionID: "bc" + suffix, OwnerUserID: owner.ID, BotUserID: bot.ID}
	events := map[domain.BotAPIUpdateKind]domain.BotAPIEvent{
		domain.BotAPIUpdateBusinessConnection:      {ActorUserID: owner.ID},
		domain.BotAPIUpdateBusinessMessage:         {Chat: chat},
		domain.BotAPIUpdateEditedBusinessMessage:   {Chat: chat},
		domain.BotAPIUpdateDeletedBusinessMessages: {Chat: chat},
	}
	for kind, event := range events {
		b := base
		b.MessageID = 5
		if kind == domain.BotAPIUpdateDeletedBusinessMessages {
			b.MessageIDs = []int{5, 6}
		}
		event.Business = &b
		event.Key = fmt.Sprintf("business-test:%s:%s", suffix, kind)
		event.Date = now
		if _, created, err := updates.EnqueueBotAPIUpdate(ctx, domain.EnqueueBotAPIUpdateRequest{BotUserID: bot.ID, Kind: kind, Date: now, Event: &event}); err != nil || !created {
			t.Fatalf("enqueue %s: created=%v err=%v", kind, created, err)
		}
	}
	list, err := updates.ListBotAPIUpdates(ctx, bot.ID, 1, 100)
	if err != nil || len(list) != len(events) {
		t.Fatalf("list = %d, %v", len(list), err)
	}
	for _, item := range list {
		if item.Event == nil || item.Event.Business == nil || item.Event.Business.ConnectionID != base.ConnectionID {
			t.Fatalf("round trip lost the business payload: %+v", item)
		}
	}
	// Earlier kinds are still listed when the check is an explicit list.
	var def string
	if err := pool.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname='bot_api_updates_kind_check'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if containsString(def, "event_payload") {
		// The generic form (any event kind with a payload) needs no list.
		return
	}
	for _, kind := range []string{"message", "callback_query", "purchased_paid_media", "business_connection", "deleted_business_messages"} {
		if !containsString(def, "'"+kind+"'") {
			t.Fatalf("kind check lacks %s: %s", kind, def)
		}
	}
}

func containsString(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

type businessStarsFixture struct {
	ctx   context.Context
	stars *StarsStore
	life  *StarGiftLifecycleStore
	owner domain.User
	bot   domain.User
	now   int
}

func newBusinessStarsFixture(t *testing.T, grant int64) businessStarsFixture {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner := createTestUser(t, ctx, users, "+1899"+suffix+"01", "StarsOwner", "")
	bot := createTestUser(t, ctx, users, "+1899"+suffix+"02", "StarsBot", "")
	registerTestBot(t, ctx, pool, bot.ID, owner.ID)
	stars := NewStarsStore(pool)
	if _, _, err := stars.EnsureGrant(ctx, owner.ID, grant, 1700000000); err != nil {
		t.Fatal(err)
	}
	return businessStarsFixture{ctx: ctx, stars: stars, life: NewStarGiftLifecycleStore(pool, NewMessageStore(pool), 1_000_000),
		owner: owner, bot: bot, now: int(time.Now().Unix())}
}

func (f businessStarsFixture) transfer(key string, amount int64) (domain.BusinessStarsTransferResult, error) {
	return f.life.TransferBusinessStars(f.ctx, domain.BusinessStarsTransfer{
		OwnerUserID: f.owner.ID, BotUserID: f.bot.ID, Amount: amount, Key: key, Date: f.now,
	})
}

func (f businessStarsFixture) ownerBalance(t *testing.T) int64 {
	t.Helper()
	b, err := f.stars.GetBalance(f.ctx, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	return b.Balance
}

// A transfer is one ledger entry on each side; the same key twice moves the
// Stars once, and the bot's side is held as pending earnings.
func TestBusinessStarsTransferDoubleSubmitAndHoldPostgres(t *testing.T) {
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newBusinessStarsFixture(t, 500)
	key := "transfer-" + randomSuffix(t)
	res, err := f.transfer(key, 120)
	if err != nil || res.Duplicate || res.OwnerBalance != 380 || res.BotBalance != 120 {
		t.Fatalf("transfer = %+v, %v", res, err)
	}
	replay, err := f.transfer(key, 120)
	if err != nil || !replay.Duplicate || replay.OwnerBalance != 380 || replay.BotBalance != 120 {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	if got := f.ownerBalance(t); got != 380 {
		t.Fatalf("owner balance = %d, want 380 (one debit)", got)
	}
	st, err := f.life.BotStarsWalletStatus(f.ctx, f.bot.ID, f.now)
	if err != nil || st.Balance != 120 || st.Pending != 120 || st.Available != 0 {
		t.Fatalf("bot wallet = %+v, %v; want 120 pending", st, err)
	}
	later, err := f.life.BotStarsWalletStatus(f.ctx, f.bot.ID, f.now+22*86400)
	if err != nil || later.Available != 120 || later.Pending != 0 {
		t.Fatalf("after hold = %+v, %v", later, err)
	}
	// One row per side, keyed.
	var userRows, botRows int
	if err := f.life.db.QueryRow(f.ctx, `SELECT count(*) FROM stars_transactions WHERE user_id=$1 AND reason=$2`, f.owner.ID, domain.StarsReasonBusinessTransfer).Scan(&userRows); err != nil {
		t.Fatal(err)
	}
	if err := f.life.db.QueryRow(f.ctx, `SELECT count(*) FROM bot_stars_transactions WHERE bot_user_id=$1 AND reason=$2`, f.bot.ID, domain.StarsReasonBusinessTransfer).Scan(&botRows); err != nil {
		t.Fatal(err)
	}
	if userRows != 1 || botRows != 1 {
		t.Fatalf("ledger rows user=%d bot=%d, want 1/1", userRows, botRows)
	}
	// Too much is refused without moving anything.
	if _, err := f.transfer("too-much-"+randomSuffix(t), 381); !errors.Is(err, domain.ErrStarsInsufficient) {
		t.Fatalf("overdraft = %v, want ErrStarsInsufficient", err)
	}
	if got := f.ownerBalance(t); got != 380 {
		t.Fatalf("owner balance after refused transfer = %d", got)
	}
}

// Concurrent transfers cannot spend the same Stars twice, and the same key
// submitted concurrently debits once.
func TestBusinessStarsTransferRacePostgres(t *testing.T) {
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{EarningsHoldDays: 21})
	f := newBusinessStarsFixture(t, 100)
	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.transfer(fmt.Sprintf("race-%d-%s", i, randomSuffix(t)), 30)
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, domain.ErrStarsInsufficient) {
			t.Fatalf("race error = %v", err)
		}
	}
	if ok != 3 || f.ownerBalance(t) != 10 {
		t.Fatalf("race: %d transfers succeeded, owner balance %d; want 3 and 10", ok, f.ownerBalance(t))
	}
	// Same key, concurrently.
	key := "same-" + randomSuffix(t)
	results := make([]domain.BusinessStarsTransferResult, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = f.transfer(key, 10)
		}(i)
	}
	wg.Wait()
	fresh := 0
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("same-key transfer %d: %v", i, errs[i])
		}
		if !results[i].Duplicate {
			fresh++
		}
	}
	if fresh != 1 || f.ownerBalance(t) != 0 {
		t.Fatalf("same key moved %d times, owner balance %d", fresh, f.ownerBalance(t))
	}
}

// With the purchased-only switch on, only bought Stars can be moved to the
// bot, and the budget is shared with other bot payments.
func TestBusinessStarsTransferPurchasedOnlyPostgres(t *testing.T) {
	withStarsMoneyPolicy(t, domain.StarsMoneyPolicy{PaidOnlyBotPayments: true, EarningsHoldDays: 21})
	f := newBusinessStarsFixture(t, 1000)
	_, err := f.transfer("free-"+randomSuffix(t), 50)
	var paidOnly *domain.StarsPaidOnlyError
	if !errors.As(err, &paidOnly) || paidOnly.Purchased != 0 {
		t.Fatalf("granted-stars transfer = %v, want StarsPaidOnlyError", err)
	}
	if got := f.ownerBalance(t); got != 1000 {
		t.Fatalf("owner balance = %d", got)
	}
	if _, err := f.stars.Credit(f.ctx, f.owner.ID, 80, domain.StarsReasonCryptoPurchase, domain.Peer{}, f.now, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.transfer("bought-"+randomSuffix(t), 50); err != nil {
		t.Fatalf("bought-stars transfer: %v", err)
	}
	if got, _ := f.stars.PaidStarsAvailable(f.ctx, f.owner.ID); got != 30 {
		t.Fatalf("purchased budget = %d, want 30", got)
	}
	if _, err := f.transfer("over-"+randomSuffix(t), 31); !errors.Is(err, domain.ErrStarsPaidOnly) {
		t.Fatalf("over the purchased budget = %v, want ErrStarsPaidOnly", err)
	}
}

// convertGiftToStars for a business account is payments.convertStarGift as
// the owner: the gift leaves, the conversion value lands on the owner's
// balance, once.
func TestBusinessGiftConversionPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	now := int(time.Now().Unix())
	users := NewUserStore(pool)
	buyer := createTestUser(t, ctx, users, "+1890"+suffix+"01", "GiftBuyer", "")
	owner := createTestUser(t, ctx, users, "+1890"+suffix+"02", "GiftOwner", "")
	stars := NewStarsStore(pool)
	if _, _, err := stars.EnsureGrant(ctx, buyer.ID, 1000, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := stars.EnsureGrant(ctx, owner.ID, 0, now); err != nil {
		t.Fatal(err)
	}
	gifts := NewStarGiftStore(pool)
	docID := time.Now().UnixNano() & 0x7ffffffffffff000
	entry, err := gifts.CreateCatalogRevision(ctx, domain.StarGiftCatalogWrite{
		Title: "Business Gift " + suffix, Stars: 50, ConvertStars: 35, Enabled: true,
		Document: botWalletTestGiftDocument(docID, "biz.tgs"), Blob: botWalletTestGiftBlob(docID, "biz"),
		Animation: botWalletTestGiftAnimation("biz.tgs"), Actor: "integration", CommandID: "biz-catalog-" + suffix,
	})
	if err != nil {
		t.Fatal(err)
	}
	lifecycle := NewStarGiftLifecycleStore(pool, NewMessageStore(pool), 1_000_000)
	purchased, err := lifecycle.PurchaseStarGift(ctx, issueLifecyclePurchaseForm(t, ctx, lifecycle, domain.StarGiftPurchaseRequest{
		BuyerUserID: buyer.ID, To: domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}, GiftID: entry.Gift.ID,
		CommandKey: "biz-gift-" + suffix, Date: now,
	}))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := stars.GetBalance(ctx, owner.ID)
	ref := domain.SavedStarGiftRef{Owner: purchased.Saved.Owner, MsgID: purchased.Saved.MsgID}
	if _, err := lifecycle.ConvertStarGift(ctx, domain.StarGiftConvertRequest{ActorUserID: owner.ID, Ref: ref, Date: now}); err != nil {
		t.Fatalf("convert: %v", err)
	}
	if _, err := lifecycle.ConvertStarGift(ctx, domain.StarGiftConvertRequest{ActorUserID: owner.ID, Ref: ref, Date: now}); err == nil {
		t.Fatal("converted twice")
	}
	after, _ := stars.GetBalance(ctx, owner.ID)
	if after.Balance-before.Balance != 35 {
		t.Fatalf("owner balance %d -> %d, want +35", before.Balance, after.Balance)
	}
}
