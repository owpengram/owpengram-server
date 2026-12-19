package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// wave5-joinq: join request queries (Bot API 10.1; MTProto Layer 226+).
//
// The flow, as the four Telegram clients expect it:
//
//  1. An administrator names a guard bot: channels.toggleJoinRequest with
//     guard_bot. The bot must have join request queries on (user.bot_guard,
//     Bot API supports_join_request_queries) and be an administrator that
//     may invite users. channelFull.guard_bot_id shows it to administrators.
//  2. A user asks to join (messages.importChatInvite on a request_needed
//     link, or channels.joinChannel on a public chat with join_request). The
//     request is recorded as usual, but instead of telling the
//     administrators the server hands it to the guard bot (Bot API
//     chat_join_request with query_id) and waits up to
//     domain.JoinRequestQueryAnswerSeconds for its first answer:
//     - approve: the user joins; the join call answers chatInviteJoinResultOk;
//     - decline: the request is dismissed; the join call fails;
//     - queue, or no answer in time: the administrators are told as usual
//     and the join call fails with INVITE_REQUEST_SENT;
//     - web app (sendChatJoinRequestWebApp / joinChatBotResultWebView): the
//     join call answers chatInviteJoinResultWebView(bot_id, query_id). The
//     client opens the mini app with messages.requestChatJoinWebView and
//     keeps it alive with messages.prolongWebView (Android).
//  3. After a mini app the bot answers approve, decline or queue; the user
//     gets updateJoinChatWebViewDecision with the result.
//
// An administrator approving or dismissing the request themselves closes
// the query the same way.

// JoinRequestQueryService stores guard bots and join request queries.
type JoinRequestQueryService interface {
	ChannelGuardBot(ctx context.Context, channelID int64) (int64, error)
	SetChannelGuardBot(ctx context.Context, channelID, botUserID int64, now int) error
	CreateJoinRequestQuery(ctx context.Context, q domain.JoinRequestQuery) error
	JoinRequestQuery(ctx context.Context, id int64) (domain.JoinRequestQuery, bool, error)
	LatestJoinRequestQuery(ctx context.Context, channelID, userID int64) (domain.JoinRequestQuery, bool, error)
	TransitionJoinRequestQuery(ctx context.Context, id int64, from []domain.JoinRequestQueryState, to domain.JoinRequestQueryState, webAppURL string, now int) (domain.JoinRequestQuery, bool, error)
	ChannelJoinRequestQueries(ctx context.Context, channelID int64, states []domain.JoinRequestQueryState) ([]domain.JoinRequestQuery, error)
}

// joinRequestQueryAnswerTimeout is how long a join call waits for the guard
// bot's first answer (a variable so tests can shorten it).
var joinRequestQueryAnswerTimeout = time.Duration(domain.JoinRequestQueryAnswerSeconds) * time.Second

// joinRequestQueryPollInterval re-reads a waiting query, so an answer that
// arrived through another server process is seen too.
var joinRequestQueryPollInterval = 500 * time.Millisecond

var (
	joinRequestQueryOpenStates    = []domain.JoinRequestQueryState{domain.JoinRequestQueryPending, domain.JoinRequestQueryWebApp}
	joinRequestQueryPendingStates = []domain.JoinRequestQueryState{domain.JoinRequestQueryPending}
	// joinRequestQueryUnresolvedStates still have a pending join request.
	joinRequestQueryUnresolvedStates = []domain.JoinRequestQueryState{
		domain.JoinRequestQueryPending, domain.JoinRequestQueryWebApp,
		domain.JoinRequestQueryQueued, domain.JoinRequestQueryExpired,
	}
)

// joinRequestQueryOutcome is what a waiting join call learns.
type joinRequestQueryOutcome struct {
	state domain.JoinRequestQueryState
	// updates are the applicant's updates of an approval.
	updates *tg.Updates
}

// joinRequestQueryWaiters are the join calls waiting for a guard bot.
var joinRequestQueryWaiters = struct {
	mu sync.Mutex
	m  map[int64][]chan joinRequestQueryOutcome
}{m: map[int64][]chan joinRequestQueryOutcome{}}

func addJoinRequestQueryWaiter(id int64) chan joinRequestQueryOutcome {
	ch := make(chan joinRequestQueryOutcome, 1)
	joinRequestQueryWaiters.mu.Lock()
	joinRequestQueryWaiters.m[id] = append(joinRequestQueryWaiters.m[id], ch)
	joinRequestQueryWaiters.mu.Unlock()
	return ch
}

func removeJoinRequestQueryWaiter(id int64, ch chan joinRequestQueryOutcome) {
	joinRequestQueryWaiters.mu.Lock()
	defer joinRequestQueryWaiters.mu.Unlock()
	list := joinRequestQueryWaiters.m[id]
	for i, item := range list {
		if item == ch {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(joinRequestQueryWaiters.m, id)
	} else {
		joinRequestQueryWaiters.m[id] = list
	}
}

func notifyJoinRequestQueryWaiters(id int64, outcome joinRequestQueryOutcome) {
	joinRequestQueryWaiters.mu.Lock()
	defer joinRequestQueryWaiters.mu.Unlock()
	for _, ch := range joinRequestQueryWaiters.m[id] {
		select {
		case ch <- outcome:
		default:
		}
	}
}

func newJoinRequestQueryID() int64 {
	for {
		if id := randomNonZeroInt64() & math.MaxInt64; id != 0 {
			return id
		}
	}
}

func (r *Router) joinRequestQueriesReady() bool {
	return r != nil && r.deps.JoinRequestQueries != nil && r.deps.Channels != nil && r.deps.Bots != nil
}

// joinRequestBotCanGuard reports whether botID may process the chat's join
// requests: join request queries on, and an administrator that may invite.
func (r *Router) joinRequestBotCanGuard(ctx context.Context, channelID, botID int64) bool {
	if !r.joinRequestQueriesReady() || channelID == 0 || botID == 0 {
		return false
	}
	profile, found, err := r.deps.Bots.BotInfo(ctx, botID)
	if err != nil || !found || !profile.JoinRequestQueries {
		return false
	}
	admins, err := r.deps.Channels.InviteAdminMemberIDs(ctx, channelID, domain.MaxChannelRealtimeFanout)
	if err != nil {
		return false
	}
	for _, id := range admins {
		if id == botID {
			return true
		}
	}
	return false
}

// activeChannelGuardBot returns the chat's guard bot while it may still act
// as one, 0 otherwise.
func (r *Router) activeChannelGuardBot(ctx context.Context, channelID int64) int64 {
	if !r.joinRequestQueriesReady() || channelID == 0 {
		return 0
	}
	botID, err := r.deps.JoinRequestQueries.ChannelGuardBot(ctx, channelID)
	if err != nil || botID == 0 || !r.joinRequestBotCanGuard(ctx, channelID, botID) {
		return 0
	}
	return botID
}

// guardChatJoinRequest runs a join request that was just recorded through
// the chat's guard bot. handled=false leaves it to the administrators as
// before (no guard bot, or the request is already with them).
func (r *Router) guardChatJoinRequest(ctx context.Context, userID int64, channel domain.Channel, inviteHash string) (tg.MessagesChatInviteJoinResultClass, bool, error) {
	if channel.ID == 0 || userID == 0 {
		return nil, false, nil
	}
	botID := r.activeChannelGuardBot(ctx, channel.ID)
	if botID == 0 || botID == userID {
		return nil, false, nil
	}
	store := r.deps.JoinRequestQueries
	now := int(r.clock.Now().Unix())
	latest, found, err := store.LatestJoinRequestQuery(ctx, channel.ID, userID)
	if err != nil {
		r.log.Warn("join request query: latest", zap.Int64("channel_id", channel.ID), zap.Error(err))
		return nil, false, nil
	}
	if found && latest.BotUserID == botID {
		switch latest.State {
		case domain.JoinRequestQueryPending:
			if now < latest.AnswerDeadline {
				// The same user asked again while the bot is deciding.
				return r.awaitJoinRequestQuery(ctx, userID, channel, latest)
			}
			// A query nobody waited out (the server restarted).
			if _, ok, _ := store.TransitionJoinRequestQuery(ctx, latest.ID, joinRequestQueryPendingStates, domain.JoinRequestQueryExpired, "", now); ok {
				return nil, false, nil
			}
		case domain.JoinRequestQueryWebApp:
			// Reopen the mini app the bot asked for.
			return r.joinRequestWebViewResult(ctx, userID, latest), true, nil
		case domain.JoinRequestQueryQueued, domain.JoinRequestQueryExpired:
			return nil, false, nil
		}
	}
	query := domain.JoinRequestQuery{
		ID:             newJoinRequestQueryID(),
		ChannelID:      channel.ID,
		UserID:         userID,
		BotUserID:      botID,
		InviteHash:     inviteHash,
		State:          domain.JoinRequestQueryPending,
		Date:           now,
		AnswerDeadline: now + int(joinRequestQueryAnswerTimeout/time.Second),
		UpdatedAt:      now,
	}
	if query.AnswerDeadline <= now {
		query.AnswerDeadline = now + 1
	}
	if err := store.CreateJoinRequestQuery(ctx, query); err != nil {
		r.log.Warn("join request query: create", zap.Int64("channel_id", channel.ID), zap.Error(err))
		return nil, false, nil
	}
	waiter := addJoinRequestQueryWaiter(query.ID)
	r.sendJoinRequestQueryToBot(ctx, query)
	return r.waitJoinRequestQuery(ctx, userID, channel, query, waiter, joinRequestQueryAnswerTimeout)
}

// awaitJoinRequestQuery waits for a query that already exists.
func (r *Router) awaitJoinRequestQuery(ctx context.Context, userID int64, channel domain.Channel, query domain.JoinRequestQuery) (tg.MessagesChatInviteJoinResultClass, bool, error) {
	waiter := addJoinRequestQueryWaiter(query.ID)
	left := time.Duration(query.AnswerDeadline-int(r.clock.Now().Unix())) * time.Second
	if left > joinRequestQueryAnswerTimeout {
		left = joinRequestQueryAnswerTimeout
	}
	return r.waitJoinRequestQuery(ctx, userID, channel, query, waiter, left)
}

func (r *Router) waitJoinRequestQuery(ctx context.Context, userID int64, channel domain.Channel, query domain.JoinRequestQuery, waiter chan joinRequestQueryOutcome, wait time.Duration) (tg.MessagesChatInviteJoinResultClass, bool, error) {
	defer removeJoinRequestQueryWaiter(query.ID, waiter)
	if wait <= 0 {
		wait = time.Millisecond
	}
	deadline := time.Now().Add(wait)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	ticker := time.NewTicker(joinRequestQueryPollInterval)
	defer ticker.Stop()
	store := r.deps.JoinRequestQueries
	for {
		select {
		case outcome := <-waiter:
			return r.joinRequestQueryJoinResult(ctx, userID, channel, query, outcome)
		case <-ticker.C:
			current, found, err := store.JoinRequestQuery(ctx, query.ID)
			// An approval is taken from the waiter channel, which carries the
			// applicant's updates; the poll only covers the other answers.
			if err == nil && found && current.State != domain.JoinRequestQueryPending && current.State != domain.JoinRequestQueryApproved {
				return r.joinRequestQueryJoinResult(ctx, userID, channel, current, joinRequestQueryOutcome{state: current.State})
			}
		case <-timer.C:
			return r.expireWaitedJoinRequestQuery(ctx, userID, channel, query)
		case <-ctx.Done():
			// The client went away: the query still expires on time.
			bg := context.WithoutCancel(ctx)
			left := time.Until(deadline)
			go func() {
				time.Sleep(left)
				r.expireJoinRequestQuery(bg, query.ID, channel)
			}()
			return nil, true, ctx.Err()
		}
	}
}

func (r *Router) expireWaitedJoinRequestQuery(ctx context.Context, userID int64, channel domain.Channel, query domain.JoinRequestQuery) (tg.MessagesChatInviteJoinResultClass, bool, error) {
	if r.expireJoinRequestQuery(ctx, query.ID, channel) {
		return nil, true, tgerr400("INVITE_REQUEST_SENT")
	}
	current, found, err := r.deps.JoinRequestQueries.JoinRequestQuery(ctx, query.ID)
	if err != nil || !found {
		return nil, true, tgerr400("INVITE_REQUEST_SENT")
	}
	return r.joinRequestQueryJoinResult(ctx, userID, channel, current, joinRequestQueryOutcome{state: current.State})
}

// expireJoinRequestQuery queues an unanswered query for the administrators.
// It reports whether this call expired it.
func (r *Router) expireJoinRequestQuery(ctx context.Context, queryID int64, channel domain.Channel) bool {
	expired, ok, err := r.deps.JoinRequestQueries.TransitionJoinRequestQuery(ctx, queryID, joinRequestQueryPendingStates, domain.JoinRequestQueryExpired, "", int(r.clock.Now().Unix()))
	if err != nil || !ok {
		return false
	}
	r.queueJoinRequestForAdmins(ctx, channel, expired)
	return true
}

// joinRequestQueryJoinResult answers the applicant's join call.
func (r *Router) joinRequestQueryJoinResult(ctx context.Context, userID int64, channel domain.Channel, query domain.JoinRequestQuery, outcome joinRequestQueryOutcome) (tg.MessagesChatInviteJoinResultClass, bool, error) {
	switch outcome.state {
	case domain.JoinRequestQueryApproved:
		updates := outcome.updates
		if updates == nil {
			res := domain.CreateChannelResult{Channel: channel}
			if view, err := r.deps.Channels.GetChannel(ctx, userID, channel.ID); err == nil {
				res.Channel = view.Channel
			}
			updates = r.channelOperationUpdates(ctx, userID, res)
		}
		return &tg.MessagesChatInviteJoinResultOk{Updates: updates}, true, nil
	case domain.JoinRequestQueryDeclined:
		// The guard bot blocked the user from joining.
		return nil, true, tgerr400("CHANNEL_PRIVATE")
	case domain.JoinRequestQueryWebApp:
		return r.joinRequestWebViewResult(ctx, userID, query), true, nil
	default:
		return nil, true, tgerr400("INVITE_REQUEST_SENT")
	}
}

func (r *Router) joinRequestWebViewResult(ctx context.Context, userID int64, query domain.JoinRequestQuery) *tg.MessagesChatInviteJoinResultWebView {
	return &tg.MessagesChatInviteJoinResultWebView{
		BotID:   query.BotUserID,
		QueryID: query.ID,
		Users:   r.tgUsersForIDs(ctx, userID, []int64{query.BotUserID}),
	}
}

// sendJoinRequestQueryToBot gives the guard bot the request with its query
// id (Bot API chat_join_request.query_id).
func (r *Router) sendJoinRequestQueryToBot(ctx context.Context, query domain.JoinRequestQuery) {
	request := &domain.BotAPIChatJoinRequest{UserID: query.UserID, QueryID: query.ID}
	if query.InviteHash != "" {
		request.InviteLink = publicLinkWithBaseURL(r.cfg.PublicBaseURL, "+"+query.InviteHash)
	}
	r.enqueueBotAPIEvent(ctx, query.BotUserID, domain.BotAPIUpdateChatJoinRequest, domain.BotAPIEvent{
		Key:         "jrq:" + strconv.FormatInt(query.ID, 10),
		Chat:        domain.Peer{Type: domain.PeerTypeChannel, ID: query.ChannelID},
		ActorUserID: query.UserID,
		Date:        query.Date,
		JoinRequest: request,
	})
}

// queueJoinRequestForAdmins tells the administrators about a request the
// guard bot left to them: the pending list update and, for the other
// administrator bots, chat_join_request.
func (r *Router) queueJoinRequestForAdmins(ctx context.Context, channel domain.Channel, query domain.JoinRequestQuery) {
	if channel.ID == 0 {
		view, err := r.deps.Channels.ResolveChannel(ctx, query.BotUserID, query.ChannelID)
		if err != nil {
			return
		}
		channel = view.Channel
	}
	r.pushPendingJoinRequestsToAdmins(ctx, channel)
	if r.deps.BotAPIUpdates == nil {
		return
	}
	date := int(r.clock.Now().Unix())
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		adminIDs, err := r.deps.Channels.InviteAdminMemberIDs(jobCtx, channel.ID, domain.MaxChannelRealtimeFanout)
		if err != nil {
			return
		}
		request := &domain.BotAPIChatJoinRequest{UserID: query.UserID}
		if query.InviteHash != "" {
			request.InviteLink = publicLinkWithBaseURL(r.cfg.PublicBaseURL, "+"+query.InviteHash)
		}
		for _, adminID := range adminIDs {
			if adminID == 0 || adminID == query.UserID || adminID == query.BotUserID {
				continue
			}
			if isBot, err := r.botAPIKnownBot(jobCtx, adminID); err != nil || !isBot {
				continue
			}
			r.enqueueBotAPIEvent(jobCtx, adminID, domain.BotAPIUpdateChatJoinRequest, domain.BotAPIEvent{
				Key:  "jr:" + strconv.FormatInt(channel.ID, 10) + ":" + strconv.FormatInt(query.UserID, 10) + ":" + strconv.Itoa(date),
				Chat: domain.Peer{Type: domain.PeerTypeChannel, ID: channel.ID}, ActorUserID: query.UserID, Date: date,
				JoinRequest: request,
			})
		}
	})
}

// joinRequestQueryHide approves or dismisses the request as actorID, with
// the fan-out messages.hideChatJoinRequest does.
func (r *Router) joinRequestQueryHide(ctx context.Context, actorID int64, channel domain.Channel, targetID int64, approved bool) (domain.CreateChannelResult, error) {
	res, err := r.deps.Channels.HideChatJoinRequest(ctx, actorID, domain.HideChannelJoinRequestRequest{
		UserID:       actorID,
		ChannelID:    channel.ID,
		TargetUserID: targetID,
		Approved:     approved,
		Date:         int(r.clock.Now().Unix()),
	})
	if err != nil {
		return res, err
	}
	r.invalidateChannelFullBotInfoCacheForChannel(res.Channel.ID)
	r.addOnlineChannelMemberships(res.Channel.ID, channelMemberUserIDs(res.Members)...)
	r.pushChannelUpdates(ctx, actorID, res.Channel.ID, res.Recipients, func(viewerUserID int64) *tg.Updates {
		return r.channelOperationUpdates(ctx, viewerUserID, res)
	})
	r.pushPendingJoinRequestsToAdmins(ctx, res.Channel)
	if approved {
		r.botAPIChannelMembersJoined(ctx, actorID, res, true)
	}
	return res, nil
}

// pushJoinRequestDecision tells an applicant with the mini app open what
// was decided (updateJoinChatWebViewDecision).
func (r *Router) pushJoinRequestDecision(ctx context.Context, query domain.JoinRequestQuery, state domain.JoinRequestQueryState) {
	var result tg.JoinChatBotResultClass
	switch state {
	case domain.JoinRequestQueryApproved:
		result = &tg.JoinChatBotResultApproved{}
	case domain.JoinRequestQueryDeclined:
		result = &tg.JoinChatBotResultDeclined{}
	case domain.JoinRequestQueryQueued, domain.JoinRequestQueryExpired:
		result = &tg.JoinChatBotResultQueued{}
	default:
		// joinChatBotResultWebView is never pushed: Android dereferences a
		// null bulletin for it and tdesktop just closes the mini app.
		return
	}
	r.pushUserUpdates(ctx, query.UserID, &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateJoinChatWebViewDecision{
			Peer:    &tg.PeerChannel{ChannelID: query.ChannelID},
			QueryID: query.ID,
			Result:  result,
		}},
		Date: int(r.clock.Now().Unix()),
	})
}

// deliverJoinRequestQueryOutcome tells the applicant: a waiting join call
// gets the outcome, an open mini app gets updateJoinChatWebViewDecision.
func (r *Router) deliverJoinRequestQueryOutcome(ctx context.Context, before domain.JoinRequestQuery, outcome joinRequestQueryOutcome) {
	switch before.State {
	case domain.JoinRequestQueryPending:
		notifyJoinRequestQueryWaiters(before.ID, outcome)
	case domain.JoinRequestQueryWebApp:
		r.pushJoinRequestDecision(ctx, before, outcome.state)
	}
}

func validateJoinRequestWebAppURL(raw string) error {
	if raw == "" || len(raw) > domain.MaxBotInlineWebURLLen {
		return urlInvalidErr()
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "HTTPS") {
		return urlInvalidErr()
	}
	return nil
}

// answerJoinRequestQuery applies the guard bot's answer: a result, or a
// mini app to show first (webAppURL != "").
func (r *Router) answerJoinRequestQuery(ctx context.Context, botID, queryID int64, result domain.JoinRequestQueryResult, webAppURL string) error {
	if !r.joinRequestQueriesReady() || botID == 0 || queryID == 0 {
		return queryIDInvalidErr()
	}
	store := r.deps.JoinRequestQueries
	query, found, err := store.JoinRequestQuery(ctx, queryID)
	if err != nil {
		return internalErr()
	}
	if !found || query.BotUserID != botID || !query.State.Open() {
		return queryIDInvalidErr()
	}
	now := int(r.clock.Now().Unix())
	if query.State == domain.JoinRequestQueryPending && now >= query.AnswerDeadline {
		r.expireJoinRequestQuery(ctx, query.ID, domain.Channel{})
		return queryIDInvalidErr()
	}
	if webAppURL != "" {
		if err := validateJoinRequestWebAppURL(webAppURL); err != nil {
			return err
		}
		next, ok, err := store.TransitionJoinRequestQuery(ctx, query.ID, joinRequestQueryOpenStates, domain.JoinRequestQueryWebApp, webAppURL, now)
		if err != nil {
			return internalErr()
		}
		if !ok {
			return queryIDInvalidErr()
		}
		if query.State == domain.JoinRequestQueryPending {
			notifyJoinRequestQueryWaiters(query.ID, joinRequestQueryOutcome{state: next.State})
		}
		return nil
	}
	to, ok := result.State()
	if !ok {
		return tgerr400("RESULT_TYPE_INVALID")
	}
	view, err := r.deps.Channels.ResolveChannel(ctx, botID, query.ChannelID)
	if err != nil {
		return channelInvalidErr(err)
	}
	outcome := joinRequestQueryOutcome{state: to}
	if to == domain.JoinRequestQueryApproved || to == domain.JoinRequestQueryDeclined {
		res, err := r.joinRequestQueryHide(ctx, botID, view.Channel, query.UserID, to == domain.JoinRequestQueryApproved)
		if err != nil {
			if errors.Is(err, domain.ErrHideRequesterMissing) {
				// The request is gone (an administrator handled it).
				_, _, _ = store.TransitionJoinRequestQuery(ctx, query.ID, joinRequestQueryOpenStates, domain.JoinRequestQueryDeclined, "", now)
				return queryIDInvalidErr()
			}
			return channelInviteErr(err)
		}
		if to == domain.JoinRequestQueryApproved {
			outcome.updates = r.channelOperationUpdates(ctx, query.UserID, res)
		}
	}
	next, ok, err := store.TransitionJoinRequestQuery(ctx, query.ID, joinRequestQueryOpenStates, to, "", now)
	if err != nil {
		return internalErr()
	}
	if !ok {
		// Expired or closed meanwhile; an approval or dismissal stands.
		if to == domain.JoinRequestQueryQueued {
			return queryIDInvalidErr()
		}
		return nil
	}
	if to == domain.JoinRequestQueryQueued {
		r.queueJoinRequestForAdmins(ctx, view.Channel, next)
	}
	r.deliverJoinRequestQueryOutcome(ctx, query, outcome)
	return nil
}

// joinRequestHiddenByAdmin closes the query of a request an administrator
// approved or dismissed with messages.hideChatJoinRequest.
func (r *Router) joinRequestHiddenByAdmin(ctx context.Context, res domain.CreateChannelResult, channelID, userID int64, approved bool) {
	if !r.joinRequestQueriesReady() || channelID == 0 || userID == 0 {
		return
	}
	latest, found, err := r.deps.JoinRequestQueries.LatestJoinRequestQuery(ctx, channelID, userID)
	if err != nil || !found {
		return
	}
	outcome := joinRequestQueryOutcome{state: domain.JoinRequestQueryDeclined}
	if approved {
		outcome = joinRequestQueryOutcome{state: domain.JoinRequestQueryApproved, updates: r.channelOperationUpdates(ctx, userID, res)}
	}
	r.closeJoinRequestQuery(ctx, latest, outcome)
}

// joinRequestsHiddenByAdmin closes the queries of the requests
// messages.hideAllChatJoinRequests approved or dismissed.
func (r *Router) joinRequestsHiddenByAdmin(ctx context.Context, channelID int64, inviteHash string, approved bool) {
	if !r.joinRequestQueriesReady() || channelID == 0 {
		return
	}
	queries, err := r.deps.JoinRequestQueries.ChannelJoinRequestQueries(ctx, channelID, joinRequestQueryUnresolvedStates)
	if err != nil {
		return
	}
	state := domain.JoinRequestQueryDeclined
	if approved {
		state = domain.JoinRequestQueryApproved
	}
	for _, query := range queries {
		if inviteHash != "" && query.InviteHash != inviteHash {
			continue
		}
		r.closeJoinRequestQuery(ctx, query, joinRequestQueryOutcome{state: state})
	}
}

func (r *Router) closeJoinRequestQuery(ctx context.Context, query domain.JoinRequestQuery, outcome joinRequestQueryOutcome) {
	if !joinRequestQueryStateIn(query.State, joinRequestQueryUnresolvedStates) {
		return
	}
	if _, ok, err := r.deps.JoinRequestQueries.TransitionJoinRequestQuery(ctx, query.ID, joinRequestQueryUnresolvedStates, outcome.state, "", int(r.clock.Now().Unix())); err != nil || !ok {
		return
	}
	r.deliverJoinRequestQueryOutcome(ctx, query, outcome)
}

func joinRequestQueryStateIn(state domain.JoinRequestQueryState, states []domain.JoinRequestQueryState) bool {
	for _, s := range states {
		if s == state {
			return true
		}
	}
	return false
}

// --- MTProto handlers ---

func (r *Router) registerJoinRequestQueries(d *tlprofile.Dispatcher) {
	registerRPC[*tg.BotsSetJoinChatResultsRequest](d, tlprofile.SemanticMethodBotsSetJoinChatResults, func(ctx context.Context, req *tg.BotsSetJoinChatResultsRequest) (any, error) {
		return r.onBotsSetJoinChatResults(ctx, req)
	})
	registerRPC[*tg.MessagesRequestChatJoinWebViewRequest](d, tlprofile.SemanticMethodMessagesRequestChatJoinWebView, func(ctx context.Context, req *tg.MessagesRequestChatJoinWebViewRequest) (any, error) {
		return r.onMessagesRequestChatJoinWebView(ctx, req)
	})
}

// onBotsSetJoinChatResults: the guard bot answers a join request query.
func (r *Router) onBotsSetJoinChatResults(ctx context.Context, req *tg.BotsSetJoinChatResultsRequest) (bool, error) {
	botID, err := r.callerBotID(ctx)
	if err != nil {
		return false, err
	}
	if req == nil {
		return false, queryIDInvalidErr()
	}
	switch result := req.Result.(type) {
	case *tg.JoinChatBotResultApproved:
		err = r.answerJoinRequestQuery(ctx, botID, req.QueryID, domain.JoinRequestQueryResultApprove, "")
	case *tg.JoinChatBotResultDeclined:
		err = r.answerJoinRequestQuery(ctx, botID, req.QueryID, domain.JoinRequestQueryResultDecline, "")
	case *tg.JoinChatBotResultQueued:
		err = r.answerJoinRequestQuery(ctx, botID, req.QueryID, domain.JoinRequestQueryResultQueue, "")
	case *tg.JoinChatBotResultWebView:
		if result == nil || result.URL == "" {
			return false, urlInvalidErr()
		}
		err = r.answerJoinRequestQuery(ctx, botID, req.QueryID, "", result.URL)
	default:
		return false, tgerr400("RESULT_TYPE_INVALID")
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// onMessagesRequestChatJoinWebView opens the guard bot's mini app for the
// applicant. webViewResultUrl.query_id is the join query id: every client
// matches updateJoinChatWebViewDecision with it.
func (r *Router) onMessagesRequestChatJoinWebView(ctx context.Context, req *tg.MessagesRequestChatJoinWebViewRequest) (*tg.WebViewResultURL, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil || userID == 0 || !r.joinRequestQueriesReady() || r.deps.Users == nil {
		return nil, queryIDInvalidErr()
	}
	if err := validateWebViewPlatform(req.Platform); err != nil {
		return nil, err
	}
	query, found, err := r.deps.JoinRequestQueries.JoinRequestQuery(ctx, req.QueryID)
	if err != nil {
		return nil, internalErr()
	}
	if !found || query.UserID != userID || query.State != domain.JoinRequestQueryWebApp || query.WebAppURL == "" {
		return nil, queryIDInvalidErr()
	}
	profile, found, err := r.deps.Bots.BotInfo(ctx, query.BotUserID)
	if err != nil {
		return nil, internalErr()
	}
	if !found {
		return nil, botInvalidErr()
	}
	user, err := r.deps.Users.Self(ctx, userID)
	if err != nil {
		return nil, internalErr()
	}
	view, err := r.deps.Channels.ResolveChannel(ctx, query.BotUserID, query.ChannelID)
	if err != nil {
		return nil, queryIDInvalidErr()
	}
	signedURL, err := joinRequestWebAppURL(query, profile, user, view.Channel, req.Platform, r.clock.Now())
	if err != nil {
		return nil, urlInvalidErr()
	}
	out := &tg.WebViewResultURL{URL: signedURL}
	out.SetQueryID(query.ID)
	return out, nil
}

// prolongJoinRequestWebView keeps a guard bot's mini app open (Android
// prolongs it every minute with the join query id). handled=false: not a
// join query, the ordinary web view registry decides.
func (r *Router) prolongJoinRequestWebView(ctx context.Context, req *tg.MessagesProlongWebViewRequest) (bool, error) {
	if req == nil || req.QueryID == 0 || !r.joinRequestQueriesReady() {
		return false, nil
	}
	query, found, err := r.deps.JoinRequestQueries.JoinRequestQuery(ctx, req.QueryID)
	if err != nil || !found {
		return false, nil
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil || userID != query.UserID {
		return true, queryIDInvalidErr()
	}
	if bot, ok := req.Bot.(*tg.InputUser); ok && bot.UserID != query.BotUserID {
		return true, queryIDInvalidErr()
	}
	if query.State != domain.JoinRequestQueryWebApp {
		return true, queryIDInvalidErr()
	}
	return true, nil
}

// toggleJoinRequestGuardBot is channels.toggleJoinRequest with guard_bot:
// it names (or, with inputUserEmpty, clears) the chat's guard bot and sets
// join_request like the plain call. A private chat has no join_request flag
// (its requests come through request_needed links), so enabled only
// applies to public groups there.
func (r *Router) toggleJoinRequestGuardBot(ctx context.Context, req *tg.ChannelsToggleJoinRequestRequest, guard tg.InputUserClass) (tg.UpdatesClass, error) {
	if !r.joinRequestQueriesReady() {
		return nil, notImplementedErr()
	}
	userID, view, err := r.channelView(ctx, req.Channel)
	if err != nil {
		return nil, err
	}
	if !canViewChannelJoinRequests(view.Self) {
		return nil, tgerr400("CHAT_ADMIN_REQUIRED")
	}
	botID := int64(0)
	if !inputUserIsEmpty(guard) {
		ids, err := r.userIDsFromInputUsers(ctx, userID, []tg.InputUserClass{guard})
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, botInvalidErr()
		}
		botID = ids[0]
		if !r.joinRequestBotCanGuard(ctx, view.Channel.ID, botID) {
			return nil, botInvalidErr()
		}
	}
	if err := r.deps.JoinRequestQueries.SetChannelGuardBot(ctx, view.Channel.ID, botID, int(r.clock.Now().Unix())); err != nil {
		return nil, internalErr()
	}
	channel := view.Channel
	if channel.Megagroup && channel.Username != "" && channel.JoinRequest != req.Enabled {
		channel, err = r.deps.Channels.SetJoinRequest(ctx, userID, channel.ID, req.Enabled)
		if err != nil {
			return nil, channelAdminErr(err)
		}
	}
	return r.channelStateMutationUpdates(ctx, userID, channel), nil
}

// applyGuardBotToChannelFull sets channelFull.guard_bot_id for
// administrators and returns the bot to add to the users.
func (r *Router) applyGuardBotToChannelFull(ctx context.Context, channelID int64, isAdmin bool, full *tg.ChannelFull) []int64 {
	if full == nil || !isAdmin {
		return nil
	}
	botID := r.activeChannelGuardBot(ctx, channelID)
	if botID == 0 {
		return nil
	}
	full.SetGuardBotID(botID)
	return []int64{botID}
}

// --- mini app launch data ---

type joinRequestWebAppChat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Username string `json:"username,omitempty"`
}

// joinRequestWebAppURL adds the launch data to the guard bot's mini app
// URL: user, chat (the chat being joined) and chat_join_request_query_id
// (Bot API WebAppInitData), signed with the bot token like every mini app.
func joinRequestWebAppURL(query domain.JoinRequestQuery, profile domain.BotProfile, user domain.User, channel domain.Channel, platform string, now time.Time) (string, error) {
	parsed, err := url.Parse(query.WebAppURL)
	if err != nil {
		return "", err
	}
	userJSON, err := json.Marshal(webViewInitUser{ID: user.ID, FirstName: user.FirstName, LastName: user.LastName, Username: user.Username})
	if err != nil {
		return "", err
	}
	chatType := "supergroup"
	if channel.Broadcast {
		chatType = "channel"
	}
	chatJSON, err := json.Marshal(joinRequestWebAppChat{
		ID:       -botAPIChannelChatIDBase - query.ChannelID,
		Type:     chatType,
		Title:    channel.Title,
		Username: channel.Username,
	})
	if err != nil {
		return "", err
	}
	values := url.Values{}
	values.Set("user", string(userJSON))
	values.Set("chat", string(chatJSON))
	values.Set("chat_join_request_query_id", strconv.FormatInt(query.ID, 10))
	values.Set("auth_date", strconv.FormatInt(now.Unix(), 10))
	values.Set("hash", webViewInitDataHash(values, domain.FormatBotToken(profile.BotUserID, profile.TokenSecret)))
	params := url.Values{}
	params.Set("tgWebAppData", values.Encode())
	params.Set("tgWebAppVersion", "6.0")
	params.Set("tgWebAppPlatform", platform)
	fragment := params.Encode()
	if existing := parsed.EscapedFragment(); existing != "" {
		fragment = existing + "&" + fragment
	}
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String() + "#" + fragment, nil
}

// --- Bot API gateway ---

func botAPIJoinRequestQueryID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id == 0 {
		return 0, errors.New("QUERY_ID_INVALID")
	}
	return id, nil
}

// BotAPIAnswerChatJoinRequestQuery implements answerChatJoinRequestQuery.
func (r *Router) BotAPIAnswerChatJoinRequestQuery(ctx context.Context, botID int64, queryID, result string) (bool, error) {
	id, err := botAPIJoinRequestQueryID(queryID)
	if err != nil {
		return false, err
	}
	answer := domain.JoinRequestQueryResult(result)
	if _, ok := answer.State(); !ok {
		return false, errors.New("BOTAPI_JOIN_REQUEST_RESULT_INVALID")
	}
	if err := r.answerJoinRequestQuery(ctx, botID, id, answer, ""); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPISendChatJoinRequestWebApp implements sendChatJoinRequestWebApp.
func (r *Router) BotAPISendChatJoinRequestWebApp(ctx context.Context, botID int64, queryID, webAppURL string) (bool, error) {
	id, err := botAPIJoinRequestQueryID(queryID)
	if err != nil {
		return false, err
	}
	if validateJoinRequestWebAppURL(webAppURL) != nil {
		return false, errors.New("BOTAPI_WEB_APP_URL_INVALID")
	}
	if err := r.answerJoinRequestQuery(ctx, botID, id, "", webAppURL); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPISetJoinRequestQueries is setMySettings supports_join_request_queries.
func (r *Router) botAPISetJoinRequestQueries(ctx context.Context, botID int64, enabled bool) error {
	writer, ok := r.deps.Bots.(interface {
		SetJoinRequestQueries(ctx context.Context, botUserID int64, enabled bool) (int, error)
	})
	if !ok {
		return errors.New("BOTAPI_SETTING_JOIN_REQUEST_QUERIES_UNSUPPORTED")
	}
	_, err := writer.SetJoinRequestQueries(ctx, botID, enabled)
	return err
}

// botAPIGuardBot fills ChatFullInfo.guard_bot for administrators.
func (r *Router) botAPIGuardBot(ctx context.Context, botID int64, view domain.ChannelView, out *domain.BotAPIChatFullInfo) {
	if out == nil || !channelMemberIsAdmin(view.Self) || r.deps.Users == nil {
		return
	}
	guardID := r.activeChannelGuardBot(ctx, view.Channel.ID)
	if guardID == 0 {
		return
	}
	if user, found, err := r.deps.Users.ByID(ctx, botID, guardID); err == nil && found {
		out.GuardBot = &user
	}
}
