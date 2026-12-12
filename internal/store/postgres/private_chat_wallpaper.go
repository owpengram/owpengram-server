package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/postgres/sqlcgen"
)

var _ store.PrivateChatWallpaperStore = (*DialogStore)(nil)

// GetPrivateChatWallpaper implements store.PrivateChatWallpaperStore.
func (s *DialogStore) GetPrivateChatWallpaper(ctx context.Context, ownerUserID, peerUserID int64) (domain.PrivateChatWallpaperState, error) {
	if ownerUserID == 0 || peerUserID == 0 {
		return domain.PrivateChatWallpaperState{}, nil
	}
	state, _, err := loadPrivateChatWallpaper(ctx, s.db, ownerUserID, peerUserID, false)
	return state, err
}

// UpdatePrivateChatWallpapers implements store.PrivateChatWallpaperStore. Both
// rows of the pair are guarded by one transaction-scoped advisory lock keyed on
// the unordered pair, so both participants mutating the chat at once (and
// first inserts of missing rows) serialize instead of racing or deadlocking.
func (s *DialogStore) UpdatePrivateChatWallpapers(ctx context.Context, ownerUserID, peerUserID int64, mutate func(self, peer domain.PrivateChatWallpaperState) (domain.PrivateChatWallpaperState, domain.PrivateChatWallpaperState)) (domain.PrivateChatWallpaperUpdate, error) {
	if ownerUserID == 0 || peerUserID == 0 || mutate == nil {
		return domain.PrivateChatWallpaperUpdate{}, nil
	}
	var out domain.PrivateChatWallpaperUpdate
	err := withTx(ctx, s.db, "private chat wallpaper", func(tx pgx.Tx) error {
		low, high := ownerUserID, peerUserID
		if low > high {
			low, high = high, low
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('private_chat_wallpaper:' || $1::bigint::text || ':' || $2::bigint::text, 0))`,
			low, high); err != nil {
			return fmt.Errorf("lock private chat wallpaper pair: %w", err)
		}
		oldSelf, _, err := loadPrivateChatWallpaper(ctx, tx, ownerUserID, peerUserID, true)
		if err != nil {
			return err
		}
		oldPeer := oldSelf
		if ownerUserID != peerUserID {
			if oldPeer, _, err = loadPrivateChatWallpaper(ctx, tx, peerUserID, ownerUserID, true); err != nil {
				return err
			}
		}
		newSelf, newPeer := mutate(oldSelf.Clone(), oldPeer.Clone())
		out = domain.PrivateChatWallpaperUpdate{Self: newSelf.Clone(), Peer: oldPeer}
		if !newSelf.Equal(oldSelf) {
			out.SelfChanged = true
			if err := savePrivateChatWallpaper(ctx, tx, ownerUserID, peerUserID, newSelf); err != nil {
				return err
			}
		}
		if ownerUserID == peerUserID {
			out.Peer = out.Self
			return nil
		}
		out.Peer = newPeer.Clone()
		if !newPeer.Equal(oldPeer) {
			out.PeerChanged = true
			if err := savePrivateChatWallpaper(ctx, tx, peerUserID, ownerUserID, newPeer); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return domain.PrivateChatWallpaperUpdate{}, err
	}
	return out, nil
}

func loadPrivateChatWallpaper(ctx context.Context, db sqlcgen.DBTX, ownerUserID, peerUserID int64, forUpdate bool) (domain.PrivateChatWallpaperState, bool, error) {
	query := `
SELECT wallpaper, overridden, previous_wallpaper
FROM private_chat_wallpapers
WHERE user_id = $1 AND peer_user_id = $2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	var (
		wallpaper, previous []byte
		state               domain.PrivateChatWallpaperState
	)
	err := db.QueryRow(ctx, query, ownerUserID, peerUserID).Scan(&wallpaper, &state.Overridden, &previous)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.PrivateChatWallpaperState{}, false, nil
	}
	if err != nil {
		return domain.PrivateChatWallpaperState{}, false, fmt.Errorf("get private chat wallpaper: %w", err)
	}
	if state.Wallpaper, err = decodePrivateChatWallpaper(wallpaper); err != nil {
		return domain.PrivateChatWallpaperState{}, false, err
	}
	if state.Previous, err = decodePrivateChatWallpaper(previous); err != nil {
		return domain.PrivateChatWallpaperState{}, false, err
	}
	return state, true, nil
}

func savePrivateChatWallpaper(ctx context.Context, tx pgx.Tx, ownerUserID, peerUserID int64, state domain.PrivateChatWallpaperState) error {
	if state.IsZero() {
		if _, err := tx.Exec(ctx, `
DELETE FROM private_chat_wallpapers
WHERE user_id = $1 AND peer_user_id = $2`, ownerUserID, peerUserID); err != nil {
			return fmt.Errorf("delete private chat wallpaper: %w", err)
		}
		return nil
	}
	wallpaper, err := encodePrivateChatWallpaper(state.Wallpaper)
	if err != nil {
		return err
	}
	previous, err := encodePrivateChatWallpaper(state.Previous)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO private_chat_wallpapers (user_id, peer_user_id, wallpaper, overridden, previous_wallpaper, updated_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (user_id, peer_user_id) DO UPDATE
SET wallpaper = EXCLUDED.wallpaper,
    overridden = EXCLUDED.overridden,
    previous_wallpaper = EXCLUDED.previous_wallpaper,
    updated_at = now()`,
		ownerUserID, peerUserID, wallpaper, state.Overridden, previous); err != nil {
		return fmt.Errorf("save private chat wallpaper: %w", err)
	}
	return nil
}

// encodePrivateChatWallpaper returns nil (SQL NULL) for no wallpaper.
func encodePrivateChatWallpaper(wp *domain.Wallpaper) ([]byte, error) {
	if wp == nil {
		return nil, nil
	}
	b, err := json.Marshal(wp)
	if err != nil {
		return nil, fmt.Errorf("encode private chat wallpaper: %w", err)
	}
	return b, nil
}

func decodePrivateChatWallpaper(b []byte) (*domain.Wallpaper, error) {
	if len(b) == 0 || string(b) == "null" {
		return nil, nil
	}
	var wp domain.Wallpaper
	if err := json.Unmarshal(b, &wp); err != nil {
		return nil, fmt.Errorf("decode private chat wallpaper: %w", err)
	}
	return &wp, nil
}
