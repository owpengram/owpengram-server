package main

// wave3-money: Stars movements of a bot's or a channel's wallet, for the bot
// and channel detail pages. Read-only: balance split into available and
// pending (TELESRV_STARS_EARNINGS_HOLD_DAYS), and the signed journal newest
// first, keyset-paged on the entry id.

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// StarsWalletStatusRow is a wallet's position. Pending is what is still on
// hold; Available can be spent.
type StarsWalletStatusRow struct {
	Balance        int64 `json:"Balance,string"`
	Available      int64 `json:"Available,string"`
	Pending        int64 `json:"Pending,string"`
	OverallRevenue int64 `json:"OverallRevenue,string"`
	NextReleaseAt  int64 `json:"NextReleaseAt,string"`
}

// StarsWalletEntryRow is one signed wallet movement. Key is the charge id or
// idempotency key when the movement has one; HoldUntil > now means pending.
type StarsWalletEntryRow struct {
	ID        int64 `json:"ID,string"`
	Amount    int64 `json:"Amount,string"`
	Date      int64 `json:"Date,string"`
	Reason    string
	PeerType  string
	PeerID    int64 `json:"PeerID,string"`
	ActorID   int64 `json:"ActorID,string"`
	Key       string
	HoldUntil int64 `json:"HoldUntil,string"`
}

type starsWalletTable struct {
	balances, txns, owner, key string
}

var (
	botStarsWalletTable     = starsWalletTable{"bot_stars_balances", "bot_stars_transactions", "bot_user_id", "invoice_key"}
	channelStarsWalletTable = starsWalletTable{"channel_stars_balances", "channel_stars_transactions", "channel_id", "idempotency_key"}
)

// StarsWallet reads one wallet's status and a page of its journal. Table and
// column names come only from the two package constants above.
func (s *readStore) StarsWallet(ctx context.Context, table starsWalletTable, ownerID, beforeID int64, limit int, now int64) (StarsWalletStatusRow, []StarsWalletEntryRow, bool, error) {
	if limit <= 0 {
		limit = starsHistoryDefaultLimit
	}
	if limit > starsHistoryMaxLimit {
		limit = starsHistoryMaxLimit
	}
	var st StarsWalletStatusRow
	var held int64
	if err := s.pool.QueryRow(ctx, `SELECT
  COALESCE((SELECT balance FROM `+table.balances+` WHERE `+table.owner+`=$1),0),
  COALESCE((SELECT sum(amount) FROM `+table.txns+` WHERE `+table.owner+`=$1 AND amount>0 AND hold_until>$2),0)::bigint,
  COALESCE((SELECT sum(amount) FROM `+table.txns+` WHERE `+table.owner+`=$1 AND amount>0),0)::bigint,
  COALESCE((SELECT min(hold_until) FROM `+table.txns+` WHERE `+table.owner+`=$1 AND amount>0 AND hold_until>$2),0)::bigint`,
		ownerID, now).Scan(&st.Balance, &held, &st.OverallRevenue, &st.NextReleaseAt); err != nil {
		return st, nil, false, fmt.Errorf("stars wallet status: %w", err)
	}
	st.Pending = held
	if st.Pending > st.Balance {
		st.Pending = st.Balance
	}
	if st.Pending < 0 {
		st.Pending = 0
	}
	st.Available = st.Balance - st.Pending
	if st.Pending == 0 {
		st.NextReleaseAt = 0
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, amount, date, reason, COALESCE(peer_type,''), COALESCE(peer_id,0), actor_user_id, COALESCE(`+table.key+`,''), hold_until
FROM `+table.txns+`
WHERE `+table.owner+` = $1 AND ($2::bigint = 0 OR id < $2)
ORDER BY id DESC
LIMIT $3`, ownerID, beforeID, limit+1)
	if err != nil {
		return st, nil, false, fmt.Errorf("list stars wallet: %w", err)
	}
	defer rows.Close()
	out := make([]StarsWalletEntryRow, 0, limit+1)
	for rows.Next() {
		var item StarsWalletEntryRow
		if err := rows.Scan(&item.ID, &item.Amount, &item.Date, &item.Reason, &item.PeerType, &item.PeerID, &item.ActorID, &item.Key, &item.HoldUntil); err != nil {
			return st, nil, false, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return st, nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return st, out, hasMore, nil
}

func (s *server) handleBotStarsWalletAPI(w http.ResponseWriter, r *http.Request) {
	s.handleStarsWalletAPI(w, r, botStarsWalletTable)
}

func (s *server) handleChannelStarsWalletAPI(w http.ResponseWriter, r *http.Request) {
	s.handleStarsWalletAPI(w, r, channelStarsWalletTable)
}

func (s *server) handleStarsWalletAPI(w http.ResponseWriter, r *http.Request, table starsWalletTable) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	ownerID, err := parseInt64(r.PathValue("id"))
	if err != nil || ownerID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid id")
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
	status, entries, hasMore, err := s.read.StarsWallet(r.Context(), table, ownerID, beforeID, limit, time.Now().Unix())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := map[string]any{"status": status, "entries": entries, "has_more": hasMore}
	if hasMore && len(entries) > 0 {
		resp["next_before_id"] = fmt.Sprint(entries[len(entries)-1].ID)
	}
	writeJSON(w, http.StatusOK, resp)
}
