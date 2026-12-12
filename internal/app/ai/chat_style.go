package ai

import (
	"context"
	"strings"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// chatStyleStore returns the store's chat-style capability, if it has one.
func (s *Service) chatStyleStore() store.AIComposeChatStyleStore {
	if s == nil || s.store == nil {
		return nil
	}
	cs, _ := s.store.(store.AIComposeChatStyleStore)
	return cs
}

// SetChatStyle stores (or with a nil/empty style clears) the AI writing style
// of one chat (aicompose.setChatStyle). Setting a style is Premium-only like
// the AI tools it drives; clearing is always allowed.
func (s *Service) SetChatStyle(ctx context.Context, userID int64, peer domain.Peer, style *domain.AIComposeStyle) error {
	cs := s.chatStyleStore()
	if !s.ready() || !s.enabled || cs == nil {
		return domain.ErrAIComposeDisabled
	}
	if userID == 0 || peer.ID == 0 {
		return domain.ErrAIComposeInvalid
	}
	if style == nil || style.Empty() {
		return cs.DeleteAIComposeChatStyle(ctx, userID, peer)
	}
	if err := s.RequirePremium(ctx, userID); err != nil {
		return err
	}
	normalized := *style
	normalized.ToLang = strings.ToLower(strings.TrimSpace(normalized.ToLang))
	if normalized.ToLang != "" && !validLangCode(normalized.ToLang) {
		return domain.ErrAIComposeLanguageInvalid
	}
	if !normalized.Tone.Empty() {
		if normalized.Tone.Kind == domain.AIComposeToneRefSingleUse {
			return domain.ErrAIComposeToneInvalid
		}
		if _, ok, err := s.resolveTone(ctx, userID, normalized.Tone); err != nil {
			return err
		} else if !ok {
			return domain.ErrAIComposeToneNotFound
		}
	}
	return cs.SetAIComposeChatStyle(ctx, userID, peer, normalized)
}

// ChatStyles returns every stored chat style of a user, keyed by peer.
func (s *Service) ChatStyles(ctx context.Context, userID int64) (map[domain.Peer]domain.AIComposeStyle, error) {
	cs := s.chatStyleStore()
	if cs == nil || userID == 0 {
		return nil, nil
	}
	list, err := cs.ListAIComposeChatStyles(ctx, userID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	out := make(map[domain.Peer]domain.AIComposeStyle, len(list))
	for _, item := range list {
		out[item.Peer] = item.Style
	}
	return out, nil
}

// ChatStyle returns one chat's style.
func (s *Service) ChatStyle(ctx context.Context, userID int64, peer domain.Peer) (domain.AIComposeStyle, bool, error) {
	cs := s.chatStyleStore()
	if cs == nil || userID == 0 {
		return domain.AIComposeStyle{}, false, nil
	}
	return cs.GetAIComposeChatStyle(ctx, userID, peer)
}

// validLangCode accepts ISO 639-1 codes with an optional region ("pt-br").
func validLangCode(code string) bool {
	if len(code) < 2 || len(code) > 8 {
		return false
	}
	for i, r := range code {
		switch {
		case r >= 'a' && r <= 'z':
		case r == '-' && i >= 2 && i < len(code)-1:
		default:
			return false
		}
	}
	return true
}
