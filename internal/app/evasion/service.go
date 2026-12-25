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

// Config holds the operator settings (TELESRV_LOGIN_HISTORY_*, TELESRV_EVASION_*,
// TELESRV_SIGNUP_LIMIT_*, TELESRV_MEMBER_ADD_LIMIT_PER_DAY).
type Config struct {
	// HistoryEnabled records login history. Linking needs it.
	HistoryEnabled bool
	// HistoryRetention: history of accounts that are not frozen is deleted
	// after this long. <=0 means 90 days.
	HistoryRetention time.Duration
	// LinkingEnabled compares every sign-up and log-in with frozen accounts.
	LinkingEnabled bool
	// Score thresholds; 0 turns the action off. A link below FlagScore is
	// not stored.
	FlagScore     int
	RestrictScore int
	FreezeScore   int
	// SharedIPMaxAccounts: an IP seen on more accounts than this in the last
	// 30 days is treated as shared (CGNAT, proxy, cafe) and ignored by the
	// linking score and the sign-up limits. Subnets get 5x this.
	SharedIPMaxAccounts int
	// IgnoreNetworks are never used as a signal or rate-limited: front
	// proxies whose address hides the client (the old VPS forwarder, NPM).
	IgnoreNetworks []netip.Prefix
	// Sign-ups per IP / per subnet in 24 hours; 0 = unlimited.
	SignupLimitPerIP     int
	SignupLimitPerSubnet int
	// MemberAddLimitPerDay: people one account may add to groups/channels
	// per 24 hours, counting only people who do not have the adder in their
	// contacts; 0 = unlimited.
	MemberAddLimitPerDay int
	// DefaultAppealURL is used for an automatic freeze when the original
	// freeze has none.
	DefaultAppealURL string
}

// Freezer freezes an account through the admin command path, so the freeze
// is audit-logged and notified exactly like a manual one.
type Freezer interface {
	FreezeForEvasion(ctx context.Context, userID int64, until time.Time, appealURL, reason, commandID string) error
}

const (
	defaultRetention      = 90 * 24 * time.Hour
	sharedWindow          = 30 * 24 * time.Hour
	signupWindow          = 24 * time.Hour
	memberAddWindow       = 24 * time.Hour
	touchThrottle         = 10 * time.Minute
	cacheRefresh          = 30 * time.Second
	pruneInterval         = time.Hour
	evalQueueSize         = 512
	evalTimeout           = 20 * time.Second
	maxCandidates         = 300
	maxTouchEntries       = 200_000
	defaultSharedAccounts = 20
)

// Service is the ban-evasion engine.
type Service struct {
	store   Store
	cfg     Config
	log     *zap.Logger
	freezer Freezer
	now     func() time.Time

	queue     chan evalJob
	startOnce sync.Once

	restricted atomic.Pointer[map[int64]struct{}]
	bans       atomic.Pointer[[]IPBan]

	touchMu sync.Mutex
	touched map[touchKey]time.Time
}

type evalJob struct {
	userID int64
	signup bool
}

type touchKey struct {
	authKeyID int64
	ip        string
}

// New builds the engine. Call Run to start its background workers.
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
		queue:   make(chan evalJob, evalQueueSize),
		touched: make(map[touchKey]time.Time),
	}
	empty := map[int64]struct{}{}
	s.restricted.Store(&empty)
	noBans := []IPBan{}
	s.bans.Store(&noBans)
	return s
}

// SetFreezer wires the automatic freeze (the admin service).
func (s *Service) SetFreezer(f Freezer) {
	if s != nil {
		s.freezer = f
	}
}

// Config returns the effective settings.
func (s *Service) Config() Config {
	if s == nil {
		return Config{}
	}
	return s.cfg
}

// Run loads the caches and runs the linking worker, the cache refresh and
// the retention sweep until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.startOnce.Do(func() {
		s.refreshCaches(ctx)
		go s.evalWorker(ctx)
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
			s.refreshCaches(ctx)
		}
	}
}

func (s *Service) refreshCaches(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if ids, err := s.store.ActiveRestrictedUsers(cctx); err == nil {
		m := make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			m[id] = struct{}{}
		}
		s.restricted.Store(&m)
	} else if ctx.Err() == nil {
		s.log.Warn("evasion: restricted cache refresh failed", zap.Error(err))
	}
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
	now := s.now()
	total := int64(0)
	for i := 0; i < 50; i++ {
		n, err := s.store.PruneHistory(cctx, now.Add(-s.cfg.HistoryRetention), 5000)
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
	if _, err := s.store.PruneMemberAdds(cctx, now.Add(-2*memberAddWindow)); err != nil && ctx.Err() == nil {
		s.log.Warn("evasion: member add sweep failed", zap.Error(err))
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

// CheckLogin refuses a sign-up or log-in from a banned network
// (domain.ErrLoginAddressBanned) and a sign-up over the per-IP/subnet daily
// limit (domain.ErrSignupRateLimited). An empty ip (unknown) passes.
func (s *Service) CheckLogin(ctx context.Context, ip string, signup bool) error {
	if s == nil || s.store == nil {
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
		s.log.Info("evasion: login refused by ip ban", zap.Int64("ban_id", b.ID), zap.Bool("signup", signup))
		return domain.ErrLoginAddressBanned
	}
	if !signup || (s.cfg.SignupLimitPerIP <= 0 && s.cfg.SignupLimitPerSubnet <= 0) || s.ignoredIP(ip) {
		return nil
	}
	subnet := SubnetOf(ip)
	if shared, err := s.store.AccountsPerIP(ctx, []string{ip}, s.now().Add(-sharedWindow)); err == nil &&
		shared[ip] > s.cfg.SharedIPMaxAccounts {
		return nil
	}
	byIP, bySubnet, err := s.store.CountSignups(ctx, ip, subnet, s.now().Add(-signupWindow))
	if err != nil {
		s.log.Warn("evasion: signup count failed", zap.Error(err))
		return nil
	}
	if (s.cfg.SignupLimitPerIP > 0 && byIP >= s.cfg.SignupLimitPerIP) ||
		(s.cfg.SignupLimitPerSubnet > 0 && bySubnet >= s.cfg.SignupLimitPerSubnet) {
		s.log.Info("evasion: signup rate limited", zap.Int("by_ip", byIP), zap.Int("by_subnet", bySubnet))
		return domain.ErrSignupRateLimited
	}
	return nil
}

// ObserveBind records a completed sign-up or log-in and queues the linking
// check. It never fails the login.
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
	if s.cfg.LinkingEnabled {
		select {
		case s.queue <- evalJob{userID: userID, signup: signup}:
		default:
			s.log.Warn("evasion: linking queue full, check skipped", zap.Int64("user_id", userID))
		}
	}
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
// Restricted mode gates

// IsRestricted reports whether userID is in restricted mode (cached).
func (s *Service) IsRestricted(userID int64) bool {
	if s == nil || userID == 0 {
		return false
	}
	_, ok := (*s.restricted.Load())[userID]
	return ok
}

// CheckCreate refuses channel/group/bot creation by a restricted account.
func (s *Service) CheckCreate(_ context.Context, userID int64) error {
	if s.IsRestricted(userID) {
		return domain.ErrAccountRestricted
	}
	return nil
}

// CheckPrivateMessage lets a restricted account write only to its contacts
// (either direction), bots and system accounts.
func (s *Service) CheckPrivateMessage(ctx context.Context, senderUserID, recipientUserID int64) error {
	if !s.IsRestricted(senderUserID) || recipientUserID == 0 || recipientUserID == senderUserID {
		return nil
	}
	if domain.IsSystemUserID(recipientUserID) {
		return nil
	}
	if ok, err := s.store.IsBotOrSystem(ctx, recipientUserID); err != nil {
		return err
	} else if ok {
		return nil
	}
	contact, err := s.store.IsContactEitherWay(ctx, senderUserID, recipientUserID)
	if err != nil {
		return err
	}
	if !contact {
		return domain.ErrPeerFlood
	}
	return nil
}

// CheckMemberAdd is called before an account adds people to a group or
// channel. A restricted account may not add anyone; others may add at most
// MemberAddLimitPerDay people a day who do not have them as a contact. It
// returns how many of the invitees count toward the limit, to be passed to
// RecordMemberAdd once the add succeeded.
func (s *Service) CheckMemberAdd(ctx context.Context, actorUserID int64, invitees []int64) (int, error) {
	if s == nil || s.store == nil || actorUserID == 0 || len(invitees) == 0 {
		return 0, nil
	}
	if s.IsRestricted(actorUserID) {
		return 0, domain.ErrPeerFlood
	}
	if s.cfg.MemberAddLimitPerDay <= 0 {
		return 0, nil
	}
	n, err := s.store.NonContactInvitees(ctx, actorUserID, invitees)
	if err != nil || n == 0 {
		return 0, err
	}
	used, err := s.store.CountMemberAdds(ctx, actorUserID, s.now().Add(-memberAddWindow))
	if err != nil {
		return 0, err
	}
	if used+n > s.cfg.MemberAddLimitPerDay {
		s.log.Info("evasion: member add limit reached",
			zap.Int64("actor_user_id", actorUserID), zap.Int("used", used), zap.Int("requested", n))
		return 0, domain.ErrPeerFlood
	}
	return n, nil
}

// RecordMemberAdd counts a successful add (n from CheckMemberAdd).
func (s *Service) RecordMemberAdd(ctx context.Context, actorUserID, channelID int64, n int) {
	if s == nil || s.store == nil || n <= 0 || s.cfg.MemberAddLimitPerDay <= 0 {
		return
	}
	if err := s.store.RecordMemberAdds(context.WithoutCancel(ctx), actorUserID, channelID, n); err != nil {
		s.log.Warn("evasion: record member add failed", zap.Error(err))
	}
}

// ---------------------------------------------------------------------------
// Linking

func (s *Service) evalWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-s.queue:
			jctx, cancel := context.WithTimeout(ctx, evalTimeout)
			if err := s.Evaluate(jctx, job.userID); err != nil && ctx.Err() == nil {
				s.log.Warn("evasion: linking check failed", zap.Int64("user_id", job.userID), zap.Error(err))
			}
			cancel()
		}
	}
}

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
func (s *Service) candidates(ctx context.Context, p *Profile, ips, subnets []string, frozenOnly bool) ([]int64, error) {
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
	ids, err := s.store.SignalCandidates(ctx, filtered, time.Time{}, frozenOnly, maxCandidates)
	if err != nil {
		return nil, err
	}
	stems := nameStems(p)
	if len(stems) > 0 {
		more, err := s.store.NameCandidates(ctx, stems, frozenOnly, maxCandidates)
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

// Evaluate compares userID with every frozen account that shares a signal,
// stores the links at or above FlagScore and applies the configured action.
func (s *Service) Evaluate(ctx context.Context, userID int64) error {
	if s == nil || s.store == nil || userID == 0 || domain.IsSystemUserID(userID) {
		return nil
	}
	links, err := s.score(ctx, userID, true)
	if err != nil {
		return err
	}
	flag := s.cfg.FlagScore
	if flag <= 0 {
		flag = 1
	}
	var stored []Link
	for _, l := range links {
		if l.Score < flag {
			continue
		}
		saved, err := s.store.UpsertLink(ctx, l)
		if err != nil {
			return err
		}
		stored = append(stored, saved)
		s.log.Info("evasion: account linked to a frozen account",
			zap.Int64("user_id", userID), zap.Int64("linked_user_id", l.LinkedUserID),
			zap.Int("score", l.Score), zap.String("reasons", reasonCodes(l.Reasons)))
	}
	if len(stored) == 0 {
		return nil
	}
	return s.applyActions(ctx, userID, stored)
}

func actionRank(a string) int {
	switch a {
	case ActionFreeze:
		return 3
	case ActionRestrict:
		return 2
	case ActionFlag:
		return 1
	}
	return 0
}

func (s *Service) applyActions(ctx context.Context, userID int64, links []Link) error {
	selfFreeze, err := s.store.ActiveFreezes(ctx, []int64{userID})
	if err != nil {
		return err
	}
	if _, frozen := selfFreeze[userID]; frozen {
		return nil
	}
	linkedIDs := make([]int64, 0, len(links))
	for _, l := range links {
		linkedIDs = append(linkedIDs, l.LinkedUserID)
	}
	freezes, err := s.store.ActiveFreezes(ctx, linkedIDs)
	if err != nil {
		return err
	}
	sort.Slice(links, func(i, j int) bool { return links[i].Score > links[j].Score })

	// Automatic freeze: the strongest not-yet-frozen-for, not-dismissed link
	// at or above FreezeScore. Follows the original freeze's end date.
	if s.cfg.FreezeScore > 0 && s.freezer != nil {
		for _, l := range links {
			if l.Score < s.cfg.FreezeScore || l.Review == ReviewDismissed || actionRank(l.Action) >= actionRank(ActionFreeze) {
				continue
			}
			orig, ok := freezes[l.LinkedUserID]
			if !ok || !orig.Until.After(s.now()) {
				continue
			}
			appeal := orig.AppealURL
			if appeal == "" {
				appeal = s.cfg.DefaultAppealURL
			}
			reason := fmt.Sprintf("ban evasion: linked to %d (score %d: %s)", l.LinkedUserID, l.Score, reasonCodes(l.Reasons))
			commandID := fmt.Sprintf("evasion-freeze-%d-%d-%d", userID, l.LinkedUserID, s.now().Unix())
			if err := s.freezer.FreezeForEvasion(ctx, userID, orig.Until, appeal, reason, commandID); err != nil {
				return fmt.Errorf("auto freeze: %w", err)
			}
			if err := s.store.SetLinkAction(ctx, userID, l.LinkedUserID, ActionFreeze); err != nil {
				return err
			}
			s.log.Warn("evasion: account frozen automatically",
				zap.Int64("user_id", userID), zap.Int64("linked_user_id", l.LinkedUserID), zap.Int("score", l.Score))
			return nil
		}
	}
	if s.cfg.RestrictScore > 0 {
		for _, l := range links {
			if l.Score < s.cfg.RestrictScore || l.Review == ReviewDismissed || actionRank(l.Action) >= actionRank(ActionRestrict) {
				continue
			}
			if _, ok := freezes[l.LinkedUserID]; !ok {
				continue
			}
			created, err := s.store.Restrict(ctx, Restriction{
				UserID:       userID,
				LinkedUserID: l.LinkedUserID,
				Score:        l.Score,
				Reason:       fmt.Sprintf("linked to frozen account %d (score %d: %s)", l.LinkedUserID, l.Score, reasonCodes(l.Reasons)),
				CreatedBy:    ActorAuto,
			})
			if err != nil {
				return err
			}
			if err := s.store.SetLinkAction(ctx, userID, l.LinkedUserID, ActionRestrict); err != nil {
				return err
			}
			if created {
				s.addRestricted(userID)
				s.log.Warn("evasion: account restricted automatically",
					zap.Int64("user_id", userID), zap.Int64("linked_user_id", l.LinkedUserID), zap.Int("score", l.Score))
			}
			return nil
		}
	}
	return nil
}

func (s *Service) addRestricted(userID int64) {
	for {
		cur := s.restricted.Load()
		next := make(map[int64]struct{}, len(*cur)+1)
		for id := range *cur {
			next[id] = struct{}{}
		}
		next[userID] = struct{}{}
		if s.restricted.CompareAndSwap(cur, &next) {
			return
		}
	}
}

func (s *Service) removeRestricted(userID int64) {
	for {
		cur := s.restricted.Load()
		if _, ok := (*cur)[userID]; !ok {
			return
		}
		next := make(map[int64]struct{}, len(*cur))
		for id := range *cur {
			if id != userID {
				next[id] = struct{}{}
			}
		}
		if s.restricted.CompareAndSwap(cur, &next) {
			return
		}
	}
}

// score scores userID against candidates (frozen accounts only, or every
// account for the admin's live scan). Links come back unsaved.
func (s *Service) score(ctx context.Context, userID int64, frozenOnly bool) ([]Link, error) {
	profiles, err := s.store.LoadProfiles(ctx, []int64{userID}, time.Time{})
	if err != nil {
		return nil, err
	}
	p := profiles[userID]
	if p == nil {
		return nil, nil
	}
	sc, ips, subnets, err := s.scorerFor(ctx, p)
	if err != nil {
		return nil, err
	}
	cands, err := s.candidates(ctx, p, ips, subnets, frozenOnly)
	if err != nil || len(cands) == 0 {
		return nil, err
	}
	others, err := s.store.LoadProfiles(ctx, cands, time.Time{})
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []Link
	for _, id := range cands {
		o := others[id]
		if o == nil {
			continue
		}
		score, reasons := sc.Score(*p, *o)
		if score <= 0 {
			continue
		}
		out = append(out, Link{
			UserID: userID, LinkedUserID: id, Score: score, Reasons: reasons,
			Action: ActionFlag, FirstSeenAt: now, LastSeenAt: now,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].LinkedUserID < out[j].LinkedUserID
	})
	return out, nil
}

// LiveLinks is the admin's on-demand scan: every account (frozen or not)
// that shares a signal with userID, scored, strongest first.
func (s *Service) LiveLinks(ctx context.Context, userID int64, limit int) ([]Link, error) {
	if s == nil || s.store == nil || userID == 0 {
		return nil, nil
	}
	links, err := s.score(ctx, userID, false)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(links) > limit {
		links = links[:limit]
	}
	return links, nil
}

// GroupLinked splits userIDs into groups of accounts that look like one
// person (pairwise score at or above the flag threshold, or a stored link
// between them). Accounts with no partner are left out.
func (s *Service) GroupLinked(ctx context.Context, userIDs []int64) ([][]int64, error) {
	ids := uniqueIDs(userIDs, 0)
	if s == nil || s.store == nil || len(ids) < 2 {
		return nil, nil
	}
	if len(ids) > 400 {
		ids = ids[:400]
	}
	profiles, err := s.store.LoadProfiles(ctx, ids, time.Time{})
	if err != nil {
		return nil, err
	}
	union := newUnionFind(ids)
	threshold := s.cfg.FlagScore
	if threshold <= 0 {
		threshold = 30
	}
	sc := Scorer{IgnoreIP: s.ignoredIP}
	// Shared IPs say nothing; drop the ones over the cap.
	ipSet := map[string]struct{}{}
	for _, p := range profiles {
		for _, sess := range p.Sessions {
			if sess.IP != "" && !s.ignoredIP(sess.IP) {
				ipSet[sess.IP] = struct{}{}
			}
		}
	}
	if len(ipSet) > 0 {
		counts, err := s.store.AccountsPerIP(ctx, keys(ipSet), s.now().Add(-sharedWindow))
		if err != nil {
			return nil, err
		}
		shared := map[string]bool{}
		for ip, n := range counts {
			if n > s.cfg.SharedIPMaxAccounts {
				shared[ip] = true
			}
		}
		sc.IgnoreIP = func(ip string) bool { return s.ignoredIP(ip) || shared[ip] }
	}
	for i := 0; i < len(ids); i++ {
		a := profiles[ids[i]]
		if a == nil {
			continue
		}
		for j := i + 1; j < len(ids); j++ {
			b := profiles[ids[j]]
			if b == nil {
				continue
			}
			if score, _ := sc.Score(*a, *b); score >= threshold {
				union.join(ids[i], ids[j])
			}
		}
	}
	for _, id := range ids {
		links, err := s.store.LinksOfUser(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			if l.Review == ReviewDismissed {
				continue
			}
			other := l.LinkedUserID
			if other == id {
				other = l.UserID
			}
			if union.has(other) {
				union.join(id, other)
			}
		}
	}
	return union.groups(), nil
}

// ---------------------------------------------------------------------------
// Admin operations

// Trace is everything the account page shows about one account.
type Trace struct {
	LoginHistory []LoginRecord   `json:"login_history"`
	NameHistory  []ProfileChange `json:"name_history"`
	Restriction  *Restriction    `json:"restriction,omitempty"`
	Links        []Link          `json:"links"`
}

// AccountTrace returns the login history, name history, restriction and
// stored links of userID.
func (s *Service) AccountTrace(ctx context.Context, userID int64) (Trace, error) {
	out := Trace{LoginHistory: []LoginRecord{}, NameHistory: []ProfileChange{}, Links: []Link{}}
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
	if r, found, err := s.store.Restriction(ctx, userID); err != nil {
		return out, err
	} else if found {
		out.Restriction = &r
	}
	if out.Links, err = s.store.LinksOfUser(ctx, userID); err != nil {
		return out, err
	}
	if out.LoginHistory == nil {
		out.LoginHistory = []LoginRecord{}
	}
	if out.NameHistory == nil {
		out.NameHistory = []ProfileChange{}
	}
	if out.Links == nil {
		out.Links = []Link{}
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

// ListLinks returns stored links for the admin queue.
func (s *Service) ListLinks(ctx context.Context, f LinkFilter) ([]Link, error) {
	if s == nil || s.store == nil {
		return []Link{}, nil
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	out, err := s.store.ListLinks(ctx, f)
	if out == nil {
		out = []Link{}
	}
	return out, err
}

// ReviewLink records a moderator's verdict on a stored link. A dismissed
// link never triggers an automatic action again.
func (s *Service) ReviewLink(ctx context.Context, userID, linkedUserID int64, review, actor string) (bool, error) {
	if review != ReviewConfirmed && review != ReviewDismissed {
		return false, ErrInvalidReview
	}
	return s.store.ReviewLink(ctx, userID, linkedUserID, review, actor)
}

// ClearRestriction lifts restricted mode.
func (s *Service) ClearRestriction(ctx context.Context, userID int64, actor string) (bool, error) {
	ok, err := s.store.ClearRestriction(ctx, userID, actor)
	if err == nil && ok {
		s.removeRestricted(userID)
	}
	return ok, err
}

// ListRestrictions lists restricted accounts.
func (s *Service) ListRestrictions(ctx context.Context, activeOnly bool) ([]Restriction, error) {
	out, err := s.store.ListRestrictions(ctx, activeOnly, 500)
	if out == nil {
		out = []Restriction{}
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
		s.refreshCaches(ctx)
	}
	return b, err
}

// LiftIPBan ends a ban early.
func (s *Service) LiftIPBan(ctx context.Context, id int64, actor string) (bool, error) {
	ok, err := s.store.LiftIPBan(ctx, id, actor)
	if err == nil && ok {
		s.refreshCaches(ctx)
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

func reasonCodes(rs []Reason) string {
	parts := make([]string, 0, len(rs))
	for _, r := range rs {
		parts = append(parts, r.Code)
	}
	return strings.Join(parts, ",")
}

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

type unionFind struct {
	parent map[int64]int64
	order  []int64
}

func newUnionFind(ids []int64) *unionFind {
	u := &unionFind{parent: make(map[int64]int64, len(ids)), order: ids}
	for _, id := range ids {
		u.parent[id] = id
	}
	return u
}

func (u *unionFind) has(id int64) bool { _, ok := u.parent[id]; return ok }

func (u *unionFind) find(id int64) int64 {
	for u.parent[id] != id {
		u.parent[id] = u.parent[u.parent[id]]
		id = u.parent[id]
	}
	return id
}

func (u *unionFind) join(a, b int64) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	if ra < rb {
		u.parent[rb] = ra
	} else {
		u.parent[ra] = rb
	}
}

func (u *unionFind) groups() [][]int64 {
	byRoot := map[int64][]int64{}
	for _, id := range u.order {
		r := u.find(id)
		byRoot[r] = append(byRoot[r], id)
	}
	var out [][]int64
	for _, g := range byRoot {
		if len(g) < 2 {
			continue
		}
		sort.Slice(g, func(i, j int) bool { return g[i] < g[j] })
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}
