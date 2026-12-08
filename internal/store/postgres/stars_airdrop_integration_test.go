package postgres

import (
	"context"
	"slices"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// TestStarsAirdropPostgres covers the admin "grant Stars to everyone": only
// real accounts are credited (no bots, no deleted accounts, no system
// accounts), balance and ledger are written together, and the starting-grant
// flag is left alone so a fresh account still gets its grant later.
func TestStarsAirdropPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := NewStarsStore(pool)
	users := NewUserStore(pool)
	suffix := randomSuffix(t)

	alice, err := users.Create(ctx, domain.User{AccessHash: 93, Phone: "+1667" + suffix + "01", FirstName: "AirdropAlice"})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bot, err := users.Create(ctx, domain.User{AccessHash: 93, Phone: "+1667" + suffix + "02", FirstName: "AirdropBot"})
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	gone, err := users.Create(ctx, domain.User{AccessHash: 93, Phone: "+1667" + suffix + "03", FirstName: "AirdropGone"})
	if err != nil {
		t.Fatalf("create deleted: %v", err)
	}
	ids := []int64{alice.ID, bot.ID, gone.ID}
	if _, err := pool.Exec(ctx, "UPDATE users SET is_bot = true WHERE id = $1", bot.ID); err != nil {
		t.Fatalf("mark bot: %v", err)
	}
	if _, err := NewAccountLifecycleStore(pool).ExecuteAccountDeletion(ctx, gone.ID, domain.AccountDeletionManual, "airdrop test", time.Now()); err != nil {
		t.Fatalf("delete account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM stars_transactions WHERE user_id = ANY($1)", ids)
		_, _ = pool.Exec(ctx, "DELETE FROM stars_balances WHERE user_id = ANY($1)", ids)
	})

	count, err := st.CountCreditAllUsers(ctx)
	if err != nil || count < 1 {
		t.Fatalf("count = %d, %v; want >= 1", count, err)
	}
	affected, err := st.CreditAll(ctx, 500, domain.StarsReasonAdjust, 1700000010, "Admin grant", "promo")
	if err != nil {
		t.Fatalf("credit all: %v", err)
	}
	if affected != count {
		t.Fatalf("affected = %d, want the counted %d", affected, count)
	}
	if bal, err := st.GetBalance(ctx, alice.ID); err != nil || bal.Balance != 500 || bal.Granted {
		t.Fatalf("alice balance = %+v, %v; want 500, granted=false", bal, err)
	}
	for _, id := range []int64{bot.ID, gone.ID} {
		if bal, err := st.GetBalance(ctx, id); err != nil || bal.Balance != 0 {
			t.Fatalf("excluded account %d balance = %+v, %v; want 0", id, bal, err)
		}
	}
	page, err := st.ListTransactions(ctx, alice.ID, domain.StarsTransactionQuery{Limit: 10})
	if err != nil || len(page.Transactions) != 1 || page.Transactions[0].Amount != 500 || page.Transactions[0].Reason != domain.StarsReasonAdjust {
		t.Fatalf("alice ledger = %+v, %v; want one +500 adjust", page.Transactions, err)
	}
	// The starting grant still applies on top of the airdrop.
	if bal, applied, err := st.EnsureGrant(ctx, alice.ID, 1000, 1700000020); err != nil || !applied || bal.Balance != 1500 {
		t.Fatalf("starting grant after airdrop = %+v applied=%v err=%v; want 1500 applied", bal, applied, err)
	}

	candidates, err := NewAutoSubscribeCandidateStore(pool).AutoSubscribeCandidateUserIDs(ctx)
	if err != nil {
		t.Fatalf("auto-subscribe candidates: %v", err)
	}
	if !slices.Contains(candidates, alice.ID) || slices.Contains(candidates, bot.ID) || slices.Contains(candidates, gone.ID) ||
		slices.Contains(candidates, domain.OfficialSystemUserID) {
		t.Fatalf("candidates %v: want alice only among the test accounts, no system account", candidates)
	}
}
