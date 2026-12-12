package rpc

import (
	"context"

	"go.uber.org/zap"
)

// statusReciprocityEvaluator is privacy.Service's last-seen reciprocity check
// (see privacy.Service.StatusHiddenByViewers).
type statusReciprocityEvaluator interface {
	StatusHiddenByViewers(ctx context.Context, viewerUserIDs, ownerUserIDs []int64) (map[int64]map[int64]bool, error)
}

// statusHiddenByViewers returns map[viewer][owner] = true when the viewer
// hides their own last seen from the owner and has no Premium, so the viewer
// gets only the owner's approximate status (by_me). Errors degrade to "not
// hidden": the owner-side check still applies.
func (r *Router) statusHiddenByViewers(ctx context.Context, viewerUserIDs, ownerUserIDs []int64) map[int64]map[int64]bool {
	evaluator, ok := r.deps.Privacy.(statusReciprocityEvaluator)
	if !ok || len(viewerUserIDs) == 0 || len(ownerUserIDs) == 0 {
		return nil
	}
	hidden, err := evaluator.StatusHiddenByViewers(ctx, viewerUserIDs, ownerUserIDs)
	if err != nil {
		r.log.Warn("evaluate last seen reciprocity", zap.Error(err))
		return nil
	}
	return hidden
}

// statusTimestampVisibleToViewer reports, per owner, whether viewerUserID may
// see the owner's exact status: the owner's rule allows it and the viewer
// doesn't lose it through last-seen reciprocity.
func (r *Router) statusTimestampVisibleToViewer(ctx context.Context, ownerUserIDs []int64, viewerUserID int64) map[int64]bool {
	out := r.statusTimestampAllowedToViewer(ctx, ownerUserIDs, viewerUserID)
	hidden := r.statusHiddenByViewers(ctx, []int64{viewerUserID}, ownerUserIDs)[viewerUserID]
	for ownerID := range hidden {
		if out[ownerID] {
			out[ownerID] = false
		}
	}
	return out
}

// statusTimestampVisibleToViewers is statusTimestampVisibleToViewer for one
// owner and many viewers.
func (r *Router) statusTimestampVisibleToViewers(ctx context.Context, ownerUserID int64, viewerUserIDs []int64) map[int64]bool {
	out := r.statusTimestampAllowedToViewers(ctx, ownerUserID, viewerUserIDs)
	hidden := r.statusHiddenByViewers(ctx, viewerUserIDs, []int64{ownerUserID})
	for viewerID, owners := range hidden {
		if owners[ownerUserID] && out[viewerID] {
			out[viewerID] = false
		}
	}
	return out
}

// statusHiddenByMeForViewer lists owners whose exact status the viewer may
// not see only because of the viewer's own setting (by_me).
func (r *Router) statusHiddenByMeForViewer(ctx context.Context, ownerUserIDs []int64, viewerUserID int64) map[int64]bool {
	allowed := r.statusTimestampAllowedToViewer(ctx, ownerUserIDs, viewerUserID)
	hidden := r.statusHiddenByViewers(ctx, []int64{viewerUserID}, ownerUserIDs)[viewerUserID]
	out := make(map[int64]bool, len(hidden))
	for ownerID := range hidden {
		if allowed[ownerID] {
			out[ownerID] = true
		}
	}
	return out
}
