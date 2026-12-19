package rpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestSuggestedPostApprovalUpdatesFailsClosedOnIncompleteUserEnvelope(t *testing.T) {
	const (
		viewerID    = int64(1000000401)
		savedPeerID = int64(1000000402)
		monoforumID = int64(1000000491)
	)
	router := New(Config{}, Deps{Users: mapUsersService{users: map[int64]domain.User{
		viewerID: {ID: viewerID, FirstName: "viewer"},
	}}}, zaptest.NewLogger(t), clock.System)
	savedPeer := domain.Peer{Type: domain.PeerTypeUser, ID: savedPeerID}
	message := domain.ChannelMessage{
		ChannelID: monoforumID, ID: 1, SenderUserID: viewerID,
		From: domain.Peer{Type: domain.PeerTypeUser, ID: viewerID}, SavedPeer: savedPeer,
		Date: 1700000800,
	}
	result := domain.ToggleSuggestedPostApprovalResult{
		Monoforum: domain.Channel{ID: monoforumID, Monoforum: true}, SavedPeer: savedPeer,
		OriginalMessage: message,
		OriginalEvent:   domain.ChannelUpdateEvent{ChannelID: monoforumID, Type: domain.ChannelUpdateEditMessage, Pts: 3, PtsCount: 1, Message: message},
	}

	updates, err := router.suggestedPostApprovalUpdatesStrict(context.Background(), viewerID, result)
	if !errors.Is(err, ErrDurableUserProjectionIncomplete) || updates != nil {
		t.Fatalf("suggested-post strict envelope = %T, %v; want nil ErrDurableUserProjectionIncomplete", updates, err)
	}
}

func TestMessagesToggleSuggestedPostApprovalRegisteredAndProjectsLifecycle(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	owner, err := users.Create(ctx, domain.User{AccessHash: 101, Phone: "15551110001", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	subscriber, err := users.Create(ctx, domain.User{AccessHash: 102, Phone: "15551110002", FirstName: "Subscriber"})
	if err != nil {
		t.Fatal(err)
	}
	channelsStore := memory.NewChannelStore()
	channels := appchannels.NewService(channelsStore)
	created, err := channels.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{Title: "Suggested", Broadcast: true, Date: 1_700_000_000})
	if err != nil {
		t.Fatal(err)
	}
	enabled, err := channelsStore.SetPaidMessagesPrice(ctx, owner.ID, created.Channel.ID, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	mono, err := channelsStore.GetChannelByID(ctx, enabled.Channel.LinkedMonoforumID)
	if err != nil {
		t.Fatal(err)
	}
	saved := domain.Peer{Type: domain.PeerTypeUser, ID: subscriber.ID}
	suggestion, err := channels.SendMonoforumMessage(ctx, domain.SendMonoforumMessageRequest{MonoforumID: mono.ID, SenderUserID: subscriber.ID, SavedPeer: saved, RandomID: 91, Message: "RPC suggestion", SuggestedPost: &domain.SuggestedPost{}, Date: 1_700_000_100})
	if err != nil {
		t.Fatal(err)
	}
	router := New(Config{}, Deps{Users: appusers.NewService(users), Channels: channels}, zaptest.NewLogger(t), clock.System)
	req := &tg.MessagesToggleSuggestedPostApprovalRequest{Peer: &tg.InputPeerChannel{ChannelID: mono.ID, AccessHash: mono.AccessHash}, MsgID: suggestion.Message.ID}
	var raw bin.Buffer
	if err := req.Encode(&raw); err != nil {
		t.Fatal(err)
	}
	response, err := router.Dispatch(WithLayer(WithUserID(ctx, owner.ID), 228), [8]byte{}, 0, &raw)
	if err != nil {
		t.Fatalf("dispatch toggleSuggestedPostApproval: %v", err)
	}
	updates, ok := response.(*tg.Updates)
	if !ok {
		t.Fatalf("response=%T, want *tg.Updates", response)
	}
	var edited, approval, published bool
	for _, update := range updates.Updates {
		switch item := update.(type) {
		case *tg.UpdateEditChannelMessage:
			message, ok := item.Message.(*tg.Message)
			if ok && message.ID == suggestion.Message.ID {
				post, present := message.GetSuggestedPost()
				edited = present && post.GetAccepted()
			}
		case *tg.UpdateNewChannelMessage:
			switch message := item.Message.(type) {
			case *tg.MessageService:
				action, ok := message.Action.(*tg.MessageActionSuggestedPostApproval)
				if ok {
					scheduleDate, hasScheduleDate := action.GetScheduleDate()
					approval = !action.Rejected && !action.BalanceTooLow && hasScheduleDate && scheduleDate > 0
				}
				if savedPeer, present := message.GetSavedPeerID(); !present {
					t.Fatalf("approval service missing saved_peer_id")
				} else if peer, ok := savedPeer.(*tg.PeerUser); !ok || peer.UserID != subscriber.ID {
					t.Fatalf("approval saved_peer=%#v", savedPeer)
				}
			case *tg.Message:
				published = message.PeerID.(*tg.PeerChannel).ChannelID == created.Channel.ID && message.Post && message.Message == "RPC suggestion"
			}
		}
	}
	if !edited || !approval || !published {
		t.Fatalf("updates missing edit/approval/publish: %#v", updates.Updates)
	}

	var retryRaw bin.Buffer
	if err := req.Encode(&retryRaw); err != nil {
		t.Fatal(err)
	}
	retry, err := router.Dispatch(WithLayer(WithUserID(ctx, owner.ID), 227), [8]byte{}, 0, &retryRaw)
	if err != nil {
		t.Fatalf("layer 227 retry: %v", err)
	}
	got, ok := retry.(*tg.Updates)
	if !ok {
		t.Fatalf("layer 227 response=%T", retry)
	}
	// Duplicate replay returns the persisted approval + published update to
	// the caller but is never fanned out again.
	if len(got.Updates) != 3 {
		t.Fatalf("layer 227 duplicate updates=%d, want 3", len(got.Updates))
	}
}

func TestMessagesToggleSuggestedPostApprovalAcceptsDelayedAbsoluteDate(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	owner, err := users.Create(ctx, domain.User{AccessHash: 111, Phone: "15551110111", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	subscriber, err := users.Create(ctx, domain.User{AccessHash: 112, Phone: "15551110112", FirstName: "Subscriber"})
	if err != nil {
		t.Fatal(err)
	}
	channelsStore := memory.NewChannelStore()
	channels := appchannels.NewService(channelsStore)
	created, err := channels.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{
		Title: "Delayed Suggested", Broadcast: true, Date: 1_700_030_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	enabled, err := channelsStore.SetPaidMessagesPrice(ctx, owner.ID, created.Channel.ID, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	mono, err := channelsStore.GetChannelByID(ctx, enabled.Channel.LinkedMonoforumID)
	if err != nil {
		t.Fatal(err)
	}
	saved := domain.Peer{Type: domain.PeerTypeUser, ID: subscriber.ID}
	suggestion, err := channels.SendMonoforumMessage(ctx, domain.SendMonoforumMessageRequest{
		MonoforumID: mono.ID, SenderUserID: subscriber.ID, SavedPeer: saved,
		RandomID: 101, Message: "delayed RPC suggestion", SuggestedPost: &domain.SuggestedPost{}, Date: 1_700_030_010,
	})
	if err != nil {
		t.Fatal(err)
	}

	const now = 1_700_030_100
	req := &tg.MessagesToggleSuggestedPostApprovalRequest{
		Peer:  &tg.InputPeerChannel{ChannelID: mono.ID, AccessHash: mono.AccessHash},
		MsgID: suggestion.Message.ID,
	}
	req.SetScheduleDate(now + 2*60)
	dispatch := func(t *testing.T, router *Router, layer int) *tg.Updates {
		t.Helper()
		var raw bin.Buffer
		if err := req.Encode(&raw); err != nil {
			t.Fatal(err)
		}
		response, err := router.Dispatch(WithLayer(WithUserID(ctx, owner.ID), layer), [8]byte{}, 0, &raw)
		if err != nil {
			t.Fatalf("dispatch delayed approval at Layer %d: %v", layer, err)
		}
		updates, ok := response.(*tg.Updates)
		if !ok {
			t.Fatalf("delayed approval response=%T", response)
		}
		return updates
	}
	first := dispatch(t, New(Config{}, Deps{
		Users: appusers.NewService(users), Channels: channels,
	}, zaptest.NewLogger(t), fixedClock{now: time.Unix(now, 0)}), 228)
	if len(first.Updates) != 2 {
		t.Fatalf("near-future approval updates=%d, want edit + approval service", len(first.Updates))
	}
	replay := dispatch(t, New(Config{}, Deps{
		Users: appusers.NewService(users), Channels: channels,
	}, zaptest.NewLogger(t), fixedClock{now: time.Unix(now+10*60, 0)}), 227)
	if len(replay.Updates) != 2 {
		t.Fatalf("late duplicate updates=%d, want persisted edit + approval service", len(replay.Updates))
	}

	due, err := channels.SendMonoforumMessage(ctx, domain.SendMonoforumMessageRequest{
		MonoforumID: mono.ID, SenderUserID: subscriber.ID, SavedPeer: saved,
		RandomID: 102, Message: "due RPC suggestion", SuggestedPost: &domain.SuggestedPost{}, Date: now + 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	dueReq := &tg.MessagesToggleSuggestedPostApprovalRequest{
		Peer:  &tg.InputPeerChannel{ChannelID: mono.ID, AccessHash: mono.AccessHash},
		MsgID: due.Message.ID,
	}
	dueReq.SetScheduleDate(now - 1)
	var dueRaw bin.Buffer
	if err := dueReq.Encode(&dueRaw); err != nil {
		t.Fatal(err)
	}
	response, err := New(Config{}, Deps{
		Users: appusers.NewService(users), Channels: channels,
	}, zaptest.NewLogger(t), fixedClock{now: time.Unix(now+2, 0)}).Dispatch(
		WithLayer(WithUserID(ctx, owner.ID), 228), [8]byte{}, 0, &dueRaw,
	)
	if err != nil {
		t.Fatalf("dispatch already-due approval: %v", err)
	}
	dueUpdates, ok := response.(*tg.Updates)
	if !ok || len(dueUpdates.Updates) != 3 {
		t.Fatalf("already-due response=%T %#v, want edit + approval + published", response, response)
	}
}

func TestSuggestedPostTLProjectionSeparatesSuggestionAndPublishedPaymentFlags(t *testing.T) {
	original := domain.ChannelMessage{ChannelID: 10, ID: 1, SenderUserID: 20, From: domain.Peer{Type: domain.PeerTypeUser, ID: 20}, SavedPeer: domain.Peer{Type: domain.PeerTypeUser, ID: 20}, Date: 100, Body: "proposal", SuggestedPost: &domain.SuggestedPost{Accepted: true, Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 10}}}
	proposal := tgChannelMessage(20, original).(*tg.Message)
	if _, present := proposal.GetSuggestedPost(); !present || proposal.GetPaidSuggestedPostStars() {
		t.Fatalf("proposal flags=%+v", proposal)
	}
	published := original
	published.ChannelID, published.ID, published.Post, published.SavedPeer = 11, 2, true, domain.Peer{}
	post := tgChannelMessage(20, published).(*tg.Message)
	if !post.GetPaidSuggestedPostStars() {
		t.Fatalf("published Stars post missing paid flag")
	}
	if _, present := post.GetSuggestedPost(); present {
		t.Fatalf("published post leaked suggested_post")
	}
	published.SuggestedPost.Price = &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceTON, Amount: 10_000_000}
	ton := tgChannelMessage(20, published).(*tg.Message)
	if !ton.GetPaidSuggestedPostTon() || ton.GetPaidSuggestedPostStars() {
		t.Fatalf("published TON flags=%+v", ton)
	}
}

func TestSuggestedPostApprovalScheduleDateSurvivesExactProfiles(t *testing.T) {
	action := tgChannelMessageAction(domain.ChannelMessageAction{
		Type:                      domain.ChannelActionSuggestedPostApproval,
		SuggestedPostScheduleDate: 1_700_000_200,
	})
	for _, profile := range []tlprofile.Profile{tlprofile.Profile227, tlprofile.Profile228} {
		wire := &bin.Buffer{}
		if err := tlprofile.EncodeObject(profile, action, wire); err != nil {
			t.Fatalf("encode Layer %d approval action: %v", profile, err)
		}
		decodedObject, err := tlprofile.DecodeObject(profile, &bin.Buffer{Buf: wire.Copy()}, tlprofile.Limits{})
		if err != nil {
			t.Fatalf("decode Layer %d approval action: %v", profile, err)
		}
		decoded, ok := decodedObject.(*tg.MessageActionSuggestedPostApproval)
		if !ok {
			t.Fatalf("decode Layer %d approval action = %T", profile, decodedObject)
		}
		date, present := decoded.GetScheduleDate()
		if !present || date != 1_700_000_200 {
			t.Fatalf("Layer %d approval date=%d/%v, want 1700000200/true", profile, date, present)
		}
	}
}

// suggested-money: the payer is told their new balance when the escrow is
// taken and when it is refunded; the admin who approves is not. The money
// service messages reach MTProto as messageActionSuggestedPostSuccess (the
// channel's share) and messageActionSuggestedPostRefund.
func TestSuggestedPostMoneyUpdatesForPayer(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	owner, err := users.Create(ctx, domain.User{AccessHash: 111, Phone: "15551120001", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	subscriber, err := users.Create(ctx, domain.User{AccessHash: 112, Phone: "15551120002", FirstName: "Payer"})
	if err != nil {
		t.Fatal(err)
	}
	channelsStore := memory.NewChannelStore()
	channels := appchannels.NewService(channelsStore)
	created, err := channels.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{Title: "Paid", Broadcast: true, Date: 1_700_000_000})
	if err != nil {
		t.Fatal(err)
	}
	enabled, err := channelsStore.SetPaidMessagesPrice(ctx, owner.ID, created.Channel.ID, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	mono, err := channelsStore.GetChannelByID(ctx, enabled.Channel.LinkedMonoforumID)
	if err != nil {
		t.Fatal(err)
	}
	router := New(Config{}, Deps{Users: appusers.NewService(users), Channels: channels}, zaptest.NewLogger(t), clock.System)
	saved := domain.Peer{Type: domain.PeerTypeUser, ID: subscriber.ID}
	balanceUpdate := func(updates *tg.Updates) (int64, bool) {
		for _, update := range updates.Updates {
			if item, ok := update.(*tg.UpdateStarsBalance); ok {
				return item.Balance.(*tg.StarsAmount).Amount, true
			}
		}
		return 0, false
	}
	suggestAndApprove := func(randomID int64) domain.ToggleSuggestedPostApprovalResult {
		t.Helper()
		suggestion, err := channels.SendMonoforumMessage(ctx, domain.SendMonoforumMessageRequest{MonoforumID: mono.ID, SenderUserID: subscriber.ID, SavedPeer: saved, RandomID: randomID, Message: "paid", SuggestedPost: &domain.SuggestedPost{Price: &domain.SuggestedPostPrice{Kind: domain.SuggestedPostPriceStars, Amount: 50}}, Date: int(time.Now().Unix())})
		if err != nil {
			t.Fatal(err)
		}
		req := &tg.MessagesToggleSuggestedPostApprovalRequest{Peer: &tg.InputPeerChannel{ChannelID: mono.ID, AccessHash: mono.AccessHash}, MsgID: suggestion.Message.ID}
		var raw bin.Buffer
		if err := req.Encode(&raw); err != nil {
			t.Fatal(err)
		}
		response, err := router.Dispatch(WithLayer(WithUserID(ctx, owner.ID), 228), [8]byte{}, 0, &raw)
		if err != nil {
			t.Fatalf("approve: %v", err)
		}
		if _, ok := balanceUpdate(response.(*tg.Updates)); ok {
			t.Fatalf("the approving admin got the payer's balance")
		}
		result, err := channelsStore.ToggleSuggestedPostApproval(ctx, domain.ToggleSuggestedPostApprovalRequest{UserID: owner.ID, MonoforumID: mono.ID, MessageID: suggestion.Message.ID, Date: int(time.Now().Unix())})
		if err != nil || !result.Duplicate || result.Published == nil {
			t.Fatalf("approval replay=%+v err=%v", result, err)
		}
		return result
	}

	first := suggestAndApprove(301)
	// The live approval result carries the balance; project it for the payer.
	first.PayerStarsBalance = new(int64)
	*first.PayerStarsBalance = domain.DefaultStarsStartingGrant - 50
	payerView, err := router.suggestedPostApprovalUpdatesStrict(ctx, subscriber.ID, first)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := balanceUpdate(payerView); !ok || got != domain.DefaultStarsStartingGrant-50 {
		t.Fatalf("payer balance update=%d/%v", got, ok)
	}

	// Deleted before the age: refund to the payer.
	if _, err := channels.DeleteMessages(ctx, owner.ID, domain.DeleteChannelMessagesRequest{ChannelID: created.Channel.ID, IDs: []int{first.Published.Message.ID}, Date: int(time.Now().Unix())}); err != nil {
		t.Fatal(err)
	}
	refunds, err := channelsStore.ProcessSuggestedPostLifecycle(ctx, domain.SuggestedPostLifecycleRequest{Now: int(time.Now().Unix()) + 1, Limit: 10})
	if err != nil || len(refunds) != 1 {
		t.Fatalf("refunds=%+v err=%v", refunds, err)
	}
	payerView, err = router.suggestedPostApprovalUpdatesStrict(ctx, subscriber.ID, refunds[0])
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := balanceUpdate(payerView); !ok || got != domain.DefaultStarsStartingGrant {
		t.Fatalf("payer refund balance update=%d/%v", got, ok)
	}
	adminView, err := router.suggestedPostApprovalUpdatesStrict(ctx, owner.ID, refunds[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := balanceUpdate(adminView); ok {
		t.Fatalf("admin got the payer's refund balance")
	}
	foundRefund := false
	for _, update := range adminView.Updates {
		if item, ok := update.(*tg.UpdateNewChannelMessage); ok {
			if service, ok := item.Message.(*tg.MessageService); ok {
				if action, ok := service.Action.(*tg.MessageActionSuggestedPostRefund); ok && !action.PayerInitiated {
					foundRefund = true
				}
			}
		}
	}
	if !foundRefund {
		t.Fatalf("refund service message missing: %#v", adminView.Updates)
	}

	// Live for the whole age: success with the channel's share.
	suggestAndApprove(302)
	paid, err := channelsStore.ProcessSuggestedPostLifecycle(ctx, domain.SuggestedPostLifecycleRequest{Now: int(time.Now().Unix()) + domain.SuggestedPostAgeMin + 5, Limit: 10})
	if err != nil || len(paid) != 1 {
		t.Fatalf("payout=%+v err=%v", paid, err)
	}
	view, err := router.suggestedPostApprovalUpdatesStrict(ctx, subscriber.ID, paid[0])
	if err != nil {
		t.Fatal(err)
	}
	foundSuccess := false
	for _, update := range view.Updates {
		if item, ok := update.(*tg.UpdateNewChannelMessage); ok {
			if service, ok := item.Message.(*tg.MessageService); ok {
				if action, ok := service.Action.(*tg.MessageActionSuggestedPostSuccess); ok {
					foundSuccess = action.Price.(*tg.StarsAmount).Amount == 42
				}
			}
		}
	}
	if !foundSuccess {
		t.Fatalf("success service message missing: %#v", view.Updates)
	}
}

// suggested-money: the payer's history shows the escrow as a payment to the
// channel and its return as a refund.
func TestSuggestedPostStarsTransactionsProjection(t *testing.T) {
	channel := domain.Peer{Type: domain.PeerTypeChannel, ID: 777}
	txns := tgStarsTransactions([]domain.StarsTransaction{
		{ID: 1, Amount: -30, Date: 10, Peer: channel, Reason: domain.StarsReasonSuggestedPost, Title: domain.SuggestedPostStarsTitle, LedgerKey: domain.SuggestedPostLedgerKey(5, 6, "escrow")},
		{ID: 2, Amount: 30, Date: 11, Peer: channel, Reason: domain.StarsReasonSuggestedPost, Title: domain.SuggestedPostStarsRefundTitle, LedgerKey: domain.SuggestedPostLedgerKey(5, 6, "refund")},
		{ID: 3, Amount: 25, Date: 12, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: 9}, Reason: domain.StarsReasonSuggestedPost, LedgerKey: domain.SuggestedPostLedgerKey(5, 6, "payout")},
	})
	if len(txns) != 3 || txns[0].Refund || !txns[1].Refund || txns[2].Refund {
		t.Fatalf("refund flags = %v/%v/%v", txns[0].Refund, txns[1].Refund, txns[2].Refund)
	}
	if peer, ok := txns[0].Peer.(*tg.StarsTransactionPeer); !ok || peer.Peer.(*tg.PeerChannel).ChannelID != 777 {
		t.Fatalf("escrow peer = %#v", txns[0].Peer)
	}
	if title, _ := txns[0].GetTitle(); title != domain.SuggestedPostStarsTitle {
		t.Fatalf("escrow title = %q", title)
	}
}
