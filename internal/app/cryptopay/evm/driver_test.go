package evm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/hdkey"
)

// fakeNode is a tiny JSON-RPC Ethereum node: a list of blocks (index =
// height), each with native transfers and token logs.
type fakeNode struct {
	mu       sync.Mutex
	chainID  uint64
	blocks   []fakeBlock
	failNext int // answer this many calls with HTTP 500
	rpcErr   string
	calls    map[string]int
	lastLogs LogFilter
}

type fakeTx struct {
	hash, to string
	value    *big.Int
	status   uint64
}

type fakeLog struct {
	contract, to, txHash string
	amount               *big.Int
	logIndex             int
}

type fakeBlock struct {
	hash, parent string
	txs          []fakeTx
	logs         []fakeLog
}

func newFakeNode(n int) *fakeNode {
	f := &fakeNode{chainID: 11155111, calls: map[string]int{}}
	for i := 0; i < n; i++ {
		f.appendBlock("a")
	}
	return f
}

func (f *fakeNode) appendBlock(fork string) int64 {
	h := int64(len(f.blocks))
	parent := "0x0"
	if h > 0 {
		parent = f.blocks[h-1].hash
	}
	f.blocks = append(f.blocks, fakeBlock{hash: fmt.Sprintf("0x%s%062x", fork[:1], h), parent: parent})
	return h
}

// reorg replaces every block from height on with a fresh fork.
func (f *fakeNode) reorg(from int64, fork string) {
	n := len(f.blocks)
	f.blocks = f.blocks[:from]
	for len(f.blocks) < n {
		f.appendBlock(fork)
	}
}

func (f *fakeNode) find(txHash string) (int64, *fakeBlock) {
	for i := range f.blocks {
		for _, t := range f.blocks[i].txs {
			if t.hash == txHash {
				return int64(i), &f.blocks[i]
			}
		}
		for _, l := range f.blocks[i].logs {
			if l.txHash == txHash {
				return int64(i), &f.blocks[i]
			}
		}
	}
	return -1, nil
}

func word(n *big.Int) string { return fmt.Sprintf("0x%064x", n) }

func (f *fakeNode) logJSON(l fakeLog, height int64, b *fakeBlock) map[string]any {
	return map[string]any{
		"address": l.contract,
		"topics":  []string{TransferTopic, addressTopic("0x00000000000000000000000000000000000000ff"), addressTopic(l.to)},
		"data":    word(l.amount), "blockNumber": Quantity(uint64(height)), "blockHash": b.hash,
		"transactionHash": l.txHash, "logIndex": Quantity(uint64(l.logIndex)), "removed": false,
	}
}

func (f *fakeNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	var req struct {
		ID     json.RawMessage   `json:"id"`
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	f.calls[req.Method]++
	if f.failNext > 0 {
		f.failNext--
		http.Error(w, "upstream exploded", http.StatusInternalServerError)
		return
	}
	reply := func(result any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	if f.rpcErr != "" {
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32005, "message": f.rpcErr}})
		return
	}
	head := int64(len(f.blocks) - 1)
	switch req.Method {
	case "eth_chainId":
		reply(Quantity(f.chainID))
	case "eth_blockNumber":
		reply(Quantity(uint64(head)))
	case "eth_getBlockByNumber":
		var tag string
		_ = json.Unmarshal(req.Params[0], &tag)
		n, _ := ParseQuantity(tag)
		if int64(n) > head {
			reply(nil)
			return
		}
		b := f.blocks[n]
		txs := []any{}
		for _, t := range b.txs {
			txs = append(txs, map[string]any{"hash": t.hash, "to": t.to, "value": BigQuantity(t.value)})
		}
		reply(map[string]any{"number": Quantity(n), "hash": b.hash, "parentHash": b.parent, "transactions": txs})
	case "eth_getLogs":
		var filter LogFilter
		_ = json.Unmarshal(req.Params[0], &filter)
		f.lastLogs = filter
		from, _ := ParseQuantity(filter.FromBlock)
		to, _ := ParseQuantity(filter.ToBlock)
		out := []any{}
		for h := from; h <= to && int64(h) <= head; h++ {
			b := &f.blocks[h]
			for _, l := range b.logs {
				out = append(out, f.logJSON(l, int64(h), b))
			}
		}
		reply(out)
	case "eth_getTransactionReceipt":
		var hash string
		_ = json.Unmarshal(req.Params[0], &hash)
		h, b := f.find(hash)
		if b == nil {
			reply(nil)
			return
		}
		status := uint64(1)
		logs := []any{}
		for _, t := range b.txs {
			if t.hash == hash && t.status == 2 {
				status = 0
			}
		}
		for _, l := range b.logs {
			if l.txHash == hash {
				logs = append(logs, f.logJSON(l, h, b))
			}
		}
		reply(map[string]any{"status": Quantity(status), "blockNumber": Quantity(uint64(h)), "blockHash": b.hash, "logs": logs})
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
	}
}

const (
	usdcContract = "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238"
	addrA        = "0x00000000000000000000000000000000000000a1"
	addrB        = "0x00000000000000000000000000000000000000b2"
)

func testDriver(t *testing.T, node *fakeNode, opts ...Option) *Driver {
	t.Helper()
	srv := httptest.NewServer(node)
	t.Cleanup(srv.Close)
	native := cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18}
	cfg := cryptopay.ChainConfig{
		Key: "sepolia", Kind: "evm", Name: "Sepolia", NetworkID: 11155111, Testnet: true,
		RPCURL: srv.URL + "/v3/secret-api-key", Confirmations: 3, Native: native,
		Tokens: []cryptopay.Asset{{Chain: "sepolia", Symbol: "USDC", Decimals: 6, Contract: usdcContract}},
	}
	root, err := hdkey.Parse("xpub661MyMwAqRbcFW31YEwpkMuc5THy2PSt5bDMsktWQcFF8syAmRUapSCGu8ED9W6oDMSgv6Zz8idoc4a6mr8BDzTJY47LJhkJ8UB7WEGuduB")
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, root, opts...)
}

func nativeWatch(addr string, from int64) cryptopay.Watch {
	return cryptopay.Watch{InvoiceID: 1, Address: addr, Asset: cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18}, FromHeight: from, Fresh: true}
}

func usdcWatch(addr string, from int64) cryptopay.Watch {
	return cryptopay.Watch{InvoiceID: 2, Address: addr, Asset: cryptopay.Asset{Chain: "sepolia", Symbol: "USDC", Decimals: 6, Contract: usdcContract}, FromHeight: from, Fresh: true}
}

func TestScanFindsNativeTransfersAndCountsConfirmations(t *testing.T) {
	node := newFakeNode(10)
	node.blocks[8].txs = append(node.blocks[8].txs,
		fakeTx{hash: "0xt1", to: strings.ToUpper(addrA[:2]) + addrA[2:], value: big.NewInt(5e15)},
		fakeTx{hash: "0xt2", to: addrB, value: big.NewInt(7)}, // not watched
		fakeTx{hash: "0xt3", to: "", value: big.NewInt(9)},    // contract creation
	)
	d := testDriver(t, node)
	ctx := context.Background()
	res, err := d.Scan(ctx, nil, []cryptopay.Watch{nativeWatch(addrA, 7)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Head != 9 || res.ScannedTo != 9 || len(res.Transfers) != 1 {
		t.Fatalf("scan = %+v", res)
	}
	tr := res.Transfers[0]
	if tr.TxHash != "0xt1" || tr.Address != addrA || tr.Amount.Int64() != 5e15 || tr.Height != 8 {
		t.Fatalf("transfer = %+v", tr)
	}
	// Continue from the cursor: nothing new, no block re-read.
	before := node.calls["eth_getBlockByNumber"]
	res2, err := d.Scan(ctx, res.Cursor, []cryptopay.Watch{{Address: addrA, Asset: tr.Asset, FromHeight: 7}})
	if err != nil || len(res2.Transfers) != 0 || node.calls["eth_getBlockByNumber"] != before {
		t.Fatalf("rescan: %+v err=%v calls=%d->%d", res2, err, before, node.calls["eth_getBlockByNumber"])
	}
	node.appendBlock("a")
	states, err := d.Check(ctx, 10, []cryptopay.TransferRef{{TxHash: "0xt1", Address: addrA, Asset: tr.Asset}})
	if err != nil {
		t.Fatal(err)
	}
	if !states[0].Found || states[0].Confirmations != 3 || states[0].Height != 8 || states[0].Failed {
		t.Fatalf("state = %+v", states[0])
	}
}

func TestScanCatchesUpInBoundedSteps(t *testing.T) {
	node := newFakeNode(60)
	node.blocks[55].txs = []fakeTx{{hash: "0xlate", to: addrA, value: big.NewInt(1)}}
	d := testDriver(t, node, WithMaxBlocksPerScan(20))
	ctx := context.Background()
	var cursor []byte
	var found int
	for i := 0; i < 5; i++ {
		w := nativeWatch(addrA, 10)
		w.Fresh = i == 0 // the watcher clears Fresh once the invoice was scanned
		res, err := d.Scan(ctx, cursor, []cryptopay.Watch{w})
		if err != nil {
			t.Fatal(err)
		}
		found += len(res.Transfers)
		cursor = res.Cursor
	}
	if found != 1 || decodeCursor(cursor).Height != 59 {
		t.Fatalf("found=%d cursor=%s", found, cursor)
	}
}

func TestScanTokenTransfersFromLogs(t *testing.T) {
	node := newFakeNode(10)
	node.blocks[9].logs = []fakeLog{
		{contract: usdcContract, to: addrA, txHash: "0xu1", amount: big.NewInt(1_000_000), logIndex: 4},
		{contract: usdcContract, to: addrA, txHash: "0xu1", amount: big.NewInt(990_000), logIndex: 7},
		{contract: usdcContract, to: addrB, txHash: "0xu2", amount: big.NewInt(5), logIndex: 8},
		{contract: "0x00000000000000000000000000000000000000cc", to: addrA, txHash: "0xu3", amount: big.NewInt(5), logIndex: 9},
	}
	d := testDriver(t, node)
	ctx := context.Background()
	res, err := d.Scan(ctx, nil, []cryptopay.Watch{usdcWatch(addrA, 8)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Transfers) != 2 {
		t.Fatalf("transfers = %+v", res.Transfers)
	}
	if res.Transfers[0].TxIndex != 0 || res.Transfers[1].TxIndex != 1 || res.Transfers[1].Amount.Int64() != 990_000 || res.Transfers[0].Asset.Symbol != "USDC" {
		t.Fatalf("ordinals/amounts: %+v", res.Transfers)
	}
	if len(node.lastLogs.Topics) != 3 || len(node.lastLogs.Address) != 1 {
		t.Fatalf("log filter = %+v", node.lastLogs)
	}
	asset := res.Transfers[1].Asset
	states, err := d.Check(ctx, 11, []cryptopay.TransferRef{
		{TxHash: "0xu1", TxIndex: 1, Address: addrA, Asset: asset},
		{TxHash: "0xu1", TxIndex: 5, Address: addrA, Asset: asset},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !states[0].Found || states[0].Amount.Int64() != 990_000 || states[0].Confirmations != 3 || states[1].Found {
		t.Fatalf("states = %+v", states)
	}
}

func TestReorgRewindsCursorAndDropsTransfer(t *testing.T) {
	node := newFakeNode(10)
	node.blocks[8].txs = []fakeTx{{hash: "0xt1", to: addrA, value: big.NewInt(1)}}
	d := testDriver(t, node)
	ctx := context.Background()
	res, err := d.Scan(ctx, nil, []cryptopay.Watch{nativeWatch(addrA, 5)})
	if err != nil || len(res.Transfers) != 1 {
		t.Fatalf("scan: %+v %v", res, err)
	}
	// Blocks 8.. are replaced (the transfer is gone) and the chain grows.
	node.reorg(8, "b")
	node.appendBlock("b")
	res2, err := d.Scan(ctx, res.Cursor, []cryptopay.Watch{{Address: addrA, Asset: res.Transfers[0].Asset, FromHeight: 5}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Transfers) != 0 || decodeCursor(res2.Cursor).Height >= 8 {
		t.Fatalf("no rewind: %+v cursor=%s", res2, res2.Cursor)
	}
	states, err := d.Check(ctx, 10, []cryptopay.TransferRef{{TxHash: "0xt1", Address: addrA, Asset: res.Transfers[0].Asset}})
	if err != nil || states[0].Found {
		t.Fatalf("dropped tx still found: %+v %v", states, err)
	}
	// Rescanning from the rewound cursor walks the new fork cleanly.
	res3, err := d.Scan(ctx, res2.Cursor, []cryptopay.Watch{{Address: addrA, Asset: res.Transfers[0].Asset, FromHeight: 5}})
	if err != nil || res3.ScannedTo != 10 || len(res3.Transfers) != 0 {
		t.Fatalf("rescan: %+v %v", res3, err)
	}
}

func TestFailedTransactionReported(t *testing.T) {
	node := newFakeNode(5)
	node.blocks[4].txs = []fakeTx{{hash: "0xbad", to: addrA, value: big.NewInt(1), status: 2}}
	d := testDriver(t, node)
	states, err := d.Check(context.Background(), 4, []cryptopay.TransferRef{{TxHash: "0xbad", Address: addrA, Asset: cryptopay.Asset{Chain: "sepolia", Symbol: "ETH"}}})
	if err != nil || !states[0].Found || !states[0].Failed {
		t.Fatalf("states = %+v err=%v", states, err)
	}
}

func TestRPCErrorsAreReportedWithoutTheEndpoint(t *testing.T) {
	node := newFakeNode(5)
	d := testDriver(t, node)
	ctx := context.Background()
	node.failNext = 1
	_, err := d.Head(ctx)
	if err == nil || strings.Contains(err.Error(), "secret-api-key") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("http 500: %v", err)
	}
	node.rpcErr = "limit exceeded"
	_, err = d.Scan(ctx, nil, []cryptopay.Watch{nativeWatch(addrA, 1)})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32005 {
		t.Fatalf("rpc error: %v", err)
	}
	node.rpcErr = ""
	// Endpoint unreachable: the transport error carries no URL either.
	dead := New(d.cfg, d.root)
	dead.rpc = NewClient("http://127.0.0.1:1/v3/secret-api-key", 0)
	if _, err := dead.Head(ctx); err == nil || strings.Contains(err.Error(), "secret-api-key") {
		t.Fatalf("dial error: %v", err)
	}
}

func TestChainIDMismatchRefused(t *testing.T) {
	node := newFakeNode(5)
	node.chainID = 1 // a mainnet endpoint configured for Sepolia
	d := testDriver(t, node)
	if _, err := d.Head(context.Background()); !errors.Is(err, ErrChainMismatch) {
		t.Fatalf("err = %v", err)
	}
	if _, err := d.Scan(context.Background(), nil, []cryptopay.Watch{nativeWatch(addrA, 1)}); !errors.Is(err, ErrChainMismatch) {
		t.Fatalf("scan err = %v", err)
	}
}

func TestEmptyWatchListFastForwards(t *testing.T) {
	node := newFakeNode(50)
	d := testDriver(t, node)
	res, err := d.Scan(context.Background(), nil, nil)
	if err != nil || decodeCursor(res.Cursor).Height != 49 || node.calls["eth_getBlockByNumber"] != 0 {
		t.Fatalf("res=%+v err=%v calls=%v", res, err, node.calls)
	}
}

func TestPaymentURIAndAddresses(t *testing.T) {
	d := testDriver(t, newFakeNode(1))
	a0, err := d.DeriveAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	a1, _ := d.DeriveAddress(1)
	if a0 == a1 || len(a0) != 42 || a0 != hdkey.ChecksumAddress(a0) {
		t.Fatalf("addresses %s %s", a0, a1)
	}
	eth := cryptopay.Asset{Chain: "sepolia", Symbol: "ETH", Decimals: 18}
	if got := d.PaymentURI(eth, a0, big.NewInt(2997000000000000)); got != "ethereum:"+a0+"@11155111?value=2997000000000000" {
		t.Fatalf("native uri = %s", got)
	}
	usdc := cryptopay.Asset{Chain: "sepolia", Symbol: "USDC", Decimals: 6, Contract: usdcContract}
	want := "ethereum:0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238@11155111/transfer?address=" + a0 + "&uint256=1990000"
	if got := d.PaymentURI(usdc, a0, big.NewInt(1990000)); got != want {
		t.Fatalf("token uri = %s", got)
	}
}
