package rpc

import (
	"context"

	"telesrv/internal/domain"
)

// Test doubles from gramsrv account_collectible_emoji_status_test.go, used by
// the collectible peer color tests.

type collectibleEmojiGiftService struct {
	GiftsService
	gifts map[int64]domain.UniqueStarGift
}

func (s *collectibleEmojiGiftService) UniqueByID(_ context.Context, id int64) (domain.UniqueStarGift, bool, error) {
	gift, ok := s.gifts[id]
	return gift, ok, nil
}

func (s *collectibleEmojiGiftService) ListUniqueByOwner(_ context.Context, owner domain.Peer, limit int) ([]domain.UniqueStarGift, error) {
	out := make([]domain.UniqueStarGift, 0, len(s.gifts))
	for _, gift := range s.gifts {
		if gift.Owner == owner && !gift.Burned && gift.OwnerAddress == "" {
			out = append(out, gift)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func collectibleEmojiTestGift(ownerID int64) domain.UniqueStarGift {
	return domain.UniqueStarGift{
		ID: 9001, Title: "Plush Pepe", Slug: "PlushPepe-1",
		Owner:   domain.Peer{Type: domain.PeerTypeUser, ID: ownerID},
		Model:   domain.StarGiftCollectibleAttribute{Document: &domain.Document{ID: 7101}},
		Pattern: domain.StarGiftCollectibleAttribute{Document: &domain.Document{ID: 7201}},
		Backdrop: domain.StarGiftCollectibleAttribute{
			CenterColor: 0x102030, EdgeColor: 0x405060,
			PatternColor: 0x708090, TextColor: 0xa0b0c0,
		},
	}
}
