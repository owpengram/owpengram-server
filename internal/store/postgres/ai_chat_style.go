package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
)

// SetAIComposeChatStyle upserts one chat's AI writing style.
func (s *AIComposeStore) SetAIComposeChatStyle(ctx context.Context, userID int64, peer domain.Peer, style domain.AIComposeStyle) error {
	if userID == 0 || peer.ID == 0 || peer.Type == "" {
		return domain.ErrAIComposeInvalid
	}
	t := style.Tone
	_, err := s.db.Exec(ctx, `
INSERT INTO ai_compose_chat_styles (
  user_id, peer_type, peer_id, tone_kind, tone_default, tone_id, tone_access_hash, tone_slug,
  to_lang, emojify, proofread, updated_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,now())
ON CONFLICT (user_id, peer_type, peer_id) DO UPDATE SET
  tone_kind = EXCLUDED.tone_kind, tone_default = EXCLUDED.tone_default,
  tone_id = EXCLUDED.tone_id, tone_access_hash = EXCLUDED.tone_access_hash,
  tone_slug = EXCLUDED.tone_slug, to_lang = EXCLUDED.to_lang,
  emojify = EXCLUDED.emojify, proofread = EXCLUDED.proofread, updated_at = now()`,
		userID, string(peer.Type), peer.ID, string(t.Kind), t.DefaultTone, t.ID, t.AccessHash, t.Slug,
		style.ToLang, style.Emojify, style.Proofread)
	if err != nil {
		return fmt.Errorf("set ai compose chat style: %w", err)
	}
	return nil
}

// DeleteAIComposeChatStyle removes one chat's style (no-op when absent).
func (s *AIComposeStore) DeleteAIComposeChatStyle(ctx context.Context, userID int64, peer domain.Peer) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM ai_compose_chat_styles WHERE user_id = $1 AND peer_type = $2 AND peer_id = $3`,
		userID, string(peer.Type), peer.ID); err != nil {
		return fmt.Errorf("delete ai compose chat style: %w", err)
	}
	return nil
}

const aiComposeChatStyleColumns = `peer_type, peer_id, tone_kind, tone_default, tone_id, tone_access_hash, tone_slug, to_lang, emojify, proofread`

// GetAIComposeChatStyle reads one chat's style.
func (s *AIComposeStore) GetAIComposeChatStyle(ctx context.Context, userID int64, peer domain.Peer) (domain.AIComposeStyle, bool, error) {
	row := s.db.QueryRow(ctx, `SELECT `+aiComposeChatStyleColumns+` FROM ai_compose_chat_styles
WHERE user_id = $1 AND peer_type = $2 AND peer_id = $3`, userID, string(peer.Type), peer.ID)
	item, err := scanAIComposeChatStyle(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AIComposeStyle{}, false, nil
		}
		return domain.AIComposeStyle{}, false, fmt.Errorf("get ai compose chat style: %w", err)
	}
	return item.Style, true, nil
}

// ListAIComposeChatStyles reads all styles of one user.
func (s *AIComposeStore) ListAIComposeChatStyles(ctx context.Context, userID int64) ([]domain.AIComposeChatStyle, error) {
	rows, err := s.db.Query(ctx, `SELECT `+aiComposeChatStyleColumns+` FROM ai_compose_chat_styles
WHERE user_id = $1 ORDER BY peer_type, peer_id`, userID)
	if err != nil {
		return nil, fmt.Errorf("list ai compose chat styles: %w", err)
	}
	defer rows.Close()
	var out []domain.AIComposeChatStyle
	for rows.Next() {
		item, err := scanAIComposeChatStyle(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ai compose chat style: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanAIComposeChatStyle(row pgx.Row) (domain.AIComposeChatStyle, error) {
	var (
		item     domain.AIComposeChatStyle
		peerType string
		toneKind string
	)
	t := &item.Style.Tone
	if err := row.Scan(&peerType, &item.Peer.ID, &toneKind, &t.DefaultTone, &t.ID, &t.AccessHash, &t.Slug,
		&item.Style.ToLang, &item.Style.Emojify, &item.Style.Proofread); err != nil {
		return domain.AIComposeChatStyle{}, err
	}
	item.Peer.Type = domain.PeerType(peerType)
	t.Kind = domain.AIComposeToneRefKind(toneKind)
	return item, nil
}
