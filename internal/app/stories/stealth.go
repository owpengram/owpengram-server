package stories

import (
	"context"

	"telesrv/internal/domain"
)

// GetStealthMode returns the user's stealth timers.
func (s *Service) GetStealthMode(ctx context.Context, userID int64) (domain.StoryStealthMode, error) {
	if s == nil || s.stories == nil || userID == 0 {
		return domain.StoryStealthMode{}, nil
	}
	return s.stories.GetStoryStealthMode(ctx, userID)
}

// ActivateStealthMode applies stories.activateStealthMode. The Premium check
// belongs to the caller (rpc), which owns the user read model.
func (s *Service) ActivateStealthMode(ctx context.Context, userID int64, now int, past, future bool) (domain.StoryStealthActivation, error) {
	if !past && !future {
		return domain.StoryStealthActivation{}, domain.ErrStoryPeerInvalid
	}
	if s == nil || s.stories == nil || userID == 0 {
		return domain.StoryStealthActivation{}, nil
	}
	return s.stories.ActivateStoryStealthMode(ctx, userID, now, past, future)
}

// stealthActive reports whether the viewer's views must not be recorded.
func (s *Service) stealthActive(ctx context.Context, viewerUserID int64, now int) (bool, error) {
	mode, err := s.stories.GetStoryStealthMode(ctx, viewerUserID)
	if err != nil {
		return false, err
	}
	return mode.Active(now), nil
}
