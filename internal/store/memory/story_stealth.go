package memory

import (
	"context"
	"sort"

	"telesrv/internal/domain"
)

// GetStoryStealthMode returns the user's stealth timers.
func (s *StoryStore) GetStoryStealthMode(_ context.Context, userID int64) (domain.StoryStealthMode, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stealth[userID], nil
}

// ActivateStoryStealthMode mirrors the PostgreSQL store.
func (s *StoryStore) ActivateStoryStealthMode(_ context.Context, userID int64, now int, past, future bool) (domain.StoryStealthActivation, error) {
	if userID == 0 {
		return domain.StoryStealthActivation{}, domain.ErrStoryPeerInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stealth == nil {
		s.stealth = make(map[int64]domain.StoryStealthMode)
	}
	mode := s.stealth[userID]
	if mode.CoolingDown(now) {
		return domain.StoryStealthActivation{Mode: mode}, nil
	}
	if future {
		mode.ActiveUntil = now + domain.StoryStealthFuturePeriod
	}
	mode.CooldownUntil = now + domain.StoryStealthCooldownPeriod
	s.stealth[userID] = mode
	out := domain.StoryStealthActivation{Mode: mode, Activated: true}
	if !past {
		return out, nil
	}
	since := now - domain.StoryStealthPastPeriod
	owners := make(map[domain.Peer]struct{})
	for key, view := range s.views {
		if key.viewerID != userID || view.Date < since || view.Reaction != nil {
			continue
		}
		delete(s.views, key)
		owner := domain.Peer{Type: key.peerType, ID: key.peerID}
		owners[owner] = struct{}{}
		storyKey := keyForStory(owner, key.storyID)
		if story, ok := s.stories[storyKey]; ok {
			if story.Views.ViewsCount > 0 {
				story.Views.ViewsCount--
			}
			story.Views.HasViewers = story.Views.ViewsCount > 0
			recent := story.Views.RecentViewers[:0:0]
			for _, id := range story.Views.RecentViewers {
				if id != userID {
					recent = append(recent, id)
				}
			}
			story.Views.RecentViewers = recent
			s.stories[storyKey] = story
		}
	}
	for owner := range owners {
		out.AffectedOwners = append(out.AffectedOwners, owner)
	}
	sort.Slice(out.AffectedOwners, func(i, j int) bool {
		if out.AffectedOwners[i].Type != out.AffectedOwners[j].Type {
			return out.AffectedOwners[i].Type < out.AffectedOwners[j].Type
		}
		return out.AffectedOwners[i].ID < out.AffectedOwners[j].ID
	})
	return out, nil
}
