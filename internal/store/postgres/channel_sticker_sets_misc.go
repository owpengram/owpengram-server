package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/store/postgres/sqlcgen"
)

// wave4-misc: the sticker set of a supergroup (channels.setStickers, Bot API
// setChatStickerSet).

// ChannelStickerSetStore keeps one sticker set id per supergroup.
type ChannelStickerSetStore struct {
	db sqlcgen.DBTX
}

func NewChannelStickerSetStore(db sqlcgen.DBTX) *ChannelStickerSetStore {
	return &ChannelStickerSetStore{db: db}
}

// ChannelStickerSet returns the supergroup's sticker set id, 0 for none.
func (s *ChannelStickerSetStore) ChannelStickerSet(ctx context.Context, channelID int64) (int64, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("channel sticker set store is not configured")
	}
	var setID int64
	err := s.db.QueryRow(ctx, `SELECT sticker_set_id FROM channel_sticker_sets WHERE channel_id = $1`, channelID).Scan(&setID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return setID, err
}

// SetChannelStickerSet sets (setID != 0) or removes (setID == 0) the
// supergroup's sticker set.
func (s *ChannelStickerSetStore) SetChannelStickerSet(ctx context.Context, channelID, setID int64) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("channel sticker set store is not configured")
	}
	if channelID <= 0 {
		return fmt.Errorf("channel sticker set: invalid channel id %d", channelID)
	}
	if setID == 0 {
		_, err := s.db.Exec(ctx, `DELETE FROM channel_sticker_sets WHERE channel_id = $1`, channelID)
		return err
	}
	_, err := s.db.Exec(ctx, `
INSERT INTO channel_sticker_sets (channel_id, sticker_set_id, updated_at)
VALUES ($1, $2, $3)
ON CONFLICT (channel_id) DO UPDATE SET sticker_set_id = EXCLUDED.sticker_set_id, updated_at = EXCLUDED.updated_at`,
		channelID, setID, time.Now().Unix())
	return err
}
