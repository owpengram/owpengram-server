package evm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/hdkey"
)

// TransferTopic is keccak256("Transfer(address,address,uint256)").
const TransferTopic = "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"

const (
	defaultMaxBlocksPerScan = 25
	// topicFilterLimit: up to this many token addresses go into the
	// eth_getLogs topic filter; beyond it the driver asks for every Transfer
	// of the token contracts and filters locally (long OR-lists are refused
	// by many public endpoints).
	topicFilterLimit = 100
)

// ErrChainMismatch: the RPC endpoint serves a different chain than the
// configured one (e.g. a mainnet URL configured for Sepolia).
var ErrChainMismatch = errors.New("rpc endpoint serves a different chain id")

// Driver watches one EVM chain.
type Driver struct {
	cfg       cryptopay.ChainConfig
	rpc       *Client
	root      *hdkey.ExtendedPublicKey
	maxBlocks int

	mu          sync.Mutex
	chainIDOK   bool
	chainIDErr  error
	chainIDTime time.Time
}

// Option configures a Driver.
type Option func(*Driver)

// WithMaxBlocksPerScan bounds how many blocks one Scan reads (catch-up speed
// vs. RPC load).
func WithMaxBlocksPerScan(n int) Option {
	return func(d *Driver) {
		if n > 0 {
			d.maxBlocks = n
		}
	}
}

// New returns a driver for cfg, deriving addresses under root (the external
// chain node, see hdkey.ExternalChain).
func New(cfg cryptopay.ChainConfig, root *hdkey.ExtendedPublicKey, opts ...Option) *Driver {
	d := &Driver{cfg: cfg, rpc: NewClient(cfg.RPCURL, 20*time.Second), root: root, maxBlocks: defaultMaxBlocksPerScan}
	for _, o := range opts {
		o(d)
	}
	return d
}

var _ cryptopay.Driver = (*Driver)(nil)

// Chain implements cryptopay.Driver.
func (d *Driver) Chain() cryptopay.ChainConfig { return d.cfg }

// DeriveAddress implements cryptopay.Driver: root/<i>, EIP-55 form.
func (d *Driver) DeriveAddress(i uint32) (string, error) {
	child, err := d.root.Child(i)
	if err != nil {
		return "", err
	}
	return hdkey.EthereumAddress(child.PublicKey()), nil
}

// NormalizeAddress implements cryptopay.Driver (lower-case hex).
func (d *Driver) NormalizeAddress(addr string) string {
	return strings.ToLower(strings.TrimSpace(addr))
}

// checkChainID verifies eth_chainId once (re-checked after a failure).
func (d *Driver) checkChainID(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.chainIDOK {
		return nil
	}
	if d.chainIDErr != nil && time.Since(d.chainIDTime) < time.Minute {
		return d.chainIDErr
	}
	id, err := d.rpc.ChainID(ctx)
	if err != nil {
		return err
	}
	if id != d.cfg.NetworkID {
		d.chainIDErr, d.chainIDTime = fmt.Errorf("%w: %s expects %d, endpoint reports %d", ErrChainMismatch, d.cfg.Key, d.cfg.NetworkID, id), time.Now()
		return d.chainIDErr
	}
	d.chainIDOK = true
	return nil
}

// Head implements cryptopay.Driver.
func (d *Driver) Head(ctx context.Context) (int64, error) {
	if err := d.checkChainID(ctx); err != nil {
		return 0, err
	}
	return d.rpc.BlockNumber(ctx)
}

type cursor struct {
	Height int64  `json:"h"`
	Hash   string `json:"x,omitempty"`
}

func decodeCursor(b []byte) cursor {
	var c cursor
	if len(b) > 0 {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func (c cursor) bytes() []byte {
	b, _ := json.Marshal(c)
	return b
}

// rewindDepth is how far the scan cursor moves back when the chain under it
// changed (a reorg): deeper than any credit depth, so every replaced block
// is scanned again.
func (d *Driver) rewindDepth() int64 { return int64(d.cfg.Confirmations)*2 + 6 }

// Scan implements cryptopay.Driver: native transfers from full blocks
// (tx.to == watched address), ERC-20 transfers from Transfer logs. The cursor
// remembers the last scanned block's hash; a parent-hash mismatch rewinds it.
func (d *Driver) Scan(ctx context.Context, raw []byte, watches []cryptopay.Watch) (cryptopay.ScanResult, error) {
	head, err := d.Head(ctx)
	if err != nil {
		return cryptopay.ScanResult{}, err
	}
	cur := decodeCursor(raw)
	if len(watches) == 0 {
		// Nothing to watch: keep the cursor at the head without reading blocks.
		next := cursor{Height: head}
		return cryptopay.ScanResult{Cursor: next.bytes(), Head: head, ScannedTo: head}, nil
	}
	// Continue after the cursor; a fresh watch (a new invoice) also covers
	// its own start, which may lie before the cursor. Without a cursor, start
	// at the oldest watch.
	from := cur.Height + 1
	native := map[string]bool{}
	tokens := map[string]map[string]bool{} // contract -> addresses
	for i, w := range watches {
		switch {
		case cur.Height <= 0 && (i == 0 || w.FromHeight < from):
			from = w.FromHeight
		case cur.Height > 0 && w.Fresh && w.FromHeight < from:
			from = w.FromHeight
		}
		addr := d.NormalizeAddress(w.Address)
		if w.Asset.Native() {
			native[addr] = true
			continue
		}
		c := strings.ToLower(w.Asset.Contract)
		if tokens[c] == nil {
			tokens[c] = map[string]bool{}
		}
		tokens[c][addr] = true
	}
	if from < 0 {
		from = 0
	}
	if from > head {
		return cryptopay.ScanResult{Cursor: cur.bytes(), Head: head, ScannedTo: cur.Height}, nil
	}
	to := from + int64(d.maxBlocks) - 1
	if to > head {
		to = head
	}
	checkParent := cur.Hash != "" && from == cur.Height+1

	var transfers []cryptopay.Transfer
	hashes := map[int64]string{}
	lastHash := ""
	scannedTo := from - 1
	for n := from; n <= to; n++ {
		blk, err := d.rpc.BlockByNumber(ctx, n, len(native) > 0)
		if err != nil {
			return cryptopay.ScanResult{}, err
		}
		if blk == nil {
			break // the node is behind its own eth_blockNumber; next time
		}
		hash := strings.ToLower(blk.Hash)
		parent := strings.ToLower(blk.ParentHash)
		if n == from && checkParent && parent != strings.ToLower(cur.Hash) {
			// The block we scanned last was replaced: rewind and rescan.
			back := cur.Height - d.rewindDepth()
			if back < 0 {
				back = 0
			}
			next := cursor{Height: back}
			return cryptopay.ScanResult{Cursor: next.bytes(), Head: head, ScannedTo: 0}, nil
		}
		if n > from && parent != lastHash {
			break // changed while we were reading; continue from here next time
		}
		if len(native) > 0 {
			for _, rawTx := range blk.Transactions {
				var tx Tx
				if err := json.Unmarshal(rawTx, &tx); err != nil {
					return cryptopay.ScanResult{}, fmt.Errorf("decode block %d transaction: %w", n, err)
				}
				to := d.NormalizeAddress(tx.To)
				if to == "" || !native[to] {
					continue
				}
				value, err := ParseBig(tx.Value)
				if err != nil || value.Sign() <= 0 {
					continue
				}
				transfers = append(transfers, cryptopay.Transfer{
					Address: to, Asset: d.cfg.Native, TxHash: strings.ToLower(tx.Hash), TxIndex: 0, LogIndex: -1,
					Amount: value, Height: n, BlockHash: hash,
				})
			}
		}
		hashes[n] = hash
		lastHash = hash
		scannedTo = n
	}
	if scannedTo < from {
		return cryptopay.ScanResult{Cursor: cur.bytes(), Head: head, ScannedTo: cur.Height}, nil
	}
	if len(tokens) > 0 {
		tt, err := d.scanTokenLogs(ctx, from, scannedTo, tokens, hashes)
		if err != nil {
			return cryptopay.ScanResult{}, err
		}
		transfers = append(transfers, tt...)
	}
	next := cursor{Height: scannedTo, Hash: lastHash}
	return cryptopay.ScanResult{Cursor: next.bytes(), Head: head, ScannedTo: scannedTo, Transfers: transfers}, nil
}

func (d *Driver) tokenAsset(contract string) (cryptopay.Asset, bool) {
	for _, t := range d.cfg.Tokens {
		if strings.EqualFold(t.Contract, contract) {
			return t, true
		}
	}
	return cryptopay.Asset{}, false
}

func addressTopic(addr string) string {
	return "0x000000000000000000000000" + strings.TrimPrefix(strings.ToLower(addr), "0x")
}

func topicAddress(topic string) string {
	t := strings.ToLower(strings.TrimPrefix(topic, "0x"))
	if len(t) != 64 {
		return ""
	}
	return "0x" + t[24:]
}

func (d *Driver) scanTokenLogs(ctx context.Context, from, to int64, tokens map[string]map[string]bool, hashes map[int64]string) ([]cryptopay.Transfer, error) {
	contracts := make([]string, 0, len(tokens))
	var addrs []string
	for c, set := range tokens {
		contracts = append(contracts, c)
		for a := range set {
			addrs = append(addrs, a)
		}
	}
	sort.Strings(contracts)
	sort.Strings(addrs)
	topics := []any{TransferTopic}
	if len(addrs) <= topicFilterLimit {
		list := make([]string, len(addrs))
		for i, a := range addrs {
			list[i] = addressTopic(a)
		}
		topics = append(topics, nil, list)
	}
	logs, err := d.rpc.Logs(ctx, LogFilter{FromBlock: Quantity(uint64(from)), ToBlock: Quantity(uint64(to)), Address: contracts, Topics: topics})
	if err != nil {
		return nil, err
	}
	type key struct{ tx, contract, addr string }
	groups := map[key][]Log{}
	var order []key
	for _, l := range logs {
		if l.Removed || len(l.Topics) < 3 || !strings.EqualFold(l.Topics[0], TransferTopic) {
			continue
		}
		contract := strings.ToLower(l.Address)
		addr := topicAddress(l.Topics[2])
		if tokens[contract] == nil || !tokens[contract][addr] {
			continue
		}
		n, err := ParseQuantity(l.BlockNumber)
		if err != nil {
			continue
		}
		if want := hashes[int64(n)]; want != "" && want != strings.ToLower(l.BlockHash) {
			return nil, fmt.Errorf("block %d changed during the scan (reorg), retrying", n)
		}
		k := key{tx: strings.ToLower(l.TransactionHash), contract: contract, addr: addr}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], l)
	}
	var out []cryptopay.Transfer
	for _, k := range order {
		ls := groups[k]
		sort.Slice(ls, func(i, j int) bool { return logIndex(ls[i]) < logIndex(ls[j]) })
		asset, ok := d.tokenAsset(k.contract)
		if !ok {
			continue
		}
		for i, l := range ls {
			amount, err := ParseBig(l.Data)
			if err != nil || amount.Sign() <= 0 {
				continue
			}
			n, _ := ParseQuantity(l.BlockNumber)
			out = append(out, cryptopay.Transfer{
				Address: k.addr, Asset: asset, TxHash: k.tx, TxIndex: i, LogIndex: logIndex(l),
				Amount: amount, Height: int64(n), BlockHash: strings.ToLower(l.BlockHash),
			})
		}
	}
	return out, nil
}

func logIndex(l Log) int {
	n, err := ParseQuantity(l.LogIndex)
	if err != nil {
		return -1
	}
	return int(n)
}

// Check implements cryptopay.Driver via transaction receipts: a missing
// receipt means the transaction is not in the canonical chain (anymore).
func (d *Driver) Check(ctx context.Context, head int64, refs []cryptopay.TransferRef) ([]cryptopay.TransferState, error) {
	if err := d.checkChainID(ctx); err != nil {
		return nil, err
	}
	receipts := map[string]*Receipt{}
	out := make([]cryptopay.TransferState, len(refs))
	for i, ref := range refs {
		h := strings.ToLower(ref.TxHash)
		r, ok := receipts[h]
		if !ok {
			var err error
			if r, err = d.rpc.TransactionReceipt(ctx, h); err != nil {
				return nil, err
			}
			receipts[h] = r
		}
		if r == nil || r.BlockNumber == "" {
			continue // Found=false
		}
		height, err := ParseQuantity(r.BlockNumber)
		if err != nil {
			return nil, fmt.Errorf("receipt %s: %w", h, err)
		}
		st := cryptopay.TransferState{
			Found:         true,
			Height:        int64(height),
			BlockHash:     strings.ToLower(r.BlockHash),
			Confirmations: confirmations(head, int64(height)),
		}
		if status, err := ParseQuantity(r.Status); err == nil && status == 0 && r.Status != "" {
			st.Failed = true
		}
		if !ref.Asset.Native() && !st.Failed {
			var matching []Log
			addr := d.NormalizeAddress(ref.Address)
			for _, l := range r.Logs {
				if l.Removed || len(l.Topics) < 3 || !strings.EqualFold(l.Topics[0], TransferTopic) ||
					!strings.EqualFold(l.Address, ref.Asset.Contract) || topicAddress(l.Topics[2]) != addr {
					continue
				}
				matching = append(matching, l)
			}
			sort.Slice(matching, func(i, j int) bool { return logIndex(matching[i]) < logIndex(matching[j]) })
			if ref.TxIndex >= len(matching) {
				continue // the transfer is gone from this tx: Found=false
			}
			amount, err := ParseBig(matching[ref.TxIndex].Data)
			if err != nil {
				return nil, fmt.Errorf("receipt %s: %w", h, err)
			}
			st.Amount = amount
		}
		out[i] = st
	}
	return out, nil
}

func confirmations(head, height int64) int64 {
	if height <= 0 {
		return 0
	}
	if head < height {
		return 1
	}
	return head - height + 1
}

// PaymentURI implements cryptopay.Driver with EIP-681 links:
//
//	native: ethereum:<address>@<chainId>?value=<wei>
//	ERC-20: ethereum:<token>@<chainId>/transfer?address=<address>&uint256=<units>
func (d *Driver) PaymentURI(asset cryptopay.Asset, address string, amount *big.Int) string {
	if amount == nil {
		amount = new(big.Int)
	}
	if asset.Native() {
		return fmt.Sprintf("ethereum:%s@%d?value=%s", address, d.cfg.NetworkID, amount.String())
	}
	return fmt.Sprintf("ethereum:%s@%d/transfer?address=%s&uint256=%s", hdkey.ChecksumAddress(asset.Contract), d.cfg.NetworkID, address, amount.String())
}
