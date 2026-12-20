package postgres

import (
	"context"
	"fmt"
	"testing"

	"telesrv/deploy"
	"telesrv/internal/domain"
)

// TestAttachMenuReviewMigrationPostgres replays the prod state the migration
// meets (2026-12-20): @BotFather, @PremiumBot and a third-party bot all
// registered as "main" with the menu flags switched off by a hotfix, users
// having added two of them. After it: the system rows and their install
// states are gone; the third-party row is approved (not promoted), shown in
// both menus again and labelled with the bot's name.
func TestAttachMenuReviewMigrationPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	upSQL, err := deploy.Migrations.ReadFile("migrations/20261226120000_attach_menu_review.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	downSQL, err := deploy.Migrations.ReadFile("migrations/20261226120000_attach_menu_review.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, string(downSQL)); err != nil {
		t.Fatalf("down: %v", err)
	}

	const human, vpn = int64(9_100_000_000_050_001), int64(9_100_000_000_050_002)
	for _, u := range []struct {
		id    int64
		name  string
		isBot bool
	}{
		{human, "Human", false},
		{vpn, "VPN", true},
		{domain.BotFatherUserID, "BotFather", true},
		{domain.PremiumBotUserID, "Premium Bot", true},
	} {
		if _, err := tx.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, is_bot) VALUES ($1, 1, $2, $3, $4)
ON CONFLICT (id) DO NOTHING`, u.id, fmt.Sprintf("+1950%d", u.id%100000000), u.name, u.isBot); err != nil {
			t.Fatalf("seed user %d: %v", u.id, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET first_name=$2 WHERE id=$1`, u.id, u.name); err != nil {
			t.Fatal(err)
		}
	}
	for _, bot := range []int64{vpn, domain.BotFatherUserID, domain.PremiumBotUserID} {
		if _, err := tx.Exec(ctx, `INSERT INTO bots (bot_user_id, owner_user_id, token_secret) VALUES ($1, $2, 's') ON CONFLICT (bot_user_id) DO NOTHING`, bot, human); err != nil {
			t.Fatalf("seed bot %d: %v", bot, err)
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO attach_menu_bots (bot_user_id, short_name, show_in_attach_menu, show_in_side_menu)
VALUES ($1, 'main', false, false)
ON CONFLICT (bot_user_id) DO UPDATE SET short_name='main', show_in_attach_menu=false, show_in_side_menu=false`, bot); err != nil {
			t.Fatalf("seed attach row %d: %v", bot, err)
		}
	}
	for _, bot := range []int64{vpn, domain.BotFatherUserID} {
		if _, err := tx.Exec(ctx, `
INSERT INTO attach_menu_user_states (user_id, bot_user_id, enabled) VALUES ($1, $2, true)
ON CONFLICT DO NOTHING`, human, bot); err != nil {
			t.Fatalf("seed state %d: %v", bot, err)
		}
	}

	if _, err := tx.Exec(ctx, string(upSQL)); err != nil {
		t.Fatalf("up: %v", err)
	}

	var systemRows, systemStates int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM attach_menu_bots WHERE bot_user_id = ANY($1)`, domain.SystemUserIDs()).Scan(&systemRows); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM attach_menu_user_states WHERE bot_user_id = ANY($1)`, domain.SystemUserIDs()).Scan(&systemStates); err != nil {
		t.Fatal(err)
	}
	if systemRows != 0 || systemStates != 0 {
		t.Fatalf("system bots left: %d rows, %d states", systemRows, systemStates)
	}
	var label, status, reviewer string
	var promoted, inAttach, inSide bool
	if err := tx.QueryRow(ctx, `
SELECT short_name, review_status, reviewed_by, promoted, show_in_attach_menu, show_in_side_menu
FROM attach_menu_bots WHERE bot_user_id=$1`, vpn).Scan(&label, &status, &reviewer, &promoted, &inAttach, &inSide); err != nil {
		t.Fatalf("read vpn row: %v", err)
	}
	if label != "VPN" || status != domain.AttachMenuReviewApproved || reviewer == "" || promoted || !inAttach || !inSide {
		t.Fatalf("vpn row = %q %q %q promoted=%v attach=%v side=%v", label, status, reviewer, promoted, inAttach, inSide)
	}
	var enabled bool
	if err := tx.QueryRow(ctx, `SELECT enabled FROM attach_menu_user_states WHERE user_id=$1 AND bot_user_id=$2`, human, vpn).Scan(&enabled); err != nil || !enabled {
		t.Fatalf("vpn install state lost: enabled=%v err=%v", enabled, err)
	}
	// A new registration defaults to pending.
	if _, err := tx.Exec(ctx, `DELETE FROM attach_menu_bots WHERE bot_user_id=$1`, vpn); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO attach_menu_bots (bot_user_id, short_name) VALUES ($1, 'VPN')`, vpn); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT review_status, promoted FROM attach_menu_bots WHERE bot_user_id=$1`, vpn).Scan(&status, &promoted); err != nil {
		t.Fatal(err)
	}
	if status != domain.AttachMenuReviewPending || promoted {
		t.Fatalf("new row = %q promoted=%v, want pending", status, promoted)
	}
}

// TestAttachMenuReviewStorePostgres: a bot's own re-registration keeps the
// operator's review; bot_attach_menu follows approval.
func TestAttachMenuReviewStorePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 9701, Phone: "+1970" + suffix + "01", FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := users.Create(ctx, domain.User{AccessHash: 9702, Phone: "+1970" + suffix + "02", FirstName: "Menu Bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO bots (bot_user_id, owner_user_id, token_secret) VALUES ($1, $2, 'menu-secret')`, bot.ID, owner.ID); err != nil {
		t.Fatalf("seed bot: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET is_bot = true WHERE id = $1`, bot.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM bots WHERE bot_user_id = $1`, bot.ID)
	})
	store := NewBotStore(pool)
	reg := domain.BotAttachMenuBot{BotUserID: bot.ID, ShortName: "Menu Bot", ShowInAttachMenu: true, ShowInSideMenu: true, PeerTypes: []string{"pm"}}
	if _, err := store.UpsertAttachMenuBot(ctx, reg); err != nil {
		t.Fatalf("register: %v", err)
	}
	row, found, err := store.GetAttachMenuBot(ctx, bot.ID)
	if err != nil || !found || row.ReviewStatus != domain.AttachMenuReviewPending || row.ShortName != "Menu Bot" || row.CreatedAt.IsZero() {
		t.Fatalf("registered row = %+v found=%v err=%v", row, found, err)
	}
	if profile, _, _ := store.GetBot(ctx, bot.ID); profile.HasAttachMenu {
		t.Fatal("pending bot has bot_attach_menu")
	}
	if ok, err := store.SetAttachMenuBotReview(ctx, bot.ID, domain.AttachMenuReviewApproved, true, "ops"); err != nil || !ok {
		t.Fatalf("approve: %v %v", ok, err)
	}
	reg.ReviewStatus = domain.AttachMenuReviewPending // a bot cannot reset it
	if _, err := store.UpsertAttachMenuBot(ctx, reg); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	row, _, _ = store.GetAttachMenuBot(ctx, bot.ID)
	if !row.Approved() || !row.Promoted || row.ReviewedBy != "ops" || row.ReviewedAt.IsZero() {
		t.Fatalf("after re-register = %+v", row)
	}
	if profile, _, _ := store.GetBot(ctx, bot.ID); !profile.HasAttachMenu {
		t.Fatal("approved bot lacks bot_attach_menu")
	}
	if n, err := store.CountAttachMenuEnabledUsers(ctx, bot.ID); err != nil || n != 0 {
		t.Fatalf("enabled users = %d, %v", n, err)
	}
	if ok, err := store.SetAttachMenuBotReview(ctx, -5, domain.AttachMenuReviewApproved, false, "ops"); err != nil || ok {
		t.Fatalf("review of unknown bot = %v %v", ok, err)
	}
}
