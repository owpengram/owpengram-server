package postgres

import (
	"context"
	"strconv"
	"testing"

	"telesrv/internal/domain"
)

// wave5-joinq: guard bots, the bot setting and query state changes.
func TestJoinRequestQueryStore(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	bots := NewBotStore(pool)
	owner := createTestUser(t, ctx, users, "+1779"+suffix+"01", "GuardOwner", "")
	applicant := createTestUser(t, ctx, users, "+1779"+suffix+"02", "Applicant", "")
	bot, _, err := bots.CreateBotAccount(ctx,
		domain.User{AccessHash: 8911, FirstName: "Guard", Username: "guard_" + suffix + "_bot"},
		domain.BotProfile{OwnerUserID: owner.ID, TokenSecret: "secret_" + suffix})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Guarded " + suffix, Megagroup: true, Date: 1700000000,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelID := created.Channel.ID
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		_, _ = pool.Exec(ctx, "DELETE FROM bots WHERE bot_user_id = $1", bot.ID)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, applicant.ID, bot.ID})
	})

	// The bot setting shows in the profile and bumps bot_info_version.
	before, _, _ := bots.GetBot(ctx, bot.ID)
	if before.JoinRequestQueries {
		t.Fatal("join request queries on by default")
	}
	version, err := bots.SetBotJoinRequestQueries(ctx, bot.ID, true)
	if err != nil || version == 0 {
		t.Fatalf("set join request queries = %d %v", version, err)
	}
	if after, _, _ := bots.GetBot(ctx, bot.ID); !after.JoinRequestQueries {
		t.Fatal("setting not stored")
	}
	if got, err := bots.GetBots(ctx, []int64{bot.ID}); err != nil || !got[bot.ID].JoinRequestQueries {
		t.Fatalf("batch profile = %+v %v", got[bot.ID], err)
	}

	store := NewJoinRequestQueryStore(pool)
	if got, err := store.ChannelGuardBot(ctx, channelID); err != nil || got != 0 {
		t.Fatalf("initial guard = %d %v", got, err)
	}
	if err := store.SetChannelGuardBot(ctx, channelID, bot.ID, 1700000001); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ChannelGuardBot(ctx, channelID); err != nil || got != bot.ID {
		t.Fatalf("guard = %d %v", got, err)
	}

	idBase, _ := strconv.ParseInt(suffix, 16, 64)
	q := domain.JoinRequestQuery{ID: 7000000000 + idBase*4, ChannelID: channelID, UserID: applicant.ID, BotUserID: bot.ID,
		InviteHash: "abc", State: domain.JoinRequestQueryPending, Date: 1700000010, AnswerDeadline: 1700000020}
	if err := store.CreateJoinRequestQuery(ctx, q); err != nil {
		t.Fatalf("create query: %v", err)
	}
	if err := store.CreateJoinRequestQuery(ctx, q); err == nil {
		t.Fatal("duplicate query id accepted")
	}
	if got, found, err := store.JoinRequestQuery(ctx, q.ID); err != nil || !found || got.State != domain.JoinRequestQueryPending || got.InviteHash != "abc" || got.UpdatedAt != q.Date {
		t.Fatalf("query = %+v %v %v", got, found, err)
	}
	open := []domain.JoinRequestQueryState{domain.JoinRequestQueryPending, domain.JoinRequestQueryWebApp}
	web, ok, err := store.TransitionJoinRequestQuery(ctx, q.ID, open, domain.JoinRequestQueryWebApp, "https://example.com/app", 1700000011)
	if err != nil || !ok || web.WebAppURL != "https://example.com/app" || web.UpdatedAt != 1700000011 {
		t.Fatalf("to web app = %+v %v %v", web, ok, err)
	}
	// An empty URL keeps the stored one.
	if done, ok, err := store.TransitionJoinRequestQuery(ctx, q.ID, open, domain.JoinRequestQueryApproved, "", 1700000012); err != nil || !ok || done.WebAppURL != web.WebAppURL {
		t.Fatalf("to approved = %+v %v %v", done, ok, err)
	}
	// A closed query does not move again.
	if _, ok, err := store.TransitionJoinRequestQuery(ctx, q.ID, open, domain.JoinRequestQueryDeclined, "", 1700000013); err != nil || ok {
		t.Fatalf("closed query moved: %v %v", ok, err)
	}
	if _, ok, err := store.TransitionJoinRequestQuery(ctx, 1, open, domain.JoinRequestQueryDeclined, "", 1700000013); err != nil || ok {
		t.Fatalf("unknown query moved: %v %v", ok, err)
	}
	second := q
	second.ID++
	second.Date = 1700000030
	second.State = domain.JoinRequestQueryQueued
	if err := store.CreateJoinRequestQuery(ctx, second); err != nil {
		t.Fatal(err)
	}
	if latest, found, err := store.LatestJoinRequestQuery(ctx, channelID, applicant.ID); err != nil || !found || latest.ID != second.ID {
		t.Fatalf("latest = %+v %v %v", latest, found, err)
	}
	if list, err := store.ChannelJoinRequestQueries(ctx, channelID, []domain.JoinRequestQueryState{domain.JoinRequestQueryQueued, domain.JoinRequestQueryPending}); err != nil || len(list) != 1 || list[0].ID != second.ID {
		t.Fatalf("open list = %+v %v", list, err)
	}
	if err := store.SetChannelGuardBot(ctx, channelID, 0, 1700000040); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.ChannelGuardBot(ctx, channelID); got != 0 {
		t.Fatalf("guard after clearing = %d", got)
	}
	// Deleting the chat removes its guard bot and queries.
	if err := store.SetChannelGuardBot(ctx, channelID, bot.ID, 1700000050); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM chat_join_request_queries WHERE channel_id = $1) + (SELECT count(*) FROM channel_guard_bots WHERE channel_id = $1)", channelID).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows after channel delete = %d %v", rows, err)
	}
}
