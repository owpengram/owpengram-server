package main

import (
	"context"
	"fmt"
)

// botOwnerName is what the bot list shows for a bot's owner instead of a bare
// user id: the owner's name and @username.
type botOwnerName struct {
	FirstName string
	LastName  string
	Username  string
}

// BotOwnerNames resolves the owners of a page of bots in one query. Owners
// that no longer exist are simply absent from the map.
func (s *readStore) BotOwnerNames(ctx context.Context, ownerIDs []int64) (map[int64]botOwnerName, error) {
	out := make(map[int64]botOwnerName, len(ownerIDs))
	ids := make([]int64, 0, len(ownerIDs))
	seen := make(map[int64]bool, len(ownerIDs))
	for _, id := range ownerIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT u.id, COALESCE(u.first_name, ''), COALESCE(u.last_name, ''),
	COALESCE(NULLIF(u.username, ''), p.username_lower, '')
FROM users u
LEFT JOIN peer_usernames p ON p.peer_type = 'user' AND p.peer_id = u.id AND p.editable
WHERE u.id = ANY($1::bigint[])`, ids)
	if err != nil {
		return nil, fmt.Errorf("bot owner names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name botOwnerName
		if err := rows.Scan(&id, &name.FirstName, &name.LastName, &name.Username); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// botOwnerIDs lists the owner ids of a page of bots.
func botOwnerIDs(rows []BotRow) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.OwnerUserID > 0 {
			ids = append(ids, row.OwnerUserID)
		}
	}
	return ids
}

// attachBotOwners copies each resolved owner name onto its bot rows.
func attachBotOwners(rows []BotRow, owners map[int64]botOwnerName) {
	for i := range rows {
		owner, ok := owners[rows[i].OwnerUserID]
		if !ok {
			continue
		}
		rows[i].OwnerFirstName = owner.FirstName
		rows[i].OwnerLastName = owner.LastName
		rows[i].OwnerUsername = owner.Username
	}
}
