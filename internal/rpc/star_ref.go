package rpc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// wave3-affiliate: bot affiliate programs (core.telegram.org/api/bots/referrals).
//
// Bot side: bots.updateStarRefProgram and userFull.starref_program. Affiliate
// side: payments.getSuggestedStarRefBots, connectStarRefBot,
// getConnectedStarRefBots, getConnectedStarRefBot and editConnectedStarRefBot.
// Referral: contacts.resolveUsername(referer) and messages.startBot with a
// _tgr_ start parameter bind a first-time user to the affiliate. The money
// split lives in the payment stores (postgres/star_ref_money.go).

type starRefProvider interface {
	StarRefPrograms() store.StarRefPrograms
}

func (r *Router) starRefPrograms() store.StarRefPrograms {
	if r == nil || r.deps.Bots == nil {
		return nil
	}
	if direct, ok := r.deps.Bots.(store.StarRefPrograms); ok {
		return direct
	}
	if p, ok := r.deps.Bots.(starRefProvider); ok {
		return p.StarRefPrograms()
	}
	return nil
}

func (r *Router) registerStarRef(d *tlprofile.Dispatcher) {
	registerRPC[*tg.PaymentsGetSuggestedStarRefBotsRequest](d, tlprofile.SemanticMethodPaymentsGetSuggestedStarRefBots, func(ctx context.Context, req *tg.PaymentsGetSuggestedStarRefBotsRequest) (any, error) {
		return r.onPaymentsGetSuggestedStarRefBots(ctx, req)
	})
	registerRPC[*tg.PaymentsConnectStarRefBotRequest](d, tlprofile.SemanticMethodPaymentsConnectStarRefBot, func(ctx context.Context, req *tg.PaymentsConnectStarRefBotRequest) (any, error) {
		return r.onPaymentsConnectStarRefBot(ctx, req)
	})
	registerRPC[*tg.PaymentsGetConnectedStarRefBotsRequest](d, tlprofile.SemanticMethodPaymentsGetConnectedStarRefBots, func(ctx context.Context, req *tg.PaymentsGetConnectedStarRefBotsRequest) (any, error) {
		return r.onPaymentsGetConnectedStarRefBots(ctx, req)
	})
	registerRPC[*tg.PaymentsGetConnectedStarRefBotRequest](d, tlprofile.SemanticMethodPaymentsGetConnectedStarRefBot, func(ctx context.Context, req *tg.PaymentsGetConnectedStarRefBotRequest) (any, error) {
		return r.onPaymentsGetConnectedStarRefBot(ctx, req)
	})
	registerRPC[*tg.PaymentsEditConnectedStarRefBotRequest](d, tlprofile.SemanticMethodPaymentsEditConnectedStarRefBot, func(ctx context.Context, req *tg.PaymentsEditConnectedStarRefBotRequest) (any, error) {
		return r.onPaymentsEditConnectedStarRefBot(ctx, req)
	})
}

func starRefExpiredErr() error { return tgerr.New(400, "STARREF_EXPIRED") }

// starRefErr maps the store's errors to Telegram's RPC errors.
func starRefErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrStarRefAwaitingEnd):
		return tgerr.New(400, "STARREF_AWAITING_END")
	case errors.Is(err, domain.ErrStarRefPermilleInvalid):
		return tgerr.New(400, "STARREF_PERMILLE_INVALID")
	case errors.Is(err, domain.ErrStarRefPermilleTooLow):
		return tgerr.New(400, "STARREF_PERMILLE_TOO_LOW")
	case errors.Is(err, domain.ErrStarRefDurationInvalid), errors.Is(err, domain.ErrStarRefDurationTooShort):
		// Telegram documents no error for the duration; the clients only
		// offer valid values. Same family as the commission errors.
		return tgerr.New(400, "STARREF_DURATION_INVALID")
	case errors.Is(err, domain.ErrStarRefExpired), errors.Is(err, domain.ErrStarRefNoProgram):
		return starRefExpiredErr()
	case errors.Is(err, domain.ErrStarRefHashRevoked), errors.Is(err, domain.ErrStarRefNotFound):
		return tgerr.New(400, "STARREF_HASH_REVOKED")
	case errors.Is(err, domain.ErrStarRefAffiliateInvalid):
		return peerIDInvalidErr()
	}
	return internalErr()
}

func tgStarRefProgram(p domain.StarRefProgram) tg.StarRefProgram {
	out := tg.StarRefProgram{BotID: p.BotUserID, CommissionPermille: p.CommissionPermille}
	if p.DurationMonths > 0 {
		out.SetDurationMonths(p.DurationMonths)
	}
	if p.EndDate > 0 {
		out.SetEndDate(p.EndDate)
	}
	return out
}

// onBotsUpdateStarRefProgram creates, raises or ends (commission_permille 0)
// the program of a bot the caller owns.
func (r *Router) onBotsUpdateStarRefProgram(ctx context.Context, req *tg.BotsUpdateStarRefProgramRequest) (*tg.StarRefProgram, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	bot, err := r.resolveOwnedBotUser(ctx, userID, req.Bot)
	if err != nil {
		return nil, err
	}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return nil, botInvalidErr()
	}
	months := 0
	if m, ok := req.GetDurationMonths(); ok {
		if m <= 0 {
			return nil, starRefErr(domain.ErrStarRefDurationInvalid)
		}
		months = m
	}
	if req.CommissionPermille < 0 {
		return nil, starRefErr(domain.ErrStarRefPermilleInvalid)
	}
	program, err := refs.UpdateStarRefProgram(ctx, bot.ID, req.CommissionPermille, months, int(r.clock.Now().Unix()))
	if err != nil {
		if errors.Is(err, domain.ErrStarRefNoProgram) {
			// Ending a program the bot does not have.
			return nil, tgerr.New(400, "STARREF_PERMILLE_INVALID")
		}
		if isInternalStarRefErr(err) {
			r.logStarRef("update program", err)
		}
		return nil, starRefErr(err)
	}
	out := tgStarRefProgram(program)
	return &out, nil
}

func isInternalStarRefErr(err error) bool {
	for _, known := range []error{domain.ErrStarRefAwaitingEnd, domain.ErrStarRefPermilleInvalid, domain.ErrStarRefPermilleTooLow,
		domain.ErrStarRefDurationInvalid, domain.ErrStarRefDurationTooShort, domain.ErrStarRefExpired, domain.ErrStarRefNoProgram,
		domain.ErrStarRefHashRevoked, domain.ErrStarRefNotFound, domain.ErrStarRefAffiliateInvalid} {
		if errors.Is(err, known) {
			return false
		}
	}
	return true
}

func (r *Router) logStarRef(what string, err error) {
	if r.log != nil {
		r.log.Warn("star ref: "+what, zap.Error(err))
	}
}

// applyStarRefProgramToUserFull sets userFull.starref_program on a bot with a
// running or ending program. Like the verification mark it is applied after
// the userFull cache, so an update shows at once.
func (r *Router) applyStarRefProgramToUserFull(ctx context.Context, u domain.User, full *tg.UserFull) {
	if full == nil || !u.Bot {
		return
	}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return
	}
	program, found, err := refs.StarRefProgram(ctx, u.ID)
	if err != nil || !found || !program.Visible(int(r.clock.Now().Unix())) {
		return
	}
	full.SetStarrefProgram(tgStarRefProgram(program))
}

// starRefAffiliate resolves the affiliate peer of a payments.*StarRef* call:
// the caller (inputPeerSelf), a bot the caller owns, or a channel the caller
// manages the Stars of (creator, or admin with post_messages). Only users
// may call these methods.
func (r *Router) starRefAffiliate(ctx context.Context, userID int64, input tg.InputPeerClass) (domain.StarRefAffiliate, error) {
	if r.userIsBot(ctx, userID) {
		return domain.StarRefAffiliate{}, botMethodInvalidErr()
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, userID, input)
	if err != nil {
		return domain.StarRefAffiliate{}, err
	}
	switch peer.Type {
	case domain.PeerTypeUser:
		if peer.ID == userID {
			return domain.StarRefAffiliate{Kind: domain.StarRefAffiliateUser, ID: userID}, nil
		}
		if r.deps.Bots != nil {
			owns, err := r.deps.Bots.OwnsBot(ctx, userID, peer.ID)
			if err != nil {
				return domain.StarRefAffiliate{}, internalErr()
			}
			if owns {
				return domain.StarRefAffiliate{Kind: domain.StarRefAffiliateBot, ID: peer.ID}, nil
			}
		}
	case domain.PeerTypeChannel:
		if view, ok := r.channelStarsWalletOwner(ctx, userID, input); ok {
			return domain.StarRefAffiliate{Kind: domain.StarRefAffiliateChannel, ID: view.Channel.ID}, nil
		}
		return domain.StarRefAffiliate{}, tgerr.New(400, "CHAT_ADMIN_REQUIRED")
	}
	return domain.StarRefAffiliate{}, peerIDInvalidErr()
}

// starRefLink is the referral link of a connection:
// <base>/<bot username>?start=_tgr_<code>.
func (r *Router) starRefLink(bot domain.User, code string) string {
	return publicLinkParamWithBaseURL(r.cfg.PublicBaseURL, bot.Username, "start", domain.StarRefStartPrefix+code)
}

// starRefCodeFromLink takes the referral code out of a link we issued (or
// of a bare code).
func starRefCodeFromLink(link string) (string, bool) {
	if i := strings.Index(link, domain.StarRefStartPrefix); i >= 0 {
		rest := link[i+len(domain.StarRefStartPrefix):]
		if j := strings.IndexAny(rest, "&#/?"); j >= 0 {
			rest = rest[:j]
		}
		return rest, domain.ValidStarRefCode(rest)
	}
	return link, domain.ValidStarRefCode(link)
}

func newStarRefCode() (string, error) {
	var buf [9]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

// tgConnectedStarRefBots renders connections with the bots they name.
func (r *Router) tgConnectedStarRefBots(ctx context.Context, userID int64, conns []domain.StarRefConnection, count int) *tg.PaymentsConnectedStarRefBots {
	now := int(r.clock.Now().Unix())
	ids := make([]int64, 0, len(conns))
	for _, c := range conns {
		ids = append(ids, c.BotUserID)
	}
	bots := make(map[int64]domain.User, len(ids))
	var users []domain.User
	if len(ids) > 0 {
		for _, u := range r.domainUsersForIDs(ctx, userID, ids) {
			bots[u.ID] = u
			users = append(users, u)
		}
	}
	out := &tg.PaymentsConnectedStarRefBots{Count: count, ConnectedBots: []tg.ConnectedBotStarRef{}, Users: []tg.UserClass{}}
	for _, c := range conns {
		bot, ok := bots[c.BotUserID]
		if !ok {
			continue
		}
		item := tg.ConnectedBotStarRef{
			URL: r.starRefLink(bot, c.Code), Date: c.Date, BotID: c.BotUserID,
			CommissionPermille: c.Program.CommissionPermille, Participants: c.Participants, Revenue: c.Revenue,
		}
		if c.Program.DurationMonths > 0 {
			item.SetDurationMonths(c.Program.DurationMonths)
		}
		if c.ShownRevoked(now) {
			item.SetRevoked(true)
		}
		out.ConnectedBots = append(out.ConnectedBots, item)
	}
	if out.Count < len(out.ConnectedBots) {
		out.Count = len(out.ConnectedBots)
	}
	if len(users) > 0 {
		out.Users = tgUsersForViewer(userID, users)
	}
	return out
}

func (r *Router) onPaymentsGetSuggestedStarRefBots(ctx context.Context, req *tg.PaymentsGetSuggestedStarRefBotsRequest) (*tg.PaymentsSuggestedStarRefBots, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	if req.OrderByRevenue && req.OrderByDate {
		return nil, inputRequestInvalidErr()
	}
	affiliate, err := r.starRefAffiliate(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	out := &tg.PaymentsSuggestedStarRefBots{SuggestedBots: []tg.StarRefProgram{}, Users: []tg.UserClass{}}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return out, nil
	}
	limit := req.Limit
	if limit <= 0 || limit > domain.StarRefListLimit {
		limit = domain.StarRefListLimit
	}
	offset := 0
	if req.Offset != "" {
		if n, err := strconv.Atoi(req.Offset); err == nil && n > 0 {
			offset = n
		}
	}
	order := domain.StarRefSuggestByCommission
	switch {
	case req.OrderByRevenue:
		order = domain.StarRefSuggestByRevenue
	case req.OrderByDate:
		order = domain.StarRefSuggestByDate
	}
	programs, count, err := refs.SuggestedStarRefPrograms(ctx, affiliate, order, offset, limit)
	if err != nil {
		r.logStarRef("suggested", err)
		return nil, internalErr()
	}
	ids := make([]int64, 0, len(programs))
	for _, p := range programs {
		ids = append(ids, p.BotUserID)
	}
	live := make(map[int64]domain.User, len(ids))
	var users []domain.User
	if len(ids) > 0 {
		for _, u := range r.domainUsersForIDs(ctx, userID, ids) {
			if u.Bot && !u.Deleted {
				live[u.ID] = u
				users = append(users, u)
			}
		}
	}
	for _, p := range programs {
		if _, ok := live[p.BotUserID]; ok {
			out.SuggestedBots = append(out.SuggestedBots, tgStarRefProgram(p))
		}
	}
	out.Count = count
	if next := offset + len(programs); next < count {
		out.SetNextOffset(strconv.Itoa(next))
	}
	if len(users) > 0 {
		out.Users = tgUsersForViewer(userID, users)
	}
	return out, nil
}

func (r *Router) onPaymentsConnectStarRefBot(ctx context.Context, req *tg.PaymentsConnectStarRefBotRequest) (*tg.PaymentsConnectedStarRefBots, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	affiliate, err := r.starRefAffiliate(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	bot, found, err := r.userFromInput(ctx, userID, req.Bot)
	if err != nil || !found || !bot.Bot || bot.Deleted {
		return nil, botInvalidErr()
	}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return nil, starRefExpiredErr()
	}
	var conn domain.StarRefConnection
	for attempt := 0; ; attempt++ {
		code, err := newStarRefCode()
		if err != nil {
			return nil, internalErr()
		}
		conn, err = refs.ConnectStarRefBot(ctx, affiliate, bot.ID, code, int(r.clock.Now().Unix()))
		if errors.Is(err, domain.ErrStarRefCodeTaken) && attempt < 3 {
			continue
		}
		if err != nil {
			if isInternalStarRefErr(err) {
				r.logStarRef("connect", err)
			}
			return nil, starRefErr(err)
		}
		break
	}
	return r.tgConnectedStarRefBots(ctx, userID, []domain.StarRefConnection{conn}, 1), nil
}

func (r *Router) onPaymentsGetConnectedStarRefBots(ctx context.Context, req *tg.PaymentsGetConnectedStarRefBotsRequest) (*tg.PaymentsConnectedStarRefBots, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	affiliate, err := r.starRefAffiliate(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return r.tgConnectedStarRefBots(ctx, userID, nil, 0), nil
	}
	limit := req.Limit
	if limit <= 0 || limit > domain.StarRefListLimit {
		limit = domain.StarRefListLimit
	}
	offsetDate, _ := req.GetOffsetDate()
	offsetCode := ""
	if link, ok := req.GetOffsetLink(); ok && link != "" {
		if code, valid := starRefCodeFromLink(link); valid {
			offsetCode = code
		}
	}
	conns, count, err := refs.StarRefConnections(ctx, affiliate, offsetDate, offsetCode, limit)
	if err != nil {
		r.logStarRef("connections", err)
		return nil, internalErr()
	}
	return r.tgConnectedStarRefBots(ctx, userID, conns, count), nil
}

func (r *Router) onPaymentsGetConnectedStarRefBot(ctx context.Context, req *tg.PaymentsGetConnectedStarRefBotRequest) (*tg.PaymentsConnectedStarRefBots, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	affiliate, err := r.starRefAffiliate(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	bot, found, err := r.userFromInput(ctx, userID, req.Bot)
	if err != nil || !found || !bot.Bot {
		return nil, botInvalidErr()
	}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return r.tgConnectedStarRefBots(ctx, userID, nil, 0), nil
	}
	conn, ok, err := refs.StarRefConnectionForBot(ctx, affiliate, bot.ID)
	if err != nil {
		r.logStarRef("connection", err)
		return nil, internalErr()
	}
	if !ok {
		return r.tgConnectedStarRefBots(ctx, userID, nil, 0), nil
	}
	return r.tgConnectedStarRefBots(ctx, userID, []domain.StarRefConnection{conn}, 1), nil
}

// onPaymentsEditConnectedStarRefBot leaves a program: the link stops working
// at once. Users it already referred keep earning for the affiliate until
// their term ends, as after the bot ends its program.
func (r *Router) onPaymentsEditConnectedStarRefBot(ctx context.Context, req *tg.PaymentsEditConnectedStarRefBotRequest) (*tg.PaymentsConnectedStarRefBots, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil || !req.Revoked {
		return nil, inputRequestInvalidErr()
	}
	affiliate, err := r.starRefAffiliate(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	code, ok := starRefCodeFromLink(req.Link)
	if !ok {
		return nil, starRefErr(domain.ErrStarRefNotFound)
	}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return nil, starRefErr(domain.ErrStarRefNotFound)
	}
	conn, err := refs.RevokeStarRefConnection(ctx, affiliate, code, int(r.clock.Now().Unix()))
	if err != nil {
		if isInternalStarRefErr(err) {
			r.logStarRef("revoke", err)
		}
		return nil, starRefErr(err)
	}
	return r.tgConnectedStarRefBots(ctx, userID, []domain.StarRefConnection{conn}, 1), nil
}

// bindStarRefReferral binds userID, who opens bot through a referral link,
// to the link's affiliate. It returns domain.ErrStarRefExpired for a link
// that no longer works; any other failure is logged and ignored, so a
// referral problem never blocks opening the bot.
func (r *Router) bindStarRefReferral(ctx context.Context, userID int64, bot domain.User, code string) error {
	if !bot.Bot || bot.ID == userID {
		return nil
	}
	refs := r.starRefOffered() // wave4-misc
	if refs == nil {
		return nil
	}
	code = strings.TrimPrefix(code, domain.StarRefStartPrefix)
	if !domain.ValidStarRefCode(code) {
		return domain.ErrStarRefExpired
	}
	if r.userIsBot(ctx, userID) {
		return nil
	}
	_, err := refs.BindStarRefReferral(ctx, bot.ID, code, userID, int(r.clock.Now().Unix()))
	if errors.Is(err, domain.ErrStarRefExpired) {
		return err
	}
	if err != nil {
		r.logStarRef("bind referral", err)
	}
	return nil
}

// releaseStarRefEarnings moves user affiliates' commissions whose hold ended
// into their balances (run with the subscription renewal job).
func (r *Router) releaseStarRefEarnings(ctx context.Context) {
	refs := r.starRefPrograms()
	if refs == nil {
		return
	}
	for pass := 0; pass < 100; pass++ {
		if ctx.Err() != nil {
			return
		}
		n, err := refs.ReleaseStarRefEarnings(ctx, int(r.clock.Now().Unix()), 200)
		if err != nil {
			r.logStarRef("release earnings", err)
			return
		}
		if n < 200 {
			return
		}
	}
}

// starRefLedger names the ledger a page of transactions comes from.
type starRefLedger int

const (
	starRefLedgerPersonal starRefLedger = iota
	starRefLedgerBot
	starRefLedgerChannel
)

// decorateStarRefTransactions fills the starref_* fields of split payments:
// the paid bot's own row gets the affiliate, the rate and the affiliate's
// share (starref_peer/starref_amount); the affiliate's commission row gets
// the rate only, which the clients show as "Commission N%". The payer sees
// nothing of the split, as in Telegram.
func (r *Router) decorateStarRefTransactions(ctx context.Context, ledger starRefLedger, txns []domain.StarsTransaction) {
	refs := r.starRefPrograms()
	if refs == nil || len(txns) == 0 {
		return
	}
	keys := make([]string, 0, len(txns))
	seen := make(map[string]struct{}, len(txns))
	for _, t := range txns {
		if t.LedgerKey == "" {
			continue
		}
		if ledger == starRefLedgerPersonal && t.Reason != domain.StarsReasonStarRefCommission {
			continue
		}
		key, _ := domain.StarRefChargeKeyOf(t.LedgerKey)
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return
	}
	infos, err := refs.StarRefLedgerInfo(ctx, keys)
	if err != nil {
		r.logStarRef("ledger info", err)
		return
	}
	for i := range txns {
		t := &txns[i]
		if t.LedgerKey == "" {
			continue
		}
		key, affiliateSide := domain.StarRefChargeKeyOf(t.LedgerKey)
		info, ok := infos[key]
		if !ok {
			continue
		}
		if t.Reason == domain.StarsReasonStarRefCommission {
			if affiliateSide {
				t.StarRefPermille = info.CommissionPermille
			}
			continue
		}
		if ledger != starRefLedgerBot || affiliateSide {
			continue
		}
		// The paid bot's own row (payment or its refund).
		t.StarRefPermille = info.CommissionPermille
		t.StarRefPeer = info.Affiliate.Peer()
		t.StarRefAmount = info.CommissionAmount
		if t.Amount < 0 {
			t.StarRefAmount = -info.ReversedAmount
		}
	}
}

// starRefTransactionPeers returns the affiliate peers named by decorated
// transactions, for the users/chats vectors.
func starRefTransactionPeers(txns []domain.StarsTransaction) (userIDs, channelIDs []int64) {
	for _, t := range txns {
		switch t.StarRefPeer.Type {
		case domain.PeerTypeUser:
			if t.StarRefPeer.ID > 0 {
				userIDs = append(userIDs, t.StarRefPeer.ID)
			}
		case domain.PeerTypeChannel:
			if t.StarRefPeer.ID > 0 {
				channelIDs = append(channelIDs, t.StarRefPeer.ID)
			}
		}
	}
	return userIDs, channelIDs
}

// applyStarRefTransactionFields renders the decorated fields on one
// starsTransaction (called from tgStarsTransactions).
func applyStarRefTransactionFields(item *tg.StarsTransaction, t domain.StarsTransaction) {
	if t.StarRefPermille <= 0 {
		return
	}
	item.SetStarrefCommissionPermille(t.StarRefPermille)
	if t.StarRefPeer.ID != 0 {
		if p := tgPeer(t.StarRefPeer); p != nil {
			item.SetStarrefPeer(p)
			item.SetStarrefAmount(&tg.StarsAmount{Amount: t.StarRefAmount})
		}
	}
}

// starRefTransactionChats returns the channel affiliates named by a bot's
// decorated transactions (the users vector carries the user ones).
func (r *Router) starRefTransactionChats(ctx context.Context, viewerID int64, txns []domain.StarsTransaction) []tg.ChatClass {
	_, channelIDs := starRefTransactionPeers(txns)
	if len(channelIDs) == 0 {
		return []tg.ChatClass{}
	}
	return r.tgChatsForChannelIDs(ctx, viewerID, channelIDs)
}
