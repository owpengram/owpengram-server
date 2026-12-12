package privacy

import (
	"context"

	"telesrv/internal/domain"
)

// StatusHiddenByViewers evaluates Telegram's last-seen reciprocity: a user who
// hides their own exact last seen from someone (privacyKeyStatusTimestamp)
// can't see that person's exact last seen either, unless the user has
// Premium. The result is map[viewer][owner] = true when the viewer loses the
// owner's exact status because of the viewer's own setting; clients then show
// the approximate status with by_me set ("Show my last seen" / Premium).
//
// Only the reverse direction is evaluated here; the owner's own rule is
// still checked by CanSee*/CanSeeMatrix.
func (s *Service) StatusHiddenByViewers(ctx context.Context, viewerUserIDs, ownerUserIDs []int64) (map[int64]map[int64]bool, error) {
	viewers := dedupNonZero(viewerUserIDs)
	owners := dedupNonZero(ownerUserIDs)
	out := make(map[int64]map[int64]bool, len(viewers))
	if len(viewers) == 0 || len(owners) == 0 {
		return out, nil
	}
	facts, err := s.loadViewerFacts(ctx, viewers)
	if err != nil {
		return nil, err
	}
	now := s.now().Unix()
	candidates := make([]int64, 0, len(viewers))
	for _, viewer := range viewers {
		fact := facts[viewer]
		if fact.Found && !fact.Bot && fact.PremiumUntil > now {
			continue
		}
		candidates = append(candidates, viewer)
	}
	if len(candidates) == 0 {
		return out, nil
	}
	// The viewer is the rule owner here: can the owner see the viewer's
	// exact status?
	matrix, err := s.CanSeeMatrix(ctx, candidates, owners, []domain.PrivacyKey{domain.PrivacyKeyStatusTimestamp})
	if err != nil {
		return nil, err
	}
	for _, viewer := range candidates {
		for _, owner := range owners {
			if owner == viewer {
				continue
			}
			if !matrix[viewer][owner][domain.PrivacyKeyStatusTimestamp] {
				if out[viewer] == nil {
					out[viewer] = make(map[int64]bool)
				}
				out[viewer][owner] = true
			}
		}
	}
	return out, nil
}

// StatusHiddenByViewersSparse is StatusHiddenByViewers for an exact
// viewer->owners graph. contactsByViewer must hold the viewers' own contact
// rows of those owners (the sparse projector already loaded them), so no extra
// contact read happens.
func (s *Service) StatusHiddenByViewersSparse(
	ctx context.Context,
	ownerUserIDsByViewer map[int64][]int64,
	contactsByViewer map[int64]map[int64]domain.Contact,
) (map[int64]map[int64]bool, error) {
	out := make(map[int64]map[int64]bool)
	viewers := make([]int64, 0, len(ownerUserIDsByViewer))
	for viewer := range ownerUserIDsByViewer {
		viewers = append(viewers, viewer)
	}
	viewers = dedupNonZero(viewers)
	if len(viewers) == 0 {
		return out, nil
	}
	facts, err := s.loadViewerFacts(ctx, viewers)
	if err != nil {
		return nil, err
	}
	now := s.now().Unix()
	// The viewer is the rule owner: which of its owners may see its status?
	reversed := make(map[int64][]int64)
	for _, viewer := range viewers {
		fact := facts[viewer]
		if fact.Found && !fact.Bot && fact.PremiumUntil > now {
			continue
		}
		for _, owner := range ownerUserIDsByViewer[viewer] {
			if owner != 0 && owner != viewer {
				reversed[owner] = append(reversed[owner], viewer)
			}
		}
	}
	if len(reversed) == 0 {
		return out, nil
	}
	if contactsByViewer == nil {
		contactsByViewer = map[int64]map[int64]domain.Contact{}
	}
	vis, err := s.CanSeeForViewerUserIDs(ctx, reversed, []domain.PrivacyKey{domain.PrivacyKeyStatusTimestamp}, contactsByViewer)
	if err != nil {
		return nil, err
	}
	for owner, ruleOwners := range reversed {
		for _, viewer := range ruleOwners {
			if !vis[viewer][owner][domain.PrivacyKeyStatusTimestamp] {
				if out[viewer] == nil {
					out[viewer] = make(map[int64]bool)
				}
				out[viewer][owner] = true
			}
		}
	}
	return out, nil
}
