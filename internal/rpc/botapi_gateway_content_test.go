package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appchannels "telesrv/internal/app/channels"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave4-content: suggested posts in a channel's direct messages chat and
// prepared keyboard buttons through the Bot API gateway.

type botAPIDirectMessagesFixture struct {
	ctx        context.Context
	owner      domain.User
	subscriber domain.User
	bot        domain.User
	channel    domain.Channel
	mono       domain.Channel
	router     *Router
	channels   *appchannels.Service
	updates    *memory.BotAPIUpdateStore
	users      *memory.UserStore
}

func newBotAPIDirectMessagesFixture(t *testing.T, rights domain.ChannelAdminRights) botAPIDirectMessagesFixture {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 1101, Phone: "15550041001", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	subscriber, err := userStore.Create(ctx, domain.User{AccessHash: 1102, Phone: "15550041002", FirstName: "Subscriber"})
	if err != nil {
		t.Fatal(err)
	}
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	botStore := memory.NewBotStore(userStore)
	bot, _, err := botStore.CreateBotAccount(ctx, domain.User{AccessHash: 2101, FirstName: "DMBot", Username: "DMBot"}, domain.BotProfile{OwnerUserID: owner.ID, TokenSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	botsService := appbots.NewService(userStore, botStore, messageStore)
	channelStore := memory.NewChannelStore()
	channels := appchannels.NewService(channelStore, appchannels.WithBotProfileResolver(botsService))
	created, err := channels.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{Title: "News", Broadcast: true, Date: 1_700_000_000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := channels.EditAdmin(ctx, owner.ID, domain.EditChannelAdminRequest{
		UserID: owner.ID, ChannelID: created.Channel.ID, MemberID: bot.ID, AdminRights: rights, Date: 1_700_000_010,
	}); err != nil {
		t.Fatalf("promote bot: %v", err)
	}
	enabled, err := channelStore.SetPaidMessagesPrice(ctx, owner.ID, created.Channel.ID, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	mono, err := channelStore.GetChannelByID(ctx, enabled.Channel.LinkedMonoforumID)
	if err != nil {
		t.Fatal(err)
	}
	updates := memory.NewBotAPIUpdateStore()
	router := New(Config{}, Deps{
		Users:         appusers.NewService(userStore),
		Messages:      appmessages.NewService(messageStore, dialogStore),
		Channels:      channels,
		Bots:          botsService,
		BotAPIUpdates: updates,
		Sessions:      &captureSessions{},
	}, zaptest.NewLogger(t), clock.System)
	return botAPIDirectMessagesFixture{
		ctx: ctx, owner: owner, subscriber: subscriber, bot: bot, channel: created.Channel, mono: mono,
		router: router, channels: channels, updates: updates, users: userStore,
	}
}

func (f botAPIDirectMessagesFixture) monoChatID() int64 {
	return -botAPIChannelChatIDBase - f.mono.ID
}

func (f botAPIDirectMessagesFixture) suggest(t *testing.T, randomID int64, post *domain.SuggestedPost) domain.ChannelMessage {
	t.Helper()
	res, err := f.channels.SendMonoforumMessage(f.ctx, domain.SendMonoforumMessageRequest{
		MonoforumID: f.mono.ID, SenderUserID: f.subscriber.ID,
		SavedPeer: domain.Peer{Type: domain.PeerTypeUser, ID: f.subscriber.ID},
		RandomID:  randomID, Message: "Please post this", SuggestedPost: post, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	return res.Message
}

func directMessagesRights() domain.ChannelAdminRights {
	return domain.ChannelAdminRights{PostMessages: true, ManageDirectMessages: true, EditMessages: true, DeleteMessages: true}
}

func TestBotAPIApproveSuggestedPostPublishes(t *testing.T) {
	f := newBotAPIDirectMessagesFixture(t, directMessagesRights())
	msg := f.suggest(t, 1, &domain.SuggestedPost{})

	if err := f.router.BotAPIApproveSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), msg.ID, 0); err != nil {
		t.Fatalf("approve: %v", err)
	}
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.mono.ID, []int{msg.ID})
	if err != nil || len(history.Messages) != 1 {
		t.Fatalf("reload suggestion: %+v, %v", history, err)
	}
	if post := history.Messages[0].SuggestedPost; post == nil || !post.Accepted {
		t.Fatalf("suggestion state = %+v, want accepted", post)
	}
	// A repeated decision replays the first one (the store's idempotency):
	// a decline after the approval changes nothing.
	if err := f.router.BotAPIApproveSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), msg.ID, 0); err != nil {
		t.Fatalf("repeated approve = %v", err)
	}
	_ = f.router.BotAPIDeclineSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), msg.ID, "")
	history, err = f.channels.GetMessages(f.ctx, f.owner.ID, f.mono.ID, []int{msg.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].SuggestedPost == nil || !history.Messages[0].SuggestedPost.Accepted || history.Messages[0].SuggestedPost.Rejected {
		t.Fatalf("suggestion after late decline = %+v, %v", history, err)
	}
}

func TestBotAPIDeclineSuggestedPostRights(t *testing.T) {
	// Declining needs can_manage_direct_messages only; approving also needs
	// can_post_messages.
	f := newBotAPIDirectMessagesFixture(t, domain.ChannelAdminRights{ManageDirectMessages: true})
	msg := f.suggest(t, 1, &domain.SuggestedPost{})
	if err := f.router.BotAPIApproveSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), msg.ID, 0); err == nil || err.Error() != "CHAT_ADMIN_REQUIRED" {
		t.Fatalf("approve without can_post_messages = %v, want CHAT_ADMIN_REQUIRED", err)
	}
	if err := f.router.BotAPIDeclineSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), msg.ID, "Not our topic"); err != nil {
		t.Fatalf("decline: %v", err)
	}
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.mono.ID, []int{msg.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].SuggestedPost == nil || !history.Messages[0].SuggestedPost.Rejected {
		t.Fatalf("suggestion after decline = %+v, %v", history, err)
	}
}

func TestBotAPISuggestedPostNeedsDirectMessagesRight(t *testing.T) {
	f := newBotAPIDirectMessagesFixture(t, domain.ChannelAdminRights{PostMessages: true})
	msg := f.suggest(t, 1, &domain.SuggestedPost{})
	if err := f.router.BotAPIDeclineSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), msg.ID, ""); err == nil || err.Error() != "CHAT_ADMIN_REQUIRED" {
		t.Fatalf("decline without can_manage_direct_messages = %v, want CHAT_ADMIN_REQUIRED", err)
	}
	// The channel itself is not a direct messages chat.
	if err := f.router.BotAPIDeclineSuggestedPost(f.ctx, f.bot.ID, -botAPIChannelChatIDBase-f.channel.ID, msg.ID, ""); err == nil || err.Error() != "SUGGESTED_POST_INVALID" {
		t.Fatalf("decline in the channel = %v, want SUGGESTED_POST_INVALID", err)
	}
	// A send date more than 30 days ahead is refused.
	far := int(time.Now().Unix()) + domain.SuggestedPostMaxSendDelay + 600
	if err := f.router.BotAPIApproveSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), msg.ID, far); err == nil || err.Error() != "SCHEDULE_DATE_INVALID" {
		t.Fatalf("approve with far send_date = %v, want SCHEDULE_DATE_INVALID", err)
	}
}

func TestBotAPISuggestedPostUnknownChat(t *testing.T) {
	f := newBotAPIDirectMessagesFixture(t, directMessagesRights())
	if err := f.router.BotAPIApproveSuggestedPost(f.ctx, f.bot.ID, -botAPIChannelChatIDBase-987654, 1, 0); err == nil || err.Error() != "CHAT_ID_INVALID" {
		t.Fatalf("approve in unknown chat = %v, want CHAT_ID_INVALID", err)
	}
}

// A subscriber's suggestion and the bot's decision reach the bot as
// messages of the direct messages chat, with the topic and suggested post
// state.
func TestBotAPIDirectMessagesReachAdminBot(t *testing.T) {
	f := newBotAPIDirectMessagesFixture(t, directMessagesRights())
	savedPeer := domain.Peer{Type: domain.PeerTypeUser, ID: f.subscriber.ID}
	res, err := f.channels.SendMonoforumMessage(f.ctx, domain.SendMonoforumMessageRequest{
		MonoforumID: f.mono.ID, SenderUserID: f.subscriber.ID, SavedPeer: savedPeer, RandomID: 7,
		Message: "Please post this", SuggestedPost: &domain.SuggestedPost{Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 50}},
		Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.router.enqueueMonoforumMessageFanout(f.ctx, f.subscriber.ID, f.mono, savedPeer, res)

	events, err := f.router.BotAPIUpdates(f.ctx, f.bot.ID, 0)
	if err != nil {
		t.Fatalf("updates: %v", err)
	}
	var got *domain.Message
	for i := range events {
		if events[i].Message.ID == res.Message.ID && events[i].Message.Peer.ID == f.mono.ID {
			got = &events[i].Message
		}
	}
	if got == nil {
		t.Fatalf("bot did not get the suggestion: %+v", events)
	}
	if got.SavedPeer != savedPeer || got.SuggestedPost == nil || got.SuggestedPost.Price == nil || got.SuggestedPost.Price.Amount != 50 {
		t.Fatalf("suggestion projection = saved %+v post %+v", got.SavedPeer, got.SuggestedPost)
	}

	if err := f.router.BotAPIDeclineSuggestedPost(f.ctx, f.bot.ID, f.monoChatID(), res.Message.ID, "No"); err != nil {
		t.Fatalf("decline: %v", err)
	}
	events, err = f.router.BotAPIUpdates(f.ctx, f.bot.ID, 0)
	if err != nil {
		t.Fatalf("updates: %v", err)
	}
	var declined bool
	for _, event := range events {
		action := event.Message.ChannelAction
		if action != nil && action.Type == domain.ChannelActionSuggestedPostApproval && action.SuggestedPostRejected && action.SuggestedPostRejectComment == "No" {
			declined = true
		}
	}
	// The bot's own decision is not echoed back to it.
	if declined {
		t.Fatalf("bot got its own decision back: %+v", events)
	}
}

// A bot administrator answers in a topic of the direct messages chat; a
// send without a topic does not leak into the chat.
func TestBotAPISendIntoDirectMessagesTopic(t *testing.T) {
	f := newBotAPIDirectMessagesFixture(t, directMessagesRights())
	f.suggest(t, 1, nil)
	msg, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.monoChatID(), "Hello", nil, nil, domain.BotAPISendOptions{DirectMessagesTopicID: f.subscriber.ID})
	if err != nil {
		t.Fatalf("send into topic: %v", err)
	}
	if msg.Peer.ID != f.mono.ID || msg.SavedPeer.ID != f.subscriber.ID || msg.Body != "Hello" {
		t.Fatalf("sent = %+v", msg)
	}
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.mono.ID, []int{msg.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].SavedPeer.ID != f.subscriber.ID {
		t.Fatalf("stored = %+v, %v", history, err)
	}

	// A counter-offer as a suggested post.
	sendDate := int(time.Now().Unix()) + 3600
	offer, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.monoChatID(), "Offer", nil, nil, domain.BotAPISendOptions{
		DirectMessagesTopicID: f.subscriber.ID,
		SuggestedPost:         &domain.SuggestedPost{Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 10}, ScheduleDate: sendDate},
	})
	if err != nil {
		t.Fatalf("send suggested post: %v", err)
	}
	if offer.SuggestedPost == nil || offer.SuggestedPost.ScheduleDate != sendDate {
		t.Fatalf("offer = %+v", offer.SuggestedPost)
	}

	for name, opts := range map[string]domain.BotAPISendOptions{
		"no topic for a suggested post": {SuggestedPost: &domain.SuggestedPost{}},
		"bot topic":                     {DirectMessagesTopicID: f.bot.ID},
		"unknown topic":                 {DirectMessagesTopicID: 987654321},
		"send date too soon":            {DirectMessagesTopicID: f.subscriber.ID, SuggestedPost: &domain.SuggestedPost{ScheduleDate: int(time.Now().Unix()) + 10}},
	} {
		if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.monoChatID(), "x", nil, nil, opts); err == nil {
			t.Fatalf("%s: send succeeded", name)
		}
	}
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.monoChatID(), "x", nil, nil, domain.BotAPISendOptions{}); err == nil {
		t.Fatal("send without a topic succeeded")
	}
	// A suggested post outside a direct messages chat.
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, -botAPIChannelChatIDBase-f.channel.ID, "x", nil, nil, domain.BotAPISendOptions{SuggestedPost: &domain.SuggestedPost{}}); err == nil || err.Error() != "SUGGESTED_POST_PEER_INVALID" {
		t.Fatalf("suggested post in a channel = %v", err)
	}
}

// Without can_manage_direct_messages the bot neither writes into nor
// receives the direct messages chat.
func TestBotAPIDirectMessagesNeedRight(t *testing.T) {
	f := newBotAPIDirectMessagesFixture(t, domain.ChannelAdminRights{PostMessages: true})
	savedPeer := domain.Peer{Type: domain.PeerTypeUser, ID: f.subscriber.ID}
	res, err := f.channels.SendMonoforumMessage(f.ctx, domain.SendMonoforumMessageRequest{
		MonoforumID: f.mono.ID, SenderUserID: f.subscriber.ID, SavedPeer: savedPeer, RandomID: 8, Message: "hi", Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.router.enqueueMonoforumMessageFanout(f.ctx, f.subscriber.ID, f.mono, savedPeer, res)
	events, err := f.router.BotAPIUpdates(f.ctx, f.bot.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Message.Peer.ID == f.mono.ID {
			t.Fatalf("bot without the right got %+v", event.Message)
		}
	}
	if _, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.monoChatID(), "x", nil, nil, domain.BotAPISendOptions{DirectMessagesTopicID: f.subscriber.ID}); err == nil {
		t.Fatal("bot without the right wrote into the direct messages chat")
	}
}

// A prepared request_users button is what bots.getRequestedWebViewButton
// later shows to that user only.
func TestBotAPISavePreparedKeyboardButton(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	id, err := f.router.BotAPISavePreparedKeyboardButton(f.ctx, f.bot.ID, f.owner.ID, domain.MarkupButton{
		Type: domain.MarkupButtonRequestPeer, Text: "Pick friends", ButtonID: 4, RequestPeerType: "user", MaxQuantity: 3, NameRequested: true,
	})
	if err != nil || id == "" {
		t.Fatalf("save: %q, %v", id, err)
	}
	saved, found, err := f.router.deps.Bots.GetRequestedWebViewButton(f.ctx, f.bot.ID, f.owner.ID, id)
	if err != nil || !found {
		t.Fatalf("load: %v %v", found, err)
	}
	if saved.ButtonID != 4 || saved.PeerType != "user" || saved.MaxQuantity != 3 || !saved.NameRequested || saved.Text != "Pick friends" {
		t.Fatalf("saved = %+v", saved)
	}
	if _, found, _ := f.router.deps.Bots.GetRequestedWebViewButton(f.ctx, f.bot.ID, f.bot.ID, id); found {
		t.Fatal("another user sees the prepared button")
	}
	if _, err := f.router.BotAPISavePreparedKeyboardButton(f.ctx, f.bot.ID, 987654321, domain.MarkupButton{
		Type: domain.MarkupButtonRequestPeer, Text: "x", ButtonID: 1, RequestPeerType: "user",
	}); err == nil || err.Error() != "USER_ID_INVALID" {
		t.Fatalf("unknown user = %v", err)
	}
	if _, err := f.router.BotAPISavePreparedKeyboardButton(f.ctx, f.bot.ID, f.owner.ID, domain.MarkupButton{Type: domain.MarkupButtonText, Text: "x"}); err == nil {
		t.Fatal("saved a plain button")
	}
}

// getChat of a direct messages chat names its channel (parent_chat).
func TestBotAPIGetChatDirectMessagesParent(t *testing.T) {
	f := newBotAPIDirectMessagesFixture(t, directMessagesRights())
	info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, f.monoChatID())
	if err != nil {
		t.Fatalf("getChat: %v", err)
	}
	if info.Channel == nil || !info.Channel.Monoforum || info.ParentChannel == nil || info.ParentChannel.ID != f.channel.ID {
		t.Fatalf("chat = %+v parent = %+v", info.Channel, info.ParentChannel)
	}
}
