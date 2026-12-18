package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestRetryChannelTxRetriesDeadlockVictim(t *testing.T) {
	calls := 0
	got, err := retryChannelTx(context.Background(), func() (int, error) {
		calls++
		if calls == 1 {
			return 0, &pgconn.PgError{Code: "40P01"}
		}
		return 42, nil
	})
	if err != nil || got != 42 || calls != 2 {
		t.Fatalf("got=%d err=%v calls=%d, want 42 nil 2", got, err, calls)
	}
}

func TestRetryChannelTxStopsOnOtherErrors(t *testing.T) {
	calls := 0
	boom := errors.New("boom")
	_, err := retryChannelTx(context.Background(), func() (int, error) {
		calls++
		return 0, boom
	})
	if !errors.Is(err, boom) || calls != 1 {
		t.Fatalf("err=%v calls=%d, want boom after 1 call", err, calls)
	}
}

func TestRetryChannelTxGivesUpAfterAttempts(t *testing.T) {
	calls := 0
	_, err := retryChannelTx(context.Background(), func() (int, error) {
		calls++
		return 0, &pgconn.PgError{Code: "40001"}
	})
	if err == nil || calls != retryableChannelTxAttempts {
		t.Fatalf("err=%v calls=%d, want error after %d calls", err, calls, retryableChannelTxAttempts)
	}
}
