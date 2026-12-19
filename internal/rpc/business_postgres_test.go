package rpc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	accountapp "telesrv/internal/app/account"
	appbots "telesrv/internal/app/bots"
	appmessages "telesrv/internal/app/messages"
	appgifts "telesrv/internal/app/stargifts"
	appstars "telesrv/internal/app/stars"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// wave4-business: the business Stars and gift methods through the gateway on
// Postgres, the backend that moves real balances.
func TestBusinessMoneyThroughGatewayPostgres(t *testing.T) {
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
	botStore := postgres.NewBotStore(pool)
	bots := appbots.NewService(users, botStore, msgStore)
	suffix := time.Now().UnixNano() % 100000000
	now := time.Now()
	owner, err := users.Create(ctx, domain.User{AccessHash: 91001 + suffix, Phone: fmt.Sprintf("1557%08d", suffix), FirstName: "Pg Shop",
		PremiumUntil: int(now.Add(30 * 24 * time.Hour).Unix())})
	if err != nil {
		t.Fatal(err)
	}
	buyer, err := users.Create(ctx, domain.User{AccessHash: 92001 + suffix, Phone: fmt.Sprintf("1558%08d", suffix), FirstName: "Pg Fan"})
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := bots.CreateBot(ctx, buyer.ID, "Pg Shop Bot", fmt.Sprintf("pgshop%d_bot", suffix))
	if err != nil {
		t.Fatal(err)
	}
	passwords := postgres.NewPasswordStore(pool)
	stars := appstars.NewService(postgres.NewStarsStore(pool), appstars.WithStartingGrant(0))
	lifecycle := postgres.NewStarGiftLifecycleStore(pool, msgStore, 1_000_000)
	giftStore := postgres.NewStarGiftStore(pool)
	r := New(Config{DC: 2}, Deps{
		Users:         appusers.NewService(users),
		Bots:          bots,
		Messages:      appmessages.NewService(msgStore, postgres.NewDialogStore(pool)),
		Stars:         stars,
		Gifts:         appgifts.NewService(giftStore, nil, 2, appgifts.WithLifecycleStore(lifecycle)),
		Account:       accountapp.NewService(passwords, accountapp.WithBusinessAutomation(passwords)),
		BotAPIUpdates: postgres.NewBotAPIUpdateStore(pool),
	}, zaptest.NewLogger(t), clock.System)

	if self, found, _ := r.deps.Users.ByID(ctx, owner.ID, owner.ID); !found || !self.PremiumActiveAt(now.Unix()) {
		t.Fatalf("owner premium is not persisted: %+v", self)
	}
	ownerCtx := WithSessionID(WithAuthKeyID(WithUserID(ctx, owner.ID), [8]byte{7}), 701)
	req := &tg.AccountUpdateConnectedBotRequest{
		Bot:        &tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash},
		Recipients: tg.InputBusinessBotRecipients{ExcludeSelected: true},
	}
	req.SetRights(tg.BusinessBotRights{ViewGifts: true, SellGifts: true, TransferStars: true})
	if _, err := r.onAccountUpdateConnectedBot(ownerCtx, req); err != nil {
		t.Fatalf("connect: %v", err)
	}
	conn, found, err := passwords.GetBusinessBotConnectionByPair(ctx, owner.ID, bot.ID)
	if err != nil || !found || !conn.Enabled {
		t.Fatalf("connection = %+v, %v, %v", conn, found, err)
	}

	// The buyer gives the business account a gift worth 40 Stars when converted.
	if _, _, err := postgres.NewStarsStore(pool).EnsureGrant(ctx, buyer.ID, 500, int(now.Unix())); err != nil {
		t.Fatal(err)
	}
	docID := now.UnixNano() & 0x7ffffffffffff000
	data := []byte("biz-gift-" + fmt.Sprint(suffix))
	digest := sha256.Sum256(data)
	entry, err := giftStore.CreateCatalogRevision(ctx, domain.StarGiftCatalogWrite{
		Title: fmt.Sprintf("Pg Business Gift %d", suffix), Stars: 60, ConvertStars: 40, Enabled: true,
		Document: domain.Document{ID: docID, AccessHash: docID + 100, FileReference: []byte("biz"), Date: 1700001000,
			MimeType: "application/x-tgsticker", Size: int64(len(data)), DCID: 2,
			Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrImageSize, W: 512, H: 512}, {Kind: domain.DocAttrSticker, Alt: "🎁"}, {Kind: domain.DocAttrFilename, FileName: "biz.tgs"}}},
		Blob: domain.FileBlob{LocationKey: fmt.Sprintf("doc:%d", docID), Backend: domain.MediaBackendLocalFS,
			ObjectKey: hex.EncodeToString(digest[:]), Size: int64(len(data)), SHA256: digest[:], MimeType: "application/x-tgsticker"},
		Animation: domain.StarGiftAnimation{SourceName: "biz.tgs", SourceFormat: domain.StarGiftAnimationTGS,
			JSON: []byte(`{"v":"5.7","w":512,"h":512,"fr":30,"ip":0,"op":30,"layers":[{}]}`),
			TGS:  []byte("test"), SHA256: make([]byte, 32), Width: 512, Height: 512, FrameRate: 30, OutPoint: 30},
		Actor: "integration", CommandID: fmt.Sprintf("biz-catalog-%d", suffix),
	})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	form, err := lifecycle.IssueStarGiftPurchaseForm(ctx, domain.StarGiftPurchaseForm{
		BuyerUserID: buyer.ID, To: domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}, GiftID: entry.Gift.ID,
		RevisionID: entry.Gift.RevisionID, ChargeStars: entry.Gift.Stars, IssuedAt: int(now.Unix()), ExpiresAt: int(now.Unix()) + 600,
	})
	if err != nil {
		t.Fatalf("form: %v", err)
	}
	purchased, err := lifecycle.PurchaseStarGift(ctx, domain.StarGiftPurchaseRequest{
		BuyerUserID: buyer.ID, To: domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}, GiftID: entry.Gift.ID,
		RevisionID: entry.Gift.RevisionID, ChargeStars: entry.Gift.Stars, FormID: form.FormID,
		CommandKey: fmt.Sprintf("biz-gift-%d", suffix), Date: int(now.Unix()),
	})
	if err != nil {
		t.Fatalf("purchase: %v", err)
	}

	page, err := r.BotAPIBusinessAccountGifts(ctx, bot.ID, conn.ID, domain.BotAPIOwnedGiftsFilter{Limit: 10})
	if err != nil || len(page.Gifts) != 1 || page.Gifts[0].MsgID != purchased.Saved.MsgID {
		t.Fatalf("gifts = %+v, %v", page, err)
	}
	ownedID := fmt.Sprint(purchased.Saved.MsgID)
	if ok, err := r.BotAPIConvertBusinessGift(ctx, bot.ID, conn.ID, ownedID); err != nil || !ok {
		t.Fatalf("convertGiftToStars = %v, %v", ok, err)
	}
	if _, err := r.BotAPIConvertBusinessGift(ctx, bot.ID, conn.ID, ownedID); err == nil {
		t.Fatal("converted twice")
	}
	balance, err := r.BotAPIBusinessStarBalance(ctx, bot.ID, conn.ID)
	if err != nil || balance != 40 {
		t.Fatalf("balance after conversion = %d, %v; want 40", balance, err)
	}

	// The bot takes 25 of those Stars; they are held as its pending earnings.
	if ok, err := r.BotAPITransferBusinessStars(ctx, bot.ID, conn.ID, 25); err != nil || !ok {
		t.Fatalf("transferBusinessAccountStars = %v, %v", ok, err)
	}
	if _, err := r.BotAPITransferBusinessStars(ctx, bot.ID, conn.ID, 16); errType(err) != "BALANCE_TOO_LOW" {
		t.Fatalf("overdraft = %v, want BALANCE_TOO_LOW", err)
	}
	if balance, _ := r.BotAPIBusinessStarBalance(ctx, bot.ID, conn.ID); balance != 15 {
		t.Fatalf("owner balance = %d, want 15", balance)
	}
	st, err := lifecycle.BotStarsWalletStatus(ctx, bot.ID, int(now.Unix()))
	if err != nil || st.Balance != 25 || st.Pending != 25 {
		t.Fatalf("bot wallet = %+v, %v; want 25 pending", st, err)
	}
}
