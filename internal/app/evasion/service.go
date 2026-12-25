package evasion

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/transport"
)

// Config holds the operator settings (TELESRV_LOGIN_HISTORY_*,
// TELESRV_EVASION_IGNORE_NETWORKS).
type Config struct {
	// HistoryEnabled records login history.
	HistoryEnabled bool
	// HistoryRetention: history of accounts that are not frozen is deleted
	// after this long. <=0 means 90 days.
	HistoryRetention time.Duration
	// SharedIPMaxAccounts: an IP seen on more accounts than this in the last
	// 30 days is treated as shared (CGNAT, proxy, cafe) and ignored by the
	// linked-accounts scan. Subnets get 5x this. <=0 means 20.
	SharedIPMaxAccounts int
	// IgnoreNetworks are never used as a signal: front proxies whose address
	// hides the client (the old VPS forwarder, NPM).
	IgnoreNetworks []netip.Prefix
}

const (
	defaultRetention      = 90 * 24 * time.Hour
	sharedWindow          = 30 * 24 * time.Hour
	touchThrottle         = 10 * time.Minute
	cacheRefresh          = 30 * time.Second
	pruneInterval         = time.Hour
	maxCandidates         = 300
	maxTouchEntries       = 200_000
	defaultSharedAccounts = 20
)

// Service keeps the login history, answers the admin panel's
// linked-accounts scan and enforces manual IP bans. It takes no action on its
// own: links are a hint for a moderator, computed only when asked for.
type Service struct {
	store Store
	cfg   Config
	log   *zap.Logger
	now   func() time.Time

	startOnce sync.Once
	bans      atomic.Pointer[[]IPBan]

	touchMu sync.Mutex
	touched map[touchKey]time.Time
}

type touchKey struct {
	authKeyID int64
	ip        string
}

// New builds the service. Call Run to start its background workers.
func New(store Store, cfg Config, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	if cfg.HistoryRetention <= 0 {
		cfg.HistoryRetention = defaultRetention
	}
	if cfg.SharedIPMaxAccounts <= 0 {
		cfg.SharedIPMaxAccounts = defaultSharedAccounts
	}
	s := &Service{
		store:   store,
		cfg:     cfg,
		log:     log,
		now:     time.Now,
		touched: make(map[touchKey]time.Time),
	}
	noBans := []IPBan{}
	s.bans.Store(&noBans)
	return s
}

// Config returns the effective settings.
func (s *Service) Config() Config {
	if s == nil {
		return Config{}
	}
	return s.cfg
}

// Run starts the IP-ban cache refresh and the history retention sweep. It
// returns at once; the workers stop with ctx.
func (s *Service) Run(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.startOnce.Do(func() {
		s.refreshBans(ctx)
		go s.cacheLoop(ctx)
		go s.pruneLoop(ctx)
	})
}

func (s *Service) cacheLoop(ctx context.Context) {
	t := time.NewTicker(cacheRefresh)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.refreshBans(ctx)
		}
	}
}

func (s *Service) refreshBans(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if bans, err := s.store.ListIPBans(cctx, false, 10_000); err == nil {
		s.bans.Store(&bans)
	} else if ctx.Err() == nil {
		s.log.Warn("evasion: ip ban cache refresh failed", zap.Error(err))
	}
}

func (s *Service) pruneLoop(ctx context.Context) {
	t := time.NewTicker(pruneInterval)
	defer t.Stop()
	for {
		s.prune(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) prune(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	total := int64(0)
	for i := 0; i < 50; i++ {
		n, err := s.store.PruneHistory(cctx, s.now().Add(-s.cfg.HistoryRetention), 5000)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn("evasion: history retention sweep failed", zap.Error(err))
			}
			break
		}
		total += n
		if n < 5000 {
			break
		}
	}
	if total > 0 {
		s.log.Info("evasion: history retention sweep", zap.Int64("rows", total))
	}
}

// ---------------------------------------------------------------------------
// Auth hooks

// ignoredIP reports addresses that are never a signal: not public, or inside
// a configured proxy/ignore network.
func (s *Service) ignoredIP(ip string) bool {
	return !IsPublicIP(ip) || NetworksContain(s.cfg.IgnoreNetworks, ip)
}

// BannedIP returns the active manual ban covering ip, if any.
func (s *Service) BannedIP(ip string) (IPBan, bool) {
	if s == nil {
		return IPBan{}, false
	}
	addr, ok := parseIP(ip)
	if !ok {
		return IPBan{}, false
	}
	now := s.now()
	for _, b := range *s.bans.Load() {
		if b.LiftedAt == nil && now.Before(b.ExpiresAt) && b.Network.Contains(addr) {
			return b, true
		}
	}
	return IPBan{}, false
}

// CheckLogin refuses a sign-up or log-in from a network an admin banned
// (domain.ErrLoginAddressBanned). An empty ip (unknown) passes.
func (s *Service) CheckLogin(ctx context.Context, ip string) error {
	if s == nil {
		return nil
	}
	if ip == "" {
		ip, _ = transport.ClientIPFrom(ctx)
	}
	ip = NormalizeIP(ip)
	if ip == "" {
		return nil
	}
	if b, banned := s.BannedIP(ip); banned {
		s.log.Info("evasion: login refused by ip ban", zap.Int64("ban_id", b.ID))
		return domain.ErrLoginAddressBanned
	}
	return nil
}

// ObserveBind records a completed sign-up or log-in in the login history.
// It never fails the login.
func (s *Service) ObserveBind(ctx context.Context, a domain.Authorization, userID int64, signup bool) {
	if s == nil || s.store == nil || userID == 0 || !s.cfg.HistoryEnabled {
		return
	}
	ip := NormalizeIP(a.IP)
	if ip == "" {
		if v, ok := transport.ClientIPFrom(ctx); ok {
			ip = NormalizeIP(v)
		}
	}
	event := EventLogin
	if signup {
		event = EventSignup
	}
	rec := LoginRecord{
		UserID:        userID,
		AuthKeyID:     authKeyInt64(a.AuthKeyID),
		IP:            ip,
		Subnet:        SubnetOf(ip),
		Event:         event,
		DeviceModel:   clip(a.DeviceModel, 128),
		Platform:      clip(a.Platform, 64),
		SystemVersion: clip(a.SystemVersion, 64),
		AppVersion:    clip(a.AppVersion, 64),
		APIID:         a.APIID,
		Layer:         a.Layer,
		LangCode:      clip(a.LangCode, 16),
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.RecordLogin(wctx, rec); err != nil {
		s.log.Warn("evasion: record login failed", zap.Int64("user_id", userID), zap.Error(err))
	}
	s.rememberTouch(rec.AuthKeyID, ip)
}

// ObserveClientInfo records a new address (or keeps last_seen fresh) for an
// existing session; called on every initConnection, throttled in memory.
func (s *Service) ObserveClientInfo(ctx context.Context, authKeyID [8]byte, info domain.AuthKeyClientInfo) {
	if s == nil || s.store == nil || !s.cfg.HistoryEnabled || authKeyID == ([8]byte{}) {
		return
	}
	ip := NormalizeIP(info.IP)
	if ip == "" {
		return
	}
	key := authKeyInt64(authKeyID)
	if !s.shouldTouch(key, ip) {
		return
	}
	meta := ClientMeta{
		DeviceModel:   clip(info.DeviceModel, 128),
		Platform:      clip(info.Platform, 64),
		SystemVersion: clip(info.SystemVersion, 64),
		AppVersion:    clip(info.AppVersion, 64),
		APIID:         info.APIID,
		Layer:         info.Layer,
		LangCode:      clip(info.LangCode, 16),
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.TouchLogin(wctx, key, ip, SubnetOf(ip), meta); err != nil {
		s.log.Debug("evasion: touch login failed", zap.Error(err))
	}
}

func (s *Service) shouldTouch(key int64, ip string) bool {
	now := s.now()
	s.touchMu.Lock()
	defer s.touchMu.Unlock()
	k := touchKey{authKeyID: key, ip: ip}
	if last, ok := s.touched[k]; ok && now.Sub(last) < touchThrottle {
		return false
	}
	if len(s.touched) >= maxTouchEntries {
		for old, at := range s.touched {
			if now.Sub(at) >= touchThrottle {
				delete(s.touched, old)
			}
		}
		if len(s.touched) >= maxTouchEntries {
			s.touched = make(map[touchKey]time.Time)
		}
	}
	s.touched[k] = now
	return true
}

func (s *Service) rememberTouch(key int64, ip string) {
	if key == 0 || ip == "" {
		return
	}
	s.touchMu.Lock()
	if len(s.touched) < maxTouchEntries {
		s.touched[touchKey{authKeyID: key, ip: ip}] = s.now()
	}
	s.touchMu.Unlock()
}

// ---------------------------------------------------------------------------
// Linked-accounts scan (admin panel, on demand)

// scorerFor builds a scorer that ignores proxy/private addresses and the
// shared IPs/subnets of the subject.
func (s *Service) scorerFor(ctx context.Context, p *Profile) (Scorer, []string, []string, error) {
	ipSet, subnetSet := map[string]struct{}{}, map[string]struct{}{}
	for _, sess := range p.Sessions {
		if sess.IP != "" && !s.ignoredIP(sess.IP) {
			ipSet[sess.IP] = struct{}{}
			if sess.Subnet != "" {
				subnetSet[sess.Subnet] = struct{}{}
			}
		}
	}
	ips, subnets := keys(ipSet), keys(subnetSet)
	since := s.now().Add(-sharedWindow)
	sharedIP, sharedSubnet := map[string]bool{}, map[string]bool{}
	if len(ips) > 0 {
		counts, err := s.store.AccountsPerIP(ctx, ips, since)
		if err != nil {
			return Scorer{}, nil, nil, err
		}
		for ip, n := range counts {
			if n > s.cfg.SharedIPMaxAccounts {
				sharedIP[ip] = true
			}
		}
	}
	if len(subnets) > 0 {
		counts, err := s.store.AccountsPerSubnet(ctx, subnets, since)
		if err != nil {
			return Scorer{}, nil, nil, err
		}
		for sn, n := range counts {
			if n > 5*s.cfg.SharedIPMaxAccounts {
				sharedSubnet[sn] = true
			}
		}
	}
	usableIPs := ips[:0:0]
	for _, ip := range ips {
		if !sharedIP[ip] {
			usableIPs = append(usableIPs, ip)
		}
	}
	usableSubnets := subnets[:0:0]
	for _, sn := range subnets {
		if !sharedSubnet[sn] {
			usableSubnets = append(usableSubnets, sn)
		}
	}
	sc := Scorer{
		IgnoreIP:     func(ip string) bool { return s.ignoredIP(ip) || sharedIP[ip] },
		IgnoreSubnet: func(sn string) bool { return sharedSubnet[sn] },
	}
	return sc, usableIPs, usableSubnets, nil
}

// candidates returns accounts worth scoring against p.
func (s *Service) candidates(ctx context.Context, p *Profile, ips, subnets []string) ([]int64, error) {
	filtered := &Profile{UserID: p.UserID, Emails: p.Emails, Usernames: p.Usernames}
	ipOK := map[string]bool{}
	for _, ip := range ips {
		ipOK[ip] = true
	}
	snOK := map[string]bool{}
	for _, sn := range subnets {
		snOK[sn] = true
	}
	for _, sess := range p.Sessions {
		c := sess
		if !ipOK[c.IP] {
			c.IP = ""
		}
		if !snOK[c.Subnet] {
			c.Subnet = ""
		}
		filtered.Sessions = append(filtered.Sessions, c)
	}
	ids, err := s.store.SignalCandidates(ctx, filtered, time.Time{}, maxCandidates)
	if err != nil {
		return nil, err
	}
	stems := nameStems(p)
	if len(stems) > 0 {
		more, err := s.store.NameCandidates(ctx, stems, maxCandidates)
		if err != nil {
			return nil, err
		}
		ids = append(ids, more...)
	}
	return uniqueIDs(ids, p.UserID), nil
}

// nameStems returns the LIKE fragments for name candidates: every piece of
// an email/username stem as long as the "similar" rule needs.
func nameStems(p *Profile) []string {
	set := map[string]struct{}{}
	addPieces := func(stem string, n int) {
		r := []rune(stem)
		if len(r) < n {
			return
		}
		for i := 0; i+n <= len(r); i++ {
			set[string(r[i:i+n])] = struct{}{}
		}
	}
	for _, e := range p.Emails {
		local, _ := EmailLocal(e)
		addPieces(LetterStem(local), minEmailStemLen)
	}
	for _, u := range p.Usernames {
		addPieces(LetterStem(u), minUsernameStemLen)
	}
	out := keys(set)
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

// LiveLinks scores userID against every account that shares a signal with
// it, strongest first. The result is only shown to a moderator.
func (s *Service) LiveLinks(ctx context.Context, userID int64, limit int) ([]Link, error) {
	if s == nil || s.store == nil || userID == 0 {
		return []Link{}, nil
	}
	profiles, err := s.store.LoadProfiles(ctx, []int64{userID}, time.Time{})
	if err != nil {
		return nil, err
	}
	p := profiles[userID]
	if p == nil {
		return []Link{}, nil
	}
	sc, ips, subnets, err := s.scorerFor(ctx, p)
	if err != nil {
		return nil, err
	}
	cands, err := s.candidates(ctx, p, ips, subnets)
	if err != nil || len(cands) == 0 {
		return []Link{}, err
	}
	others, err := s.store.LoadProfiles(ctx, cands, time.Time{})
	if err != nil {
		return nil, err
	}
	out := []Link{}
	for _, id := range cands {
		o := others[id]
		if o == nil {
			continue
		}
		score, reasons := sc.Score(*p, *o)
		if score <= 0 {
			continue
		}
		out = append(out, Link{UserID: userID, LinkedUserID: id, Score: score, Reasons: reasons})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].LinkedUserID < out[j].LinkedUserID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Admin operations

// Trace is the login and name history of one account.
type Trace struct {
	LoginHistory []LoginRecord   `json:"login_history"`
	NameHistory  []ProfileChange `json:"name_history"`
}

// AccountTrace returns the login history and name history of userID.
func (s *Service) AccountTrace(ctx context.Context, userID int64) (Trace, error) {
	out := Trace{LoginHistory: []LoginRecord{}, NameHistory: []ProfileChange{}}
	if s == nil || s.store == nil || userID == 0 {
		return out, nil
	}
	var err error
	if out.LoginHistory, err = s.store.LoginHistory(ctx, userID, 500); err != nil {
		return out, err
	}
	if out.NameHistory, err = s.store.ProfileHistory(ctx, "user", userID, 500); err != nil {
		return out, err
	}
	if out.LoginHistory == nil {
		out.LoginHistory = []LoginRecord{}
	}
	if out.NameHistory == nil {
		out.NameHistory = []ProfileChange{}
	}
	return out, nil
}

// ChannelNameHistory returns the title/username history of a channel.
func (s *Service) ChannelNameHistory(ctx context.Context, channelID int64) ([]ProfileChange, error) {
	if s == nil || s.store == nil || channelID == 0 {
		return []ProfileChange{}, nil
	}
	out, err := s.store.ProfileHistory(ctx, "channel", channelID, 500)
	if out == nil {
		out = []ProfileChange{}
	}
	return out, err
}

// ListIPBans lists manual bans.
func (s *Service) ListIPBans(ctx context.Context, includeInactive bool) ([]IPBan, error) {
	out, err := s.store.ListIPBans(ctx, includeInactive, 1000)
	if out == nil {
		out = []IPBan{}
	}
	return out, err
}

// ValidateIPBan checks a ban request without storing it.
func (s *Service) ValidateIPBan(network string, expiresAt time.Time) (netip.Prefix, error) {
	p, err := ParseNetwork(network)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%w: %v", ErrInvalidNetwork, err)
	}
	// A ban wider than a /16 (IPv4) or /32 (IPv6) would lock out whole
	// providers; refuse it.
	if (p.Addr().Is4() && p.Bits() < 16) || (!p.Addr().Is4() && p.Bits() < 32) {
		return netip.Prefix{}, fmt.Errorf("%w: %s is wider than /16 (IPv4) or /32 (IPv6)", ErrInvalidNetwork, p)
	}
	if !expiresAt.After(s.now()) {
		return netip.Prefix{}, ErrInvalidExpiry
	}
	return p, nil
}

// AddIPBan stores a manual ban.
func (s *Service) AddIPBan(ctx context.Context, network string, reason, actor string, expiresAt time.Time) (IPBan, error) {
	p, err := s.ValidateIPBan(network, expiresAt)
	if err != nil {
		return IPBan{}, err
	}
	b, err := s.store.AddIPBan(ctx, IPBan{Network: p, Reason: reason, Actor: actor, ExpiresAt: expiresAt.UTC()})
	if err == nil {
		s.refreshBans(ctx)
	}
	return b, err
}

// LiftIPBan ends a ban early.
func (s *Service) LiftIPBan(ctx context.Context, id int64, actor string) (bool, error) {
	ok, err := s.store.LiftIPBan(ctx, id, actor)
	if err == nil && ok {
		s.refreshBans(ctx)
	}
	return ok, err
}

// OwnedChannels / OwnedBots support "Freeze network".
func (s *Service) OwnedChannels(ctx context.Context, userIDs []int64) (map[int64][]int64, error) {
	return s.store.OwnedChannels(ctx, userIDs)
}

func (s *Service) OwnedBots(ctx context.Context, userIDs []int64) (map[int64][]int64, error) {
	return s.store.OwnedBots(ctx, userIDs)
}

// ---------------------------------------------------------------------------
// helpers

func authKeyInt64(id [8]byte) int64 {
	var v uint64
	for i := 7; i >= 0; i-- {
		v = v<<8 | uint64(id[i])
	}
	return int64(v)
}

// SessionHash is the short display id of a session key in the admin panel
// (never the key id itself).
func SessionHash(authKeyID int64) string {
	if authKeyID == 0 {
		return ""
	}
	h := uint64(authKeyID) * 0x9E3779B97F4A7C15
	return strconv.FormatUint(h>>40, 16)
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func keys[K comparable](m map[K]struct{}) []K {
	out := make([]K, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func uniqueIDs(ids []int64, exclude int64) []int64 {
	seen := map[int64]struct{}{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id == 0 || id == exclude {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
