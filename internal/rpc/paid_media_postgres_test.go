package rpc

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	appmessages "telesrv/internal/app/messages"
	appgifts "telesrv/internal/app/stargifts"
	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// wave3-paidmedia: buying paid media end to end on Postgres.

type paidMediaPgFixture struct {
	*channelSubFixture
	outsider domain.User
	buyer2   domain.User
}

func newPaidMediaPgFixture(t *testing.T) *paidMediaPgFixture {
	t.Helper()
	base := newChannelSubFixture(t)
	ctx := context.Background()
	users := postgres.NewUserStore(base.db(t))
	outsider, err := users.Create(ctx, domain.User{AccessHash: 94001 + base.suffix, Phone: fmt.Sprintf("1559%08d", base.suffix), FirstName: "Outsider"})
	if err != nil {
		t.Fatalf("create outsider: %v", err)
	}
	buyer2, err := users.Create(ctx, domain.User{AccessHash: 95001 + base.suffix, Phone: fmt.Sprintf("1560%08d", base.suffix), FirstName: "Second Buyer"})
	if err != nil {
		t.Fatalf("create second buyer: %v", err)
	}
	if _, err := base.channels.InviteToChannel(ctx, base.owner.ID, base.channel.ID, []int64{base.buyer.ID, outsider.ID, buyer2.ID}, int(time.Now().Unix())); err != nil {
		t.Fatalf("invite: %v", err)
	}
	// The bot wallet readers (getMyStarBalance, getStarTransactions).
	base.r.deps.Gifts = appgifts.NewService(postgres.NewStarGiftStore(base.db(t)), nil, 2, appgifts.WithLifecycleStore(base.gifts))
	return &paidMediaPgFixture{channelSubFixture: base, outsider: outsider, buyer2: buyer2}
}

func pgPaidMedia(id int64, stars int64, payee domain.Peer, payload string) *domain.MessageMedia {
	return &domain.MessageMedia{Kind: domain.MessageMediaKindPaidMedia, PaidMedia: &domain.MessagePaidMedia{
		ID: id, Stars: stars, PayeeType: payee.Type, PayeeID: payee.ID, Payload: payload,
		Items: []domain.MessageMedia{{Kind: domain.MessageMediaKindPhoto, Photo: &domain.Photo{
			ID: id + 1, AccessHash: 3, DCID: 1, Date: 1, FileReference: []byte("ref"),
			Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 320, H: 240, Size: 100}},
		}}},
	}}
}

// postPaid posts paid media to the channel as its owner.
func (f *paidMediaPgFixture) postPaid(t *testing.T, stars int64) (int, *domain.MessageMedia) {
	t.Helper()
	media := pgPaidMedia(randomNonZeroInt64()&0x7fffffffffff|1, stars, domain.Peer{Type: domain.PeerTypeChannel, ID: f.channel.ID}, "")
	res, err := f.channels.SendMessage(context.Background(), f.owner.ID, domain.SendChannelMessageRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, RandomID: randomNonZeroInt64(), Message: "paid post", Media: media,
	})
	if err != nil {
		t.Fatalf("post paid media: %v", err)
	}
	return res.Message.ID, media
}

func (f *paidMediaPgFixture) channelInvoice(msgID int) *tg.InputInvoiceMessage {
	return &tg.InputInvoiceMessage{Peer: f.inputPeer(), MsgID: msgID}
}

// channelPaidMedia reads a channel message as userID through
// channels.getMessages.
func (f *paidMediaPgFixture) channelPaidMedia(t *testing.T, userID int64, msgID int) *tg.MessageMediaPaidMedia {
	t.Helper()
	got, err := f.dispatch(t, userID, &tg.ChannelsGetMessagesRequest{
		Channel: &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash},
		ID:      []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}},
	})
	if err != nil {
		t.Fatalf("getMessages as %d: %v", userID, err)
	}
	return onlyPaidMedia(t, got)
}

func onlyPaidMedia(t *testing.T, got any) *tg.MessageMediaPaidMedia {
	t.Helper()
	var msgs []tg.MessageClass
	switch v := got.(type) {
	case *tg.MessagesChannelMessages:
		msgs = v.Messages
	case *tg.MessagesMessages:
		msgs = v.Messages
	case *tg.MessagesMessagesSlice:
		msgs = v.Messages
	default:
		t.Fatalf("messages = %T", got)
	}
	for _, m := range msgs {
		if msg, ok := m.(*tg.Message); ok {
			if paid, ok := msg.Media.(*tg.MessageMediaPaidMedia); ok {
				return paid
			}
		}
	}
	t.Fatalf("no paid media in %#v", got)
	return nil
}

func paidMediaIsUnlocked(t *testing.T, paid *tg.MessageMediaPaidMedia) bool {
	t.Helper()
	unlocked := 0
	for _, item := range paid.ExtendedMedia {
		if _, ok := item.(*tg.MessageExtendedMedia); ok {
			unlocked++
		}
	}
	if unlocked != 0 && unlocked != len(paid.ExtendedMedia) {
		t.Fatalf("half-unlocked paid media: %#v", paid.ExtendedMedia)
	}
	return unlocked > 0
}

func (f *paidMediaPgFixture) balance(t *testing.T, userID int64) int64 {
	t.Helper()
	st, err := f.stars.GetBalance(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return st.Balance
}

func (f *paidMediaPgFixture) buy(t *testing.T, userID int64, invoice *tg.InputInvoiceMessage) (any, error) {
	t.Helper()
	form, err := f.dispatch(t, userID, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice})
	if err != nil {
		return nil, err
	}
	stars, ok := form.(*tg.PaymentsPaymentFormStars)
	if !ok {
		t.Fatalf("form = %T", form)
	}
	return f.dispatch(t, userID, &tg.PaymentsSendStarsFormRequest{FormID: stars.FormID, Invoice: invoice})
}

func TestPaidMediaChannelPurchasePostgres(t *testing.T) {
	f := newPaidMediaPgFixture(t)
	ctx := context.Background()
	msgID, _ := f.postPaid(t, 30)
	invoice := f.channelInvoice(msgID)

	// Before buying: only the channel's admins see the media.
	if !paidMediaIsUnlocked(t, f.channelPaidMedia(t, f.owner.ID, msgID)) {
		t.Fatalf("the channel owner does not see the media")
	}
	for _, viewer := range []int64{f.buyer.ID, f.outsider.ID} {
		paid := f.channelPaidMedia(t, viewer, msgID)
		if paidMediaIsUnlocked(t, paid) || paid.StarsAmount != 30 {
			t.Fatalf("viewer %d sees %#v before buying", viewer, paid)
		}
	}
	if _, err := f.dispatch(t, f.owner.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice}); err == nil || !strings.Contains(err.Error(), "INVOICE_ALREADY_PAID") {
		t.Fatalf("owner payment form = %v", err)
	}

	// Buying: one debit, the channel credited as pending, the buyer unlocked.
	before := f.balance(t, f.buyer.ID)
	formRes, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice})
	if err != nil {
		t.Fatalf("getPaymentForm: %v", err)
	}
	form := formRes.(*tg.PaymentsPaymentFormStars)
	if form.Invoice.Currency != "XTR" || len(form.Invoice.Prices) != 1 || form.Invoice.Prices[0].Amount != 30 {
		t.Fatalf("form = %#v", form)
	}
	res, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: form.FormID, Invoice: invoice})
	if err != nil {
		t.Fatalf("sendStarsForm: %v", err)
	}
	result, ok := res.(*tg.PaymentsPaymentResult)
	if !ok {
		t.Fatalf("result = %T", res)
	}
	foundUnlock := false
	for _, u := range result.Updates.(*tg.Updates).Updates {
		if ext, ok := u.(*tg.UpdateMessageExtendedMedia); ok && ext.MsgID == msgID {
			_, foundUnlock = ext.ExtendedMedia[0].(*tg.MessageExtendedMedia)
		}
	}
	if !foundUnlock {
		t.Fatalf("no unlock update in %#v", result.Updates)
	}
	// The same form again: answered, not charged again.
	if _, err := f.dispatch(t, f.buyer.ID, &tg.PaymentsSendStarsFormRequest{FormID: form.FormID, Invoice: invoice}); err != nil {
		t.Fatalf("resubmit: %v", err)
	}
	// A new form for media already bought is refused.
	if _, err := f.buy(t, f.buyer.ID, invoice); err == nil || !strings.Contains(err.Error(), "INVOICE_ALREADY_PAID") {
		t.Fatalf("second purchase = %v", err)
	}
	if after := f.balance(t, f.buyer.ID); after != before-30 {
		t.Fatalf("balance %d -> %d, want -30 once", before, after)
	}
	st, err := f.gifts.ChannelStarsWalletStatus(ctx, f.channel.ID, int(time.Now().Unix()))
	if err != nil || st.Balance != 30 || st.Pending != 30 {
		t.Fatalf("channel wallet = %+v %v", st, err)
	}

	// After buying: the buyer sees it everywhere, the outsider nowhere.
	if !paidMediaIsUnlocked(t, f.channelPaidMedia(t, f.buyer.ID, msgID)) {
		t.Fatalf("buyer does not see the media in getMessages")
	}
	history := func(userID int64) *tg.MessageMediaPaidMedia {
		got, err := f.dispatch(t, userID, &tg.MessagesGetHistoryRequest{Peer: f.inputPeer(), Limit: 10})
		if err != nil {
			t.Fatalf("history: %v", err)
		}
		return onlyPaidMedia(t, got)
	}
	search := func(userID int64) *tg.MessageMediaPaidMedia {
		got, err := f.dispatch(t, userID, &tg.MessagesSearchRequest{Peer: f.inputPeer(), Q: "paid", Filter: &tg.InputMessagesFilterEmpty{}, Limit: 10})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		return onlyPaidMedia(t, got)
	}
	if !paidMediaIsUnlocked(t, history(f.buyer.ID)) || !paidMediaIsUnlocked(t, search(f.buyer.ID)) {
		t.Fatalf("buyer does not see the media in history/search")
	}
	if paidMediaIsUnlocked(t, f.channelPaidMedia(t, f.outsider.ID, msgID)) || paidMediaIsUnlocked(t, history(f.outsider.ID)) || paidMediaIsUnlocked(t, search(f.outsider.ID)) {
		t.Fatalf("a non-buyer sees the media")
	}
	extended := func(userID int64) int {
		got, err := f.dispatch(t, userID, &tg.MessagesGetExtendedMediaRequest{Peer: f.inputPeer(), ID: []int{msgID}})
		if err != nil {
			t.Fatalf("getExtendedMedia: %v", err)
		}
		return len(got.(*tg.Updates).Updates)
	}
	if extended(f.buyer.ID) != 1 || extended(f.outsider.ID) != 0 {
		t.Fatalf("getExtendedMedia buyer=%d outsider=%d", extended(f.buyer.ID), extended(f.outsider.ID))
	}

	// A forward keeps the media locked for whoever did not buy it.
	fwd, err := f.dispatch(t, f.buyer.ID, &tg.MessagesForwardMessagesRequest{
		FromPeer: f.inputPeer(), ID: []int{msgID}, RandomID: []int64{randomNonZeroInt64()},
		ToPeer: &tg.InputPeerUser{UserID: f.outsider.ID, AccessHash: f.outsider.AccessHash},
	})
	if err != nil {
		t.Fatalf("forward: %v", err)
	}
	_ = fwd
	got, err := f.dispatch(t, f.outsider.ID, &tg.MessagesGetHistoryRequest{Peer: &tg.InputPeerUser{UserID: f.buyer.ID, AccessHash: f.buyer.AccessHash}, Limit: 10})
	if err != nil {
		t.Fatalf("outsider history: %v", err)
	}
	if paidMediaIsUnlocked(t, onlyPaidMedia(t, got)) {
		t.Fatalf("a forward unlocked the media for a non-buyer")
	}
	got, err = f.dispatch(t, f.buyer.ID, &tg.MessagesGetHistoryRequest{Peer: &tg.InputPeerUser{UserID: f.outsider.ID, AccessHash: f.outsider.AccessHash}, Limit: 10})
	if err != nil {
		t.Fatalf("buyer history: %v", err)
	}
	if !paidMediaIsUnlocked(t, onlyPaidMedia(t, got)) {
		t.Fatalf("the buyer's own forward is locked")
	}
	// As in Telegram, the outsider may buy the forwarded copy; the Stars go to
	// the channel and every copy unlocks for the outsider.
	got, err = f.dispatch(t, f.outsider.ID, &tg.MessagesGetHistoryRequest{Peer: &tg.InputPeerUser{UserID: f.buyer.ID, AccessHash: f.buyer.AccessHash}, Limit: 10})
	if err != nil {
		t.Fatalf("outsider history: %v", err)
	}
	fwdInvoice := &tg.InputInvoiceMessage{Peer: &tg.InputPeerUser{UserID: f.buyer.ID, AccessHash: f.buyer.AccessHash}, MsgID: onlyMsgID(t, got)}
	outsiderBefore := f.balance(t, f.outsider.ID)
	if _, err := f.buy(t, f.outsider.ID, fwdInvoice); err != nil {
		t.Fatalf("buy forwarded copy: %v", err)
	}
	if after := f.balance(t, f.outsider.ID); after != outsiderBefore-30 {
		t.Fatalf("outsider balance %d -> %d, want -30", outsiderBefore, after)
	}
	if st, err := f.gifts.ChannelStarsWalletStatus(ctx, f.channel.ID, int(time.Now().Unix())); err != nil || st.Balance != 60 {
		t.Fatalf("channel wallet after forwarded sale = %+v %v", st, err)
	}
	if !paidMediaIsUnlocked(t, f.channelPaidMedia(t, f.outsider.ID, msgID)) {
		t.Fatalf("buying a forwarded copy did not unlock the post")
	}
	if _, err := f.buy(t, f.outsider.ID, invoice); err == nil || !strings.Contains(err.Error(), "INVOICE_ALREADY_PAID") {
		t.Fatalf("buying the original after the copy = %v", err)
	}
	// A message id from someone else's box is not the outsider's to buy.
	if _, err := f.buy(t, f.buyer2.ID, fwdInvoice); err == nil {
		t.Fatalf("bought through another user's message id")
	}
}

func onlyMsgID(t *testing.T, got any) int {
	t.Helper()
	switch v := got.(type) {
	case *tg.MessagesMessages:
		for _, m := range v.Messages {
			if msg, ok := m.(*tg.Message); ok {
				if _, ok := msg.Media.(*tg.MessageMediaPaidMedia); ok {
					return msg.ID
				}
			}
		}
	case *tg.MessagesMessagesSlice:
		for _, m := range v.Messages {
			if msg, ok := m.(*tg.Message); ok {
				if _, ok := msg.Media.(*tg.MessageMediaPaidMedia); ok {
					return msg.ID
				}
			}
		}
	}
	t.Fatalf("no paid media message")
	return 0
}

func TestPaidMediaConcurrentAndInsufficientPostgres(t *testing.T) {
	f := newPaidMediaPgFixture(t)
	msgID, _ := f.postPaid(t, 40)
	invoice := f.channelInvoice(msgID)
	before := f.balance(t, f.buyer2.ID)

	// Eight forms submitted at once: exactly one purchase.
	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.dispatch(t, f.buyer2.ID, &tg.PaymentsSendStarsFormRequest{FormID: int64(1000 + i), Invoice: invoice})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !strings.Contains(err.Error(), "INVOICE_ALREADY_PAID") {
			t.Fatalf("concurrent purchase error = %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d concurrent purchases succeeded, want 1 (%v)", ok, errs)
	}
	if after := f.balance(t, f.buyer2.ID); after != before-40 {
		t.Fatalf("balance %d -> %d, want -40 once", before, after)
	}

	// Too expensive for the balance: refused, nothing moves, still locked.
	expensive, _ := f.postPaid(t, 10000)
	before = f.balance(t, f.buyer.ID)
	if _, err := f.buy(t, f.buyer.ID, f.channelInvoice(expensive)); err == nil || !strings.Contains(err.Error(), "BALANCE_TOO_LOW") {
		t.Fatalf("over-balance purchase = %v", err)
	}
	if f.balance(t, f.buyer.ID) != before || paidMediaIsUnlocked(t, f.channelPaidMedia(t, f.buyer.ID, expensive)) {
		t.Fatalf("a refused purchase moved Stars or unlocked the media")
	}

	// Purchased-only policy: free Stars can't pay, bought Stars can.
	postgres.SetStarsMoneyPolicy(domain.StarsMoneyPolicy{PaidOnlyBotPayments: true, EarningsHoldDays: 21})
	cheap, _ := f.postPaid(t, 25)
	if _, err := f.buy(t, f.buyer.ID, f.channelInvoice(cheap)); err == nil {
		t.Fatalf("free Stars paid for media under the purchased-only rule")
	}
	if f.balance(t, f.buyer.ID) != before || paidMediaIsUnlocked(t, f.channelPaidMedia(t, f.buyer.ID, cheap)) {
		t.Fatalf("a refused purchase moved Stars or unlocked the media")
	}
	if _, err := postgres.NewStarsStore(f.db(t)).Credit(context.Background(), f.buyer.ID, 30, domain.StarsReasonCryptoPurchase, domain.Peer{}, int(time.Now().Unix()), "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.buy(t, f.buyer.ID, f.channelInvoice(cheap)); err != nil {
		t.Fatalf("bought Stars purchase: %v", err)
	}
	if !paidMediaIsUnlocked(t, f.channelPaidMedia(t, f.buyer.ID, cheap)) {
		t.Fatalf("purchase did not unlock")
	}
}

func TestPaidMediaBotRefundPostgres(t *testing.T) {
	f := newPaidMediaPgFixture(t)
	ctx := context.Background()
	pool := f.db(t)
	msgs := appmessages.NewService(f.msgs, postgres.NewDialogStore(pool))
	bot := domain.Peer{Type: domain.PeerTypeUser, ID: f.bot.ID}
	send := func(payload string) int {
		t.Helper()
		res, err := msgs.SendPrivateText(ctx, f.bot.ID, domain.SendPrivateTextRequest{
			SenderUserID: f.bot.ID, RecipientUserID: f.buyer.ID, RandomID: randomNonZeroInt64(), Message: "photo set",
			Media: pgPaidMedia(randomNonZeroInt64()&0x7fffffffffff|1, 20, bot, payload), Date: int(time.Now().Unix()),
		})
		if err != nil {
			t.Fatalf("bot send: %v", err)
		}
		return res.RecipientMessage.ID
	}
	botPeer := &tg.InputPeerUser{UserID: f.bot.ID, AccessHash: f.bot.AccessHash}
	locked := func(msgID int) bool {
		t.Helper()
		got, err := f.dispatch(t, f.buyer.ID, &tg.MessagesGetMessagesRequest{ID: []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}}})
		if err != nil {
			t.Fatalf("getMessages: %v", err)
		}
		return !paidMediaIsUnlocked(t, onlyPaidMedia(t, got))
	}
	chargeOf := func(msgID int) string {
		t.Helper()
		before := f.balance(t, f.buyer.ID)
		if _, err := f.buy(t, f.buyer.ID, &tg.InputInvoiceMessage{Peer: botPeer, MsgID: msgID}); err != nil {
			t.Fatalf("buy: %v", err)
		}
		if after := f.balance(t, f.buyer.ID); after != before-20 {
			t.Fatalf("balance %d -> %d, want -20", before, after)
		}
		if locked(msgID) {
			t.Fatalf("purchase did not unlock")
		}
		var charge string
		if err := pool.QueryRow(ctx, `SELECT p.charge_id FROM paid_media_purchases p JOIN stars_charges c ON c.charge_id=p.charge_id WHERE p.user_id=$1 AND p.msg_id=$2 AND NOT c.refunded`, f.buyer.ID, msgID).Scan(&charge); err != nil {
			t.Fatal(err)
		}
		return charge
	}

	// Refund while the bot's earning is still pending.
	first := send("order-1")
	if !locked(first) {
		t.Fatalf("unbought media is unlocked")
	}
	charge := chargeOf(first)
	if bal, _ := f.gifts.BotStarsBalance(ctx, f.bot.ID); bal != 20 {
		t.Fatalf("bot wallet = %d, want 20", bal)
	}
	// The purchase is in the bot's transactions with the media and payload.
	txns, _, err := f.r.BotAPIGetStarTransactions(ctx, f.bot.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	foundTxn := false
	for _, e := range txns {
		if e.ChargeID == charge && e.Reason == domain.StarsReasonPaidMedia && e.Payload == "order-1" && e.PaidMedia != nil && len(e.PaidMedia.Items) == 1 {
			foundTxn = true
		}
	}
	if !foundTxn {
		t.Fatalf("paid media sale missing from %+v", txns)
	}
	// purchased_paid_media was queued for the bot.
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM bot_api_updates WHERE bot_user_id=$1 AND update_kind='purchased_paid_media'`, f.bot.ID).Scan(&events); err != nil || events != 1 {
		t.Fatalf("purchased_paid_media updates = %d %v", events, err)
	}
	before := f.balance(t, f.buyer.ID)
	if ok, err := f.r.BotAPIRefundStarPayment(ctx, f.bot.ID, f.buyer.ID, charge); err != nil || !ok {
		t.Fatalf("refund pending = %v %v", ok, err)
	}
	if _, err := f.r.BotAPIRefundStarPayment(ctx, f.bot.ID, f.buyer.ID, charge); err == nil {
		t.Fatalf("second refund succeeded")
	}
	if after := f.balance(t, f.buyer.ID); after != before+20 {
		t.Fatalf("refund %d -> %d, want +20 exactly", before, after)
	}
	if bal, _ := f.gifts.BotStarsBalance(ctx, f.bot.ID); bal != 0 {
		t.Fatalf("bot wallet after refund = %d, want 0", bal)
	}
	if !locked(first) {
		t.Fatalf("refund did not lock the media again")
	}
	// The media can be bought again after a refund.
	charge = chargeOf(first)

	// Refund after the earning cleared the hold.
	if _, err := pool.Exec(ctx, `UPDATE bot_stars_transactions SET hold_until=1 WHERE bot_user_id=$1 AND amount>0 AND hold_until>0`, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	if avail, err := f.r.BotAPIGetMyStarBalance(ctx, f.bot.ID); err != nil || avail != 20 {
		t.Fatalf("available = %d %v, want 20", avail, err)
	}
	before = f.balance(t, f.buyer.ID)
	if ok, err := f.r.BotAPIRefundStarPayment(ctx, f.bot.ID, f.buyer.ID, charge); err != nil || !ok {
		t.Fatalf("refund available = %v %v", ok, err)
	}
	if after := f.balance(t, f.buyer.ID); after != before+20 {
		t.Fatalf("refund %d -> %d, want +20 exactly", before, after)
	}
	if bal, _ := f.gifts.BotStarsBalance(ctx, f.bot.ID); bal != 0 {
		t.Fatalf("bot wallet after refund = %d, want 0", bal)
	}
	if !locked(first) {
		t.Fatalf("refund did not lock the media again")
	}

	// No payload: no purchased_paid_media update.
	second := send("")
	chargeOf(second)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM bot_api_updates WHERE bot_user_id=$1 AND update_kind='purchased_paid_media'`, f.bot.ID).Scan(&events); err != nil || events != 2 {
		t.Fatalf("purchased_paid_media updates = %d %v, want 2", events, err)
	}
	// The bot itself can't buy its own media.
	if _, err := f.dispatch(t, f.bot.ID, &tg.PaymentsSendStarsFormRequest{FormID: 7, Invoice: &tg.InputInvoiceMessage{
		Peer: &tg.InputPeerUser{UserID: f.buyer.ID, AccessHash: f.buyer.AccessHash}, MsgID: second}}); err == nil {
		t.Fatalf("the bot bought its own media")
	}
}
