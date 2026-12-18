package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func waitBotAPIInlineEvent(t *testing.T, r *Router, botID int64, kind domain.BotAPIUpdateKind) domain.UpdateEvent {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		events, err := r.BotAPIUpdates(context.Background(), botID, 0)
		if err != nil {
			t.Fatalf("BotAPIUpdates: %v", err)
		}
		for _, event := range events {
			if event.BotAPIEventKind == kind {
				return event
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s update", kind)
	return domain.UpdateEvent{}
}

func TestBotAPIInlineQueryAnswerAndChosenResult(t *testing.T) {
	ctx := context.Background()
	f := newInlineBotRPCTestFixture(t)
	f.router.deps.BotAPIUpdates = memory.NewBotAPIUpdateStore()
	if err := f.bots.SetInlineFeedback(ctx, f.bot.ID, true); err != nil {
		t.Fatalf("enable inline feedback: %v", err)
	}
	ownerCtx := WithUserID(ctx, f.owner.ID)

	type getResult struct {
		res *tg.MessagesBotResults
		err error
	}
	gotCh := make(chan getResult, 1)
	go func() {
		res, err := f.router.onMessagesGetInlineBotResults(ownerCtx, &tg.MessagesGetInlineBotResultsRequest{
			Bot: inputUser(f.bot), Peer: inputPeerUser(f.peer), Query: "cats",
		})
		gotCh <- getResult{res: res, err: err}
	}()

	event := waitBotAPIInlineEvent(t, f.router, f.bot.ID, domain.BotAPIUpdateInlineQuery)
	query := event.BotAPIEvent.InlineQuery
	if query.Query != "cats" || query.ChatType != "private" || event.BotAPIEvent.ActorUserID != f.owner.ID {
		t.Fatalf("inline_query = %+v from %d", query, event.BotAPIEvent.ActorUserID)
	}

	markup := &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: [][]domain.MarkupButton{{
		{Type: domain.MarkupButtonCallback, Text: "More", Data: []byte("more")},
	}}}
	err := f.router.BotAPIAnswerInlineQuery(ctx, f.bot.ID, domain.BotAPIInlineAnswer{
		QueryID: query.QueryID, CacheTime: 0, IsPersonal: true,
		Results: []domain.BotAPIInlineResult{
			{Result: domain.BotInlineResult{ID: "p1", Type: "photo", Message: "a cat"}, LocationKey: "photo:8101:x"},
			{Result: domain.BotInlineResult{ID: "a1", Type: "article", Title: "Text", Message: "meow", ReplyMarkup: markup}},
		},
		SwitchPM: &domain.BotInlineSwitchPM{Text: "Settings", StartParam: "inline"},
	})
	if err != nil {
		t.Fatalf("answer inline query: %v", err)
	}
	var got getResult
	select {
	case got = <-gotCh:
	case <-time.After(2 * time.Second):
		t.Fatal("inline query was not answered")
	}
	if got.err != nil || len(got.res.Results) != 2 {
		t.Fatalf("results = %+v, %v", got.res, got.err)
	}
	if media, ok := got.res.Results[0].(*tg.BotInlineMediaResult); !ok || media.Photo == nil {
		t.Fatalf("cached photo result = %#v", got.res.Results[0])
	}
	if pm, ok := got.res.GetSwitchPm(); !ok || pm.StartParam != "inline" {
		t.Fatalf("switch_pm = %+v", pm)
	}

	if _, err := f.router.onMessagesSendInlineBotResult(ownerCtx, &tg.MessagesSendInlineBotResultRequest{
		Peer: inputPeerUser(f.peer), RandomID: 9911, QueryID: query.QueryID, ID: "a1",
	}); err != nil {
		t.Fatalf("send inline result: %v", err)
	}
	chosen := waitBotAPIInlineEvent(t, f.router, f.bot.ID, domain.BotAPIUpdateChosenInlineResult).BotAPIEvent.ChosenInline
	if chosen.ResultID != "a1" || chosen.Query != "cats" || chosen.InlineMessageID == nil {
		t.Fatalf("chosen_inline_result = %+v", chosen)
	}
}

func TestBotAPIChosenInlineResultNeedsFeedback(t *testing.T) {
	ctx := context.Background()
	f := newInlineBotRPCTestFixture(t)
	f.router.deps.BotAPIUpdates = memory.NewBotAPIUpdateStore()
	results := domain.BotInlineResults{BotUserID: f.bot.ID, QueryID: 5, Query: "q"}
	f.router.enqueueBotAPIChosenInlineResult(ctx, f.owner.ID, results, domain.BotInlineResult{ID: "x"}, nil)
	if events, _ := f.router.BotAPIUpdates(ctx, f.bot.ID, 0); len(events) != 0 {
		t.Fatalf("events without inline feedback = %+v", events)
	}
}

func TestBotAPIAnswerInlineQueryRejectsUnknownQueryAndBadFiles(t *testing.T) {
	ctx := context.Background()
	f := newInlineBotRPCTestFixture(t)
	if err := f.router.BotAPIAnswerInlineQuery(ctx, f.bot.ID, domain.BotAPIInlineAnswer{QueryID: 777}); err == nil {
		t.Fatal("unknown query id accepted")
	}
	if _, err := f.router.BotAPIResolveInlineResult(ctx, f.bot.ID, domain.BotAPIInlineResult{
		Result: domain.BotInlineResult{ID: "d", Type: "file"}, LocationKey: "doc:424242",
	}); err == nil || err.Error() != "FILE_ID_INVALID" {
		t.Fatalf("missing document err = %v", err)
	}
	doc, err := f.router.BotAPIResolveInlineResult(ctx, f.bot.ID, domain.BotAPIInlineResult{
		Result: domain.BotInlineResult{ID: "d", Type: "file"}, LocationKey: "doc:8201",
	})
	if err != nil || doc.Media == nil || doc.Media.Document == nil || doc.Media.Document.ID != 8201 {
		t.Fatalf("cached document = %+v, %v", doc, err)
	}
	web, err := f.router.BotAPIResolveInlineResult(ctx, f.bot.ID, domain.BotAPIInlineResult{
		Result: domain.BotInlineResult{ID: "w", Type: "photo", MediaAuto: true,
			Content: &domain.BotInlineWebDocument{URL: "https://example.com/a.jpg", MimeType: "image/jpeg"}},
	})
	if err != nil || web.Content.AccessHash == 0 {
		t.Fatalf("web photo = %+v, %v", web, err)
	}
}
