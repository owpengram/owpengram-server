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
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appmessages "telesrv/internal/app/messages"
	appgifts "telesrv/internal/app/stargifts"
	appstars "telesrv/internal/app/stars"
	appusernames "telesrv/internal/app/usernames"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// The @PremiumBot username shop end to end on PostgreSQL: the bot posts a
// bot invoice, the edge serves its form and settles it through the shared bot
// invoice aggregate, the built-in bot approves pre-checkout synchronously and
// fulfilment mints the name, which then projects as a collectible.
func TestPremiumBotUsernamePurchaseChainPostgres(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv("TELESRV_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TELESRV_TEST_POSTGRES_DSN to exercise the @PremiumBot username purchase")
	}
	if err := postgres.Migrate(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	suffix := time.Now().UnixNano()
	users := postgres.NewUserStore(pool)
	msgStore := postgres.NewMessageStore(pool)
	collectibles := postgres.NewCollectibleUsernameStore(pool)
	usernames := appusernames.NewService(
		appusernames.WithRegistryStore(collectibles), appusernames.WithCollectibleStore(collectibles))
	bots := appbots.NewService(users, postgres.NewBotStore(pool), msgStore,
		appbots.WithReservedUsernames([]string{"admin"}),
		appbots.WithCollectibleUsernameSales(true, domain.MustParseCollectibleUsernamePrices(domain.DefaultCollectibleUsernamePrices)))
	bots.SetCollectibleUsernames(usernames)
	stars := appstars.NewService(postgres.NewStarsStore(pool), appstars.WithStartingGrant(5000))
	gifts := postgres.NewStarGiftLifecycleStore(pool, msgStore, 0)
	r := New(Config{}, Deps{
		Users:               appusers.NewService(users),
		Bots:                bots,
		Messages:            appmessages.NewService(msgStore, postgres.NewDialogStore(pool)),
		Stars:               stars,
		Gifts:               appgifts.NewService(postgres.NewStarGiftStore(pool), nil, 2, appgifts.WithLifecycleStore(gifts)),
		BotAPIUpdates:       postgres.NewBotAPIUpdateStore(pool),
		ServiceBotCallbacks: bots,
		Usernames:           usernames,
	}, zaptest.NewLogger(t), clock.System)

	newBuyer := func(n int) int64 {
		u, err := users.Create(ctx, domain.User{AccessHash: 7700 + int64(n), Phone: fmt.Sprintf("1557%d%d", n, suffix), FirstName: "Buyer"})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	buyer := newBuyer(1)
	balance := func(userID int64) int64 {
		bal, err := stars.GetBalance(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		return bal.Balance
	}
	startBalance := balance(buyer)
	walletBefore, err := gifts.BotStarsBalance(ctx, domain.PremiumBotUserID)
	if err != nil {
		t.Fatal(err)
	}
	var botAccessHash int64
	if err := pool.QueryRow(ctx, `SELECT access_hash FROM users WHERE id = $1`, domain.PremiumBotUserID).Scan(&botAccessHash); err != nil {
		t.Fatal(err)
	}
	dispatch := func(userID int64, req bin.Encoder) (any, error) {
		var buf bin.Buffer
		if err := req.Encode(&buf); err != nil {
			t.Fatal(err)
		}
		return r.Dispatch(WithUserID(ctx, userID), [8]byte{}, 0, &buf)
	}
	// sellTo taps "Buy" for name as userID and returns the invoice as the
	// buyer addresses it.
	sellTo := func(userID int64, name string) *tg.InputInvoiceMessage {
		answer, handled, err := bots.OnCallbackQuery(ctx, domain.BotCallbackQuery{
			ID: 1, BotUserID: domain.PremiumBotUserID, UserID: userID,
			Peer: domain.Peer{Type: domain.PeerTypeUser, ID: userID}, Data: []byte("pm:v1:un:buy:" + name),
		})
		if err != nil || !handled || !strings.Contains(answer.Message, "Invoice sent") {
			t.Fatalf("buy tap: %+v handled=%v err=%v", answer, handled, err)
		}
		ids := make([]int, 0, 40)
		for i := 1; i <= 40; i++ {
			ids = append(ids, i)
		}
		list, err := msgStore.GetByIDs(ctx, userID, ids)
		if err != nil {
			t.Fatal(err)
		}
		newest := 0
		for _, m := range list.Messages {
			if m.Media != nil && m.Media.Kind == domain.MessageMediaKindInvoice && m.ID > newest {
				newest = m.ID
			}
		}
		if newest == 0 {
			t.Fatal("no invoice in the buyer box")
		}
		return &tg.InputInvoiceMessage{Peer: &tg.InputPeerUser{UserID: domain.PremiumBotUserID, AccessHash: botAccessHash}, MsgID: newest}
	}
	cleanup := func(name string) {
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), `DELETE FROM collectible_usernames WHERE username_lower = $1`, strings.ToLower(name))
		})
	}

	name := fmt.Sprintf("Pbname%d", suffix%1_000_000_000) // 15 chars -> 100 Stars
	cleanup(name)
	inv := sellTo(buyer, name)
	formAny, err := dispatch(buyer, &tg.PaymentsGetPaymentFormRequest{Invoice: inv})
	if err != nil {
		t.Fatalf("getPaymentForm: %v", err)
	}
	form, ok := formAny.(*tg.PaymentsPaymentFormStars)
	if !ok || len(form.Invoice.Prices) != 1 || form.Invoice.Prices[0].Amount != 100 || form.BotID != domain.PremiumBotUserID {
		t.Fatalf("form = %#v", formAny)
	}
	pay := func() (any, error) {
		return dispatch(buyer, &tg.PaymentsSendStarsFormRequest{FormID: form.FormID, Invoice: inv})
	}
	if res, err := pay(); err != nil {
		t.Fatalf("sendStarsForm: %v", err)
	} else if _, ok := res.(*tg.PaymentsPaymentResult); !ok {
		t.Fatalf("result = %T", res)
	}
	if got := balance(buyer); got != startBalance-100 {
		t.Fatalf("buyer balance = %d, want %d", got, startBalance-100)
	}
	if wallet, _ := gifts.BotStarsBalance(ctx, domain.PremiumBotUserID); wallet != walletBefore+100 {
		t.Fatalf("premium bot wallet = %d, want %d", wallet, walletBefore+100)
	}
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: buyer}
	rows, err := usernames.PeerUsernames(ctx, peer)
	if err != nil || len(rows) != 1 || !rows[0].Collectible() || rows[0].Username != name {
		t.Fatalf("PeerUsernames = %+v err=%v", rows, err)
	}
	asset, err := usernames.Collectible(ctx, name)
	if err != nil || asset.Owner != peer || asset.Currency != domain.CollectibleCurrencyStars || asset.Amount != 100 {
		t.Fatalf("asset = %+v err=%v", asset, err)
	}

	// A replayed payment neither charges nor mints again.
	if _, err := pay(); err != nil {
		t.Fatalf("replayed sendStarsForm: %v", err)
	}
	if got := balance(buyer); got != startBalance-100 {
		t.Fatalf("buyer balance after replay = %d", got)
	}
	transfers, err := usernames.Transfers(ctx, asset.ID, 10)
	if err != nil || len(transfers) != 1 {
		t.Fatalf("provenance after replay = %+v err=%v", transfers, err)
	}

	// A name taken after the invoice was sent is declined at pre-checkout:
	// nothing is charged.
	second := fmt.Sprintf("Pbtaken%d", suffix%1_000_000_000)
	cleanup(second)
	inv2 := sellTo(buyer, second)
	other := newBuyer(2)
	if _, err := users.UpdateUsername(ctx, other, second); err != nil {
		t.Fatal(err)
	}
	form2Any, err := dispatch(buyer, &tg.PaymentsGetPaymentFormRequest{Invoice: inv2})
	if err != nil {
		t.Fatalf("second form: %v", err)
	}
	form2 := form2Any.(*tg.PaymentsPaymentFormStars)
	_, err = dispatch(buyer, &tg.PaymentsSendStarsFormRequest{FormID: form2.FormID, Invoice: inv2})
	if code, ok := tgerr.As(err); !ok || code.Type != "PAYMENT_FAILED" {
		t.Fatalf("taken name payment err = %v, want PAYMENT_FAILED", err)
	}
	if got := balance(buyer); got != startBalance-100 {
		t.Fatalf("declined payment charged: %d", got)
	}

	// Premium plan invoices of the same bot still reach the Premium checkout
	// (a bot invoice lookup miss for @PremiumBot falls through).
	if _, err := botInvoiceLookupMissForPremium(r, ctx, buyer, botAccessHash); err != nil {
		t.Fatal(err)
	}
}

func botInvoiceLookupMissForPremium(r *Router, ctx context.Context, buyer, accessHash int64) (bool, error) {
	_, err := r.botInvoiceForMessage(ctx, buyer, &tg.InputPeerUser{UserID: domain.PremiumBotUserID, AccessHash: accessHash}, 1_000_000)
	if !isInvoiceLookupMiss(err) {
		return false, fmt.Errorf("premium bot lookup miss = %v, want errBotInvoiceNotFound", err)
	}
	return true, nil
}
