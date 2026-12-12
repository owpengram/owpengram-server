package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// GetStoryStealthMode returns the user's persisted stealth timers.
func (s *StoryStore) GetStoryStealthMode(ctx context.Context, userID int64) (domain.StoryStealthMode, error) {
	if userID == 0 {
		return domain.StoryStealthMode{}, nil
	}
	var mode domain.StoryStealthMode
	err := s.db.QueryRow(ctx, `
SELECT active_until, cooldown_until
FROM story_stealth_modes
WHERE user_id = $1`, userID).Scan(&mode.ActiveUntil, &mode.CooldownUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StoryStealthMode{}, nil
	}
	if err != nil {
		return domain.StoryStealthMode{}, fmt.Errorf("get story stealth mode: %w", err)
	}
	return mode, nil
}

// ActivateStoryStealthMode starts stealth mode unless the cooldown still runs.
// The conditional upsert takes the row lock, so two concurrent activations
// can't both pass the cooldown check.
func (s *StoryStore) ActivateStoryStealthMode(ctx context.Context, userID int64, now int, past, future bool) (domain.StoryStealthActivation, error) {
	if userID == 0 {
		return domain.StoryStealthActivation{}, domain.ErrStoryPeerInvalid
	}
	activeUntil := 0
	if future {
		activeUntil = now + domain.StoryStealthFuturePeriod
	}
	cooldownUntil := now + domain.StoryStealthCooldownPeriod
	var mode domain.StoryStealthMode
	err := s.db.QueryRow(ctx, `
INSERT INTO story_stealth_modes (user_id, active_until, cooldown_until)
VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET
  active_until = CASE WHEN $4::boolean THEN EXCLUDED.active_until ELSE story_stealth_modes.active_until END,
  cooldown_until = EXCLUDED.cooldown_until,
  updated_at = now()
WHERE story_stealth_modes.cooldown_until <= $5
RETURNING active_until, cooldown_until`, userID, int32(activeUntil), int32(cooldownUntil), future, int32(now)).Scan(&mode.ActiveUntil, &mode.CooldownUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		current, getErr := s.GetStoryStealthMode(ctx, userID)
		if getErr != nil {
			return domain.StoryStealthActivation{}, getErr
		}
		return domain.StoryStealthActivation{Mode: current}, nil
	}
	if err != nil {
		return domain.StoryStealthActivation{}, fmt.Errorf("activate story stealth mode: %w", err)
	}
	out := domain.StoryStealthActivation{Mode: mode, Activated: true}
	if !past {
		return out, nil
	}
	// A view that carries a reaction is an explicit, visible interaction; only
	// plain views are erased, as on Telegram.
	rows, err := s.db.Query(ctx, `
WITH erased AS (
  DELETE FROM story_views
  WHERE viewer_user_id = $1
    AND date >= $2
    AND (reaction = '{}'::jsonb OR reaction = 'null'::jsonb)
  RETURNING owner_peer_type, owner_peer_id
)
SELECT DISTINCT owner_peer_type, owner_peer_id
FROM erased
ORDER BY owner_peer_type, owner_peer_id`, userID, int32(now-domain.StoryStealthPastPeriod))
	if err != nil {
		return domain.StoryStealthActivation{}, fmt.Errorf("erase stealth story views: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var peerType string
		var peer domain.Peer
		if err := rows.Scan(&peerType, &peer.ID); err != nil {
			return domain.StoryStealthActivation{}, fmt.Errorf("scan erased story view owner: %w", err)
		}
		peer.Type = domain.PeerType(peerType)
		out.AffectedOwners = append(out.AffectedOwners, peer)
	}
	if err := rows.Err(); err != nil {
		return domain.StoryStealthActivation{}, fmt.Errorf("iterate erased story view owners: %w", err)
	}
	return out, nil
}
