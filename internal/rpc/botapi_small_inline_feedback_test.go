package rpc

import (
	"context"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave3-small: chosen_inline_result is sampled by the BotFather probability.
func TestBotAPIChosenInlineResultSampledByProbability(t *testing.T) {
	ctx := context.Background()
	f := newInlineBotRPCTestFixture(t)
	f.router.deps.BotAPIUpdates = memory.NewBotAPIUpdateStore()
	if err := f.bots.SetInlineFeedbackPermille(ctx, f.bot.ID, 100); err != nil { // 10%
		t.Fatalf("set inline feedback: %v", err)
	}
	roll := 0
	prev := botAPIInlineFeedbackRoll
	botAPIInlineFeedbackRoll = func() int { return roll }
	t.Cleanup(func() { botAPIInlineFeedbackRoll = prev })

	results := domain.BotInlineResults{BotUserID: f.bot.ID, QueryID: 5, Query: "q"}
	// A roll at or above 100 (of 1000) is not reported.
	roll = 100
	f.router.enqueueBotAPIChosenInlineResult(ctx, f.owner.ID, results, domain.BotInlineResult{ID: "skipped"}, nil)
	// A roll below it is.
	roll = 99
	f.router.enqueueBotAPIChosenInlineResult(ctx, f.owner.ID, results, domain.BotInlineResult{ID: "sampled"}, nil)
	chosen := waitBotAPIInlineEvent(t, f.router, f.bot.ID, domain.BotAPIUpdateChosenInlineResult).BotAPIEvent.ChosenInline
	if chosen.ResultID != "sampled" {
		t.Fatalf("chosen_inline_result = %+v", chosen)
	}
	time.Sleep(50 * time.Millisecond)
	events, _ := f.router.BotAPIUpdates(ctx, f.bot.ID, 0)
	for _, event := range events {
		if event.BotAPIEvent.ChosenInline != nil && event.BotAPIEvent.ChosenInline.ResultID == "skipped" {
			t.Fatalf("result above the probability was reported: %+v", events)
		}
	}

	// 100% never rolls.
	if err := f.bots.SetInlineFeedbackPermille(ctx, f.bot.ID, 1000); err != nil {
		t.Fatal(err)
	}
	botAPIInlineFeedbackRoll = func() int { t.Fatal("rolled at 100%"); return 0 }
	if !f.router.botInlineFeedbackEnabled(ctx, f.bot.ID) {
		t.Fatal("100% feedback disabled")
	}
	if err := f.bots.SetInlineFeedbackPermille(ctx, f.bot.ID, 0); err != nil {
		t.Fatal(err)
	}
	if f.router.botInlineFeedbackEnabled(ctx, f.bot.ID) {
		t.Fatal("disabled feedback enabled")
	}
}
