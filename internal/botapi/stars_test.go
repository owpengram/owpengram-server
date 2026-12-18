package botapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type fakeStarsGateway struct {
	fakeBotAPIGateway
	balance int64
	entries []domain.BotStarsLedgerEntry
	users   []domain.User
	offset  int
	limit   int
}

func (f *fakeStarsGateway) BotAPIGetMyStarBalance(context.Context, int64) (int64, error) {
	return f.balance, nil
}

func (f *fakeStarsGateway) BotAPIGetStarTransactions(_ context.Context, _ int64, offset, limit int) ([]domain.BotStarsLedgerEntry, []domain.User, error) {
	f.offset, f.limit = offset, limit
	return f.entries, f.users, nil
}

func TestStarBalanceAndTransactions(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeStarsGateway{
		balance: 42,
		entries: []domain.BotStarsLedgerEntry{
			{ID: 1, PeerUserID: 2001, Amount: 30, Date: 100, Reason: domain.StarsReasonBotInvoice, ChargeID: "botinv-7", Payload: "order-1"},
			{ID: 2, PeerUserID: 2001, Amount: -30, Date: 200, Reason: domain.StarsReasonBotRefund, ChargeID: "botinv-7"},
			{ID: 3, Amount: -5, Date: 300, Reason: domain.StarsReasonAdjust},
		},
		users: []domain.User{{ID: 2001, FirstName: "Payer"}},
	}
	h := (&handler{bots: bots, gateway: gateway}).routes()

	rec := performBotAPIRequest(t, h, bots.profile, "getMyStarBalance", `{}`)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"ok\":true,\"result\":{\"amount\":42}}\n" {
		t.Fatalf("balance status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getStarTransactions", `{"offset":-3,"limit":500}`)
	if rec.Code != http.StatusOK || gateway.offset != 0 || gateway.limit != 100 {
		t.Fatalf("status=%d offset=%d limit=%d", rec.Code, gateway.offset, gateway.limit)
	}
	var resp struct {
		Result struct {
			Transactions []struct {
				ID       string         `json:"id"`
				Amount   int64          `json:"amount"`
				Date     int            `json:"date"`
				Source   map[string]any `json:"source"`
				Receiver map[string]any `json:"receiver"`
			} `json:"transactions"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	txs := resp.Result.Transactions
	if len(txs) != 3 {
		t.Fatalf("transactions = %s", rec.Body.String())
	}
	if txs[0].ID != "botinv-7" || txs[0].Amount != 30 || txs[0].Source["transaction_type"] != "invoice_payment" ||
		txs[0].Source["invoice_payload"] != "order-1" || txs[0].Receiver != nil {
		t.Fatalf("payment = %+v", txs[0])
	}
	if user, _ := txs[0].Source["user"].(map[string]any); user["id"] != float64(2001) {
		t.Fatalf("payment user = %+v", txs[0].Source)
	}
	if txs[1].Amount != 30 || txs[1].Receiver["type"] != "user" || txs[1].Source != nil {
		t.Fatalf("refund = %+v", txs[1])
	}
	if txs[2].Receiver["type"] != "other" || txs[2].ID != "wallet-3" {
		t.Fatalf("adjust = %+v", txs[2])
	}
}
