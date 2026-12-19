package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave5-guest: guest mode switch, guest queries and guest answers.
func TestBotGuestModePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	alice, err := users.Create(ctx, domain.User{AccessHash: 9601, Phone: "+1960" + suffix + "01", FirstName: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := users.Create(ctx, domain.User{AccessHash: 9602, Phone: "+1960" + suffix + "02", FirstName: "Bob"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := users.Create(ctx, domain.User{AccessHash: 9603, Phone: "+1960" + suffix + "03", FirstName: "GuestBot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO bots (bot_user_id, owner_user_id, token_secret) VALUES ($1, $2, 'guest-secret')`, bot.ID, alice.ID); err != nil {
		t.Fatalf("seed bot: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET is_bot = true WHERE id = $1`, bot.ID); err != nil {
		t.Fatalf("mark bot: %v", err)
	}
	var channelID int64
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM bot_guest_queries WHERE bot_user_id = $1`, bot.ID)
		if channelID != 0 {
			_, _ = pool.Exec(bg, `DELETE FROM channels WHERE id = $1`, channelID)
		}
		_, _ = pool.Exec(bg, `DELETE FROM bots WHERE bot_user_id = $1`, bot.ID)
	})

	// The switch is read with the profile and bumps bot_info_version.
	bots := NewBotStore(pool)
	profile, found, err := bots.GetBot(ctx, bot.ID)
	if err != nil || !found || profile.GuestChat {
		t.Fatalf("default profile = %+v, %v, %v", profile, found, err)
	}
	v1, err := bots.SetBotGuestChat(ctx, bot.ID, true)
	if err != nil {
		t.Fatalf("set guest chat: %v", err)
	}
	if profile, _, _ := bots.GetBot(ctx, bot.ID); !profile.GuestChat {
		t.Fatalf("guest chat not stored")
	}
	if many, err := bots.GetBots(ctx, []int64{bot.ID}); err != nil || !many[bot.ID].GuestChat {
		t.Fatalf("batch profile = %+v, %v", many[bot.ID], err)
	}
	v2, err := bots.SetBotGuestChat(ctx, bot.ID, false)
	if err != nil || v2 <= v1 {
		t.Fatalf("second set = %d (first %d), %v", v2, v1, err)
	}
	if _, err := bots.SetBotGuestChat(ctx, -77, true); !errors.Is(err, domain.ErrBotNotFound) {
		t.Fatalf("unknown bot err = %v", err)
	}

	// Queries: single use, owned by their bot, released on failure, expire.
	queries := NewBotGuestQueryStore(pool)
	now := int(time.Now().Unix())
	q := domain.BotGuestQuery{ID: bot.ID*100 + 1, BotUserID: bot.ID, CallerUserID: alice.ID,
		Peer: domain.Peer{Type: domain.PeerTypeUser, ID: bob.ID}, MessageID: 5, ReplyToMessageID: 4,
		Date: now, ExpiresAt: now + domain.BotGuestQueryTTLSeconds}
	if err := queries.CreateBotGuestQuery(ctx, q); err != nil {
		t.Fatalf("create query: %v", err)
	}
	if err := queries.CreateBotGuestQuery(ctx, q); err == nil {
		t.Fatalf("duplicate query id accepted")
	}
	if _, found, err := queries.ClaimBotGuestQuery(ctx, alice.ID, q.ID, now); err != nil || found {
		t.Fatalf("claim by another user = %v, %v", found, err)
	}
	got, found, err := queries.ClaimBotGuestQuery(ctx, bot.ID, q.ID, now)
	if err != nil || !found || got.CallerUserID != alice.ID || got.Peer != q.Peer || got.MessageID != 5 || got.ReplyToMessageID != 4 || got.AnsweredAt != now {
		t.Fatalf("claim = %+v, %v, %v", got, found, err)
	}
	if _, found, _ := queries.ClaimBotGuestQuery(ctx, bot.ID, q.ID, now); found {
		t.Fatalf("query claimed twice")
	}
	if err := queries.ReleaseBotGuestQuery(ctx, bot.ID, q.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, found, _ := queries.ClaimBotGuestQuery(ctx, bot.ID, q.ID, now); !found {
		t.Fatalf("released query not claimable")
	}
	expired := q
	expired.ID, expired.Date, expired.ExpiresAt = q.ID+1, now-100, now-1
	if err := queries.CreateBotGuestQuery(ctx, expired); err != nil {
		t.Fatalf("create expired: %v", err)
	}
	if _, found, _ := queries.ClaimBotGuestQuery(ctx, bot.ID, expired.ID, now); found {
		t.Fatalf("expired query claimed")
	}
	next := q
	next.ID, next.Date, next.ExpiresAt = q.ID+2, now, now+60
	if err := queries.CreateBotGuestQuery(ctx, next); err != nil {
		t.Fatalf("create next: %v", err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM bot_guest_queries WHERE query_id = $1`, expired.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("expired row kept: %d, %v", left, err)
	}
	if err := queries.CreateBotGuestQuery(ctx, domain.BotGuestQuery{ID: 1}); !errors.Is(err, domain.ErrBotGuestQueryInvalid) {
		t.Fatalf("invalid query err = %v", err)
	}

	// A private guest answer: both boxes are authored by the bot.
	messages := NewMessageStore(pool)
	calling, err := messages.SendPrivateText(ctx, domain.SendPrivateTextRequest{
		SenderUserID: alice.ID, RecipientUserID: bob.ID, RandomID: 9601, Message: "@guestbot hi", Date: now,
	})
	if err != nil {
		t.Fatalf("calling message: %v", err)
	}
	answer, err := messages.SendPrivateText(ctx, domain.SendPrivateTextRequest{
		SenderUserID: alice.ID, RecipientUserID: bob.ID, RandomID: 9602, Message: "hello from the bot", Date: now + 1,
		ViaBotID: bot.ID, GuestBotID: bot.ID, ReplyTo: &domain.MessageReply{MessageID: calling.SenderMessage.ID},
	})
	if err != nil {
		t.Fatalf("guest answer: %v", err)
	}
	for _, box := range []struct {
		owner int64
		id    int
	}{{alice.ID, answer.SenderMessage.ID}, {bob.ID, answer.RecipientMessage.ID}} {
		list, err := messages.GetByIDs(ctx, box.owner, []int{box.id})
		if err != nil || len(list.Messages) != 1 {
			t.Fatalf("box of %d: %+v, %v", box.owner, list.Messages, err)
		}
		m := list.Messages[0]
		if m.From.ID != bot.ID || m.ViaBotID != bot.ID || m.GuestBotCaller() != alice.ID || m.ReplyTo == nil {
			t.Fatalf("box of %d = %+v", box.owner, m)
		}
	}

	// A group guest answer: the caller's rights, the bot as author, no slow
	// mode for the caller.
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: alice.ID, Title: "Guests " + suffix, Megagroup: true, Date: now,
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	channelID = created.Channel.ID
	if _, err := channels.InviteToChannel(ctx, channelID, alice.ID, []int64{bob.ID}, now); err != nil {
		t.Fatalf("invite bob: %v", err)
	}
	if _, err := channels.SetSlowMode(ctx, alice.ID, channelID, 60); err != nil {
		t.Fatalf("slow mode: %v", err)
	}
	first, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: bob.ID, ChannelID: channelID, RandomID: 9611, Message: "@guestbot summarize", Date: now,
	})
	if err != nil {
		t.Fatalf("bob's message: %v", err)
	}
	guest, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: bob.ID, ChannelID: channelID, RandomID: 9612, Message: "summary", Date: now + 1,
		ViaBotID: bot.ID, GuestBotID: bot.ID, ReplyTo: &domain.MessageReply{MessageID: first.Message.ID},
	})
	if err != nil {
		t.Fatalf("guest answer in slow mode: %v", err)
	}
	stored, err := channels.GetChannelMessages(ctx, alice.ID, channelID, []int{guest.Message.ID})
	if err != nil || len(stored.Messages) != 1 {
		t.Fatalf("stored answer: %+v, %v", stored.Messages, err)
	}
	m := stored.Messages[0]
	if m.From.ID != bot.ID || m.SenderUserID != bob.ID || m.ViaBotID != bot.ID || m.GuestBotCaller() != bob.ID {
		t.Fatalf("stored answer = %+v", m)
	}
	if _, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: bob.ID, ChannelID: channelID, RandomID: 9613, Message: "again", Date: now + 2,
	}); err == nil {
		t.Fatalf("bob's own slow mode was lifted by the guest answer")
	}
}
