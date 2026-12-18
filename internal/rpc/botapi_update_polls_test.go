package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appchannels "telesrv/internal/app/channels"
	appmessages "telesrv/internal/app/messages"
	apppolls "telesrv/internal/app/polls"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// newBotAPIPollFixture is newBotAPIReceiveFixture with a poll store, so the
// bot can send polls and users can vote.
func newBotAPIPollFixture(t *testing.T) botAPIReceiveFixture {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 1001, Phone: "15550008101", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	pollStore := memory.NewPollStore()
	messageStore.AttachPollStore(pollStore)
	botStore := memory.NewBotStore(userStore)
	bot, _, err := botStore.CreateBotAccount(ctx, domain.User{AccessHash: 2001, FirstName: "TetrisBot", Username: "TetrisBot"}, domain.BotProfile{
		OwnerUserID: owner.ID, TokenSecret: "secret", ChatHistory: true,
	})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	botsService := appbots.NewService(userStore, botStore, messageStore)
	channelStore := memory.NewChannelStore()
	channelStore.AttachPollStore(pollStore)
	channelsService := appchannels.NewService(channelStore, appchannels.WithBotProfileResolver(botsService))
	created, err := channelsService.CreateMegagroupFromCreateChat(ctx, owner.ID, domain.CreateChannelRequest{
		Title: "Group1", MemberUserIDs: []int64{bot.ID}, Date: 10,
	})
	if err != nil {
		t.Fatalf("create megagroup: %v", err)
	}
	messagesService := appmessages.NewService(messageStore, dialogStore)
	router := New(Config{}, Deps{
		Users:         appusers.NewService(userStore),
		Messages:      messagesService,
		Channels:      channelsService,
		Bots:          botsService,
		Polls:         apppolls.NewService(pollStore),
		BotAPIUpdates: memory.NewBotAPIUpdateStore(),
		Sessions:      &captureSessions{channelMembers: map[int64][]int64{created.Channel.ID: {owner.ID, bot.ID}}},
	}, zaptest.NewLogger(t), clock.System)
	return botAPIReceiveFixture{
		ctx: ctx, owner: owner, bot: bot, channel: created.Channel, router: router,
		channels: channelsService, messages: messagesService, users: userStore,
	}
}
