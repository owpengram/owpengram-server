package postgres

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"telesrv/deploy"
	"telesrv/internal/domain"
)

const (
	emailCanonicalMigrationUp   = "migrations/20261231000000_email_canonical.up.sql"
	emailCanonicalMigrationDown = "migrations/20261231000000_email_canonical.down.sql"
)

// The SQL function behind the lookups and indexes must agree with
// domain.CanonicalEmail on every rule, every "+tag" domain included.
func TestCanonicalEmailMatchesSQL(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	inputs := []string{
		"ijox.ut.ic.o.ya51@gmail.com", "ijox.u.t.i.c.oya.5.1@gmail.com", "ijoxuticoya51+x@gmail.com",
		"  IjoxUticoya51@GMAIL.com ", "ijox.uticoya51+a.b+c@googlemail.com", "a.+b@gmail.com",
		"+tag@gmail.com", "...@gmail.com", ".+x@googlemail.com",
		"Some.One+x@Example.org", "a.b@gmail.co.uk", "a.b+c@mail.ru", "a.b@sub.gmail.com",
		"", "  ", "nobody", "@gmail.com", "a.b@", "a.b@c@gmail.com", "\tTab.Name+t@Gmail.Com\n",
	}
	for _, d := range domain.EmailPlusAliasDomains() {
		inputs = append(inputs, "First.Last+tag@"+d, "First.Last@"+d, "+only@"+d)
	}
	for _, in := range inputs {
		var got string
		if err := pool.QueryRow(ctx, `SELECT owpg_email_canonical($1::text)`, in).Scan(&got); err != nil {
			t.Fatalf("owpg_email_canonical(%q): %v", in, err)
		}
		if want := domain.CanonicalEmail(in); got != want {
			t.Errorf("owpg_email_canonical(%q) = %q, domain.CanonicalEmail = %q", in, got, want)
		}
	}
}

// tombstoneEmailCanonicalUser marks an account deleted the way the account
// deletion does (the row must satisfy users_deletion_state_check); the
// signup email stays, as it does on a real deletion.
func tombstoneEmailCanonicalUser(t *testing.T, ctx context.Context, userID int64) {
	t.Helper()
	if _, err := testPool(t).Exec(ctx, `
UPDATE users SET
  phone = '', first_name = '', last_name = '', username = '', country_code = '', about = '',
  verified = false, support = false, last_seen_at = 0, premium_expires_at = NULL,
  deleted_at = now(), deletion_source = 'manual', deletion_reason = 'test'
WHERE id = $1`, userID); err != nil {
		t.Fatalf("tombstone %d: %v", userID, err)
	}
}

func cleanupEmailCanonicalUsers(t *testing.T, ids *[]int64) {
	pool := testPool(t)
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM account_passwords WHERE user_id = ANY($1::bigint[])`, *ids)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::bigint[])`, *ids)
	})
}

// ByEmail and LoginEmailOwner match every address of an inbox; an inbox that
// already holds several accounts resolves to the exact address first, then
// the oldest live account, then a deleted one.
func TestEmailLookupsMatchSameInboxPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	users := NewUserStore(pool)
	passwords := NewPasswordStore(pool)
	var ids []int64
	cleanupEmailCanonicalUsers(t, &ids)
	tag := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	mk := func(n int, signup string) domain.User {
		t.Helper()
		u, err := users.Create(ctx, domain.User{AccessHash: int64(n), Phone: fmt.Sprintf("1667%s%02d", tag, n), FirstName: "Canon", SignupEmail: signup})
		if err != nil {
			t.Fatalf("create %q: %v", signup, err)
		}
		ids = append(ids, u.ID)
		return u
	}
	local := "canon" + tag
	dotted := local[:3] + "." + local[3:]
	oldest := mk(1, dotted+"@gmail.com")
	newer := mk(2, local+"@gmail.com")

	for _, tc := range []struct {
		typed string
		want  int64
	}{
		{dotted + "@gmail.com", oldest.ID},
		{local + "@gmail.com", newer.ID},
		{local + "+x@gmail.com", oldest.ID},
		{"  " + dotted + "+y@GoogleMail.com", oldest.ID},
	} {
		got, found, err := users.ByEmail(ctx, tc.typed)
		if err != nil || !found || got.ID != tc.want {
			t.Fatalf("ByEmail(%q) = %d found=%v err=%v, want %d", tc.typed, got.ID, found, err, tc.want)
		}
	}
	if _, found, err := users.ByEmail(ctx, local+"x@gmail.com"); err != nil || found {
		t.Fatalf("ByEmail(other inbox) found=%v err=%v, want none", found, err)
	}

	// A deleted account only answers when nothing live matches.
	tombstoneEmailCanonicalUser(t, ctx, oldest.ID)
	if got, _, _ := users.ByEmail(ctx, local+"+x@gmail.com"); got.ID != newer.ID {
		t.Fatalf("variant after delete = %d, want the live account %d", got.ID, newer.ID)
	}
	if got, _, _ := users.ByEmail(ctx, dotted+"@gmail.com"); got.ID != oldest.ID {
		t.Fatalf("exact deleted address = %d, want the deleted account %d (its address stays burned)", got.ID, oldest.ID)
	}
	tombstoneEmailCanonicalUser(t, ctx, newer.ID)
	if got, found, _ := users.ByEmail(ctx, local+"+z@gmail.com"); !found || got.ID != oldest.ID {
		t.Fatalf("variant with only deleted accounts = %d found=%v, want the oldest deleted %d", got.ID, found, oldest.ID)
	}

	// Login emails.
	p1 := mk(3, "")
	p2 := mk(4, "")
	if err := passwords.Save(ctx, p1.ID, domain.PasswordSettings{LoginEmail: "Login." + local + "@Outlook.com"}); err != nil {
		t.Fatalf("save login email: %v", err)
	}
	if err := passwords.Save(ctx, p2.ID, domain.PasswordSettings{LoginEmail: "login." + local + "+second@outlook.com"}); err != nil {
		t.Fatalf("save second (pre-existing duplicate inbox) login email: %v", err)
	}
	for _, tc := range []struct {
		typed string
		want  int64
	}{
		{"login." + local + "@outlook.com", p1.ID},
		{"login." + local + "+second@outlook.com", p2.ID},
		{"LOGIN." + local + "+third@outlook.com", p1.ID},
	} {
		got, found, err := passwords.LoginEmailOwner(ctx, tc.typed)
		if err != nil || !found || got != tc.want {
			t.Fatalf("LoginEmailOwner(%q) = %d found=%v err=%v, want %d", tc.typed, got, found, err, tc.want)
		}
	}
	// Dots are significant on Outlook.
	if _, found, err := passwords.LoginEmailOwner(ctx, "login"+local+"@outlook.com"); err != nil || found {
		t.Fatalf("LoginEmailOwner(dots removed on outlook) found=%v err=%v, want none", found, err)
	}
}

// The migration must apply on a database that already holds several
// accounts per inbox (prod has ~100 such groups): nothing unique on the
// canonical form, nothing merged, and the lookups resolve them afterwards.
func TestEmailCanonicalMigrationWithExistingDuplicatesPostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	upSQL, err := deploy.Migrations.ReadFile(emailCanonicalMigrationUp)
	if err != nil {
		t.Fatalf("read up migration: %v", err)
	}
	downSQL, err := deploy.Migrations.ReadFile(emailCanonicalMigrationDown)
	if err != nil {
		t.Fatalf("read down migration: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, string(downSQL)); err != nil {
		t.Fatalf("return schema to before the migration: %v", err)
	}

	tag := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	local := "dup" + tag
	signups := []string{
		local[:2] + "." + local[2:] + "@gmail.com",
		local + "@gmail.com",
		local + "+x@googlemail.com",
		local[:1] + "." + local[1:] + "+y@gmail.com",
	}
	var ids []int64
	for i, email := range signups {
		var id int64
		if err := tx.QueryRow(ctx, `
INSERT INTO users (access_hash, phone, first_name, signup_email)
VALUES ($1, $2, 'Dup', $3) RETURNING id`, int64(i+1), fmt.Sprintf("1668%s%02d", tag, i), email).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", email, err)
		}
		ids = append(ids, id)
	}
	for i, email := range []string{"x." + local + "@outlook.com", "x." + local + "+2@outlook.com"} {
		if _, err := tx.Exec(ctx, `INSERT INTO account_passwords (user_id, login_email) VALUES ($1, $2)`, ids[i], email); err != nil {
			t.Fatalf("seed login email %q: %v", email, err)
		}
	}

	if _, err := tx.Exec(ctx, string(upSQL)); err != nil {
		t.Fatalf("apply migration over duplicate inboxes: %v", err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = ANY($1::bigint[]) AND deleted_at IS NULL`, ids).Scan(&n); err != nil || n != len(ids) {
		t.Fatalf("accounts after migration = %d (err %v), want all %d untouched", n, err, len(ids))
	}
	if err := tx.QueryRow(ctx, `
SELECT count(*) FROM users
WHERE signup_email <> '' AND owpg_email_canonical(signup_email) = $1`, local+"@gmail.com").Scan(&n); err != nil || n != len(signups) {
		t.Fatalf("accounts in the inbox group = %d (err %v), want %d", n, err, len(signups))
	}

	users := NewUserStore(tx)
	if got, found, err := users.ByEmail(ctx, local+"+new@gmail.com"); err != nil || !found || got.ID != ids[0] {
		t.Fatalf("ByEmail(new variant) = %d found=%v err=%v, want the oldest %d", got.ID, found, err, ids[0])
	}
	if got, _, _ := users.ByEmail(ctx, signups[2]); got.ID != ids[2] {
		t.Fatalf("ByEmail(exact) = %d, want %d", got.ID, ids[2])
	}
	if got, found, err := NewPasswordStore(tx).LoginEmailOwner(ctx, "x."+local+"+3@outlook.com"); err != nil || !found || got != ids[0] {
		t.Fatalf("LoginEmailOwner(new variant) = %d found=%v err=%v, want %d", got, found, err, ids[0])
	}

	// The lookups use the new expression indexes.
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("disable seqscan: %v", err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN (FORMAT TEXT) SELECT id FROM users
WHERE signup_email <> '' AND owpg_email_canonical(signup_email) = owpg_email_canonical($1::text)`, local+"@gmail.com")
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	full := ""
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			rows.Close()
			t.Fatalf("scan plan: %v", err)
		}
		full += line + "\n"
	}
	rows.Close()
	if !strings.Contains(full, "users_signup_email_canonical_idx") {
		t.Fatalf("signup email lookup does not use users_signup_email_canonical_idx:\n%s", full)
	}
}
