package deploy

import (
	"strconv"
	"strings"
	"testing"

	"telesrv/internal/domain"
)

// The attach-menu review migration deletes the built-in bots' attach-menu
// rows by id; its list must name every system account.
func TestAttachMenuReviewMigrationCoversSystemUsers(t *testing.T) {
	raw, err := Migrations.ReadFile("migrations/20261226120000_attach_menu_review.up.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	sql := string(raw)
	for _, id := range domain.SystemUserIDs() {
		if c := strings.Count(sql, strconv.FormatInt(id, 10)); c < 2 {
			t.Fatalf("system user %d named %d times, want in both DELETEs", id, c)
		}
	}
}
