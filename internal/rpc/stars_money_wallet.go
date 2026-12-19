package rpc

import (
	"context"
	"time"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
)

// wave3-money phase 0: bot and channel wallets split into available and
// pending (TELESRV_STARS_EARNINGS_HOLD_DAYS), and the channel wallet made
// readable by the people Telegram lets read it.

// starsWalletStatusReader is the optional split-wallet read of
// app/stargifts.Service.
type starsWalletStatusReader interface {
	BotStarsWalletStatus(ctx context.Context, botUserID int64, now int) (domain.StarsWalletStatus, error)
	ChannelStarsWalletStatus(ctx context.Context, channelID int64, now int) (domain.StarsWalletStatus, error)
}

// channelStarsWalletReader is the optional channel revenue read.
type channelStarsWalletReader interface {
	ChannelStarsTransactions(ctx context.Context, channelID int64, query domain.StarsTransactionQuery) (domain.StarsTransactionPage, error)
	ChannelStarsRevenueSeries(ctx context.Context, channelID int64, fromUnix, toUnix int) ([]domain.BotStarsRevenuePoint, error)
}

// botStarsWalletSplit reads a bot wallet. Without the split reader the whole
// balance counts as available (the pre-hold behaviour).
func (r *Router) botStarsWalletSplit(ctx context.Context, botUserID int64) (domain.StarsWalletStatus, error) {
	now := int(r.clock.Now().Unix())
	if reader, ok := r.deps.Gifts.(starsWalletStatusReader); ok {
		return reader.BotStarsWalletStatus(ctx, botUserID, now)
	}
	ledger, ok := r.deps.Gifts.(botStarsWalletReader)
	if !ok {
		return domain.StarsWalletStatus{}, nil
	}
	balance, err := ledger.BotStarsBalance(ctx, botUserID)
	if err != nil {
		return domain.StarsWalletStatus{}, err
	}
	revenue, err := ledger.BotStarsOverallRevenue(ctx, botUserID)
	if err != nil {
		return domain.StarsWalletStatus{}, err
	}
	return domain.StarsWalletStatus{Balance: balance, Available: balance, OverallRevenue: revenue}, nil
}

// canManageChannelStars mirrors TDLib's StarManager::can_manage_stars for a
// channel: the creator, or an administrator who can post (any administrator
// of a supergroup). Those are the people Telegram shows the channel's Stars
// balance, history and revenue to.
func canManageChannelStars(view domain.ChannelView) bool {
	switch view.Self.Role {
	case domain.ChannelRoleCreator:
		return true
	case domain.ChannelRoleAdmin:
		if view.Channel.Megagroup {
			return true
		}
		return view.Self.AdminRights.PostMessages
	}
	return false
}

// channelStarsWalletOwner resolves a channel peer the viewer may manage the
// Stars of. ok=false means "not a channel" or "not allowed": both keep the
// historical zero-balance answer, which reveals nothing.
func (r *Router) channelStarsWalletOwner(ctx context.Context, viewerID int64, input tg.InputPeerClass) (domain.ChannelView, bool) {
	if r.deps.Channels == nil {
		return domain.ChannelView{}, false
	}
	owner, err := r.checkedDomainPeerFromInputPeer(ctx, viewerID, input)
	if err != nil || owner.Type != domain.PeerTypeChannel || owner.ID <= 0 {
		return domain.ChannelView{}, false
	}
	_, view, err := r.channelView(ctx, &tg.InputChannel{ChannelID: owner.ID})
	if err != nil || view.Forbidden || !canManageChannelStars(view) {
		return domain.ChannelView{}, false
	}
	return view, true
}

// channelStarsRevenueStats is payments.getStarsRevenueStats for a channel.
func (r *Router) channelStarsRevenueStats(ctx context.Context, view domain.ChannelView) (*tg.PaymentsStarsRevenueStats, error) {
	stats := tdesktop.StarsRevenueStats(false)
	reader, ok := r.deps.Gifts.(starsWalletStatusReader)
	if !ok {
		return stats, nil
	}
	status, err := reader.ChannelStarsWalletStatus(ctx, view.Channel.ID, int(r.clock.Now().Unix()))
	if err != nil {
		return nil, internalErr()
	}
	applyStarsWalletStatus(stats, status)
	series, ok := r.deps.Gifts.(channelStarsWalletReader)
	if !ok {
		return stats, nil
	}
	createdAt := time.Time{}
	if view.Channel.Date > 0 {
		createdAt = time.Unix(int64(view.Channel.Date), 0)
	}
	graph, err := r.starsRevenueGraph(ctx, func(ctx context.Context, from, to int) ([]domain.BotStarsRevenuePoint, error) {
		return series.ChannelStarsRevenueSeries(ctx, view.Channel.ID, from, to)
	}, createdAt, int(r.clock.Now().Unix()))
	if err != nil {
		return nil, err
	}
	stats.RevenueGraph = graph
	return stats, nil
}

// applyStarsWalletStatus fills the revenue status block. Withdrawal stays
// disabled: telesrv has no cash-out of Stars yet.
func applyStarsWalletStatus(stats *tg.PaymentsStarsRevenueStats, status domain.StarsWalletStatus) {
	stats.Status.CurrentBalance = &tg.StarsAmount{Amount: status.Balance}
	stats.Status.AvailableBalance = &tg.StarsAmount{Amount: status.Available}
	stats.Status.OverallRevenue = &tg.StarsAmount{Amount: status.OverallRevenue}
	stats.Status.WithdrawalEnabled = false
}

// channelStarsWalletStatus is payments.getStarsStatus for a channel: the
// spendable (available) balance.
func (r *Router) channelStarsWalletStatus(ctx context.Context, viewerID int64, view domain.ChannelView) (*tg.PaymentsStarsStatus, error) {
	reader, ok := r.deps.Gifts.(starsWalletStatusReader)
	if !ok {
		return emptyStarsStatus(&tg.StarsAmount{}), nil
	}
	status, err := reader.ChannelStarsWalletStatus(ctx, view.Channel.ID, int(r.clock.Now().Unix()))
	if err != nil {
		return nil, internalErr()
	}
	out := emptyStarsStatus(&tg.StarsAmount{Amount: status.Available})
	out.Chats = []tg.ChatClass{tgChannelChat(viewerID, view.Channel, &view.Self)}
	return out, nil
}

// channelStarsWalletTransactions is payments.getStarsTransactions for a
// channel the viewer manages.
func (r *Router) channelStarsWalletTransactions(ctx context.Context, viewerID int64, view domain.ChannelView, req *tg.PaymentsGetStarsTransactionsRequest) (*tg.PaymentsStarsStatus, error) {
	query, err := starsTransactionQuery(req)
	if err != nil {
		return nil, err
	}
	ledger, ok := r.deps.Gifts.(channelStarsWalletReader)
	if !ok {
		return emptyStarsStatus(&tg.StarsAmount{}), nil
	}
	page, err := ledger.ChannelStarsTransactions(ctx, view.Channel.ID, query)
	if err != nil {
		return nil, internalErr()
	}
	balance := page.Balance
	if reader, ok := r.deps.Gifts.(starsWalletStatusReader); ok {
		if status, err := reader.ChannelStarsWalletStatus(ctx, view.Channel.ID, int(r.clock.Now().Unix())); err == nil {
			balance = status.Available
		}
	}
	out := emptyStarsStatus(&tg.StarsAmount{Amount: balance})
	r.decorateStarRefTransactions(ctx, starRefLedgerChannel, page.Transactions) // wave3-affiliate
	if txns := tgStarsTransactions(page.Transactions); len(txns) > 0 {
		out.SetHistory(txns)
	}
	if page.NextOffset != "" {
		out.SetNextOffset(page.NextOffset)
	}
	out.Chats = []tg.ChatClass{tgChannelChat(viewerID, view.Channel, &view.Self)}
	if len(page.Transactions) > 0 {
		out.Users = tgUsersForViewer(viewerID, r.domainUsersForIDs(ctx, viewerID, starsTransactionUserIDs(page.Transactions)))
	}
	return out, nil
}
