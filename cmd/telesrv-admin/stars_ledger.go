package main

// Stars ledger audit (ported from gramsrv ce466e9e): the accounts holding the
// most Stars, and one account's signed history. Read-only.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	starsListDefaultLimit    = 50
	starsListMaxLimit        = 200
	starsHistoryDefaultLimit = 50
	starsHistoryMaxLimit     = 100
)

// StarsAccountRow is one account's current Stars position plus the size of
// its ledger. A balance row exists once an account ever had Stars, so a
// balance drained to zero is still findable by search.
type StarsAccountRow struct {
	UserID int64 `json:"UserID,string"`
	Phone  string
	// SignupEmail is set for email-signup accounts, whose Phone is a stand-in.
	SignupEmail string
	Username    string
	FirstName   string
	LastName    string
	Deleted     bool
	Balance     int64 `json:"Balance,string"`
	Granted     bool
	UpdatedAt   time.Time
	TxnCount    int64 `json:"TxnCount,string"`
}

// StarsLedgerEntryRow is one signed entry, newest first: positive amounts are
// credits, negative ones debits. Reason is the stored reason ("grant",
// "adjust" for admin grants/debits, "monthly_claim", "gift", ...).
type StarsLedgerEntryRow struct {
	ID          int64 `json:"ID,string"`
	Amount      int64 `json:"Amount,string"`
	Date        int64 `json:"Date,string"`
	Reason      string
	Title       string
	Description string
	PeerType    string
	PeerID      int64 `json:"PeerID,string"`
}

const starsAccountSelectColumns = `u.id,
	COALESCE(u.phone, ''),
	COALESCE(u.signup_email, ''),
	COALESCE(NULLIF(u.username, ''), p.username_lower, '') AS display_username,
	COALESCE(u.first_name, ''),
	COALESCE(u.last_name, ''),
	u.deleted_at IS NOT NULL,
	sb.balance,
	sb.granted,
	sb.updated_at,
	(SELECT count(*) FROM stars_transactions st WHERE st.user_id = sb.user_id)`

const starsAccountFrom = `
FROM stars_balances sb
JOIN users u ON u.id = sb.user_id
LEFT JOIN peer_usernames p ON p.peer_type = 'user' AND p.peer_id = sb.user_id AND p.editable`

func scanStarsAccountRow(scan func(dest ...any) error, item *StarsAccountRow) error {
	return scan(&item.UserID, &item.Phone, &item.SignupEmail, &item.Username, &item.FirstName, &item.LastName,
		&item.Deleted, &item.Balance, &item.Granted, &item.UpdatedAt, &item.TxnCount)
}

// ListStarsTopAccounts pages the accounts by current balance (DESC, user id
// as the tie-break); the keyset cursor is the last row's user id. With an
// empty query only positive balances are listed; a search matches every
// account that ever had a Stars row (username/name/phone prefix or the id).
// hidePhones (an email server) leaves the phone out of the search: it is a random stand-in there.
func (s *readStore) ListStarsTopAccounts(ctx context.Context, beforeID int64, limit int, query string, hidePhones bool) ([]StarsAccountRow, bool, error) {
	if limit <= 0 {
		limit = starsListDefaultLimit
	}
	if limit > starsListMaxLimit {
		limit = starsListMaxLimit
	}
	query = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(query), "@"), "+"))
	pattern := ""
	queryUserID := int64(0)
	if query != "" {
		pattern = strings.ToLower(escapeLikePattern(query)) + "%"
		if parsed, err := strconv.ParseInt(query, 10, 64); err == nil && parsed > 0 {
			queryUserID = parsed
		}
	}
	rows, err := s.pool.Query(ctx, `
WITH cursor_row AS (
	SELECT balance AS c_balance, user_id AS c_user_id
	FROM stars_balances WHERE $1::bigint <> 0 AND user_id = $1
)
SELECT `+starsAccountSelectColumns+starsAccountFrom+`
LEFT JOIN cursor_row c ON true
WHERE (($3::text = '' AND sb.balance > 0) OR ($3::text <> '' AND (
	($4::bigint <> 0 AND sb.user_id = $4)
	OR lower(COALESCE(u.username, '')) LIKE $2::text
	OR lower(COALESCE(u.first_name, '')) LIKE $2::text
	OR lower(COALESCE(u.last_name, '')) LIKE $2::text
	OR (NOT $6::bool AND lower(COALESCE(u.phone, '')) LIKE $2::text)
	OR lower(COALESCE(u.signup_email, '')) LIKE $2::text
	OR EXISTS (
		SELECT 1 FROM peer_usernames pu
		WHERE pu.peer_type = 'user' AND pu.peer_id = sb.user_id
			AND pu.username_lower LIKE $2::text
	)
)))
AND (
	c.c_user_id IS NULL
	OR sb.balance < c.c_balance
	OR (sb.balance = c.c_balance AND sb.user_id > c.c_user_id)
)
ORDER BY sb.balance DESC, sb.user_id
LIMIT $5::int`, beforeID, pattern, query, queryUserID, limit+1, hidePhones)
	if err != nil {
		return nil, false, fmt.Errorf("list stars top accounts: %w", err)
	}
	defer rows.Close()
	out := make([]StarsAccountRow, 0, limit+1)
	for rows.Next() {
		var item StarsAccountRow
		if err := scanStarsAccountRow(rows.Scan, &item); err != nil {
			return nil, false, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// StarsTotals is the strip above the leaderboard.
type StarsTotals struct {
	Accounts      int64 `json:"Accounts,string"`
	TotalBalance  int64 `json:"TotalBalance,string"`
	AdminCredited int64 `json:"AdminCredited,string"`
	AdminDebited  int64 `json:"AdminDebited,string"`
}

// StarsTotals sums the balances that are currently held and the admin
// adjustments ever made, so an operator sees the size of the economy.
func (s *readStore) StarsTotals(ctx context.Context) (StarsTotals, error) {
	var out StarsTotals
	if err := s.pool.QueryRow(ctx, `
SELECT
	(SELECT count(*) FROM stars_balances WHERE balance > 0),
	(SELECT COALESCE(sum(balance), 0)::bigint FROM stars_balances),
	(SELECT COALESCE(sum(amount) FILTER (WHERE amount > 0), 0)::bigint FROM stars_transactions WHERE reason = 'adjust'),
	(SELECT COALESCE(-sum(amount) FILTER (WHERE amount < 0), 0)::bigint FROM stars_transactions WHERE reason = 'adjust')`).
		Scan(&out.Accounts, &out.TotalBalance, &out.AdminCredited, &out.AdminDebited); err != nil {
		return StarsTotals{}, fmt.Errorf("stars totals: %w", err)
	}
	return out, nil
}

func (s *readStore) starsAccount(ctx context.Context, userID int64) (StarsAccountRow, error) {
	var out StarsAccountRow
	err := scanStarsAccountRow(s.pool.QueryRow(ctx,
		`SELECT `+starsAccountSelectColumns+starsAccountFrom+` WHERE sb.user_id = $1`, userID).Scan, &out)
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, pgx.ErrNoRows):
		return out, errReadNotFound
	default:
		return out, fmt.Errorf("get stars account: %w", err)
	}
}

// StarsAccountLedger returns one account's position and signed history,
// newest first, keyset-paged on the transaction id.
func (s *readStore) StarsAccountLedger(ctx context.Context, userID, beforeID int64, limit int) (StarsAccountRow, []StarsLedgerEntryRow, bool, error) {
	if limit <= 0 {
		limit = starsHistoryDefaultLimit
	}
	if limit > starsHistoryMaxLimit {
		limit = starsHistoryMaxLimit
	}
	account, err := s.starsAccount(ctx, userID)
	if err != nil {
		return account, nil, false, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, amount, date, reason, title, description, peer_type, COALESCE(peer_id, 0)
FROM stars_transactions
WHERE user_id = $1 AND ($2::bigint = 0 OR id < $2)
ORDER BY id DESC
LIMIT $3`, userID, beforeID, limit+1)
	if err != nil {
		return account, nil, false, fmt.Errorf("list stars ledger: %w", err)
	}
	defer rows.Close()
	out := make([]StarsLedgerEntryRow, 0, limit+1)
	for rows.Next() {
		var item StarsLedgerEntryRow
		if err := rows.Scan(&item.ID, &item.Amount, &item.Date, &item.Reason, &item.Title, &item.Description, &item.PeerType, &item.PeerID); err != nil {
			return account, nil, false, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return account, nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return account, out, hasMore, nil
}

func (s *server) handleStarsTopAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	query := r.URL.Query()
	beforeID, err := parseInt64(query.Get("before_id"))
	if err != nil || beforeID < 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid before_id")
		return
	}
	limit, err := parseInt(query.Get("limit"))
	if err != nil || limit < 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	rows, hasMore, err := s.read.ListStarsTopAccounts(r.Context(), beforeID, limit, query.Get("q"), s.accountIdentity() == "email")
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	nextBeforeID := ""
	if hasMore && len(rows) > 0 {
		nextBeforeID = strconv.FormatInt(rows[len(rows)-1].UserID, 10)
	}
	out := map[string]any{
		"rows":           rows,
		"has_more":       hasMore,
		"next_before_id": nextBeforeID,
	}
	// Totals only ride along with the first page.
	if beforeID == 0 {
		if totals, err := s.read.StarsTotals(r.Context()); err == nil {
			out["totals"] = totals
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleStarsLedgerAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	userID, err := parseInt64(r.PathValue("user_id"))
	if err != nil || userID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid user_id")
		return
	}
	query := r.URL.Query()
	beforeID, err := parseInt64(query.Get("before_id"))
	if err != nil || beforeID < 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid before_id")
		return
	}
	limit, err := parseInt(query.Get("limit"))
	if err != nil || limit < 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	account, entries, hasMore, err := s.read.StarsAccountLedger(r.Context(), userID, beforeID, limit)
	if err != nil {
		if errors.Is(err, errReadNotFound) {
			writeAPIError(w, http.StatusNotFound, "this account never had Stars")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	nextBeforeID := ""
	if hasMore && len(entries) > 0 {
		nextBeforeID = strconv.FormatInt(entries[len(entries)-1].ID, 10)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account":        account,
		"entries":        entries,
		"has_more":       hasMore,
		"next_before_id": nextBeforeID,
	})
}
