package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// wave3-small: /setinlinefeedback is stored as a probability in thousandths.
func TestBotInlineFeedbackPermillePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	bots := NewBotStore(pool)
	botID := domain.BotFatherUserID
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE bots SET inline_feedback_permille = 0 WHERE bot_user_id = $1`, botID)
	})
	if got, err := bots.BotInlineFeedbackPermille(ctx, botID); err != nil || got != 0 {
		t.Fatalf("default = %d, %v", got, err)
	}
	for _, permille := range []int{1, 100, 1000, 0} {
		if err := bots.SetBotInlineFeedbackPermille(ctx, botID, permille); err != nil {
			t.Fatalf("set %d: %v", permille, err)
		}
		if got, err := bots.BotInlineFeedbackPermille(ctx, botID); err != nil || got != permille {
			t.Fatalf("get after %d = %d, %v", permille, got, err)
		}
	}
	if err := bots.SetBotInlineFeedbackPermille(ctx, botID, 1001); err == nil {
		t.Fatal("probability above 100% accepted")
	}
	if got, err := bots.BotInlineFeedbackPermille(ctx, -42); err != nil || got != 0 {
		t.Fatalf("unknown bot = %d, %v", got, err)
	}
	var legacy bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'bots' AND column_name = 'inline_feedback')`).Scan(&legacy); err != nil || legacy {
		t.Fatalf("legacy inline_feedback column still present: %v %v", legacy, err)
	}
}
