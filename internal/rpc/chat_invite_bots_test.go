package rpc

// Ported from gramsrv c7dc3836 + efad37d4: bots ignore chat_invite privacy and
// cannot be invited into broadcast channels as plain members.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appdialogs "telesrv/internal/app/dialogs"
	appprivacy "telesrv/internal/app/privacy"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestChatInvitePrivacyDoesNotApplyToBotsRPC(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 41, Phone: "15550001041", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	bot, err := userStore.Create(ctx, domain.User{AccessHash: 42, FirstName: "Helper", Username: "helper_bot", Bot: true, BotInfoVersion: 1})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	human, err := userStore.Create(ctx, domain.User{AccessHash: 43, Phone: "15550001043", FirstName: "Stranger"})
	if err != nil {
		t.Fatalf("create human: %v", err)
	}
	// Neither the bot nor the human has the owner as a contact, and both carry
	// the strictest chat_invite rule: only the human may be filtered out.
	privacy := appprivacy.NewService(memory.NewPrivacyStore(), memory.NewContactStore())
	for _, id := range []int64{bot.ID, human.ID} {
		if _, err := privacy.SetRules(ctx, id, domain.PrivacyKeyChatInvite, []domain.PrivacyRule{{Kind: domain.PrivacyRuleDisallowAll}}); err != nil {
			t.Fatalf("set invite privacy: %v", err)
		}
	}
	channelStore := memory.NewChannelStore()
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Channels: appchannels.NewService(channelStore),
		Dialogs:  appdialogs.NewService(memory.NewDialogStore(), channelStore),
		Privacy:  privacy,
	}, zaptest.NewLogger(t), clock.System)

	invited, err := r.onMessagesCreateChat(WithUserID(ctx, owner.ID), &tg.MessagesCreateChatRequest{
		Users: []tg.InputUserClass{
			&tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash},
			&tg.InputUser{UserID: human.ID, AccessHash: human.AccessHash},
		},
		Title: "Bot Group",
	})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if len(invited.MissingInvitees) != 1 || invited.MissingInvitees[0].UserID != human.ID {
		t.Fatalf("missing invitees = %+v, want only the human %d (bots ignore chat_invite privacy)", invited.MissingInvitees, human.ID)
	}
	channel := invited.Updates.(*tg.Updates).Chats[len(invited.Updates.(*tg.Updates).Chats)-1].(*tg.Channel)
	members, err := r.onChannelsGetParticipants(WithUserID(ctx, owner.ID), &tg.ChannelsGetParticipantsRequest{
		Channel: &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash},
		Filter:  &tg.ChannelParticipantsRecent{},
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("get participants: %v", err)
	}
	botIsMember := false
	for _, p := range members.(*tg.ChannelsChannelParticipants).Participants {
		if participant, ok := p.(*tg.ChannelParticipant); ok && participant.UserID == bot.ID {
			botIsMember = true
		}
	}
	if !botIsMember {
		t.Fatalf("participants = %+v, want the invited bot %d", members.(*tg.ChannelsChannelParticipants).Participants, bot.ID)
	}
}

type failingBotStatusUsers struct {
	*appusers.Service
	failUserID int64
}

func (u failingBotStatusUsers) BotStatus(ctx context.Context, userID int64) (bool, bool, error) {
	if userID == u.failUserID {
		return false, false, errors.New("bot status unavailable")
	}
	return u.Service.BotStatus(ctx, userID)
}

func TestChatInviteBotStatusFailureAbortsBeforeMembershipWritesRPC(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 51, Phone: "15550001051", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	bot, err := userStore.Create(ctx, domain.User{AccessHash: 52, FirstName: "Helper", Username: "flaky_bot", Bot: true, BotInfoVersion: 1})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	privacy := appprivacy.NewService(memory.NewPrivacyStore(), memory.NewContactStore())
	if _, err := privacy.SetRules(ctx, bot.ID, domain.PrivacyKeyChatInvite, []domain.PrivacyRule{{Kind: domain.PrivacyRuleDisallowAll}}); err != nil {
		t.Fatalf("set invite privacy: %v", err)
	}
	channelStore := memory.NewChannelStore()
	dialogStore := memory.NewDialogStore()
	r := New(Config{}, Deps{
		Users:    failingBotStatusUsers{Service: appusers.NewService(userStore), failUserID: bot.ID},
		Channels: appchannels.NewService(channelStore),
		Dialogs:  appdialogs.NewService(dialogStore, channelStore),
		Privacy:  privacy,
	}, zaptest.NewLogger(t), clock.System)

	// Guessing "human" here would report the bot as privacy-restricted and
	// still create the group; the request must fail before any write instead.
	if _, err := r.onMessagesCreateChat(WithUserID(ctx, owner.ID), &tg.MessagesCreateChatRequest{
		Users: []tg.InputUserClass{&tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash}},
		Title: "Flaky Bot Group",
	}); err == nil {
		t.Fatal("create chat succeeded although the bot classification failed")
	}
	ids, err := channelStore.ListActiveChannelIDsForUser(ctx, owner.ID, 0, 10)
	if err != nil {
		t.Fatalf("active channels: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("owner channels = %v, want no group written", ids)
	}
}

func TestChannelsInviteToBroadcastRejectsBotsRPC(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 61, Phone: "15550001061", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	bot, err := userStore.Create(ctx, domain.User{AccessHash: 62, FirstName: "Poster", Username: "poster_bot", Bot: true, BotInfoVersion: 1})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	human, err := userStore.Create(ctx, domain.User{AccessHash: 63, Phone: "15550001063", FirstName: "Reader"})
	if err != nil {
		t.Fatalf("create human: %v", err)
	}
	privacy := appprivacy.NewService(memory.NewPrivacyStore(), memory.NewContactStore())
	if _, err := privacy.SetRules(ctx, human.ID, domain.PrivacyKeyChatInvite, []domain.PrivacyRule{{Kind: domain.PrivacyRuleAllowAll}}); err != nil {
		t.Fatalf("set invite privacy: %v", err)
	}
	channelStore := memory.NewChannelStore()
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Channels: appchannels.NewService(channelStore),
		Dialogs:  appdialogs.NewService(memory.NewDialogStore(), channelStore),
		Privacy:  privacy,
	}, zaptest.NewLogger(t), clock.System)
	ownerCtx := WithUserID(ctx, owner.ID)
	created, err := r.onChannelsCreateChannel(ownerCtx, &tg.ChannelsCreateChannelRequest{Broadcast: true, Title: "Broadcast"})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channel := created.(*tg.Updates).Chats[0].(*tg.Channel)
	input := &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}

	for _, users := range [][]tg.InputUserClass{
		{&tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash}},
		{&tg.InputUser{UserID: human.ID, AccessHash: human.AccessHash}, &tg.InputUser{UserID: bot.ID, AccessHash: bot.AccessHash}},
	} {
		if _, err := r.onChannelsInviteToChannel(ownerCtx, &tg.ChannelsInviteToChannelRequest{Channel: input, Users: users}); err == nil || !strings.Contains(err.Error(), "USER_BOT") {
			t.Fatalf("invite %d users with a bot err = %v, want USER_BOT", len(users), err)
		}
	}
	if _, err := channelStore.GetParticipant(ctx, owner.ID, channel.ID, human.ID); !errors.Is(err, domain.ErrUserNotParticipant) {
		t.Fatalf("human participant after rejected batch err = %v, want not a participant", err)
	}
	invited, err := r.onChannelsInviteToChannel(ownerCtx, &tg.ChannelsInviteToChannelRequest{
		Channel: input,
		Users:   []tg.InputUserClass{&tg.InputUser{UserID: human.ID, AccessHash: human.AccessHash}},
	})
	if err != nil || len(invited.MissingInvitees) != 0 {
		t.Fatalf("invite human = %+v, %v; want success", invited, err)
	}
}
