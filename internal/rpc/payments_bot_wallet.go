package rpc

// Bot Stars wallet read paths (ported from gramsrv f15dadb9): an XTR invoice
// credits the bot's own wallet, which the bot owner reads through
// payments.getStarsRevenueStats / getStarsStatus / getStarsTransactions with
// the bot as the peer.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
)

// botStarsRevenueStats reports a bot's own Stars wallet, which holds the XTR
// invoice proceeds and is deliberately separate from the bot user identity's
// personal balance.
//
// Only the bot's owner may read it: revenue is operator business data, and
// payments.getStarsStatus is the method that exposes a principal's own
// spendable balance. A non-owner asking for a peer's wallet gets
// USER_PERMISSION_DENIED rather than a zeroed stub, so an operator cannot
// mistake "not yours" for "you earned nothing".
func (r *Router) botStarsRevenueStats(ctx context.Context, viewerID, botUserID int64, createdAt time.Time, ton bool) (*tg.PaymentsStarsRevenueStats, error) {
	stats := tdesktop.StarsRevenueStats(ton)
	ledger, ok := r.deps.Gifts.(botStarsWalletReader)
	if !ok {
		return stats, nil
	}
	// The TON wallet is a separate bucket that telesrv does not model, so the
	// chart keeps the compatibility error for a ton=true request.
	if ton {
		return stats, nil
	}
	// wave3-money: current = available + pending (earnings on hold).
	// Bot wallet funds are spent through the bot's own gifts and Premium, not
	// withdrawn, so withdrawal stays disabled.
	status, err := r.botStarsWalletSplit(ctx, botUserID)
	if err != nil {
		return nil, internalErr()
	}
	applyStarsWalletStatus(stats, status)
	graph, err := r.botStarsRevenueGraph(ctx, ledger, botUserID, createdAt, int(r.clock.Now().Unix()))
	if err != nil {
		return nil, err
	}
	stats.RevenueGraph = graph
	return stats, nil
}

// botStarsRevenueGraph renders the wallet journal as the inline-JSON chart the
// official clients expect.
//
// Layer 228 ships no line/bar StatsGraph constructor: statsGraph is the only
// data-carrying form and its payload is a DataJSON object. The client parses
// {"columns":[["x",<ms>,...],["revenue",<v>,...]],"yTickFormatter":"XTR"}
// directly out of the response, so nothing has to be fetched over HTTP.
//
// An empty series must stay a statsGraphError: the renderer logs "Empty
// columns list" and draws nothing for a column array without an x column.
func (r *Router) botStarsRevenueGraph(ctx context.Context, ledger botStarsWalletReader, botUserID int64, createdAt time.Time, now int) (tg.StatsGraphClass, error) {
	return r.starsRevenueGraph(ctx, func(ctx context.Context, from, to int) ([]domain.BotStarsRevenuePoint, error) {
		return ledger.BotStarsRevenueSeries(ctx, botUserID, from, to)
	}, createdAt, now)
}

// starsRevenueGraph renders any wallet's daily series (wave3-money: shared by
// the bot and the channel revenue screens).
func (r *Router) starsRevenueGraph(ctx context.Context, series func(ctx context.Context, from, to int) ([]domain.BotStarsRevenuePoint, error), createdAt time.Time, now int) (tg.StatsGraphClass, error) {
	const (
		bucketSeconds = 86400
		maxPoints     = 366
		// minPoints is the smallest window the official stack renderer draws
		// correctly; see the padding below.
		minPoints = 3
	)
	// Anchor to UTC midnight so the daily buckets line up with the day boundary
	// the client assumes when it derives a day label from an x value.
	today := (now / bucketSeconds) * bucketSeconds
	// The axis starts at the day the bot was created, not at a fixed lookback:
	// a bot three days old must not be drawn against a year of empty space.
	// The window is still capped so a long-lived bot stays bounded.
	earliest := today - (maxPoints-1)*bucketSeconds
	from := today
	if !createdAt.IsZero() {
		createdDay := int(createdAt.Unix()) / bucketSeconds * bucketSeconds
		switch {
		case createdDay < earliest:
			from = earliest
		case createdDay > today:
			// Clock skew or a creation date in the future: never plot a window
			// that ends before it starts.
			from = today
		default:
			from = createdDay
		}
	}
	// The stack renderer derives the bar step from xPercentage[1] and reads that
	// index unguarded, so fewer than three points is not merely ugly: one point
	// is an out-of-bounds read and two points collapse the bar step to zero.
	// Pad a young bot's window instead of shipping a broken chart.
	if from > today-(minPoints-1)*bucketSeconds {
		from = today - (minPoints-1)*bucketSeconds
	}
	points, err := series(ctx, from, today)
	if err != nil {
		return nil, internalErr()
	}
	if len(points) == 0 {
		return &tg.StatsGraphError{Error: "Not enough data to display."}, nil
	}
	// A stack bar needs equal-length columns, so gaps are filled with zero
	// rather than leaving a shorter y column the renderer would truncate.
	byDay := make(map[int]domain.BotStarsRevenuePoint, len(points))
	for _, point := range points {
		byDay[point.DayStart] = point
	}
	// Column 0 is the shared x axis, then one column per stacked series.
	columns := make([][]any, 0, 3)
	xColumn := make([]any, 0, maxPoints)
	xColumn = append(xColumn, "x")
	revenueColumn := make([]any, 0, maxPoints)
	revenueColumn = append(revenueColumn, "revenue")
	for day := from; day <= today; day += bucketSeconds {
		point := byDay[day]
		// The renderer derives its default one-day step from milliseconds.
		xColumn = append(xColumn, int64(day)*1000)
		revenueColumn = append(revenueColumn, point.Amount)
	}
	// One line only. A second line is what makes the client draw its legend
	// buttons (ChartWidget::setupFilterButtons bails out at lines.size() <= 1),
	// and an extra row of buttons under the chart reads as a rendering glitch.
	// Spend and refunds stay in the transaction list, where they belong, and the
	// overview numbers already carry the balance.
	columns = append(columns, xColumn, revenueColumn)
	payload, err := json.Marshal(map[string]any{
		"columns": columns,
		// XTR selects the Stars formatter in the client; without it the axis
		// renders as a plain number and the chart looks like fiat.
		"yTickFormatter": "XTR",
		// TDesktop paints each line from the colorKey via
		// FillLineColorsByKey, so without this it falls back to a black bar.
		// GOLDEN is the theme key the client itself uses for Stars; the hex is
		// only the pre-theme fallback and is the palette value #eba52d. Android
		// overrides the color with its own yellow either way.
		"colors": map[string]string{"revenue": "GOLDEN#eba52d"},
		// An absent name leaves the point-details label blank, and the client
		// does not localize a server-supplied string.
		"names": map[string]string{"revenue": "Revenue"},
	})
	if err != nil {
		return nil, internalErr()
	}
	return &tg.StatsGraph{JSON: tg.DataJSON{Data: string(payload)}}, nil
}

// botStarsWalletStatus serves payments.getStarsStatus for a bot wallet peer by
// reporting the wallet balance in the same starsStatus envelope the personal
// and channel paths use.
//
// The TON wallet is a separate bucket that telesrv does not model, so a
// ton=true request returns a zeroed envelope instead of the XTR balance.
func (r *Router) botStarsWalletStatus(ctx context.Context, req *tg.PaymentsGetStarsStatusRequest) (*tg.PaymentsStarsStatus, bool, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, true, internalErr()
	}
	// handled must stay true on an error: the caller only propagates the error
	// when it considers the peer handled, so a false here would silently drop a
	// permission denial and fall through to the personal-user path.
	botID, _, ok, err := r.botStarsWalletOwner(ctx, userID, req.Peer)
	if err != nil {
		return nil, true, err
	}
	if !ok {
		return nil, false, nil
	}
	ton := req.GetTon()
	if ton {
		return emptyStarsStatus(&tg.StarsTonAmount{}), true, nil
	}
	if _, supported := r.deps.Gifts.(botStarsWalletReader); !supported {
		return emptyStarsStatus(&tg.StarsAmount{}), true, nil
	}
	// wave3-money: the spendable part; pending earnings are not spendable.
	status, err := r.botStarsWalletSplit(ctx, botID)
	if err != nil {
		return nil, true, internalErr()
	}
	out := emptyStarsStatus(&tg.StarsAmount{Amount: status.Available})
	// The wallet belongs to a bot, so hand the viewer that user object; the
	// client renders the balance next to the bot it is showing.
	if bot, found, err := r.deps.Users.ByID(ctx, userID, botID); err == nil && found {
		out.Users = tgUsersForViewer(userID, []domain.User{bot})
	}
	return out, true, nil
}

// botStarsWalletReader is the optional bot-wallet projection. Gateways without
// the lifecycle store keep returning the zeroed compatibility response.
type botStarsWalletReader interface {
	BotStarsBalance(ctx context.Context, botUserID int64) (int64, error)
	BotStarsOverallRevenue(ctx context.Context, botUserID int64) (int64, error)
	BotStarsRevenueSeries(ctx context.Context, botUserID int64, fromUnix, toUnix int) ([]domain.BotStarsRevenuePoint, error)
	BotStarsTransactions(ctx context.Context, botUserID int64, query domain.StarsTransactionQuery) (domain.StarsTransactionPage, error)
}

// botStarsWalletTransactions serves payments.getStarsTransactions for a bot
// wallet peer. handled=false means the peer is not a bot wallet and the caller
// must fall through to the personal/channel path.
//
// The TON wallet is a different bucket that telesrv does not model, so a
// ton=true request returns a zeroed envelope instead of an XTR history.
func (r *Router) botStarsWalletTransactions(ctx context.Context, req *tg.PaymentsGetStarsTransactionsRequest) (*tg.PaymentsStarsStatus, bool, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, true, internalErr()
	}
	// handled must stay true on an error: the caller only propagates the error
	// when it considers the peer handled, so a false here would silently drop a
	// permission denial and fall through to the personal-user path.
	botID, _, ok, err := r.botStarsWalletOwner(ctx, userID, req.Peer)
	if err != nil {
		return nil, true, err
	}
	if !ok {
		return nil, false, nil
	}
	ton := req.GetTon()
	if ton {
		return emptyStarsStatus(&tg.StarsTonAmount{}), true, nil
	}
	query, err := starsTransactionQuery(req)
	if err != nil {
		return nil, true, err
	}
	ledger, supported := r.deps.Gifts.(botStarsWalletReader)
	if !supported {
		return emptyStarsStatus(&tg.StarsAmount{}), true, nil
	}
	page, err := ledger.BotStarsTransactions(ctx, botID, query)
	if err != nil {
		return nil, true, internalErr()
	}
	balance := page.Balance
	if status, err := r.botStarsWalletSplit(ctx, botID); err == nil { // wave3-money
		balance = status.Available
	}
	out := emptyStarsStatus(&tg.StarsAmount{Amount: balance})
	r.decorateStarRefTransactions(ctx, starRefLedgerBot, page.Transactions) // wave3-affiliate
	if txns := tgStarsTransactions(page.Transactions); len(txns) > 0 {
		out.SetHistory(txns)
	}
	// The last page must omit next_offset, otherwise the client pages forever.
	if page.NextOffset != "" {
		out.SetNextOffset(page.NextOffset)
	}
	// Counterparties are payers, so the viewer needs their user objects or the
	// history renders as bare ids.
	if len(page.Transactions) > 0 {
		out.Users = tgUsersForViewer(userID, r.domainUsersForIDs(ctx, userID, starsTransactionUserIDs(page.Transactions)))
		out.Chats = r.starRefTransactionChats(ctx, userID, page.Transactions) // wave3-affiliate
	}
	return out, true, nil
}

// botStarsWalletOwner resolves an input peer to the bot whose wallet the
// viewer is allowed to read.
//
// ok=false means the peer is not a bot wallet at all (a plain user or a
// channel), so the caller falls back to its normal path. A bot wallet the
// viewer does not own is an error rather than a zeroed stub, so an operator
// cannot mistake "not yours" for "you earned nothing".
// botStarsWalletOwner returns the bot id plus its creation day, which anchors
// the revenue chart. A zero createdAt means the record predates the field and
// the caller falls back to a single-day window.
func (r *Router) botStarsWalletOwner(ctx context.Context, viewerID int64, input tg.InputPeerClass) (botUserID int64, createdAt time.Time, ok bool, err error) {
	owner, err := r.checkedDomainPeerFromInputPeer(ctx, viewerID, input)
	if err != nil {
		return 0, time.Time{}, false, err
	}
	// A plain user peer has no separate revenue bucket: getStarsStatus is the
	// method that exposes a principal's own spendable balance.
	if owner.Type != domain.PeerTypeUser || owner.ID == viewerID {
		return 0, time.Time{}, false, nil
	}
	if r.deps.Users == nil || r.deps.Bots == nil {
		return 0, time.Time{}, false, nil
	}
	bot, found, err := r.deps.Users.ByID(ctx, viewerID, owner.ID)
	if err != nil {
		return 0, time.Time{}, false, internalErr()
	}
	if !found || !bot.Bot {
		return 0, time.Time{}, false, nil
	}
	owns, err := r.deps.Bots.OwnsBot(ctx, viewerID, owner.ID)
	if err != nil {
		return 0, time.Time{}, false, internalErr()
	}
	if !owns {
		return 0, time.Time{}, false, tgerr.New(403, "USER_PERMISSION_DENIED")
	}
	return owner.ID, bot.CreatedAt, true, nil
}

// onPaymentsSendBotInvoicePaymentForm settles a bot XTR invoice paid through
// payments.sendPaymentForm. Only inputInvoiceMessage pointing at a bot invoice
// is accepted: telesrv models no fiat checkout, so anything else keeps the
// NOT_IMPLEMENTED answer the method had before bot invoices existed.
func (r *Router) onPaymentsSendBotInvoicePaymentForm(ctx context.Context, req *tg.PaymentsSendPaymentFormRequest) (tg.PaymentsPaymentResultClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	inv, ok := req.Invoice.(*tg.InputInvoiceMessage)
	if !ok {
		return nil, notImplementedErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	result, settled, err := r.botInvoiceSettle(ctx, userID, req, inv)
	if !settled {
		return nil, notImplementedErr()
	}
	return result, err
}
