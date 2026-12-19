package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appbots "telesrv/internal/app/bots"
	appchannels "telesrv/internal/app/channels"
	appmessages "telesrv/internal/app/messages"
	apppolls "telesrv/internal/app/polls"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// newMsgsFixture is newBotAPIReceiveFixture with files, polls wired into the
// channel and message stores, the bot started by the owner, and the
// supergroup's Bot API chat id. chatHistory turns the bot's privacy mode off.
func newMsgsFixtureWith(t *testing.T, chatHistory bool) (botAPIReceiveFixture, *fakeFiles, int64) {
	t.Helper()
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 1001, Phone: "15550008101", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	pollStore := memory.NewPollStore()
	dialogStore := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogStore)
	messageStore.AttachPollStore(pollStore)
	botStore := memory.NewBotStore(userStore)
	bot, _, err := botStore.CreateBotAccount(ctx, domain.User{AccessHash: 2001, FirstName: "TetrisBot", Username: "TetrisBot"}, domain.BotProfile{
		OwnerUserID: owner.ID, TokenSecret: "secret", ChatHistory: chatHistory,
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
	files := &fakeFiles{
		docs: map[int64]domain.Document{
			8500: {ID: 8500, AccessHash: 85, DCID: 2, MimeType: "application/pdf", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: "a.pdf"}}},
		},
		photos: map[int64]domain.Photo{
			8600: {ID: 8600, AccessHash: 86, DCID: 2, Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 10, H: 10, Size: 3}}},
			8601: {ID: 8601, AccessHash: 87, DCID: 2, Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 10, H: 10, Size: 3}}},
		},
		reactions: []domain.AvailableReaction{{Reaction: "👍", Title: "Thumbs Up"}},
	}
	messagesService := appmessages.NewService(messageStore, dialogStore)
	router := New(Config{DC: 2}, Deps{
		Users:         appusers.NewService(userStore),
		Messages:      messagesService,
		Channels:      channelsService,
		Bots:          botsService,
		Files:         files,
		Polls:         apppolls.NewService(pollStore),
		BotAPIUpdates: memory.NewBotAPIUpdateStore(),
		Sessions:      &captureSessions{channelMembers: map[int64][]int64{created.Channel.ID: {owner.ID, bot.ID}}},
	}, zaptest.NewLogger(t), clock.System)
	fixture := botAPIReceiveFixture{
		ctx: ctx, owner: owner, bot: bot, channel: created.Channel, router: router,
		channels: channelsService, messages: messagesService, users: userStore,
	}
	botAPITestStartBot(t, router, owner.ID, bot.ID)
	return fixture, files, -botAPIChannelChatIDBase - created.Channel.ID
}

func newMsgsFixture(t *testing.T) (botAPIReceiveFixture, *fakeFiles, int64) {
	t.Helper()
	return newMsgsFixtureWith(t, true)
}

func ownerChannelPost(t *testing.T, fixture botAPIReceiveFixture, text string, randomID int64) domain.ChannelMessage {
	t.Helper()
	res, err := fixture.channels.SendMessage(fixture.ctx, fixture.owner.ID, domain.SendChannelMessageRequest{
		UserID: fixture.owner.ID, ChannelID: fixture.channel.ID, RandomID: randomID, Message: text, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("owner channel post: %v", err)
	}
	return res.Message
}

func TestBotAPIForwardMessagesKeepsHeaderAndRefusesProtectedContent(t *testing.T) {
	fixture, _, groupID := newMsgsFixture(t)
	first := ownerChannelPost(t, fixture, "first", 9101)
	protected, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, groupID, "secret", nil, nil, domain.BotAPISendOptions{NoForwards: true})
	if err != nil {
		t.Fatalf("protected send: %v", err)
	}
	third := ownerChannelPost(t, fixture, "third", 9102)

	sent, err := fixture.router.BotAPIForwardMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{first.ID}, false, 0, domain.BotAPISendOptions{})
	if err != nil || len(sent) != 1 {
		t.Fatalf("forwardMessage: %v %v", sent, err)
	}
	if sent[0].Body != "first" || sent[0].Forward == nil || sent[0].Forward.From.ID != fixture.owner.ID {
		t.Fatalf("forwarded = %+v, want the text with a forward header from the owner", sent[0])
	}
	if owner := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID); owner.Body != "first" || owner.Forward == nil {
		t.Fatalf("owner sees %+v, want the forwarded message", owner)
	}

	_, err = fixture.router.BotAPIForwardMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{protected.ID}, false, 0, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "forward protected", err, botAPIErrForwardRestricted)
	_, err = fixture.router.BotAPICopyMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{protected.ID}, false, domain.BotAPICopyOptions{}, nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "copy protected", err, botAPIErrForwardRestricted)

	// forwardMessages skips what can't be forwarded and keeps id order.
	many, err := fixture.router.BotAPIForwardMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{third.ID, protected.ID, 999999, first.ID}, true, 0, domain.BotAPISendOptions{})
	if err != nil || len(many) != 2 || many[0].Body != "first" || many[1].Body != "third" {
		t.Fatalf("forwardMessages = %+v err=%v, want first and third", many, err)
	}
	_, err = fixture.router.BotAPIForwardMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{999999}, false, 0, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "forward missing", err, "MESSAGE_ID_INVALID")
}

// wave3-small: as in Telegram, a bot in privacy mode may forward or copy any
// message of a group it is a member of by id, even one it never got.
func TestBotAPIForwardIgnoresBotPrivacyMode(t *testing.T) {
	fixture, _, groupID := newMsgsFixtureWith(t, false)
	hidden := ownerChannelPost(t, fixture, "not for bots", 9150)
	forwarded, err := fixture.router.BotAPIForwardMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{hidden.ID}, false, 0, domain.BotAPISendOptions{})
	if err != nil || len(forwarded) != 1 || forwarded[0].Body != "not for bots" {
		t.Fatalf("forward unseen message = %+v, %v", forwarded, err)
	}
	copied, err := fixture.router.BotAPICopyMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{hidden.ID}, false, domain.BotAPICopyOptions{}, nil, domain.BotAPISendOptions{})
	if err != nil || len(copied) != 1 {
		t.Fatalf("copy unseen message = %+v, %v", copied, err)
	}
}

func TestBotAPIForwardFromChatBotIsNotInIsRefused(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	other, err := fixture.channels.CreateMegagroupFromCreateChat(fixture.ctx, fixture.owner.ID, domain.CreateChannelRequest{Title: "Private", Date: 11})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	res, err := fixture.channels.SendMessage(fixture.ctx, fixture.owner.ID, domain.SendChannelMessageRequest{
		UserID: fixture.owner.ID, ChannelID: other.Channel.ID, RandomID: 9201, Message: "members only", Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	otherID := -botAPIChannelChatIDBase - other.Channel.ID
	before := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID)
	if _, err := fixture.router.BotAPIForwardMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, otherID, []int{res.Message.ID}, false, 0, domain.BotAPISendOptions{}); err == nil {
		t.Fatal("bot forwarded from a chat it is not in")
	}
	if _, err := fixture.router.BotAPICopyMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, otherID, []int{res.Message.ID}, false, domain.BotAPICopyOptions{}, nil, domain.BotAPISendOptions{}); err == nil {
		t.Fatal("bot copied from a chat it is not in")
	}
	if after := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID); after.ID != before.ID {
		t.Fatalf("a message reached the owner: %+v", after)
	}
}

func TestBotAPICopyMessagesDropsHeaderAndReplacesCaption(t *testing.T) {
	fixture, _, groupID := newMsgsFixture(t)
	photo, err := fixture.router.BotAPISendMedia(fixture.ctx, fixture.bot.ID, groupID, domain.BotAPISendMediaInput{
		Kind: "photo", File: domain.BotAPIFileInput{LocationKey: "photo:8600:x"}, Caption: "old",
	}, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send photo: %v", err)
	}
	keyboard := &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: [][]domain.MarkupButton{{{
		Type: domain.MarkupButtonCallback, Text: "Go", Data: []byte("go"),
	}}}}
	copied, err := fixture.router.BotAPICopyMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{photo.ID}, false,
		domain.BotAPICopyOptions{SetCaption: true, Caption: "new", SetInvertMedia: true, InvertMedia: true}, keyboard, domain.BotAPISendOptions{})
	if err != nil || len(copied) != 1 {
		t.Fatalf("copyMessage: %v %v", copied, err)
	}
	got := copied[0]
	if got.Forward != nil || got.Body != "new" || got.Media == nil || got.Media.Photo == nil || got.Media.Photo.ID != 8600 ||
		!got.Media.InvertMedia || got.ReplyMarkup == nil {
		t.Fatalf("copy = %+v", got)
	}
	removed, err := fixture.router.BotAPICopyMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{photo.ID}, true,
		domain.BotAPICopyOptions{RemoveCaption: true}, nil, domain.BotAPISendOptions{})
	if err != nil || len(removed) != 1 || removed[0].Body != "" || removed[0].Media == nil {
		t.Fatalf("copyMessages remove_caption = %+v err=%v", removed, err)
	}
}

func TestBotAPISendMediaGroupSharesGroupedID(t *testing.T) {
	fixture, _, groupID := newMsgsFixture(t)
	items := []domain.BotAPIMediaGroupItem{
		{Kind: "photo", File: domain.BotAPIFileInput{LocationKey: "photo:8600:x"}, Caption: "one", Spoiler: true},
		{Kind: "photo", File: domain.BotAPIFileInput{LocationKey: "photo:8601:x"}},
	}
	sent, err := fixture.router.BotAPISendMediaGroup(fixture.ctx, fixture.bot.ID, groupID, items, domain.BotAPISendOptions{})
	if err != nil || len(sent) != 2 {
		t.Fatalf("sendMediaGroup: %v %v", sent, err)
	}
	if sent[0].GroupedID == 0 || sent[0].GroupedID != sent[1].GroupedID || sent[0].Body != "one" || !sent[0].Media.Spoiler || sent[1].ID <= sent[0].ID {
		t.Fatalf("album = %+v / %+v", sent[0], sent[1])
	}
	mixed := []domain.BotAPIMediaGroupItem{
		{Kind: "photo", File: domain.BotAPIFileInput{LocationKey: "photo:8600:x"}},
		{Kind: "document", File: domain.BotAPIFileInput{LocationKey: "doc:8500"}},
	}
	_, err = fixture.router.BotAPISendMediaGroup(fixture.ctx, fixture.bot.ID, groupID, mixed, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "mixed album", err, botAPIErrMediaGroupInvalid)
	// wave3-small: one item is a valid album, as in Telegram.
	if single, err := fixture.router.BotAPISendMediaGroup(fixture.ctx, fixture.bot.ID, groupID, items[:1], domain.BotAPISendOptions{}); err != nil || len(single) != 1 {
		t.Fatalf("one item = %+v, %v", single, err)
	}
	_, err = fixture.router.BotAPISendMediaGroup(fixture.ctx, fixture.bot.ID, groupID, nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "no items", err, botAPIErrMediaGroupEmpty)

	// Forwarding the album keeps it an album, with a new grouped id.
	forwarded, err := fixture.router.BotAPIForwardMessages(fixture.ctx, fixture.bot.ID, fixture.owner.ID, groupID, []int{sent[0].ID, sent[1].ID}, true, 0, domain.BotAPISendOptions{})
	if err != nil || len(forwarded) != 2 || forwarded[0].GroupedID == 0 || forwarded[0].GroupedID != forwarded[1].GroupedID || forwarded[0].GroupedID == sent[0].GroupedID {
		t.Fatalf("forwarded album = %+v err=%v", forwarded, err)
	}
}

func TestBotAPISendPollAndStopPoll(t *testing.T) {
	fixture, _, groupID := newMsgsFixture(t)
	input := domain.BotAPIPollInput{
		Question: "2+2?", Anonymous: true, Quiz: true, CorrectOptionIDs: []int{1}, Explanation: "math",
		Options: []domain.BotAPIPollOption{{Text: "3"}, {Text: "4"}, {Text: "5"}},
	}
	sent, err := fixture.router.BotAPISendPoll(fixture.ctx, fixture.bot.ID, groupID, input, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("sendPoll: %v", err)
	}
	if sent.Media == nil || sent.Media.Kind != domain.MessageMediaKindPoll || sent.Media.Poll == nil || !sent.Media.Poll.Quiz ||
		len(sent.Media.Poll.Answers) != 3 || sent.Media.Poll.Closed {
		t.Fatalf("poll message = %+v", sent.Media)
	}
	// Members see the poll through the normal MTProto history.
	history, err := fixture.channels.GetMessages(fixture.ctx, fixture.owner.ID, fixture.channel.ID, []int{sent.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].Media == nil || history.Messages[0].Media.Poll == nil {
		t.Fatalf("owner view = %+v err=%v", history.Messages, err)
	}

	stopped, err := fixture.router.BotAPIStopPoll(fixture.ctx, fixture.bot.ID, groupID, sent.ID, false, nil)
	if err != nil || stopped.Media == nil || stopped.Media.Poll == nil || !stopped.Media.Poll.Closed {
		t.Fatalf("stopPoll = %+v err=%v", stopped.Media, err)
	}
	_, err = fixture.router.BotAPIStopPoll(fixture.ctx, fixture.bot.ID, groupID, sent.ID, false, nil)
	wantBotAPIErr(t, "second stop", err, botAPIErrPollClosed)

	text, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, groupID, "no poll", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fixture.router.BotAPIStopPoll(fixture.ctx, fixture.bot.ID, groupID, text.ID, false, nil)
	wantBotAPIErr(t, "stop text", err, botAPIErrMessagePollNotFound)

	closed, err := fixture.router.BotAPISendPoll(fixture.ctx, fixture.bot.ID, fixture.owner.ID, domain.BotAPIPollInput{
		Question: "Closed?", Anonymous: true, Closed: true, Options: []domain.BotAPIPollOption{{Text: "a"}, {Text: "b"}},
	}, nil, domain.BotAPISendOptions{})
	if err != nil || closed.Media == nil || closed.Media.Poll == nil || !closed.Media.Poll.Closed {
		t.Fatalf("is_closed poll = %+v err=%v", closed.Media, err)
	}
}

func TestBotAPISendDiceThrowsOnServer(t *testing.T) {
	fixture, _, groupID := newMsgsFixture(t)
	for emoji, sides := range map[string]int{"🎲": 6, "🏀": 5, "🎰": 64, "": 6} {
		sent, err := fixture.router.BotAPISendDice(fixture.ctx, fixture.bot.ID, groupID, emoji, nil, domain.BotAPISendOptions{})
		if err != nil || sent.Media == nil || sent.Media.Dice == nil {
			t.Fatalf("sendDice %q: %+v err=%v", emoji, sent.Media, err)
		}
		if value := sent.Media.Dice.Value; value < 1 || value > sides {
			t.Fatalf("sendDice %q value = %d, want 1..%d", emoji, value, sides)
		}
	}
	_, err := fixture.router.BotAPISendDice(fixture.ctx, fixture.bot.ID, groupID, "🍕", nil, domain.BotAPISendOptions{})
	wantBotAPIErr(t, "bad dice", err, "EMOTICON_INVALID")
}

func TestBotAPIEditMessageMediaReplacesMedia(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	photo, err := fixture.router.BotAPISendMedia(fixture.ctx, fixture.bot.ID, fixture.owner.ID, domain.BotAPISendMediaInput{
		Kind: "photo", File: domain.BotAPIFileInput{LocationKey: "photo:8600:x"}, Caption: "before",
	}, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send photo: %v", err)
	}
	edited, err := fixture.router.BotAPIEditMessageMedia(fixture.ctx, fixture.bot.ID, fixture.owner.ID, photo.ID, domain.BotAPIEditMediaInput{
		Kind: "document", File: domain.BotAPIFileInput{LocationKey: "doc:8500"}, Caption: "after",
	}, false, nil)
	if err != nil {
		t.Fatalf("editMessageMedia: %v", err)
	}
	if edited.Body != "after" || edited.Media == nil || edited.Media.Document == nil || edited.Media.Document.ID != 8500 {
		t.Fatalf("edited = %+v", edited)
	}
	if owner := privateBotAPIHistory(t, fixture, fixture.owner.ID, fixture.bot.ID); owner.Media == nil || owner.Media.Document == nil || owner.Body != "after" {
		t.Fatalf("owner sees %+v", owner)
	}
	text, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "plain", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fixture.router.BotAPIEditMessageMedia(fixture.ctx, fixture.bot.ID, fixture.owner.ID, text.ID, domain.BotAPIEditMediaInput{
		Kind: "photo", File: domain.BotAPIFileInput{LocationKey: "photo:8600:x"},
	}, false, nil)
	wantBotAPIErr(t, "edit text media", err, botAPIErrPrevMediaInvalid)
}

func TestBotAPILiveLocationEditAndStop(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	live := &domain.MessageMedia{Kind: domain.MessageMediaKindGeoLive, GeoLive: &domain.MessageGeoLive{
		Geo: domain.MessageGeoPoint{Lat: 50, Long: 30, AccessHash: 5}, Period: 3600,
	}}
	sent, err := fixture.router.BotAPISendMedia(fixture.ctx, fixture.bot.ID, fixture.owner.ID, domain.BotAPISendMediaInput{Kind: "location", DirectMedia: live}, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send live location: %v", err)
	}
	moved, err := fixture.router.BotAPIEditMessageLiveLocation(fixture.ctx, fixture.bot.ID, fixture.owner.ID, sent.ID, domain.BotAPILiveLocationEdit{
		Latitude: 51, Longitude: 31, Heading: 45,
	}, false, nil)
	if err != nil || moved.Media == nil || moved.Media.GeoLive == nil || moved.Media.GeoLive.Geo.Lat != 51 || moved.Media.GeoLive.Heading != 45 || moved.Media.GeoLive.Period != 3600 {
		t.Fatalf("edit = %+v err=%v", moved.Media, err)
	}
	stopped, err := fixture.router.BotAPIEditMessageLiveLocation(fixture.ctx, fixture.bot.ID, fixture.owner.ID, sent.ID, domain.BotAPILiveLocationEdit{Stop: true}, false, nil)
	if err != nil || stopped.Media == nil || stopped.Media.GeoLive == nil || stopped.Media.GeoLive.Period >= 3600 {
		t.Fatalf("stop = %+v err=%v", stopped.Media, err)
	}
	time.Sleep(1100 * time.Millisecond)
	_, err = fixture.router.BotAPIEditMessageLiveLocation(fixture.ctx, fixture.bot.ID, fixture.owner.ID, sent.ID, domain.BotAPILiveLocationEdit{Latitude: 1, Longitude: 1}, false, nil)
	wantBotAPIErr(t, "edit stopped", err, botAPIErrEditExpired)
	text, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "plain", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fixture.router.BotAPIEditMessageLiveLocation(fixture.ctx, fixture.bot.ID, fixture.owner.ID, text.ID, domain.BotAPILiveLocationEdit{Stop: true}, false, nil)
	wantBotAPIErr(t, "stop text", err, "MESSAGE_ID_INVALID")
}

func TestBotAPINextLiveLocationLimits(t *testing.T) {
	current := domain.MessageGeoLive{Geo: domain.MessageGeoPoint{AccessHash: 1}, Period: 600}
	if _, err := botAPINextLiveLocation(current, 1000, 1700, domain.BotAPILiveLocationEdit{Latitude: 1}); err == nil {
		t.Fatal("expired live location edited")
	}
	next, err := botAPINextLiveLocation(current, 1000, 1100, domain.BotAPILiveLocationEdit{Latitude: 1, LivePeriod: 3600})
	if err != nil || next.Period != 3600 || next.Geo.AccessHash != 1 {
		t.Fatalf("extend = %+v err=%v", next, err)
	}
	if _, err := botAPINextLiveLocation(current, 1000, 1100, domain.BotAPILiveLocationEdit{LivePeriod: 600 + 86401}); err == nil {
		t.Fatal("live_period extended by more than a day")
	}
	if _, err := botAPINextLiveLocation(current, 1000, 1100, domain.BotAPILiveLocationEdit{LivePeriod: 90}); err == nil {
		t.Fatal("live_period that already ended accepted")
	}
}

func TestBotAPISetMessageReaction(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	res, err := fixture.messages.SendPrivateText(fixture.ctx, fixture.owner.ID, domain.SendPrivateTextRequest{
		SenderUserID: fixture.owner.ID, RecipientUserID: fixture.bot.ID, RandomID: 9301, Message: "react to me", Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatal(err)
	}
	botMsgID := res.RecipientMessage.ID
	ok, err := fixture.router.BotAPISetMessageReaction(fixture.ctx, fixture.bot.ID, fixture.owner.ID, botMsgID,
		[]domain.MessageReaction{{Type: domain.MessageReactionEmoji, Emoticon: "👍"}}, false)
	if err != nil || !ok {
		t.Fatalf("setMessageReaction: %v %v", ok, err)
	}
	list, err := fixture.messages.GetMessages(fixture.ctx, fixture.owner.ID, []int{res.SenderMessage.ID})
	if err != nil || len(list.Messages) != 1 || list.Messages[0].Reactions == nil || len(list.Messages[0].Reactions.Results) != 1 {
		t.Fatalf("owner message reactions = %+v err=%v", list.Messages, err)
	}
	_, err = fixture.router.BotAPISetMessageReaction(fixture.ctx, fixture.bot.ID, fixture.owner.ID, botMsgID,
		[]domain.MessageReaction{{Type: domain.MessageReactionEmoji, Emoticon: "🦄"}}, false)
	wantBotAPIErr(t, "unknown emoji", err, botAPIErrReactionInvalid)
	_, err = fixture.router.BotAPISetMessageReaction(fixture.ctx, fixture.bot.ID, fixture.owner.ID, botMsgID,
		[]domain.MessageReaction{{Type: domain.MessageReactionCustomEmoji, DocumentID: 42}}, false)
	wantBotAPIErr(t, "custom emoji not on the message", err, botAPIErrReactionInvalid)
	_, err = fixture.router.BotAPISetMessageReaction(fixture.ctx, fixture.bot.ID, fixture.owner.ID, botMsgID,
		[]domain.MessageReaction{{Type: domain.MessageReactionEmoji, Emoticon: "👍"}, {Type: domain.MessageReactionEmoji, Emoticon: "👍"}}, false)
	wantBotAPIErr(t, "two reactions", err, botAPIErrReactionsTooMany)
	// An empty list removes the bot's reaction.
	if ok, err := fixture.router.BotAPISetMessageReaction(fixture.ctx, fixture.bot.ID, fixture.owner.ID, botMsgID, nil, false); err != nil || !ok {
		t.Fatalf("clear reaction: %v %v", ok, err)
	}
	list, _ = fixture.messages.GetMessages(fixture.ctx, fixture.owner.ID, []int{res.SenderMessage.ID})
	if len(list.Messages) == 1 && list.Messages[0].Reactions != nil && len(list.Messages[0].Reactions.Results) != 0 {
		t.Fatalf("reaction not removed: %+v", list.Messages[0].Reactions)
	}
}

func TestBotAPIReplyParametersUsernameChat(t *testing.T) {
	fixture, _, _ := newMsgsFixture(t)
	_, err := fixture.router.BotAPISendMessage(fixture.ctx, fixture.bot.ID, fixture.owner.ID, "x", nil, nil, domain.BotAPISendOptions{
		Reply: domain.BotAPIReplyParameters{MessageID: 1, ChatUsername: "nosuchchat"},
	})
	wantBotAPIErr(t, "unknown username reply", err, "REPLY_MESSAGE_ID_INVALID")
}

func TestBotAPIVideoCoverAndThumbnail(t *testing.T) {
	fixture, files, _ := newMsgsFixture(t)
	if got := botAPIDocumentThumbnail("video", domain.BotAPIFileInput{Bytes: []byte("v"), Thumbnail: []byte("t")}); string(got) != "t" {
		t.Fatalf("thumbnail of an upload = %q", got)
	}
	if got := botAPIDocumentThumbnail("video", domain.BotAPIFileInput{LocationKey: "doc:1", Thumbnail: []byte("t")}); got != nil {
		t.Fatal("thumbnail kept for a file_id send")
	}
	if got := botAPIDocumentThumbnail("photo", domain.BotAPIFileInput{Bytes: []byte("v"), Thumbnail: []byte("t")}); got != nil {
		t.Fatal("thumbnail kept for a photo")
	}
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindDocument, Video: true, Document: &domain.Document{ID: 8500}}
	err := fixture.router.botAPIApplyVideoCover(fixture.ctx, fixture.bot.ID, "video", domain.BotAPIFileInput{
		StartTimestamp: 9, Cover: &domain.BotAPIFileInput{LocationKey: "photo:8600:x"},
	}, media)
	if err != nil || media.VideoCover == nil || media.VideoCover.ID != 8600 || media.VideoTimestamp != 9 {
		t.Fatalf("cover = %+v err=%v", media, err)
	}
	wire, ok := tgMessageMedia(media).(*tg.MessageMediaDocument)
	if !ok {
		t.Fatalf("tg media = %T", tgMessageMedia(media))
	}
	if cover, ok := wire.GetVideoCover(); !ok || cover == nil {
		t.Fatal("video_cover not projected to MTProto")
	}
	if start, ok := wire.GetVideoTimestamp(); !ok || start != 9 {
		t.Fatalf("video_timestamp = %d %v", start, ok)
	}
	_ = files
}
