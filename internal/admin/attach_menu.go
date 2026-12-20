package admin

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/domain"
)

// Attach menu bots: bots registered for the attachment (paperclip) and side
// menu. A registration reaches clients only after an operator approves it;
// "promoted" additionally offers an approved bot to every user instead of
// only to the users who added it.

const ActionSetAttachMenuBotReview = "attach_menu.set_review"

// ErrAttachMenuUnavailable means the server runs without the bots service.
var ErrAttachMenuUnavailable = errors.New("attach menu bots are unavailable")

// AttachMenuService is the bots-service slice behind the Attach menu page.
type AttachMenuService interface {
	ListAttachMenuBotsForReview(ctx context.Context) ([]domain.BotAttachMenuReview, error)
	SetAttachMenuBotReview(ctx context.Context, botUserID int64, status string, promoted bool, reviewer string) error
}

// AttachMenuBotView is one attach-menu registration on the admin page.
type AttachMenuBotView struct {
	BotUserID        int64      `json:"bot_user_id,string"`
	Label            string     `json:"label"`
	Username         string     `json:"username"`
	OwnerUserID      int64      `json:"owner_user_id,string"`
	ReviewStatus     string     `json:"review_status"`
	Promoted         bool       `json:"promoted"`
	ShowInAttachMenu bool       `json:"show_in_attach_menu"`
	ShowInSideMenu   bool       `json:"show_in_side_menu"`
	HasOwnIcon       bool       `json:"has_own_icon"`
	EnabledUsers     int        `json:"enabled_users"`
	System           bool       `json:"system"`
	ReviewedBy       string     `json:"reviewed_by"`
	ReviewedAt       *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

// AttachMenuBotsView lists every registration, pending first.
type AttachMenuBotsView struct {
	Bots []AttachMenuBotView `json:"bots"`
}

// SetAttachMenuBotReviewRequest approves, disables or re-queues a bot and
// sets whether it is promoted (approved bots only).
type SetAttachMenuBotReviewRequest struct {
	CommandMeta
	BotUserID int64  `json:"bot_user_id"`
	Status    string `json:"status"`
	Promoted  bool   `json:"promoted"`
}

func (s *Service) attachMenuService() AttachMenuService {
	if s == nil || s.bots == nil {
		return nil
	}
	svc, _ := s.bots.(AttachMenuService)
	return svc
}

// AttachMenuBots lists the attach-menu registrations for review.
func (s *Service) AttachMenuBots(ctx context.Context) (AttachMenuBotsView, error) {
	svc := s.attachMenuService()
	if svc == nil {
		return AttachMenuBotsView{}, ErrAttachMenuUnavailable
	}
	items, err := svc.ListAttachMenuBotsForReview(ctx)
	if err != nil {
		return AttachMenuBotsView{}, err
	}
	out := AttachMenuBotsView{Bots: make([]AttachMenuBotView, 0, len(items))}
	for _, item := range items {
		view := AttachMenuBotView{
			BotUserID:        item.Bot.BotUserID,
			Label:            item.Label,
			Username:         item.Username,
			OwnerUserID:      item.OwnerUserID,
			ReviewStatus:     item.Bot.ReviewStatus,
			Promoted:         item.Bot.Promoted,
			ShowInAttachMenu: item.Bot.ShowInAttachMenu,
			ShowInSideMenu:   item.Bot.ShowInSideMenu,
			HasOwnIcon:       len(item.Bot.Icons) > 0,
			EnabledUsers:     item.EnabledUsers,
			System:           item.System,
			ReviewedBy:       item.Bot.ReviewedBy,
			CreatedAt:        item.Bot.CreatedAt,
		}
		if !item.Bot.ReviewedAt.IsZero() {
			at := item.Bot.ReviewedAt
			view.ReviewedAt = &at
		}
		out.Bots = append(out.Bots, view)
	}
	rank := func(status string) int {
		switch status {
		case domain.AttachMenuReviewPending:
			return 0
		case domain.AttachMenuReviewApproved:
			return 1
		}
		return 2
	}
	sort.SliceStable(out.Bots, func(i, j int) bool {
		a, b := out.Bots[i], out.Bots[j]
		if ra, rb := rank(a.ReviewStatus), rank(b.ReviewStatus); ra != rb {
			return ra < rb
		}
		return a.BotUserID < b.BotUserID
	})
	return out, nil
}

// SetAttachMenuBotReview records the operator's decision in the audit log.
func (s *Service) SetAttachMenuBotReview(ctx context.Context, req SetAttachMenuBotReviewRequest) (CommandResult, error) {
	svc := s.attachMenuService()
	if svc == nil {
		return CommandResult{}, ErrAttachMenuUnavailable
	}
	req.Status = strings.TrimSpace(req.Status)
	if req.BotUserID <= 0 || !domain.ValidAttachMenuReviewStatus(req.Status) {
		return CommandResult{}, domain.ErrBotAttachMenuInvalid
	}
	if req.Promoted && req.Status != domain.AttachMenuReviewApproved {
		return CommandResult{}, errors.New("only an approved bot can be promoted")
	}
	if req.Status == domain.AttachMenuReviewApproved && domain.IsSystemUserID(req.BotUserID) {
		return CommandResult{}, errors.New("built-in bots are never shown in the attachment menu")
	}
	target := domain.Peer{Type: domain.PeerTypeUser, ID: req.BotUserID}
	return s.runCommand(ctx, req.CommandMeta, ActionSetAttachMenuBotReview, req.BotUserID, target, req, func() (CommandResult, error) {
		details := map[string]any{
			"bot_user_id": strconv.FormatInt(req.BotUserID, 10),
			"status":      req.Status,
			"promoted":    req.Promoted,
		}
		if req.DryRun {
			return CommandResult{Message: "attach menu review validated", Details: details}, nil
		}
		reviewer := strings.TrimSpace(req.Actor)
		if err := svc.SetAttachMenuBotReview(ctx, req.BotUserID, req.Status, req.Promoted, reviewer); err != nil {
			if errors.Is(err, domain.ErrBotNotFound) {
				return CommandResult{Details: details}, errors.New("bot has no attach menu registration")
			}
			return CommandResult{Details: details}, err
		}
		return CommandResult{Message: "attach menu review saved", Details: details}, nil
	})
}
