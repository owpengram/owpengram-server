package rpc

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
	"telesrv/internal/store/postgres"
)

// wave3-affiliate: the affiliate program end to end on Postgres: the owner
// opens a program, a user joins, a new user arrives through the link and
// pays an invoice link, both ledgers show the split.
func TestStarRefAffiliateFlowPostgres(t *testing.T) {
	f := newMoneyPgFixture(t)
	ctx := context.Background()
	users := postgres.NewUserStore(f.db(t))
	mkUser := func(name string, n int64) domain.User {
		t.Helper()
		u, err := users.Create(ctx, domain.User{AccessHash: 93000 + n + f.suffix, Phone: fmt.Sprintf("1559%d%08d", n, f.suffix), FirstName: name})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return u
	}
	affiliate := mkUser("Affiliate", 1)
	payer := mkUser("Referred", 2)
	stranger := mkUser("Stranger", 3)
	owner := f.buyer

	// Only the owner may open a program, within the limits.
	update := func(userID int64, permille, months int) (*tg.StarRefProgram, error) {
		req := &tg.BotsUpdateStarRefProgramRequest{Bot: inputUser(f.bot), CommissionPermille: permille}
		if months > 0 {
			req.SetDurationMonths(months)
		}
		got, err := f.dispatch(t, userID, req)
		if err != nil {
			return nil, err
		}
		return got.(*tg.StarRefProgram), nil
	}
	if _, err := update(stranger.ID, 100, 0); err == nil {
		t.Fatal("stranger opened a program for someone else's bot")
	}
	if _, err := update(owner.ID, 901, 0); !tgerr.Is(err, "STARREF_PERMILLE_INVALID") {
		t.Fatalf("901 permille = %v", err)
	}
	program, err := update(owner.ID, 200, 12)
	if err != nil || program.CommissionPermille != 200 || program.BotID != f.bot.ID {
		t.Fatalf("open program = %+v, %v", program, err)
	}
	if m, ok := program.GetDurationMonths(); !ok || m != 12 {
		t.Fatalf("duration = %d %v", m, ok)
	}
	if _, err := update(owner.ID, 150, 12); !tgerr.Is(err, "STARREF_PERMILLE_TOO_LOW") {
		t.Fatalf("lower commission = %v", err)
	}
	// Every user sees the program on the bot's profile.
	full, err := f.dispatch(t, stranger.ID, &tg.UsersGetFullUserRequest{ID: inputUser(f.bot)})
	if err != nil {
		t.Fatalf("getFullUser: %v", err)
	}
	if p, ok := full.(*tg.UsersUserFull).FullUser.GetStarrefProgram(); !ok || p.CommissionPermille != 200 {
		t.Fatalf("userFull starref = %+v %v", p, ok)
	}

	// The affiliate joins for itself; a stranger cannot join for it.
	self := &tg.InputPeerSelf{}
	if _, err := f.dispatch(t, stranger.ID, &tg.PaymentsConnectStarRefBotRequest{
		Peer: &tg.InputPeerUser{UserID: affiliate.ID, AccessHash: affiliate.AccessHash}, Bot: inputUser(f.bot)}); err == nil {
		t.Fatal("connected on behalf of another user")
	}
	got, err := f.dispatch(t, affiliate.ID, &tg.PaymentsConnectStarRefBotRequest{Peer: self, Bot: inputUser(f.bot)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	conns := got.(*tg.PaymentsConnectedStarRefBots)
	if len(conns.ConnectedBots) != 1 || conns.ConnectedBots[0].CommissionPermille != 200 {
		t.Fatalf("connected = %+v", conns)
	}
	link := conns.ConnectedBots[0].URL
	prefix := "https://owpen.test/" + f.bot.Username + "?start=_tgr_"
	if !strings.HasPrefix(link, prefix) {
		t.Fatalf("link = %q, want prefix %q", link, prefix)
	}
	code := strings.TrimPrefix(link, prefix)

	// A bad referer is STARREF_EXPIRED; the right one binds the new user.
	resolve := func(userID int64, referer string) error {
		req := &tg.ContactsResolveUsernameRequest{Username: f.bot.Username}
		req.SetReferer(referer)
		_, err := f.dispatch(t, userID, req)
		return err
	}
	if err := resolve(payer.ID, "nope"); !tgerr.Is(err, "STARREF_EXPIRED") {
		t.Fatalf("bad referer = %v", err)
	}
	if err := resolve(payer.ID, code); err != nil {
		t.Fatalf("resolve with referer: %v", err)
	}

	// The referred user pays a 50 Star invoice link: 10 to the affiliate.
	if _, err := f.stars.GetBalance(ctx, payer.ID); err != nil {
		t.Fatal(err)
	}
	invLink, err := f.r.BotAPICreateInvoiceLink(ctx, f.bot.ID, domain.BotInvoiceLink{Title: "Pack", Payload: "p", Amount: 50})
	if err != nil {
		t.Fatal(err)
	}
	invoice := &tg.InputInvoiceSlug{Slug: strings.TrimPrefix(invLink, "https://owpen.test/$")}
	formRes, err := f.dispatch(t, payer.ID, &tg.PaymentsGetPaymentFormRequest{Invoice: invoice})
	if err != nil {
		t.Fatalf("form: %v", err)
	}
	stop := make(chan struct{})
	go f.approvePreCheckouts(stop)
	_, err = f.dispatch(t, payer.ID, &tg.PaymentsSendStarsFormRequest{FormID: formRes.(*tg.PaymentsPaymentFormStars).FormID, Invoice: invoice})
	close(stop)
	if err != nil {
		t.Fatalf("pay: %v", err)
	}
	if bal, _ := f.gifts.BotStarsBalance(ctx, f.bot.ID); bal != 40 {
		t.Fatalf("bot wallet = %d, want 40", bal)
	}
	if pending, err := f.msgs.StarRefPendingEarnings(ctx, affiliate.ID); err != nil || pending != 10 {
		t.Fatalf("affiliate pending = %d %v", pending, err)
	}

	// The bot's ledger row: net amount, affiliate, commission.
	st, err := f.dispatch(t, owner.ID, &tg.PaymentsGetStarsTransactionsRequest{Peer: &tg.InputPeerUser{UserID: f.bot.ID, AccessHash: f.bot.AccessHash}, Limit: 10})
	if err != nil {
		t.Fatalf("bot transactions: %v", err)
	}
	history := st.(*tg.PaymentsStarsStatus).History
	if len(history) != 1 {
		t.Fatalf("bot history = %+v", history)
	}
	row := history[0]
	if p, ok := row.GetStarrefCommissionPermille(); !ok || p != 200 {
		t.Fatalf("row permille = %d %v", p, ok)
	}
	if peer, ok := row.GetStarrefPeer(); !ok || peer.(*tg.PeerUser).UserID != affiliate.ID {
		t.Fatalf("row starref peer = %+v %v", peer, ok)
	}
	if amt, ok := row.GetStarrefAmount(); !ok || amt.(*tg.StarsAmount).Amount != 10 {
		t.Fatalf("row starref amount = %+v %v", amt, ok)
	}
	if amt := row.GetAmount().(*tg.StarsAmount).Amount; amt != 40 {
		t.Fatalf("row amount = %d, want 40", amt)
	}

	// Bot API: AffiliateInfo on the bot's own payment.
	entries, _, err := f.r.BotAPIGetStarTransactions(ctx, f.bot.ID, 0, 10)
	if err != nil {
		t.Fatalf("bot api transactions: %v", err)
	}
	var withRef int
	for _, e := range entries {
		if e.StarRef != nil {
			withRef++
			if e.StarRef.Affiliate.ID != affiliate.ID || e.StarRef.CommissionPermille != 200 || e.StarRef.CommissionAmount != 10 {
				t.Fatalf("bot api affiliate = %+v", e.StarRef)
			}
		}
	}
	if withRef != 1 {
		t.Fatalf("bot api entries with affiliate = %d (%+v)", withRef, entries)
	}

	// Stats on the affiliate side.
	stats, err := f.dispatch(t, affiliate.ID, &tg.PaymentsGetConnectedStarRefBotsRequest{Peer: self, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	list := stats.(*tg.PaymentsConnectedStarRefBots)
	if list.Count != 1 || list.ConnectedBots[0].Participants != 1 || list.ConnectedBots[0].Revenue != 10 {
		t.Fatalf("stats = %+v", list)
	}

	// Revoke: twice is STARREF_HASH_REVOKED, the link no longer binds.
	edit := &tg.PaymentsEditConnectedStarRefBotRequest{Peer: self, Link: link}
	edit.SetRevoked(true)
	if _, err := f.dispatch(t, stranger.ID, edit); err == nil {
		t.Fatal("stranger revoked the affiliate's link")
	}
	if _, err := f.dispatch(t, affiliate.ID, edit); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := f.dispatch(t, affiliate.ID, edit); !tgerr.Is(err, "STARREF_HASH_REVOKED") {
		t.Fatalf("revoke twice = %v", err)
	}
	if err := resolve(stranger.ID, code); !tgerr.Is(err, "STARREF_EXPIRED") {
		t.Fatalf("revoked referer = %v", err)
	}

	// Ending the program: end_date set, no change until it passes.
	ended, err := update(owner.ID, 0, 0)
	if err != nil {
		t.Fatalf("end program: %v", err)
	}
	if end, ok := ended.GetEndDate(); !ok || end <= 0 {
		t.Fatalf("end date = %d %v", end, ok)
	}
	if _, err := update(owner.ID, 300, 0); !tgerr.Is(err, "STARREF_AWAITING_END") {
		t.Fatalf("update while ending = %v", err)
	}
}
