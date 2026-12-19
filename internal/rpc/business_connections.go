package rpc

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// wave4-business: Telegram Business connected bots, the Bot API side.
//
// The official clients' Chatbots screen (account.updateConnectedBot /
// getConnectedBots) keeps the connected bot, its recipients and rights. This
// file adds the Bot API BusinessConnection on top: a stable connection id per
// (business account, bot), the business_connection update to the bot when
// the owner connects, changes or disconnects it, and the checks every
// business action runs (the connection is the bot's and enabled, the owner
// has Premium, the chat is one the recipients rules give the bot).

// BusinessConnectionService is the account service surface the Bot API
// connections use (app/account.Service).
type BusinessConnectionService interface {
	BusinessConnectionsAvailable() bool
	UpsertBusinessBotConnection(ctx context.Context, conn domain.BusinessBotConnection) (domain.BusinessBotConnection, error)
	DisableBusinessBotConnections(ctx context.Context, ownerUserID, exceptBotUserID int64, date int) ([]domain.BusinessBotConnection, error)
	GetBusinessBotConnection(ctx context.Context, connectionID string) (domain.BusinessBotConnection, bool, error)
	GetBusinessBotConnectionByPair(ctx context.Context, ownerUserID, botUserID int64) (domain.BusinessBotConnection, bool, error)
	RecordBusinessBotMessages(ctx context.Context, messages []domain.BusinessBotMessage) error
	ListBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) ([]domain.BusinessBotMessage, error)
	DeleteBusinessBotMessages(ctx context.Context, ownerUserID int64, ids []int) error
	RecordBusinessBotStory(ctx context.Context, story domain.BusinessBotStory) error
	GetBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) (domain.BusinessBotStory, bool, error)
	DeleteBusinessBotStory(ctx context.Context, ownerUserID int64, storyID int) error
}

// Errors of business actions, as Telegram's server names them. The Bot API
// passes them through as "Bad Request: <CODE>" except the ones with a text in
// botapi/business.go.
const (
	businessErrConnectionInvalid = "BUSINESS_CONNECTION_INVALID"
	businessErrAccessForbidden   = "BOT_ACCESS_FORBIDDEN"
	businessErrPeerInvalid       = "BUSINESS_PEER_INVALID"
	businessErrPeerUsageMissing  = "BUSINESS_PEER_USAGE_MISSING"
)

func (r *Router) businessConnections() (BusinessConnectionService, bool) {
	if r == nil || r.deps.Account == nil {
		return nil, false
	}
	svc, ok := r.deps.Account.(BusinessConnectionService)
	if !ok || !svc.BusinessConnectionsAvailable() {
		return nil, false
	}
	return svc, true
}

// businessRouterCache keeps, per Router, the owner's current connection and
// the recipients verdict per chat for a short while: the message hooks run on
// every private message, and most owners have no connected bot.
type businessRouterCache struct {
	mu     sync.Mutex
	owners map[int64]businessOwnerEntry
	scopes map[[2]int64]businessScopeEntry
}

type businessOwnerEntry struct {
	conn    domain.BusinessBotConnection
	bot     domain.ConnectedBusinessBot
	ok      bool
	expires time.Time
}

type businessScopeEntry struct {
	in      bool
	expires time.Time
}

const businessCacheTTL = 30 * time.Second

var businessRouterCaches sync.Map // *Router -> *businessRouterCache

func (r *Router) businessCache() *businessRouterCache {
	if v, ok := businessRouterCaches.Load(r); ok {
		return v.(*businessRouterCache)
	}
	v, _ := businessRouterCaches.LoadOrStore(r, &businessRouterCache{
		owners: map[int64]businessOwnerEntry{},
		scopes: map[[2]int64]businessScopeEntry{},
	})
	return v.(*businessRouterCache)
}

// businessScopeChanged drops what the cache knows about an owner: the
// connected bot, its rights or recipients, or a chat's pause changed.
func (r *Router) businessScopeChanged(ownerUserID int64) {
	if r == nil {
		return
	}
	cache := r.businessCache()
	cache.mu.Lock()
	delete(cache.owners, ownerUserID)
	for key := range cache.scopes {
		if key[0] == ownerUserID {
			delete(cache.scopes, key)
		}
	}
	cache.mu.Unlock()
}

// businessOwnerConnection returns the owner's current enabled connection and
// the connected bot settings behind it.
func (r *Router) businessOwnerConnection(ctx context.Context, ownerUserID int64) (domain.BusinessBotConnection, domain.ConnectedBusinessBot, bool) {
	if ownerUserID <= 0 {
		return domain.BusinessBotConnection{}, domain.ConnectedBusinessBot{}, false
	}
	now := time.Now()
	cache := r.businessCache()
	cache.mu.Lock()
	entry, hit := cache.owners[ownerUserID]
	cache.mu.Unlock()
	if hit && now.Before(entry.expires) {
		return entry.conn, entry.bot, entry.ok
	}
	entry = businessOwnerEntry{expires: now.Add(businessCacheTTL)}
	if conns, ok := r.businessConnections(); ok {
		if automation, ok := r.accountBusinessAutomation(); ok {
			bot, found, err := automation.GetConnectedBusinessBot(ctx, ownerUserID)
			if err != nil {
				return domain.BusinessBotConnection{}, domain.ConnectedBusinessBot{}, false
			}
			if found && bot.BotUserID > 0 {
				conn, found, err := conns.GetBusinessBotConnectionByPair(ctx, ownerUserID, bot.BotUserID)
				if err != nil {
					return domain.BusinessBotConnection{}, domain.ConnectedBusinessBot{}, false
				}
				if found && conn.Enabled {
					entry.conn, entry.bot, entry.ok = conn, bot, true
				}
			}
		}
	}
	cache.mu.Lock()
	if len(cache.owners) > 50000 {
		cache.owners = map[int64]businessOwnerEntry{}
	}
	cache.owners[ownerUserID] = entry
	cache.mu.Unlock()
	return entry.conn, entry.bot, entry.ok
}

// businessOwnerPremium reports whether the business account has Premium,
// which Telegram Business (and so a working connection) needs.
func (r *Router) businessOwnerPremium(ctx context.Context, ownerUserID int64) bool {
	if r.deps.Users == nil || ownerUserID <= 0 {
		return false
	}
	u, found, err := r.deps.Users.ByID(ctx, ownerUserID, ownerUserID)
	if err != nil || !found || u.Deleted {
		return false
	}
	return u.PremiumActiveAt(r.clock.Now().Unix())
}

// businessRequirePremium is the account.updateConnectedBot gate: connecting
// a chatbot is a Telegram Business feature, so it needs Premium.
func (r *Router) businessRequirePremium(ctx context.Context, ownerUserID int64) error {
	if r.deps.Users == nil {
		return nil
	}
	if !r.businessOwnerPremium(ctx, ownerUserID) {
		return premiumAccountRequiredErr()
	}
	return nil
}

// businessBotConnected runs after account.updateConnectedBot saved a bot: the
// connection is (re)enabled with the new rights, any other bot the owner had
// connected is disabled, and each bot gets a business_connection update.
func (r *Router) businessBotConnected(ctx context.Context, ownerUserID int64, saved domain.ConnectedBusinessBot) {
	svc, ok := r.businessConnections()
	if !ok || saved.BotUserID <= 0 {
		return
	}
	defer r.businessScopeChanged(ownerUserID)
	now := int(r.clock.Now().Unix())
	disabled, err := svc.DisableBusinessBotConnections(ctx, ownerUserID, saved.BotUserID, now)
	if err != nil {
		r.log.Warn("disable previous business connections")
	}
	for _, conn := range disabled {
		r.enqueueBusinessConnectionEvent(ctx, conn)
	}
	conn, err := svc.UpsertBusinessBotConnection(ctx, domain.BusinessBotConnection{
		OwnerUserID: ownerUserID, BotUserID: saved.BotUserID, Rights: saved.Rights,
		Enabled: true, Date: now, UpdatedAt: now,
	})
	if err != nil {
		r.log.Warn("save business connection")
		return
	}
	r.enqueueBusinessConnectionEvent(ctx, conn)
}

// businessBotDisconnected runs after the owner removed the bot.
func (r *Router) businessBotDisconnected(ctx context.Context, ownerUserID, botUserID int64) {
	svc, ok := r.businessConnections()
	if !ok {
		return
	}
	defer r.businessScopeChanged(ownerUserID)
	conn, found, err := svc.GetBusinessBotConnectionByPair(ctx, ownerUserID, botUserID)
	if err != nil || !found || !conn.Enabled {
		return
	}
	conn.Enabled, conn.UpdatedAt = false, int(r.clock.Now().Unix())
	conn, err = svc.UpsertBusinessBotConnection(ctx, conn)
	if err != nil {
		r.log.Warn("disable business connection")
		return
	}
	r.enqueueBusinessConnectionEvent(ctx, conn)
}

func (r *Router) enqueueBusinessConnectionEvent(ctx context.Context, conn domain.BusinessBotConnection) {
	enabled := conn.Enabled && r.businessOwnerPremium(ctx, conn.OwnerUserID)
	r.enqueueBotAPIEvent(ctx, conn.BotUserID, domain.BotAPIUpdateBusinessConnection, domain.BotAPIEvent{
		Key:         "business_connection:" + conn.ID + ":" + strconv.FormatInt(randomNonZeroInt64(), 36),
		ActorUserID: conn.OwnerUserID,
		Date:        int(r.clock.Now().Unix()),
		Business: &domain.BotAPIBusinessEvent{
			ConnectionID: conn.ID, OwnerUserID: conn.OwnerUserID, BotUserID: conn.BotUserID,
			Enabled: enabled, Rights: conn.Rights, ConnectionDate: conn.Date,
		},
	})
}

// businessConnectionForBot loads a connection the bot owns. Another bot's
// connection is "not found", never revealed.
func (r *Router) businessConnectionForBot(ctx context.Context, botID int64, connectionID string) (domain.BusinessBotConnection, error) {
	svc, ok := r.businessConnections()
	if !ok || botID <= 0 || connectionID == "" {
		return domain.BusinessBotConnection{}, errors.New(businessErrConnectionInvalid)
	}
	conn, found, err := svc.GetBusinessBotConnection(ctx, connectionID)
	if err != nil {
		return domain.BusinessBotConnection{}, err
	}
	if !found || conn.BotUserID != botID {
		return domain.BusinessBotConnection{}, errors.New(businessErrConnectionInvalid)
	}
	return conn, nil
}

// businessConnectionEnabled is the Bot API is_enabled: the owner still has
// this bot connected and has Premium.
func (r *Router) businessConnectionEnabled(ctx context.Context, conn domain.BusinessBotConnection) bool {
	if !conn.Enabled {
		return false
	}
	current, _, ok := r.businessOwnerConnection(ctx, conn.OwnerUserID)
	if !ok || current.ID != conn.ID {
		return false
	}
	return r.businessOwnerPremium(ctx, conn.OwnerUserID)
}

// BotAPIBusinessConnection is getBusinessConnection: the connection with its
// owner, enabled or not.
func (r *Router) BotAPIBusinessConnection(ctx context.Context, botID int64, connectionID string) (domain.BotAPIBusinessConnectionView, error) {
	conn, err := r.businessConnectionForBot(ctx, botID, connectionID)
	if err != nil {
		return domain.BotAPIBusinessConnectionView{}, err
	}
	view := domain.BotAPIBusinessConnectionView{Connection: conn, IsEnabled: r.businessConnectionEnabled(ctx, conn)}
	if r.deps.Users != nil {
		if owner, found, err := r.deps.Users.ByID(ctx, botID, conn.OwnerUserID); err == nil && found {
			view.Owner = owner
		}
	}
	if view.Owner.ID == 0 {
		view.Owner = domain.User{ID: conn.OwnerUserID}
	}
	return view, nil
}

// BotAPIBusinessConnectionForAction is the check before any business action:
// the connection is the bot's and enabled. The HTTP layer puts the result in
// the request context (domain.WithBotAPIBusinessConnection).
func (r *Router) BotAPIBusinessConnectionForAction(ctx context.Context, botID int64, connectionID string) (domain.BusinessBotConnection, error) {
	conn, err := r.businessConnectionForBot(ctx, botID, connectionID)
	if err != nil {
		return domain.BusinessBotConnection{}, err
	}
	if !r.businessConnectionEnabled(ctx, conn) {
		return domain.BusinessBotConnection{}, errors.New(businessErrConnectionInvalid)
	}
	return conn, nil
}

// businessRight refuses an action the owner did not allow.
func businessRight(allowed bool) error {
	if !allowed {
		return errors.New(businessErrAccessForbidden)
	}
	return nil
}

// businessChatInScope reports whether the recipients rules give the bot the
// chat with peerUserID, and the chat is neither paused nor disconnected.
func (r *Router) businessChatInScope(ctx context.Context, conn domain.BusinessBotConnection, bot domain.ConnectedBusinessBot, peerUserID int64) bool {
	owner := conn.OwnerUserID
	if peerUserID <= 0 || peerUserID == owner || peerUserID == conn.BotUserID || bot.BotUserID != conn.BotUserID {
		return false
	}
	key := [2]int64{owner, peerUserID}
	now := time.Now()
	cache := r.businessCache()
	cache.mu.Lock()
	entry, hit := cache.scopes[key]
	cache.mu.Unlock()
	if hit && now.Before(entry.expires) {
		return entry.in
	}
	in := r.businessChatInScopeUncached(ctx, conn, bot, peerUserID)
	cache.mu.Lock()
	if len(cache.scopes) > 100000 {
		cache.scopes = map[[2]int64]businessScopeEntry{}
	}
	cache.scopes[key] = businessScopeEntry{in: in, expires: now.Add(businessCacheTTL)}
	cache.mu.Unlock()
	return in
}

func (r *Router) businessChatInScopeUncached(ctx context.Context, conn domain.BusinessBotConnection, bot domain.ConnectedBusinessBot, peerUserID int64) bool {
	owner := conn.OwnerUserID
	if r.deps.Users != nil {
		peer, found, err := r.deps.Users.ByID(ctx, owner, peerUserID)
		if err != nil || !found || peer.Deleted || peer.Bot || domain.IsSystemUserID(peerUserID) {
			return false
		}
	}
	if automation, ok := r.accountBusinessAutomation(); ok {
		state, found, err := automation.GetConnectedBusinessBotPeerState(ctx, owner, peerUserID)
		if err != nil || (found && (state.Disabled || state.Paused)) {
			return false
		}
	}
	isContact := false
	if r.deps.Contacts != nil {
		settings, err := r.deps.Contacts.GetPeerSettings(ctx, owner, domain.Peer{Type: domain.PeerTypeUser, ID: peerUserID})
		isContact = err == nil && !settings.AddContact
	}
	return domain.BusinessBotRecipientsMatch(bot.Recipients, r.businessExistingChat(ctx, conn, bot, peerUserID), isContact, peerUserID)
}

// businessExistingChat is "existing chats" of the recipients rules: the chat
// had messages before the bot was connected. Later chats are "new chats".
func (r *Router) businessExistingChat(ctx context.Context, conn domain.BusinessBotConnection, bot domain.ConnectedBusinessBot, peerUserID int64) bool {
	if r.deps.Messages == nil {
		return false
	}
	since := int(bot.CreatedAtUnix)
	if since <= 0 {
		since = conn.Date
	}
	if since <= 1 {
		return false
	}
	list, err := r.deps.Messages.Search(ctx, conn.OwnerUserID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: peerUserID}, MaxDate: since - 1, Limit: 1,
	})
	if err != nil {
		return false
	}
	for _, msg := range list.Messages {
		if msg.Date > 0 && msg.Date < since {
			return true
		}
	}
	return false
}

// businessPeerRecentlyActive is Telegram's "chat active in the last 24
// hours": the customer wrote to the business account in that window.
func (r *Router) businessPeerRecentlyActive(ctx context.Context, ownerUserID, peerUserID int64) bool {
	if r.deps.Messages == nil {
		return false
	}
	since := int(r.clock.Now().Unix()) - domain.BusinessPeerUsageWindowSeconds
	list, err := r.deps.Messages.Search(ctx, ownerUserID, domain.MessageFilter{
		HasPeer: true, Peer: domain.Peer{Type: domain.PeerTypeUser, ID: peerUserID},
		SenderUserID: peerUserID, MinDate: since, Limit: 1,
	})
	if err != nil {
		return false
	}
	for _, msg := range list.Messages {
		if !msg.Out && msg.Date >= since {
			return true
		}
	}
	return false
}

// businessCheckChat runs the per-chat checks of a business action: a private
// chat with a user, in the recipients scope, and (when needUsage) active in
// the last 24 hours.
func (r *Router) businessCheckChat(ctx context.Context, conn domain.BusinessBotConnection, peer domain.Peer, needUsage bool) error {
	if peer.Type != domain.PeerTypeUser || peer.ID <= 0 {
		return errors.New(businessErrPeerInvalid)
	}
	current, bot, ok := r.businessOwnerConnection(ctx, conn.OwnerUserID)
	if !ok || current.ID != conn.ID {
		return errors.New(businessErrConnectionInvalid)
	}
	if !r.businessChatInScope(ctx, current, bot, peer.ID) {
		return errors.New(businessErrPeerInvalid)
	}
	if needUsage && !r.businessPeerRecentlyActive(ctx, conn.OwnerUserID, peer.ID) {
		return errors.New(businessErrPeerUsageMissing)
	}
	return nil
}

// onAccountGetBotBusinessConnection is account.getBotBusinessConnection for
// an MTProto bot: the connection as an updateBotBusinessConnect.
func (r *Router) onAccountGetBotBusinessConnection(ctx context.Context, connectionID string) (tg.UpdatesClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil || userID == 0 {
		return nil, internalErr()
	}
	if r.deps.Users != nil {
		self, found, err := r.deps.Users.ByID(ctx, userID, userID)
		if err != nil {
			return nil, internalErr()
		}
		if !found || !self.Bot {
			return nil, tgerr400("BOT_METHOD_INVALID")
		}
	}
	view, err := r.BotAPIBusinessConnection(ctx, userID, connectionID)
	if err != nil {
		return nil, tgerr400(businessErrConnectionInvalid)
	}
	conn := tg.BotBusinessConnection{
		ConnectionID: view.Connection.ID,
		UserID:       view.Connection.OwnerUserID,
		DCID:         r.cfg.DC,
		Date:         view.Connection.Date,
		Disabled:     !view.IsEnabled,
	}
	if view.IsEnabled {
		conn.SetRights(tgBusinessBotRights(view.Connection.Rights))
	}
	users := []tg.UserClass{}
	if view.Owner.ID != 0 && view.Owner.AccessHash != 0 {
		users = append(users, r.tgUser(view.Owner))
	}
	return &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateBotBusinessConnect{Connection: conn}},
		Users:   users,
		Chats:   []tg.ChatClass{},
		Date:    int(r.clock.Now().Unix()),
	}, nil
}
