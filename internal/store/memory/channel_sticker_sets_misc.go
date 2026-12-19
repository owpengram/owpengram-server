package memory

import (
	"context"
	"sync"
)

// wave4-misc: the sticker set of a supergroup, in memory.

// ChannelStickerSetStore keeps one sticker set id per supergroup.
type ChannelStickerSetStore struct {
	mu   sync.RWMutex
	sets map[int64]int64
}

func NewChannelStickerSetStore() *ChannelStickerSetStore {
	return &ChannelStickerSetStore{sets: make(map[int64]int64)}
}

// ChannelStickerSet returns the supergroup's sticker set id, 0 for none.
func (s *ChannelStickerSetStore) ChannelStickerSet(_ context.Context, channelID int64) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sets[channelID], nil
}

// SetChannelStickerSet sets (setID != 0) or removes (setID == 0) the
// supergroup's sticker set.
func (s *ChannelStickerSetStore) SetChannelStickerSet(_ context.Context, channelID, setID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if setID == 0 {
		delete(s.sets, channelID)
		return nil
	}
	s.sets[channelID] = setID
	return nil
}
