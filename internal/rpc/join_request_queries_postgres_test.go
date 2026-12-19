package rpc

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appchannels "telesrv/internal/app/channels"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// wave5-joinq: the join request query flows on Postgres (guard bot, bot
// setting, query states, the request rows the administrators see).
func newJoinQueryPostgresFixture(t *testing.T) *joinQueryFixture {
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
	users := postgres.NewUserStore(pool)
	msgStore := postgres.NewMessageStore(pool)
	dialogStore := postgres.NewDialogStore(pool)
	botStore := postgres.NewBotStore(pool)
	suffix := time.Now().UnixNano() % 100000000
	owner, err := users.Create(ctx, domain.User{AccessHash: 93001 + suffix, Phone: fmt.Sprintf("1559%08d", suffix), FirstName: "Pg Admin"})
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := botStore.CreateBotAccount(ctx,
		domain.User{AccessHash: 94001 + suffix, FirstName: "Pg Guard", Username: fmt.Sprintf("pgguard%d_bot", suffix)},
		domain.BotProfile{OwnerUserID: owner.ID, TokenSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	bots := appbots.NewService(users, botStore, msgStore)
	channelsService := appchannels.NewService(postgres.NewChannelStore(pool), appchannels.WithBotProfileResolver(bots))
	created, err := channelsService.CreateMegagroupFromCreateChat(ctx, owner.ID, domain.CreateChannelRequest{
		Title: fmt.Sprintf("Pg Guarded %d", suffix), MemberUserIDs: []int64{bot.ID}, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("create megagroup: %v", err)
	}
	messages := appmessages.NewService(msgStore, dialogStore)
	router := New(Config{}, Deps{
		Users:         appusers.NewService(users),
		Messages:      messages,
		Channels:      channelsService,
		Bots:          bots,
		BotAPIUpdates: postgres.NewBotAPIUpdateStore(pool),
		Sessions:      &captureSessions{channelMembers: map[int64][]int64{created.Channel.ID: {owner.ID, bot.ID}}},
	}, zaptest.NewLogger(t), clock.System)
	f := &joinQueryFixture{
		botAPIReceiveFixture: botAPIReceiveFixture{
			ctx: ctx, owner: owner, bot: bot, channel: created.Channel, router: router,
			channels: channelsService, messages: messages,
		},
		phone: int(suffix) * 100,
	}
	n := int64(0)
	f.create = func(string) (domain.User, error) {
		n++
		return users.Create(ctx, domain.User{AccessHash: 95001 + suffix + n, Phone: fmt.Sprintf("1560%08d%02d", suffix, n), FirstName: "Pg Applicant"})
	}
	f.setupJoinQueries(t, postgres.NewJoinRequestQueryStore(pool))
	return f
}

func TestJoinRequestQueryApproveDeclineQueuePostgres(t *testing.T) {
	runJoinRequestQueryApproveDeclineQueue(t, newJoinQueryPostgresFixture(t))
}

func TestJoinRequestQueryWebAppPostgres(t *testing.T) {
	runJoinRequestQueryWebApp(t, newJoinQueryPostgresFixture(t))
}
