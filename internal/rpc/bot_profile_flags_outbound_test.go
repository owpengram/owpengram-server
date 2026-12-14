package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/proto"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	botsapp "telesrv/internal/app/bots"
	appcontacts "telesrv/internal/app/contacts"
	appdialogs "telesrv/internal/app/dialogs"
	appmessages "telesrv/internal/app/messages"
	appupdates "telesrv/internal/app/updates"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// requireGeoBotFlags fails unless users carries @geo with its full inline bot
// profile flags. A stripped copy overwrites the client's cached user: DrKLO
// then stops treating @geo as an inline bot (MentionsAdapter needs
// bot_inline_placeholder) and iOS stops attaching geo_point.
func requireGeoBotFlags(t *testing.T, label string, users []tg.UserClass) {
	t.Helper()
	u := requireInlineGeoBotFlags(t, label, users, domain.VenueBotUserID, "Search places")
	if !u.BotNochats {
		t.Fatalf("%s: @geo user lost bot_nochats", label)
	}
}

func requireInlineGeoBotFlags(t *testing.T, label string, users []tg.UserClass, botID int64, wantPlaceholder string) *tg.User {
	t.Helper()
	for _, item := range users {
		u, ok := item.(*tg.User)
		if !ok || u.ID != botID {
			continue
		}
		placeholder, hasPlaceholder := u.GetBotInlinePlaceholder()
		if !u.Bot || !u.BotInlineGeo || !hasPlaceholder || placeholder != wantPlaceholder {
			t.Fatalf("%s: bot %d lost its profile flags: bot=%v inline_geo=%v placeholder=%q,%v",
				label, botID, u.Bot, u.BotInlineGeo, placeholder, hasPlaceholder)
		}
		return u
	}
	t.Fatalf("%s: bot %d missing from users vector (%d users)", label, botID, len(users))
	return nil
}

func dispatchBotFlagsRPC(t *testing.T, r *Router, userID int64, authKey [8]byte, sessionID int64, req bin.Encoder) *bin.Buffer {
	t.Helper()
	var in bin.Buffer
	if err := req.Encode(&in); err != nil {
		t.Fatalf("encode %T: %v", req, err)
	}
	ctx := WithSessionID(WithAuthKeyID(WithUserID(context.Background(), userID), authKey), sessionID)
	got, err := r.Dispatch(ctx, authKey, sessionID, &in)
	if err != nil {
		t.Fatalf("dispatch %T: %v", req, err)
	}
	var out bin.Buffer
	if err := got.Encode(&out); err != nil {
		t.Fatalf("encode %T result: %v", req, err)
	}
	return &out
}

// perUserCaptureSessions keeps every user push, so a later push to another
// user (the bot's chosen-result feedback) cannot hide the recipient's update.
type perUserCaptureSessions struct {
	*captureSessions
	byUser map[int64][]tg.UpdatesClass
}

func (s *perUserCaptureSessions) PushToUserExceptAuthKeySession(ctx context.Context, userID int64, excludeAuthKeyID [8]byte, excludeSessionID int64, t proto.MessageType, msg tg.UpdatesClass) (int, error) {
	s.mu.Lock()
	if s.byUser == nil {
		s.byUser = make(map[int64][]tg.UpdatesClass)
	}
	s.byUser[userID] = append(s.byUser[userID], msg)
	s.mu.Unlock()
	return s.captureSessions.PushToUserExceptAuthKeySession(ctx, userID, excludeAuthKeyID, excludeSessionID, t, msg)
}

func (s *perUserCaptureSessions) pushesFor(userID int64) []tg.UpdatesClass {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tg.UpdatesClass(nil), s.byUser[userID]...)
}

// TestGeoBotProfileFlagsSurviveEveryOutboundPath sends a message via @geo and
// checks that every path which later hands @geo's user object to a client
// carries its bot profile flags, on the wire: history, difference, dialogs,
// contacts.search, the sender's RPC result and the recipient's live push.
func TestGeoBotProfileFlagsSurviveEveryOutboundPath(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	botStore := memory.NewBotStore(users)
	dialogs := memory.NewDialogStore()
	messageStore := memory.NewMessageStore(dialogs)
	events := memory.NewUpdateEventStore()
	messageStore.AttachUpdateEventStore(events)
	bots := botsapp.NewService(users, botStore, messageStore, botsapp.WithVenueSearch(&venueRPCSearcher{}, nil, 0))
	sessions := &perUserCaptureSessions{captureSessions: &captureSessions{}}
	owner, err := users.Create(ctx, domain.User{AccessHash: 7401, Phone: "15550007401", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := users.Create(ctx, domain.User{AccessHash: 7402, Phone: "15550007402", FirstName: "Peer"})
	if err != nil {
		t.Fatal(err)
	}
	sessions.onlineUserIDs = []int64{owner.ID, peer.ID}
	r := New(Config{DC: 2, IP: "127.0.0.1", Port: 2398}, Deps{
		Users:                   appusers.NewService(users),
		Bots:                    bots,
		ServiceBotInlineResults: bots,
		Messages:                appmessages.NewService(messageStore, dialogs),
		Dialogs:                 appdialogs.NewService(dialogs),
		Contacts:                appcontacts.NewService(memory.NewContactStore(), users),
		Updates:                 appupdates.NewService(memory.NewUpdateStateStore(), events),
		Sessions:                sessions,
	}, zaptest.NewLogger(t), clock.System)
	ownerAuth, peerAuth := [8]byte{7, 4, 1}, [8]byte{7, 4, 2}

	query := &tg.MessagesGetInlineBotResultsRequest{
		Bot:  inputUser(domain.VenueBotUser()),
		Peer: inputPeerUser(peer),
	}
	query.SetGeoPoint(&tg.InputGeoPoint{Lat: 50.4501, Long: 30.5234})
	var results tg.MessagesBotResults
	if err := results.Decode(dispatchBotFlagsRPC(t, r, owner.ID, ownerAuth, 1, query)); err != nil {
		t.Fatalf("decode messages.botResults: %v", err)
	}
	requireGeoBotFlags(t, "messages.getInlineBotResults", results.Users)

	sessions.clearMessages()
	sent, err := tg.DecodeUpdates(dispatchBotFlagsRPC(t, r, owner.ID, ownerAuth, 1, &tg.MessagesSendInlineBotResultRequest{
		Peer: inputPeerUser(peer), RandomID: 74001, QueryID: results.QueryID, ID: "node/1",
	}))
	if err != nil {
		t.Fatalf("decode sendInlineBotResult updates: %v", err)
	}
	if carrier, ok := sent.(outboundUsersCarrier); ok {
		requireGeoBotFlags(t, "messages.sendInlineBotResult result", carrier.GetUsers())
	} else {
		t.Fatalf("sendInlineBotResult result = %T, want an updates envelope with users", sent)
	}
	// The recipient's live updateNewMessage is built by the outbox update
	// builder (production's reliable private delivery) from the stored event.
	peerList, err := r.deps.Messages.GetHistory(WithUserID(ctx, peer.ID), peer.ID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}, Limit: 10,
	})
	if err != nil || len(peerList.Messages) != 1 || peerList.Messages[0].ViaBotID != domain.VenueBotUserID {
		t.Fatalf("recipient history = %+v, %v; want one message via @geo", peerList.Messages, err)
	}
	received := peerList.Messages[0]
	built, err := r.BuildOutboxUpdates(ctx, []OutboxUpdateRequest{{
		TargetUserID: peer.ID,
		Event: domain.UpdateEvent{
			UserID: peer.ID, Type: domain.UpdateEventNewMessage,
			Pts: received.Pts, PtsCount: 1, Date: received.Date, Message: received,
		},
	}})
	if err != nil || len(built) != 1 || built[0] == nil {
		t.Fatalf("BuildOutboxUpdates = %+v, %v", built, err)
	}
	requireGeoBotFlags(t, "outbox updateNewMessage to recipient", built[0].Users)

	// Any other pushed envelope that carries a bare-projected @geo is decorated
	// at the push sink.
	r.pushUserUpdates(ctx, peer.ID, &tg.Updates{Users: []tg.UserClass{tgUser(domain.VenueBotUser())}})
	pushes := sessions.pushesFor(peer.ID)
	if len(pushes) == 0 {
		t.Fatal("no live push captured for the recipient")
	}
	pushed, ok := pushes[len(pushes)-1].(*tg.Updates)
	if !ok {
		t.Fatalf("pushed update = %T, want updates", pushes[len(pushes)-1])
	}
	requireGeoBotFlags(t, "pushUserUpdates sink", pushed.Users)

	history, err := tg.DecodeMessagesMessages(dispatchBotFlagsRPC(t, r, peer.ID, peerAuth, 2, &tg.MessagesGetHistoryRequest{
		Peer: inputPeerUser(owner), Limit: 20,
	}))
	if err != nil {
		t.Fatalf("decode messages.getHistory: %v", err)
	}
	historyUsers, _ := history.(outboundUsersCarrier)
	if historyUsers == nil {
		t.Fatalf("messages.getHistory = %T", history)
	}
	requireGeoBotFlags(t, "messages.getHistory", historyUsers.GetUsers())

	diff, err := tg.DecodeUpdatesDifference(dispatchBotFlagsRPC(t, r, peer.ID, peerAuth, 2, &tg.UpdatesGetDifferenceRequest{Pts: 0, Date: 1}))
	if err != nil {
		t.Fatalf("decode updates.getDifference: %v", err)
	}
	diffUsers, _ := diff.(outboundUsersCarrier)
	if diffUsers == nil {
		t.Fatalf("updates.getDifference = %T", diff)
	}
	requireGeoBotFlags(t, "updates.getDifference", diffUsers.GetUsers())

	dialogsRes, err := tg.DecodeMessagesDialogs(dispatchBotFlagsRPC(t, r, peer.ID, peerAuth, 2, &tg.MessagesGetDialogsRequest{
		OffsetPeer: &tg.InputPeerEmpty{}, Limit: 20,
	}))
	if err != nil {
		t.Fatalf("decode messages.getDialogs: %v", err)
	}
	dialogUsers, _ := dialogsRes.(outboundUsersCarrier)
	if dialogUsers == nil {
		t.Fatalf("messages.getDialogs = %T", dialogsRes)
	}
	requireGeoBotFlags(t, "messages.getDialogs", dialogUsers.GetUsers())

	// contacts.search: the system @geo row is not in the memory user store, so
	// use an operator-created inline-geo bot found by username.
	searchBot, _, err := bots.CreateBot(ctx, owner.ID, "Nearby", "nearby_places_bot")
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	if _, err := bots.SetInlinePlaceholder(ctx, searchBot.ID, "Find nearby"); err != nil {
		t.Fatalf("set placeholder: %v", err)
	}
	if _, err := bots.SetInlineGeo(ctx, searchBot.ID, true); err != nil {
		t.Fatalf("set inline geo: %v", err)
	}
	var found tg.ContactsFound
	if err := found.Decode(dispatchBotFlagsRPC(t, r, peer.ID, peerAuth, 2, &tg.ContactsSearchRequest{Q: "nearby_places", Limit: 20})); err != nil {
		t.Fatalf("decode contacts.search: %v", err)
	}
	requireInlineGeoBotFlags(t, "contacts.search", found.Users, searchBot.ID, "Find nearby")

	usersVec := dispatchBotFlagsRPC(t, r, peer.ID, peerAuth, 2, &tg.UsersGetUsersRequest{ID: []tg.InputUserClass{inputUser(domain.VenueBotUser())}})
	var vec tg.UserClassVector
	if err := vec.Decode(usersVec); err != nil {
		t.Fatalf("decode users.getUsers: %v", err)
	}
	requireGeoBotFlags(t, "users.getUsers", vec.Elems)
}

// TestBotProfileFlagsOutboundShapes covers the result shapes the response
// boundary recognises and pins the cost: one batched profile read per pass,
// none when no bot is carried, and no rewrite of an already-flagged object.
func TestBotProfileFlagsOutboundShapes(t *testing.T) {
	users := memory.NewUserStore()
	bots := &countingBatchBotsService{Service: botsapp.NewService(users, memory.NewBotStore(users), memory.NewMessageStore(memory.NewDialogStore()))}
	r := New(Config{}, Deps{Users: appusers.NewService(users), Bots: bots}, zaptest.NewLogger(t), clock.System)
	ctx := context.Background()
	stripped := func() *tg.User { return tgUser(domain.VenueBotUser()) }
	human := func() *tg.User { return &tg.User{ID: 42, FirstName: "Human"} }

	cases := []struct {
		name  string
		value any
		users func(any) []tg.UserClass
	}{
		{"messages.messages", &tg.MessagesMessages{Users: []tg.UserClass{human(), stripped()}}, func(v any) []tg.UserClass { return v.(*tg.MessagesMessages).Users }},
		{"messages.channelMessages", &tg.MessagesChannelMessages{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.MessagesChannelMessages).Users }},
		{"updates.difference", &tg.UpdatesDifference{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.UpdatesDifference).Users }},
		{"updates.differenceSlice", &tg.UpdatesDifferenceSlice{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.UpdatesDifferenceSlice).Users }},
		{"updates.channelDifference", &tg.UpdatesChannelDifference{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.UpdatesChannelDifference).Users }},
		{"messages.dialogs", &tg.MessagesDialogsSlice{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.MessagesDialogsSlice).Users }},
		{"contacts.found", &tg.ContactsFound{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.ContactsFound).Users }},
		{"updates", &tg.Updates{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.Updates).Users }},
		{"updatesCombined", &tg.UpdatesCombined{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.UpdatesCombined).Users }},
		{"users.userFull", &tg.UsersUserFull{Users: []tg.UserClass{stripped()}}, func(v any) []tg.UserClass { return v.(*tg.UsersUserFull).Users }},
		{"Vector<User>", []tg.UserClass{stripped()}, func(v any) []tg.UserClass { return v.([]tg.UserClass) }},
		{"user", stripped(), func(v any) []tg.UserClass { return []tg.UserClass{v.(*tg.User)} }},
	}
	for _, tc := range cases {
		before := bots.batchCalls
		r.applyBotProfileFlagsToOutbound(ctx, tc.value)
		if bots.batchCalls-before != 1 || bots.singleCalls != 0 {
			t.Fatalf("%s: BotInfos calls = %d, BotInfo calls = %d, want 1 batch and no per-user reads", tc.name, bots.batchCalls-before, bots.singleCalls)
		}
		requireGeoBotFlags(t, tc.name, tc.users(tc.value))
	}

	before := bots.batchCalls
	r.applyBotProfileFlagsToOutbound(ctx, &tg.MessagesMessages{Users: []tg.UserClass{human()}}, &tg.Updates{}, &tg.UpdateShort{}, nil)
	if bots.batchCalls != before {
		t.Fatalf("no-bot payload made %d profile reads, want 0", bots.batchCalls-before)
	}

	// Several envelopes in one pass (an outbox claim) share one read.
	a, b := &tg.Updates{Users: []tg.UserClass{stripped()}}, &tg.Updates{Users: []tg.UserClass{stripped(), human()}}
	before = bots.batchCalls
	r.applyBotProfileFlagsToUpdatesBatch(ctx, []*tg.Updates{a, nil, b})
	if bots.batchCalls-before != 1 {
		t.Fatalf("outbox batch made %d profile reads, want 1", bots.batchCalls-before)
	}
	requireGeoBotFlags(t, "outbox batch a", a.Users)
	requireGeoBotFlags(t, "outbox batch b", b.Users)

	// An already-flagged object is not rewritten.
	flagged := stripped()
	r.applyBotProfileFlagsToOutbound(ctx, flagged)
	profile, _, _ := bots.Service.BotInfo(ctx, domain.VenueBotUserID)
	if botProfileFlagsMissing(flagged, profile) {
		t.Fatal("flags still missing after one pass")
	}
	if !botProfileFlagsMissing(stripped(), profile) {
		t.Fatal("stripped @geo user reported as already flagged")
	}
}
