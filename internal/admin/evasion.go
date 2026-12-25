package admin

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/app/evasion"
	"telesrv/internal/domain"
)

// Ban evasion (docs/ban-evasion.md): the account trace (login history, name
// history), links between accounts, restricted mode, IP/subnet bans and the
// "Freeze network" action. Reads are plain; every change is a command with
// dry run and an audit row.

const (
	ActionEvasionReviewLink       = "evasion.review_link"
	ActionEvasionClearRestriction = "evasion.clear_restriction"
	ActionEvasionIPBan            = "evasion.ip_ban"
	ActionEvasionIPBanLift        = "evasion.ip_ban_lift"
	ActionEvasionFreezeNetwork    = "evasion.freeze_network"

	maxFreezeNetworkAccounts = 50
)

// ErrEvasionUnavailable means the server runs without the ban-evasion engine.
var ErrEvasionUnavailable = errors.New("ban evasion protection is unavailable")

// EvasionService is the engine slice the admin panel uses
// (internal/app/evasion.Service).
type EvasionService interface {
	AccountTrace(ctx context.Context, userID int64) (evasion.Trace, error)
	LiveLinks(ctx context.Context, userID int64, limit int) ([]evasion.Link, error)
	ChannelNameHistory(ctx context.Context, channelID int64) ([]evasion.ProfileChange, error)
	ListLinks(ctx context.Context, f evasion.LinkFilter) ([]evasion.Link, error)
	ReviewLink(ctx context.Context, userID, linkedUserID int64, review, actor string) (bool, error)
	ClearRestriction(ctx context.Context, userID int64, actor string) (bool, error)
	ListRestrictions(ctx context.Context, activeOnly bool) ([]evasion.Restriction, error)
	ListIPBans(ctx context.Context, includeInactive bool) ([]evasion.IPBan, error)
	ValidateIPBan(network string, expiresAt time.Time) (netip.Prefix, error)
	AddIPBan(ctx context.Context, network, reason, actor string, expiresAt time.Time) (evasion.IPBan, error)
	LiftIPBan(ctx context.Context, id int64, actor string) (bool, error)
	OwnedChannels(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
	OwnedBots(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
	GroupLinked(ctx context.Context, userIDs []int64) ([][]int64, error)
	IsRestricted(userID int64) bool
	Config() evasion.Config
}

// channelDeleter is the channels-service method "Freeze network" uses to
// delete a channel on behalf of its creator.
type channelDeleter interface {
	DeleteChannel(ctx context.Context, userID int64, req domain.DeleteChannelRequest) (domain.DeleteChannelResult, error)
}

// SetEvasion wires the ban-evasion engine.
func (s *Service) SetEvasion(e EvasionService) {
	if s != nil {
		s.evasion = e
	}
}

func (s *Service) evasionService() (EvasionService, error) {
	if s == nil || s.evasion == nil {
		return nil, ErrEvasionUnavailable
	}
	return s.evasion, nil
}

// EvasionPeer is the short account summary shown next to a link.
type EvasionPeer struct {
	UserID      int64      `json:"user_id,string"`
	Name        string     `json:"name"`
	Username    string     `json:"username"`
	Bot         bool       `json:"bot"`
	Deleted     bool       `json:"deleted"`
	Frozen      bool       `json:"frozen"`
	FrozenUntil *time.Time `json:"frozen_until,omitempty"`
	Restricted  bool       `json:"restricted"`
	Found       bool       `json:"found"`
}

// EvasionLinkView is a link with both accounts summarized.
type EvasionLinkView struct {
	evasion.Link
	User   EvasionPeer `json:"user"`
	Linked EvasionPeer `json:"linked"`
}

// AccountEvasionView is the "Linked accounts / Login history / Name history"
// part of the account page.
type AccountEvasionView struct {
	UserID        int64                   `json:"user_id,string"`
	LoginHistory  []evasion.LoginRecord   `json:"login_history"`
	NameHistory   []evasion.ProfileChange `json:"name_history"`
	Restriction   *evasion.Restriction    `json:"restriction"`
	Links         []EvasionLinkView       `json:"links"`
	Live          []EvasionLinkView       `json:"live"`
	LiveError     string                  `json:"live_error,omitempty"`
	RetentionDays int                     `json:"retention_days"`
}

// EvasionSettingsView tells the panel what is switched on.
type EvasionSettingsView struct {
	HistoryEnabled       bool     `json:"history_enabled"`
	RetentionDays        int      `json:"retention_days"`
	LinkingEnabled       bool     `json:"linking_enabled"`
	FlagScore            int      `json:"flag_score"`
	RestrictScore        int      `json:"restrict_score"`
	FreezeScore          int      `json:"freeze_score"`
	SharedIPMaxAccounts  int      `json:"shared_ip_max_accounts"`
	IgnoreNetworks       []string `json:"ignore_networks"`
	SignupLimitPerIP     int      `json:"signup_limit_per_ip"`
	SignupLimitPerSubnet int      `json:"signup_limit_per_subnet"`
	MemberAddLimitPerDay int      `json:"member_add_limit_per_day"`
}

type peerLookup struct {
	s     *Service
	cache map[int64]EvasionPeer
}

func (s *Service) newPeerLookup() *peerLookup {
	return &peerLookup{s: s, cache: map[int64]EvasionPeer{}}
}

func (l *peerLookup) get(ctx context.Context, userID int64) EvasionPeer {
	if p, ok := l.cache[userID]; ok {
		return p
	}
	p := EvasionPeer{UserID: userID}
	if l.s.users != nil {
		if u, found, err := l.s.users.AdminUser(ctx, userID); err == nil && found {
			p.Found = true
			p.Name = strings.TrimSpace(u.FirstName + " " + u.LastName)
			p.Username = u.Username
			p.Bot = u.Bot
			p.Deleted = u.Deleted
		}
	}
	if l.s.restrictions != nil {
		if f, found, err := l.s.restrictions.GetAccountFreeze(ctx, userID); err == nil && found && f.Frozen {
			if f.Until.IsZero() || f.Until.After(l.s.now()) {
				p.Frozen = true
				if !f.Until.IsZero() {
					until := f.Until
					p.FrozenUntil = &until
				}
			}
		}
	}
	if l.s.evasion != nil {
		p.Restricted = l.s.evasion.IsRestricted(userID)
	}
	l.cache[userID] = p
	return p
}

func (l *peerLookup) links(ctx context.Context, links []evasion.Link) []EvasionLinkView {
	out := make([]EvasionLinkView, 0, len(links))
	for _, link := range links {
		if link.Reasons == nil {
			link.Reasons = []evasion.Reason{}
		}
		out = append(out, EvasionLinkView{Link: link, User: l.get(ctx, link.UserID), Linked: l.get(ctx, link.LinkedUserID)})
	}
	return out
}

// EvasionSettings returns the effective ban-evasion settings.
func (s *Service) EvasionSettings() (EvasionSettingsView, error) {
	e, err := s.evasionService()
	if err != nil {
		return EvasionSettingsView{}, err
	}
	cfg := e.Config()
	nets := make([]string, 0, len(cfg.IgnoreNetworks))
	for _, p := range cfg.IgnoreNetworks {
		nets = append(nets, p.String())
	}
	return EvasionSettingsView{
		HistoryEnabled:       cfg.HistoryEnabled,
		RetentionDays:        int(cfg.HistoryRetention / (24 * time.Hour)),
		LinkingEnabled:       cfg.LinkingEnabled,
		FlagScore:            cfg.FlagScore,
		RestrictScore:        cfg.RestrictScore,
		FreezeScore:          cfg.FreezeScore,
		SharedIPMaxAccounts:  cfg.SharedIPMaxAccounts,
		IgnoreNetworks:       nets,
		SignupLimitPerIP:     cfg.SignupLimitPerIP,
		SignupLimitPerSubnet: cfg.SignupLimitPerSubnet,
		MemberAddLimitPerDay: cfg.MemberAddLimitPerDay,
	}, nil
}

// AccountEvasion returns the account's trace, stored links and (if live) a
// fresh scan of every account sharing a signal with it.
func (s *Service) AccountEvasion(ctx context.Context, userID int64, live bool) (AccountEvasionView, error) {
	e, err := s.evasionService()
	if err != nil {
		return AccountEvasionView{}, err
	}
	if userID <= 0 {
		return AccountEvasionView{}, fmt.Errorf("user_id is required")
	}
	trace, err := e.AccountTrace(ctx, userID)
	if err != nil {
		return AccountEvasionView{}, err
	}
	lookup := s.newPeerLookup()
	out := AccountEvasionView{
		UserID:        userID,
		LoginHistory:  trace.LoginHistory,
		NameHistory:   trace.NameHistory,
		Restriction:   trace.Restriction,
		Links:         lookup.links(ctx, trace.Links),
		Live:          []EvasionLinkView{},
		RetentionDays: int(e.Config().HistoryRetention / (24 * time.Hour)),
	}
	if live {
		liveLinks, err := e.LiveLinks(ctx, userID, 50)
		if err != nil {
			out.LiveError = err.Error()
		} else {
			out.Live = lookup.links(ctx, liveLinks)
		}
	}
	return out, nil
}

// ChannelNameHistory returns a channel's title/username history.
func (s *Service) ChannelNameHistory(ctx context.Context, channelID int64) ([]evasion.ProfileChange, error) {
	e, err := s.evasionService()
	if err != nil {
		return nil, err
	}
	return e.ChannelNameHistory(ctx, channelID)
}

// EvasionLinks lists stored links (the flag queue).
func (s *Service) EvasionLinks(ctx context.Context, f evasion.LinkFilter) ([]EvasionLinkView, error) {
	e, err := s.evasionService()
	if err != nil {
		return nil, err
	}
	links, err := e.ListLinks(ctx, f)
	if err != nil {
		return nil, err
	}
	return s.newPeerLookup().links(ctx, links), nil
}

// EvasionRestrictionView is a restricted account with its summary.
type EvasionRestrictionView struct {
	evasion.Restriction
	User EvasionPeer `json:"user"`
}

// EvasionRestrictions lists accounts in restricted mode.
func (s *Service) EvasionRestrictions(ctx context.Context, activeOnly bool) ([]EvasionRestrictionView, error) {
	e, err := s.evasionService()
	if err != nil {
		return nil, err
	}
	items, err := e.ListRestrictions(ctx, activeOnly)
	if err != nil {
		return nil, err
	}
	lookup := s.newPeerLookup()
	out := make([]EvasionRestrictionView, 0, len(items))
	for _, r := range items {
		out = append(out, EvasionRestrictionView{Restriction: r, User: lookup.get(ctx, r.UserID)})
	}
	return out, nil
}

// IPBans lists manual IP/subnet bans.
func (s *Service) IPBans(ctx context.Context, includeInactive bool) ([]evasion.IPBan, error) {
	e, err := s.evasionService()
	if err != nil {
		return nil, err
	}
	return e.ListIPBans(ctx, includeInactive)
}

// ReviewEvasionLinkRequest confirms or dismisses a stored link.
type ReviewEvasionLinkRequest struct {
	CommandMeta
	UserID       int64  `json:"user_id"`
	LinkedUserID int64  `json:"linked_user_id"`
	Review       string `json:"review"`
}

func (s *Service) ReviewEvasionLink(ctx context.Context, req ReviewEvasionLinkRequest) (CommandResult, error) {
	e, err := s.evasionService()
	if err != nil {
		return CommandResult{}, err
	}
	if req.UserID <= 0 || req.LinkedUserID <= 0 {
		return CommandResult{}, fmt.Errorf("user_id and linked_user_id are required")
	}
	if req.Review != evasion.ReviewConfirmed && req.Review != evasion.ReviewDismissed {
		return CommandResult{}, evasion.ErrInvalidReview
	}
	return s.runCommand(ctx, req.CommandMeta, ActionEvasionReviewLink, req.UserID, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{
			"user_id":        strconv.FormatInt(req.UserID, 10),
			"linked_user_id": strconv.FormatInt(req.LinkedUserID, 10),
			"review":         req.Review,
		}
		if req.DryRun {
			return CommandResult{Message: "dry-run completed", Details: details}, nil
		}
		ok, err := e.ReviewLink(ctx, req.UserID, req.LinkedUserID, req.Review, req.Actor)
		if err != nil {
			return CommandResult{Details: details}, err
		}
		if !ok {
			return CommandResult{Details: details}, fmt.Errorf("link not found")
		}
		return CommandResult{Message: "link reviewed", Details: details}, nil
	})
}

// ClearEvasionRestrictionRequest lifts restricted mode.
type ClearEvasionRestrictionRequest struct {
	CommandMeta
	UserID int64 `json:"user_id"`
}

func (s *Service) ClearEvasionRestriction(ctx context.Context, req ClearEvasionRestrictionRequest) (CommandResult, error) {
	e, err := s.evasionService()
	if err != nil {
		return CommandResult{}, err
	}
	if req.UserID <= 0 {
		return CommandResult{}, fmt.Errorf("user_id is required")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionEvasionClearRestriction, req.UserID, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{"restricted": e.IsRestricted(req.UserID)}
		if req.DryRun {
			return CommandResult{Message: "dry-run completed", Details: details}, nil
		}
		ok, err := e.ClearRestriction(ctx, req.UserID, req.Actor)
		if err != nil {
			return CommandResult{Details: details}, err
		}
		details["cleared"] = ok
		if !ok {
			return CommandResult{Message: "account was not restricted", Details: details}, nil
		}
		return CommandResult{Message: "restriction cleared", Details: details}, nil
	})
}

// AddIPBanRequest bans an IP or subnet until ExpiresAt. The command reason is
// stored as the ban reason.
type AddIPBanRequest struct {
	CommandMeta
	Network   string    `json:"network"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) AddIPBan(ctx context.Context, req AddIPBanRequest) (CommandResult, error) {
	e, err := s.evasionService()
	if err != nil {
		return CommandResult{}, err
	}
	network, err := e.ValidateIPBan(req.Network, req.ExpiresAt)
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionEvasionIPBan, 0, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{
			"network":    network.String(),
			"expires_at": req.ExpiresAt.UTC().Format(time.RFC3339),
		}
		if req.DryRun {
			return CommandResult{Message: "dry-run completed", Details: details}, nil
		}
		ban, err := e.AddIPBan(ctx, network.String(), req.Reason, req.Actor, req.ExpiresAt)
		if err != nil {
			return CommandResult{Details: details}, err
		}
		details["ban_id"] = strconv.FormatInt(ban.ID, 10)
		return CommandResult{Message: "ip ban added", Details: details}, nil
	})
}

// LiftIPBanRequest ends a ban early.
type LiftIPBanRequest struct {
	CommandMeta
	ID int64 `json:"id"`
}

func (s *Service) LiftIPBan(ctx context.Context, req LiftIPBanRequest) (CommandResult, error) {
	e, err := s.evasionService()
	if err != nil {
		return CommandResult{}, err
	}
	if req.ID <= 0 {
		return CommandResult{}, fmt.Errorf("id is required")
	}
	return s.runCommand(ctx, req.CommandMeta, ActionEvasionIPBanLift, 0, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{"ban_id": strconv.FormatInt(req.ID, 10)}
		if req.DryRun {
			return CommandResult{Message: "dry-run completed", Details: details}, nil
		}
		ok, err := e.LiftIPBan(ctx, req.ID, req.Actor)
		if err != nil {
			return CommandResult{Details: details}, err
		}
		if !ok {
			return CommandResult{Details: details}, fmt.Errorf("ban not found or already lifted")
		}
		return CommandResult{Message: "ip ban lifted", Details: details}, nil
	})
}

// FreezeNetworkRequest freezes a set of linked accounts at once and,
// optionally, revokes their sessions and deletes the channels and bots they
// own. Every per-account step is its own audited command
// ("<command_id>-freeze-<user_id>" ...), so the account pages show it.
type FreezeNetworkRequest struct {
	CommandMeta
	UserIDs        []int64   `json:"user_ids"`
	Until          time.Time `json:"freeze_until"`
	AppealURL      string    `json:"freeze_appeal_url"`
	RevokeSessions bool      `json:"revoke_sessions"`
	DeleteChannels bool      `json:"delete_channels"`
	DeleteBots     bool      `json:"delete_bots"`
}

// FreezeNetworkAccountResult is what happened to one account.
type FreezeNetworkAccountResult struct {
	UserID          int64    `json:"user_id,string"`
	Frozen          bool     `json:"frozen"`
	SessionsRevoked int      `json:"sessions_revoked"`
	Channels        []string `json:"channels"`
	Bots            []string `json:"bots"`
	Errors          []string `json:"errors,omitempty"`
}

func (s *Service) FreezeNetwork(ctx context.Context, req FreezeNetworkRequest) (CommandResult, error) {
	e, err := s.evasionService()
	if err != nil {
		return CommandResult{}, err
	}
	ids := make([]int64, 0, len(req.UserIDs))
	seen := map[int64]bool{}
	for _, id := range req.UserIDs {
		if id <= 0 || seen[id] {
			continue
		}
		if domain.IsSystemUserID(id) {
			return CommandResult{}, fmt.Errorf("system account %d cannot be frozen", id)
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return CommandResult{}, fmt.Errorf("user_ids is required")
	}
	if len(ids) > maxFreezeNetworkAccounts {
		return CommandResult{}, fmt.Errorf("at most %d accounts per freeze", maxFreezeNetworkAccounts)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if req.Until.IsZero() || !req.Until.After(s.now()) {
		return CommandResult{}, fmt.Errorf("freeze_until must be in the future")
	}
	base := strings.TrimSpace(req.CommandID)
	if len(base) > maxCommandIDLength-40 {
		return CommandResult{}, fmt.Errorf("command_id must be <= %d bytes for a network freeze", maxCommandIDLength-40)
	}
	return s.runCommand(ctx, req.CommandMeta, ActionEvasionFreezeNetwork, ids[0], domain.Peer{}, req, func() (CommandResult, error) {
		var channels, bots map[int64][]int64
		if req.DeleteChannels {
			if channels, err = e.OwnedChannels(ctx, ids); err != nil {
				return CommandResult{}, err
			}
		}
		if req.DeleteBots {
			if bots, err = e.OwnedBots(ctx, ids); err != nil {
				return CommandResult{}, err
			}
		}
		deleter, _ := s.channels.(channelDeleter)
		if req.DeleteChannels && deleter == nil {
			return CommandResult{}, fmt.Errorf("channel deletion is not available")
		}
		results := make([]FreezeNetworkAccountResult, 0, len(ids))
		failures := 0
		for _, id := range ids {
			res := FreezeNetworkAccountResult{UserID: id, Channels: []string{}, Bots: []string{}}
			sub := func(step string) CommandMeta {
				return CommandMeta{CommandID: fmt.Sprintf("%s-%s-%d", base, step, id), Actor: req.Actor, Reason: req.Reason, DryRun: req.DryRun}
			}
			fail := func(step string, err error) {
				res.Errors = append(res.Errors, step+": "+err.Error())
			}
			freezeRes, err := s.SetAccountFrozen(ctx, SetAccountFrozenRequest{
				CommandMeta: sub("freeze"), UserID: id, Frozen: true, Until: req.Until, AppealURL: req.AppealURL,
			})
			if err != nil {
				fail("freeze", err)
			} else {
				res.Frozen = freezeRes.Status == string(domain.AdminCommandCompleted)
			}
			if req.RevokeSessions {
				revokeRes, err := s.RevokeSessions(ctx, RevokeSessionsRequest{CommandMeta: sub("revoke"), UserID: id, RevokeAll: true})
				if err != nil {
					fail("revoke sessions", err)
				} else if n, ok := revokeRes.Details["target_count"].(int); ok {
					res.SessionsRevoked = n
				} else if n, ok := revokeRes.Details["target_count"].(float64); ok {
					res.SessionsRevoked = int(n)
				}
			}
			for _, botID := range bots[id] {
				res.Bots = append(res.Bots, strconv.FormatInt(botID, 10))
				if _, err := s.DeleteBot(ctx, DeleteBotRequest{CommandMeta: subPeer(sub("bot"), botID), BotUserID: botID}); err != nil {
					fail(fmt.Sprintf("delete bot %d", botID), err)
				}
			}
			for _, channelID := range channels[id] {
				res.Channels = append(res.Channels, strconv.FormatInt(channelID, 10))
				if req.DryRun {
					continue
				}
				if _, err := deleter.DeleteChannel(ctx, id, domain.DeleteChannelRequest{
					UserID: id, ChannelID: channelID, Date: int(s.now().Unix()),
				}); err != nil {
					fail(fmt.Sprintf("delete channel %d", channelID), err)
				}
			}
			if len(res.Errors) > 0 {
				failures++
			}
			results = append(results, res)
		}
		details := map[string]any{
			"accounts":        results,
			"freeze_until":    req.Until.UTC().Format(time.RFC3339),
			"revoke_sessions": req.RevokeSessions,
			"delete_channels": req.DeleteChannels,
			"delete_bots":     req.DeleteBots,
		}
		msg := "network frozen"
		if req.DryRun {
			msg = "dry-run completed"
		}
		if failures > 0 {
			return CommandResult{Message: msg, Details: details}, fmt.Errorf("%d of %d accounts had errors", failures, len(ids))
		}
		return CommandResult{Message: msg, Details: details}, nil
	})
}

// subPeer makes a per-peer command id unique when one account owns several
// bots.
func subPeer(meta CommandMeta, peerID int64) CommandMeta {
	meta.CommandID = fmt.Sprintf("%s-%d", meta.CommandID, peerID)
	return meta
}

// EvasionCaseGroup is a set of open moderation cases whose target accounts
// look like one person.
type EvasionCaseGroup struct {
	UserIDs []string `json:"user_ids"`
	CaseIDs []string `json:"case_ids"`
}

// EvasionCaseGroups groups the open report cases whose targets are linked.
func (s *Service) EvasionCaseGroups(ctx context.Context) ([]EvasionCaseGroup, error) {
	e, err := s.evasionService()
	if err != nil {
		return nil, err
	}
	if s.moderation == nil {
		return []EvasionCaseGroup{}, nil
	}
	casesByUser := map[int64][]int64{}
	var userIDs []int64
	filter := domain.ModerationCaseFilter{
		Statuses: []domain.ModerationCaseStatus{domain.ModerationCaseOpen, domain.ModerationCaseInReview, domain.ModerationCaseAppealReview, domain.ModerationCaseActionFailed},
		Limit:    domain.MaxModerationCasePage,
	}
	for page := 0; page < 5; page++ {
		cases, err := s.moderation.ListCases(ctx, filter)
		if err != nil {
			return nil, err
		}
		for _, c := range cases {
			if c.Target.Type != domain.PeerTypeUser || c.Target.ID <= 0 {
				continue
			}
			if _, ok := casesByUser[c.Target.ID]; !ok {
				userIDs = append(userIDs, c.Target.ID)
			}
			casesByUser[c.Target.ID] = append(casesByUser[c.Target.ID], c.ID)
		}
		if len(cases) < filter.Limit {
			break
		}
		last := cases[len(cases)-1]
		filter.BeforeUpdate, filter.BeforeID = last.UpdatedAt, last.ID
	}
	groups, err := e.GroupLinked(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	out := make([]EvasionCaseGroup, 0, len(groups))
	for _, g := range groups {
		item := EvasionCaseGroup{UserIDs: []string{}, CaseIDs: []string{}}
		for _, id := range g {
			item.UserIDs = append(item.UserIDs, strconv.FormatInt(id, 10))
			for _, caseID := range casesByUser[id] {
				item.CaseIDs = append(item.CaseIDs, strconv.FormatInt(caseID, 10))
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// FreezeForEvasion implements evasion.Freezer: the automatic freeze goes
// through SetAccountFrozen, so it is audit-logged (actor "ban-evasion"),
// notified and cascaded to the account's bots like a manual freeze.
func (s *Service) FreezeForEvasion(ctx context.Context, userID int64, until time.Time, appealURL, reason, commandID string) error {
	if len(reason) > maxReasonLength {
		reason = reason[:maxReasonLength]
	}
	_, err := s.SetAccountFrozen(ctx, SetAccountFrozenRequest{
		CommandMeta: CommandMeta{CommandID: commandID, Actor: evasion.ActorAuto, Reason: reason},
		UserID:      userID,
		Frozen:      true,
		Until:       until,
		AppealURL:   appealURL,
	})
	return err
}
