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

// Login history, name history, IP bans and the linked-accounts hint
// (docs/login-history-and-ip-bans.md). Reads are plain; every change is a
// command with dry run and an audit row. Nothing here acts on its own: the
// linked-accounts score is computed when a moderator opens the account and
// only "Freeze network", run by hand, changes accounts.

const (
	ActionEvasionIPBan         = "evasion.ip_ban"
	ActionEvasionIPBanLift     = "evasion.ip_ban_lift"
	ActionEvasionFreezeNetwork = "evasion.freeze_network"

	maxFreezeNetworkAccounts = 50
)

// ErrEvasionUnavailable means the server runs without the login-history service.
var ErrEvasionUnavailable = errors.New("login history and ip bans are unavailable")

// EvasionService is the service slice the admin panel uses
// (internal/app/evasion.Service).
type EvasionService interface {
	AccountTrace(ctx context.Context, userID int64) (evasion.Trace, error)
	LiveLinks(ctx context.Context, userID int64, limit int) ([]evasion.Link, error)
	ChannelNameHistory(ctx context.Context, channelID int64) ([]evasion.ProfileChange, error)
	ListIPBans(ctx context.Context, includeInactive bool) ([]evasion.IPBan, error)
	ValidateIPBan(network string, expiresAt time.Time) (netip.Prefix, error)
	AddIPBan(ctx context.Context, network, reason, actor string, expiresAt time.Time) (evasion.IPBan, error)
	LiftIPBan(ctx context.Context, id int64, actor string) (bool, error)
	OwnedChannels(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
	OwnedBots(ctx context.Context, userIDs []int64) (map[int64][]int64, error)
	Config() evasion.Config
}

// channelDeleter is the channels-service method "Freeze network" uses to
// delete a channel on behalf of its creator.
type channelDeleter interface {
	DeleteChannel(ctx context.Context, userID int64, req domain.DeleteChannelRequest) (domain.DeleteChannelResult, error)
}

// SetEvasion wires the login-history / IP-ban service.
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
	Live          []EvasionLinkView       `json:"live"`
	LiveError     string                  `json:"live_error,omitempty"`
	RetentionDays int                     `json:"retention_days"`
}

// EvasionSettingsView tells the panel what is switched on.
type EvasionSettingsView struct {
	HistoryEnabled      bool     `json:"history_enabled"`
	RetentionDays       int      `json:"retention_days"`
	SharedIPMaxAccounts int      `json:"shared_ip_max_accounts"`
	IgnoreNetworks      []string `json:"ignore_networks"`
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

// EvasionSettings returns the effective login-history settings.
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
		HistoryEnabled:      cfg.HistoryEnabled,
		RetentionDays:       int(cfg.HistoryRetention / (24 * time.Hour)),
		SharedIPMaxAccounts: cfg.SharedIPMaxAccounts,
		IgnoreNetworks:      nets,
	}, nil
}

// AccountEvasion returns the account's login and name history and, if live,
// a fresh scan of every account sharing a signal with it. The scan is a hint
// for the moderator; nothing is stored or acted on.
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

// IPBans lists manual IP/subnet bans.
func (s *Service) IPBans(ctx context.Context, includeInactive bool) ([]evasion.IPBan, error) {
	e, err := s.evasionService()
	if err != nil {
		return nil, err
	}
	return e.ListIPBans(ctx, includeInactive)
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
