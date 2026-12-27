package main

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Operator sign-ins, for the Operators page's "Last login" column. A named
// operator's time goes to its admin_console_users row; the built-in operator
// has no row and gets one in admin_operator_logins instead (migration
// 20261231203000). Both are best effort: a login never fails because the
// time could not be written.

// recordOperatorLogin stores now as the operator's last sign-in.
func (s *readStore) recordOperatorLogin(ctx context.Context, actor string, userID int64) error {
	if s == nil || s.pool == nil {
		return nil
	}
	if userID > 0 {
		_, err := s.pool.Exec(ctx, `UPDATE admin_console_users SET last_login_at = now() WHERE id = $1`, userID)
		return err
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO admin_operator_logins (username, last_login_at) VALUES ($1, now())
ON CONFLICT (username) DO UPDATE SET last_login_at = excluded.last_login_at`, actor)
	return ignoreMissingTable(err)
}

// operatorLastLogin returns when the built-in operator last signed in, or nil
// when it never has (or the table is not there yet: the main server applies
// migrations, and this panel may start against a database it has not
// migrated yet).
func (s *readStore) operatorLastLogin(ctx context.Context, username string) (*time.Time, error) {
	if s == nil || s.pool == nil {
		return nil, nil
	}
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT last_login_at FROM admin_operator_logins WHERE username = $1`, username).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err = ignoreMissingTable(err); err != nil {
		return nil, err
	}
	if at.IsZero() {
		return nil, nil
	}
	return &at, nil
}

func ignoreMissingTable(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return nil
	}
	return err
}

// noteOperatorLogin records a successful sign-in without holding up the
// login response for long.
func (s *server) noteOperatorLogin(ctx context.Context, identity loginIdentity) {
	if s.read == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = s.read.recordOperatorLogin(ctx, identity.actor, identity.userID)
}
