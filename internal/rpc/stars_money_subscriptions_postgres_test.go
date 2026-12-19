package rpc

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appchannels "telesrv/internal/app/channels"
	appmessages "telesrv/internal/app/messages"
	appstars "telesrv/internal/app/stars"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// wave3-money phase 2: Stars subscriptions end to end on Postgres.

func (f *moneyPgFixture) db(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, ok := f.pool.(*pgxpool.Pool)
	if !ok {
		t.Fatalf("fixture pool is %T", f.pool)
	}
	return pool
}

func (f *moneyPgFixture) makeDue(t *testing.T, subID int64) {
	t.Helper()
	if _, err := f.db(t).Exec(context.Background(), `UPDATE stars_subscriptions SET until_date=$2 WHERE id=$1`, subID, time.Now().Unix()-60); err != nil {
		t.Fatal(err)
	}
}

func (f *moneyPgFixture) onlySubscription(t *testing.T, userID int64) (*tg.PaymentsStarsStatus, tg.StarsSubscription) {
	t.Helper()
	res, err := f.dispatch(t, userID, &tg.PaymentsGetStarsSubscriptionsRequest{Peer: &tg.InputPeerSelf{}})
	if err != nil {
		t.Fatalf("getStarsSubscriptions: %v", err)
	}
	status, ok := res.(*tg.PaymentsStarsStatus)
	if !ok {
		t.Fatalf("status = %T", res)
	}
	subs, _ := status.GetSubscriptions()
	if len(subs) != 1 {
		t.Fatalf("subscriptions = %+v", subs)
	}
	return status, subs[0]
}

func TestStarsBotSubscriptionFlowPostgres(t *testing.T) {
	f := newMoneyPgFixture(t)
	ctx := context.Background()
	link, err := f.r.BotAPICreateInvoiceLink(ctx, f.bot.ID, domain.BotInvoiceLink{Title: "Club", Payload: "club-1", Amount: 30,
		SubscriptionPeriod: domain.StarsSubscriptionPeriod})
	if err != nil {
		t.Fatalf("subscription link: %v", err)
	}
	if _, err := f.r.BotAPICreateInvoiceLink(ctx, f.bot.ID, domain.BotInvoiceLink{Title: "Too much", Amount: domain.StarsSubscriptionMaxAmount + 1,
		SubscriptionPeriod: domain.StarsSubscriptionPeriod}); err == nil {
		t.Fatalf("subscription above the limit accepted")
	}
	invoice := &tg.InputInvoiceSlug{Slug: strings.TrimPrefix(link, "https://owpen.test/$")}
	got, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice})
	if err != nil {
		t.Fatalf("getPaymentForm: %v", err)
	}
	form := got.(*tg.PaymentsPaymentFormStars)
	if p, ok := form.Invoice.GetSubscriptionPeriod(); !ok || p != domain.StarsSubscriptionPeriod {
		t.Fatalf("form period = %d %v", p, ok)
	}
	stop := make(chan struct{})
	go f.approvePreCheckouts(stop)
	defer close(stop)
	before, _ := f.stars.GetBalance(ctx, f.buyer.ID)
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: form.FormID, Invoice: invoice}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	// A second subscription on the same link while subscribed is refused.
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice}); err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_ALREADY_ACTIVE") {
		t.Fatalf("second form = %v", err)
	}
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: form.FormID + 1, Invoice: invoice}); err == nil {
		t.Fatalf("unknown form accepted")
	}

	self := &tg.InputPeerSelf{}
	status, sub := f.onlySubscription(t, f.buyer.ID)
	if sub.Pricing.Amount != 30 || sub.Pricing.Period != domain.StarsSubscriptionPeriod || sub.Canceled || len(status.Users) == 0 {
		t.Fatalf("subscription = %+v users=%d", sub, len(status.Users))
	}
	if slug, _ := sub.GetInvoiceSlug(); slug != invoice.Slug {
		t.Fatalf("subscription slug = %q", slug)
	}
	subID, _ := domain.ParseStarsSubscriptionID(sub.ID)

	// Renewal: a pass renews once; a second pass right after does nothing.
	f.makeDue(t, subID)
	if renewed, ended := f.r.RenewDueStarsSubscriptions(ctx); renewed != 1 || ended != 0 {
		t.Fatalf("renewal pass = %d/%d", renewed, ended)
	}
	if renewed, ended := f.r.RenewDueStarsSubscriptions(ctx); renewed != 0 || ended != 0 {
		t.Fatalf("second pass = %d/%d", renewed, ended)
	}
	after, _ := f.stars.GetBalance(ctx, f.buyer.ID)
	if after.Balance != before.Balance-60 {
		t.Fatalf("balance %d -> %d, want two periods", before.Balance, after.Balance)
	}
	hist, err := f.dispatch(t, f.buyer.ID, func() *tg.PaymentsGetStarsTransactionsRequest {
		req := &tg.PaymentsGetStarsTransactionsRequest{Peer: self, Offset: ""}
		req.SetSubscriptionID(sub.ID)
		return req
	}())
	if err != nil {
		t.Fatalf("subscription history: %v", err)
	}
	if items, _ := hist.(*tg.PaymentsStarsStatus).GetHistory(); len(items) != 2 {
		t.Fatalf("history = %d entries", len(items))
	} else if p, ok := items[0].GetSubscriptionPeriod(); !ok || p != domain.StarsSubscriptionPeriod {
		t.Fatalf("history entry period = %d %v", p, ok)
	}
	// The renewal reached the bot as a recurring successful_payment.
	var recurring int
	if err := f.db(t).QueryRow(ctx, `SELECT count(*) FROM stars_charges WHERE subscription_id=$1 AND recurring_used`, subID).Scan(&recurring); err != nil || recurring != 1 {
		t.Fatalf("recurring charges = %d %v", recurring, err)
	}

	// The user cancels and re-enables; a foreign user cannot touch it.
	change := func(userID int64, canceled bool) error {
		req := &tg.PaymentsChangeStarsSubscriptionRequest{Peer: self, SubscriptionID: sub.ID}
		req.SetCanceled(canceled)
		_, err := f.dispatch(t, userID, req)
		return err
	}
	if err := change(f.bot.ID, true); err == nil {
		t.Fatalf("foreign user changed the subscription")
	}
	if err := change(f.buyer.ID, true); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, sub = f.onlySubscription(t, f.buyer.ID); !sub.Canceled {
		t.Fatalf("not canceled: %+v", sub)
	}
	if err := change(f.buyer.ID, false); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	// The bot cancels by a charge id; the user can no longer re-enable.
	var chargeID string
	if err := f.db(t).QueryRow(ctx, `SELECT charge_id FROM stars_charges WHERE subscription_id=$1 ORDER BY id LIMIT 1`, subID).Scan(&chargeID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.BotAPIEditUserStarSubscription(ctx, f.bot.ID, f.bot.ID, chargeID, true); err == nil {
		t.Fatalf("bot edited with the wrong user")
	}
	if ok, err := f.r.BotAPIEditUserStarSubscription(ctx, f.bot.ID, f.buyer.ID, chargeID, true); err != nil || !ok {
		t.Fatalf("editUserStarSubscription = %v %v", ok, err)
	}
	if err := change(f.buyer.ID, false); err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_BOT_CANCELED") {
		t.Fatalf("re-enable after bot cancel = %v", err)
	}
	if _, sub = f.onlySubscription(t, f.buyer.ID); !sub.BotCanceled {
		t.Fatalf("not bot-canceled: %+v", sub)
	}
}

type channelSubFixture struct {
	*moneyPgFixture
	channels *appchannels.Service
	owner    domain.User
	channel  domain.Channel
}

func newChannelSubFixture(t *testing.T) *channelSubFixture {
	t.Helper()
	base := newMoneyPgFixture(t)
	pool := base.db(t)
	ctx := context.Background()
	users := postgres.NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 93001 + base.suffix, Phone: fmt.Sprintf("1558%08d", base.suffix), FirstName: "Channel Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	bots := appbots.NewService(users, postgres.NewBotStore(pool), base.msgs)
	channels := appchannels.NewService(postgres.NewChannelStore(pool), appchannels.WithBotProfileResolver(bots))
	created, err := channels.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "Paid Club", Broadcast: true, Date: int(time.Now().Unix())})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	stars := appstars.NewService(postgres.NewStarsStore(pool), appstars.WithStartingGrant(500))
	base.stars = stars
	base.r = New(Config{PublicBaseURL: "https://owpen.test"}, Deps{
		Users:         appusers.NewService(users),
		Bots:          bots,
		Channels:      channels,
		Messages:      appmessages.NewService(base.msgs, postgres.NewDialogStore(pool)),
		Stars:         stars,
		BotAPIUpdates: postgres.NewBotAPIUpdateStore(pool),
		Sessions:      &captureSessions{},
	}, zaptest.NewLogger(t), clock.System)
	return &channelSubFixture{moneyPgFixture: base, channels: channels, owner: owner, channel: created.Channel}
}

func (f *channelSubFixture) inputPeer() *tg.InputPeerChannel {
	return &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
}

func (f *channelSubFixture) isMember(t *testing.T, userID int64) bool {
	t.Helper()
	return f.r.isChannelParticipant(context.Background(), userID, f.channel.ID)
}

func TestStarsChannelSubscriptionFlowPostgres(t *testing.T) {
	f := newChannelSubFixture(t)
	ctx := context.Background()
	export := func(period int, amount int64, requestNeeded bool) (any, error) {
		req := &tg.MessagesExportChatInviteRequest{Peer: f.inputPeer()}
		req.SetSubscriptionPricing(tg.StarsSubscriptionPricing{Period: period, Amount: amount})
		if requestNeeded {
			req.SetRequestNeeded(true)
		}
		return f.dispatch(t, f.owner.ID, req)
	}
	if _, err := export(3600, 20, false); err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_PERIOD_INVALID") {
		t.Fatalf("bad period = %v", err)
	}
	if _, err := export(domain.StarsSubscriptionPeriod, domain.StarsSubscriptionMaxAmount+1, false); err == nil {
		t.Fatalf("price above the limit accepted")
	}
	if _, err := export(domain.StarsSubscriptionPeriod, 20, true); err == nil {
		t.Fatalf("paid link with approval accepted")
	}
	if _, err := f.dispatch(t, f.buyer.ID, func() *tg.MessagesExportChatInviteRequest {
		req := &tg.MessagesExportChatInviteRequest{Peer: f.inputPeer()}
		req.SetSubscriptionPricing(tg.StarsSubscriptionPricing{Period: domain.StarsSubscriptionPeriod, Amount: 20})
		return req
	}()); err == nil {
		t.Fatalf("an outsider created a paid link")
	}
	res, err := export(domain.StarsSubscriptionPeriod, 20, false)
	if err != nil {
		t.Fatalf("export paid link: %v", err)
	}
	exported := res.(*tg.ChatInviteExported)
	if p, ok := exported.GetSubscriptionPricing(); !ok || p.Amount != 20 {
		t.Fatalf("exported pricing = %+v %v", p, ok)
	}
	hash, err := channelInviteHashFromLink(exported.Link)
	if err != nil {
		t.Fatal(err)
	}
	// Approval cannot be switched on later either.
	edit := &tg.MessagesEditExportedChatInviteRequest{Peer: f.inputPeer(), Link: exported.Link}
	edit.SetRequestNeeded(true)
	if _, err := f.dispatch(t, f.owner.ID, edit); err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_REQUEST_NEEDED_INVALID") {
		t.Fatalf("edit to approval = %v", err)
	}

	// The preview carries the price and a form; a plain join is refused.
	check, err := f.dispatch(t, f.buyer.ID, &tg.MessagesCheckChatInviteRequest{Hash: hash})
	if err != nil {
		t.Fatalf("checkChatInvite: %v", err)
	}
	invite, ok := check.(*tg.ChatInvite)
	if !ok {
		t.Fatalf("check = %T", check)
	}
	formID, hasForm := invite.GetSubscriptionFormID()
	if p, _ := invite.GetSubscriptionPricing(); p.Amount != 20 || !hasForm || formID == 0 {
		t.Fatalf("invite preview = %+v", invite)
	}
	if _, err := f.dispatch(t, f.buyer.ID, &tg.MessagesImportChatInviteRequest{Hash: hash}); err == nil || !strings.Contains(err.Error(), "SUBSCRIPTION_PAYMENT_REQUIRED") {
		t.Fatalf("free join = %v", err)
	}
	payForm, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: &tg.InputInvoiceChatInviteSubscription{Hash: hash}})
	if err != nil {
		t.Fatalf("getPaymentForm: %v", err)
	}
	if p, _ := payForm.(*tg.PaymentsPaymentFormStars).Invoice.GetSubscriptionPeriod(); p != domain.StarsSubscriptionPeriod {
		t.Fatalf("form period = %d", p)
	}

	before, _ := f.stars.GetBalance(ctx, f.buyer.ID)
	invoice := &tg.InputInvoiceChatInviteSubscription{Hash: hash}
	paid, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: formID, Invoice: invoice})
	if err != nil {
		t.Fatalf("pay: %v", err)
	}
	assertPaymentResultStarsBalance(t, paid, before.Balance-20) // money-screens
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: formID, Invoice: invoice}); err != nil {
		t.Fatalf("double submit: %v", err)
	}
	after, _ := f.stars.GetBalance(ctx, f.buyer.ID)
	if after.Balance != before.Balance-20 || !f.isMember(t, f.buyer.ID) {
		t.Fatalf("balance %d -> %d member=%v", before.Balance, after.Balance, f.isMember(t, f.buyer.ID))
	}
	st, err := f.gifts.ChannelStarsWalletStatus(ctx, f.channel.ID, int(time.Now().Unix()))
	if err != nil || st.Balance != 20 || st.Pending != 20 {
		t.Fatalf("channel wallet = %+v %v", st, err)
	}
	status, sub := f.onlySubscription(t, f.buyer.ID)
	if h, _ := sub.GetChatInviteHash(); h != hash || len(status.Chats) == 0 || !sub.CanRefulfill {
		t.Fatalf("subscription = %+v chats=%d", sub, len(status.Chats))
	}

	// Leave, then rejoin through the running subscription without paying.
	if _, err := f.channels.LeaveChannel(ctx, f.buyer.ID, f.channel.ID, int(time.Now().Unix())); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsFulfillStarsSubscriptionRequest{Peer: &tg.InputPeerSelf{}, SubscriptionID: sub.ID}); err != nil {
		t.Fatalf("fulfill: %v", err)
	}
	if !f.isMember(t, f.buyer.ID) {
		t.Fatalf("not a member after fulfill")
	}
	if now, _ := f.stars.GetBalance(ctx, f.buyer.ID); now.Balance != after.Balance {
		t.Fatalf("fulfill charged: %d -> %d", after.Balance, now.Balance)
	}

	// Renewal without enough Stars ends the subscription, removes the user
	// and tells them through the service account.
	if _, err := f.stars.Debit(ctx, f.buyer.ID, after.Balance, domain.StarsReasonBotSpend, domain.Peer{}, "drain", ""); err != nil {
		t.Fatalf("drain: %v", err)
	}
	subID, _ := domain.ParseStarsSubscriptionID(sub.ID)
	f.makeDue(t, subID)
	if renewed, ended := f.r.RenewDueStarsSubscriptions(ctx); renewed != 0 || ended != 1 {
		t.Fatalf("renewal pass = %d/%d", renewed, ended)
	}
	if f.isMember(t, f.buyer.ID) {
		t.Fatalf("expired subscriber still in the channel")
	}
	var notices int
	if err := f.db(t).QueryRow(ctx, `SELECT count(*) FROM message_boxes WHERE owner_user_id=$1 AND peer_type='user' AND peer_id=$2 AND body LIKE '%not have enough Stars%'`, f.buyer.ID, domain.OfficialSystemUserID).Scan(&notices); err != nil || notices != 1 {
		t.Fatalf("service notices = %d %v", notices, err)
	}
	if _, sub = f.onlySubscription(t, f.buyer.ID); !sub.MissingBalance || sub.CanRefulfill {
		t.Fatalf("ended subscription = %+v", sub)
	}
	// The old paid form does not let them back in after the period.
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: formID, Invoice: invoice}); err == nil || f.isMember(t, f.buyer.ID) {
		t.Fatalf("replayed form after expiry = %v member=%v", err, f.isMember(t, f.buyer.ID))
	}
	// The owner stays a member however the subscription goes.
	if !f.isMember(t, f.owner.ID) {
		t.Fatalf("owner removed")
	}
}
