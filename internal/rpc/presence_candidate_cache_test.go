package rpc

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appcontacts "telesrv/internal/app/contacts"
	appdialogs "telesrv/internal/app/dialogs"
	appmessages "telesrv/internal/app/messages"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestInvalidatePresenceCandidateCacheSkipsNonPositiveIDsAndIsConcurrentSafe(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	alice, err := userStore.Create(ctx, domain.User{AccessHash: 11, Phone: "15550002001", FirstName: "Alice"})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	contactStore := memory.NewContactStore()
	dialogStore := memory.NewDialogStore()
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Contacts: appcontacts.NewService(contactStore),
		Dialogs:  appdialogs.NewService(dialogStore),
	}, zaptest.NewLogger(t), fixedClock{now: time.Unix(1700000000, 0)})

	// Nil receiver and non-positive IDs must be safe no-ops.
	var nilRouter *Router
	nilRouter.invalidatePresenceCandidateCache(alice.ID, 0, -1)
	r.invalidatePresenceCandidateCache(0, -42)

	if got := r.presenceFanoutCandidates(ctx, alice.ID); len(got) != 0 {
		t.Fatalf("initial candidates = %v, want empty", got)
	}
	if _, ok := r.presenceCandidateCache.Load(alice.ID); !ok {
		t.Fatal("expected cache entry after presenceFanoutCandidates")
	}

	r.invalidatePresenceCandidateCache(0, -1, alice.ID)
	if _, ok := r.presenceCandidateCache.Load(alice.ID); ok {
		t.Fatal("expected cache entry to be evicted for positive user ID")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				_ = r.presenceFanoutCandidates(ctx, alice.ID)
				r.invalidatePresenceCandidateCache(0, -int64(worker+1), alice.ID)
			}
		}(i)
	}
	wg.Wait()
}

func TestPresenceCandidateCacheInvalidatedOnContactMutations(t *testing.T) {
	newFixture := func(t *testing.T) (context.Context, *Router, *memory.ContactStore, *captureSessions, domain.User, domain.User) {
		t.Helper()
		ctx := context.Background()
		userStore := memory.NewUserStore()
		alice, err := userStore.Create(ctx, domain.User{AccessHash: 11, Phone: "15550002101", FirstName: "Alice"})
		if err != nil {
			t.Fatalf("create alice: %v", err)
		}
		bob, err := userStore.Create(ctx, domain.User{AccessHash: 22, Phone: "15550002102", FirstName: "Bob"})
		if err != nil {
			t.Fatalf("create bob: %v", err)
		}
		contactStore := memory.NewContactStore()
		dialogStore := memory.NewDialogStore()
		sessions := &captureSessions{onlineUserIDs: []int64{alice.ID, bob.ID}}
		r := New(Config{}, Deps{
			Users:    appusers.NewService(userStore),
			Contacts: appcontacts.NewService(contactStore, userStore),
			Dialogs:  appdialogs.NewService(dialogStore),
			Sessions: sessions,
		}, zaptest.NewLogger(t), fixedClock{now: time.Unix(1700000000, 0)})
		return ctx, r, contactStore, sessions, alice, bob
	}

	t.Run("AddContact", func(t *testing.T) {
		ctx, r, _, sessions, alice, bob := newFixture(t)
		aliceCtx := WithSessionID(WithUserID(ctx, alice.ID), 101)

		// Warm empty cache before adding the contact.
		if ok, err := r.onAccountUpdateStatus(aliceCtx, false); err != nil || !ok {
			t.Fatalf("initial updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{alice.ID}) {
			t.Fatalf("initial pushed users = %v, want only self", got)
		}
		sessions.clearMessages()

		if _, err := r.onContactsAddContact(aliceCtx, &tg.ContactsAddContactRequest{
			ID:        &tg.InputUser{UserID: bob.ID, AccessHash: bob.AccessHash},
			FirstName: "Bob",
		}); err != nil {
			t.Fatalf("addContact: %v", err)
		}

		// With frozen clock (still well within the 2m TTL), status update must reach bob immediately.
		if got := r.presenceFanoutCandidates(ctx, alice.ID); !reflect.DeepEqual(got, []int64{bob.ID}) {
			t.Fatalf("candidates after addContact = %v, want [%d]", got, bob.ID)
		}
		sessions.clearMessages()
		if ok, err := r.onAccountUpdateStatus(aliceCtx, true); err != nil || !ok {
			t.Fatalf("offline updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{alice.ID, bob.ID}) {
			t.Fatalf("pushed users after addContact = %v, want [%d %d]", got, alice.ID, bob.ID)
		}
		update := pushedUserStatus(t, sessions.lastUserPush())
		if update.UserID != alice.ID {
			t.Fatalf("pushed status user = %d, want %d", update.UserID, alice.ID)
		}
	})

	t.Run("ImportContacts", func(t *testing.T) {
		ctx, r, _, sessions, alice, bob := newFixture(t)
		aliceCtx := WithSessionID(WithUserID(ctx, alice.ID), 102)

		if ok, err := r.onAccountUpdateStatus(aliceCtx, false); err != nil || !ok {
			t.Fatalf("initial updateStatus: ok=%v err=%v", ok, err)
		}
		sessions.clearMessages()

		imported, err := r.onContactsImportContacts(aliceCtx, []tg.InputPhoneContact{{
			ClientID:  1,
			Phone:     bob.Phone,
			FirstName: "Bob",
		}})
		if err != nil {
			t.Fatalf("importContacts: %v", err)
		}
		if len(imported.Imported) != 1 || imported.Imported[0].UserID != bob.ID {
			t.Fatalf("imported = %+v, want user %d", imported.Imported, bob.ID)
		}

		if got := r.presenceFanoutCandidates(ctx, alice.ID); !reflect.DeepEqual(got, []int64{bob.ID}) {
			t.Fatalf("candidates after importContacts = %v, want [%d]", got, bob.ID)
		}
		sessions.clearMessages()
		if ok, err := r.onAccountUpdateStatus(aliceCtx, true); err != nil || !ok {
			t.Fatalf("offline updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{alice.ID, bob.ID}) {
			t.Fatalf("pushed users after importContacts = %v, want [%d %d]", got, alice.ID, bob.ID)
		}
	})

	t.Run("AcceptContact", func(t *testing.T) {
		ctx, r, contactStore, sessions, alice, bob := newFixture(t)
		aliceCtx := WithSessionID(WithUserID(ctx, alice.ID), 103)
		bobCtx := WithSessionID(WithUserID(ctx, bob.ID), 104)

		// Seed one-way contact alice -> bob; bob has no contacts yet.
		if _, err := contactStore.Upsert(ctx, alice.ID, domain.ContactInput{
			ContactUserID: bob.ID,
			FirstName:     "Bob",
		}); err != nil {
			t.Fatalf("seed one-way contact: %v", err)
		}

		// Warm bob's empty candidate cache.
		if ok, err := r.onAccountUpdateStatus(bobCtx, false); err != nil || !ok {
			t.Fatalf("initial bob updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{bob.ID}) {
			t.Fatalf("initial bob pushed users = %v, want only self", got)
		}
		sessions.clearMessages()

		// AcceptContact adds the reciprocal contact on bob's side.
		if _, err := r.onContactsAcceptContact(aliceCtx, &tg.InputUser{UserID: bob.ID, AccessHash: bob.AccessHash}); err != nil {
			t.Fatalf("acceptContact: %v", err)
		}

		if got := r.presenceFanoutCandidates(ctx, bob.ID); !reflect.DeepEqual(got, []int64{alice.ID}) {
			t.Fatalf("bob candidates after acceptContact = %v, want [%d]", got, alice.ID)
		}
		sessions.clearMessages()
		if ok, err := r.onAccountUpdateStatus(bobCtx, true); err != nil || !ok {
			t.Fatalf("bob offline updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{bob.ID, alice.ID}) {
			t.Fatalf("bob pushed users after acceptContact = %v, want [%d %d]", got, bob.ID, alice.ID)
		}
	})

	t.Run("DeleteContacts", func(t *testing.T) {
		ctx, r, contactStore, sessions, alice, bob := newFixture(t)
		aliceCtx := WithSessionID(WithUserID(ctx, alice.ID), 105)

		if _, err := contactStore.Upsert(ctx, alice.ID, domain.ContactInput{
			ContactUserID: bob.ID,
			FirstName:     "Bob",
		}); err != nil {
			t.Fatalf("seed contact: %v", err)
		}
		if got := r.presenceFanoutCandidates(ctx, alice.ID); !reflect.DeepEqual(got, []int64{bob.ID}) {
			t.Fatalf("warmed candidates = %v, want [%d]", got, bob.ID)
		}

		if _, err := r.onContactsDeleteContacts(aliceCtx, []tg.InputUserClass{
			&tg.InputUser{UserID: bob.ID, AccessHash: bob.AccessHash},
		}); err != nil {
			t.Fatalf("deleteContacts: %v", err)
		}

		if got := r.presenceFanoutCandidates(ctx, alice.ID); len(got) != 0 {
			t.Fatalf("candidates after deleteContacts = %v, want empty", got)
		}
		sessions.clearMessages()
		if ok, err := r.onAccountUpdateStatus(aliceCtx, false); err != nil || !ok {
			t.Fatalf("updateStatus after deleteContacts: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{alice.ID}) {
			t.Fatalf("pushed users after deleteContacts = %v, want only self", got)
		}
	})
}

func TestPresenceCandidateCacheInvalidatedOnPrivateDialogChanges(t *testing.T) {
	newFixture := func(t *testing.T) (context.Context, *Router, *captureSessions, domain.User, domain.User, domain.User) {
		t.Helper()
		ctx := context.Background()
		userStore := memory.NewUserStore()
		alice, err := userStore.Create(ctx, domain.User{AccessHash: 11, Phone: "15550002201", FirstName: "Alice"})
		if err != nil {
			t.Fatalf("create alice: %v", err)
		}
		bob, err := userStore.Create(ctx, domain.User{AccessHash: 22, Phone: "15550002202", FirstName: "Bob"})
		if err != nil {
			t.Fatalf("create bob: %v", err)
		}
		charlie, err := userStore.Create(ctx, domain.User{AccessHash: 33, Phone: "15550002203", FirstName: "Charlie"})
		if err != nil {
			t.Fatalf("create charlie: %v", err)
		}
		dialogStore := memory.NewDialogStore()
		messageStore := memory.NewMessageStore(dialogStore)
		sessions := &captureSessions{onlineUserIDs: []int64{alice.ID, bob.ID, charlie.ID}}
		r := New(Config{}, Deps{
			Users:    appusers.NewService(userStore),
			Contacts: appcontacts.NewService(memory.NewContactStore()),
			Dialogs:  appdialogs.NewService(dialogStore),
			Messages: appmessages.NewService(messageStore, dialogStore),
			Sessions: sessions,
		}, zaptest.NewLogger(t), fixedClock{now: time.Unix(1700000000, 0)})
		return ctx, r, sessions, alice, bob, charlie
	}

	t.Run("SendMessage", func(t *testing.T) {
		ctx, r, sessions, alice, bob, _ := newFixture(t)
		aliceCtx := WithSessionID(WithUserID(ctx, alice.ID), 201)
		bobCtx := WithSessionID(WithUserID(ctx, bob.ID), 202)

		// Warm empty candidate caches for both sender and recipient.
		if ok, err := r.onAccountUpdateStatus(aliceCtx, false); err != nil || !ok {
			t.Fatalf("alice initial updateStatus: ok=%v err=%v", ok, err)
		}
		if ok, err := r.onAccountUpdateStatus(bobCtx, false); err != nil || !ok {
			t.Fatalf("bob initial updateStatus: ok=%v err=%v", ok, err)
		}
		sessions.clearMessages()

		if _, err := r.onMessagesSendMessage(aliceCtx, &tg.MessagesSendMessageRequest{
			Peer:     &tg.InputPeerUser{UserID: bob.ID, AccessHash: bob.AccessHash},
			Message:  "hello bob",
			RandomID: 9001,
		}); err != nil {
			t.Fatalf("sendMessage: %v", err)
		}

		// Both sides now share a private dialog and must receive presence updates immediately.
		if got := r.presenceFanoutCandidates(ctx, alice.ID); !reflect.DeepEqual(got, []int64{bob.ID}) {
			t.Fatalf("alice candidates after sendMessage = %v, want [%d]", got, bob.ID)
		}
		if got := r.presenceFanoutCandidates(ctx, bob.ID); !reflect.DeepEqual(got, []int64{alice.ID}) {
			t.Fatalf("bob candidates after sendMessage = %v, want [%d]", got, alice.ID)
		}

		sessions.clearMessages()
		if ok, err := r.onAccountUpdateStatus(aliceCtx, true); err != nil || !ok {
			t.Fatalf("alice offline updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{alice.ID, bob.ID}) {
			t.Fatalf("alice pushed users = %v, want [%d %d]", got, alice.ID, bob.ID)
		}

		sessions.clearMessages()
		if ok, err := r.onAccountUpdateStatus(bobCtx, true); err != nil || !ok {
			t.Fatalf("bob offline updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{bob.ID, alice.ID}) {
			t.Fatalf("bob pushed users = %v, want [%d %d]", got, bob.ID, alice.ID)
		}
	})

	t.Run("ForwardMessages", func(t *testing.T) {
		ctx, r, sessions, alice, _, charlie := newFixture(t)
		aliceCtx := WithSessionID(WithUserID(ctx, alice.ID), 203)
		charlieCtx := WithSessionID(WithUserID(ctx, charlie.ID), 204)

		// Seed a Saved Messages source message for alice; neither alice nor charlie has peer candidates.
		seed, err := r.sendPrivateText(aliceCtx, alice.ID, domain.SendPrivateTextRequest{
			SenderUserID:    alice.ID,
			RecipientUserID: alice.ID,
			RandomID:        9002,
			Message:         "note",
			Date:            1700000000,
		})
		if err != nil {
			t.Fatalf("seed saved message: %v", err)
		}

		if ok, err := r.onAccountUpdateStatus(aliceCtx, false); err != nil || !ok {
			t.Fatalf("alice initial updateStatus: ok=%v err=%v", ok, err)
		}
		if ok, err := r.onAccountUpdateStatus(charlieCtx, false); err != nil || !ok {
			t.Fatalf("charlie initial updateStatus: ok=%v err=%v", ok, err)
		}
		sessions.clearMessages()

		if _, err := r.onMessagesForwardMessages(aliceCtx, &tg.MessagesForwardMessagesRequest{
			FromPeer: &tg.InputPeerSelf{},
			ID:       []int{seed.SenderMessage.ID},
			RandomID: []int64{9003},
			ToPeer:   &tg.InputPeerUser{UserID: charlie.ID, AccessHash: charlie.AccessHash},
		}); err != nil {
			t.Fatalf("forwardMessages: %v", err)
		}

		if got := r.presenceFanoutCandidates(ctx, charlie.ID); !reflect.DeepEqual(got, []int64{alice.ID}) {
			t.Fatalf("charlie candidates after forwardMessages = %v, want [%d]", got, alice.ID)
		}
		sessions.clearMessages()
		if ok, err := r.onAccountUpdateStatus(charlieCtx, true); err != nil || !ok {
			t.Fatalf("charlie offline updateStatus: ok=%v err=%v", ok, err)
		}
		if got := sessions.pushedUserIDs(); !reflect.DeepEqual(got, []int64{charlie.ID, alice.ID}) {
			t.Fatalf("charlie pushed users = %v, want [%d %d]", got, charlie.ID, alice.ID)
		}
	})

	t.Run("DeleteHistory", func(t *testing.T) {
		ctx, r, _, alice, bob, _ := newFixture(t)
		aliceCtx := WithSessionID(WithUserID(ctx, alice.ID), 205)

		if _, err := r.onMessagesSendMessage(aliceCtx, &tg.MessagesSendMessageRequest{
			Peer:     &tg.InputPeerUser{UserID: bob.ID, AccessHash: bob.AccessHash},
			Message:  "temporary chat",
			RandomID: 9004,
		}); err != nil {
			t.Fatalf("sendMessage: %v", err)
		}
		if got := r.presenceFanoutCandidates(ctx, alice.ID); !reflect.DeepEqual(got, []int64{bob.ID}) {
			t.Fatalf("warmed alice candidates = %v, want [%d]", got, bob.ID)
		}
		if got := r.presenceFanoutCandidates(ctx, bob.ID); !reflect.DeepEqual(got, []int64{alice.ID}) {
			t.Fatalf("warmed bob candidates = %v, want [%d]", got, alice.ID)
		}

		req := &tg.MessagesDeleteHistoryRequest{
			Peer:  &tg.InputPeerUser{UserID: bob.ID, AccessHash: bob.AccessHash},
			MaxID: 100,
		}
		req.SetRevoke(true)
		if _, err := r.onMessagesDeleteHistory(aliceCtx, req); err != nil {
			t.Fatalf("deleteHistory: %v", err)
		}

		if got := r.presenceFanoutCandidates(ctx, alice.ID); len(got) != 0 {
			t.Fatalf("alice candidates after deleteHistory = %v, want empty", got)
		}
		if got := r.presenceFanoutCandidates(ctx, bob.ID); len(got) != 0 {
			t.Fatalf("bob candidates after deleteHistory = %v, want empty", got)
		}
	})
}
