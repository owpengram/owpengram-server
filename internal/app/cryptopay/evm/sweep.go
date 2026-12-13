package evm

// Sweep plans and transactions: the public half of moving the coins off the
// deposit addresses. Everything here works without a private key -- building
// the unsigned transactions of a plan, decoding a signed transaction and
// recovering its sender -- so both the server (admin wallet: plan, check,
// broadcast) and the offline cmd/cryptopay-sweep tool share it. Signing
// happens elsewhere: in the operator's browser (admin wallet) or in the
// offline tool, never on the server.

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"

	"telesrv/internal/app/cryptopay/hdkey"
)

const (
	// NativeTransferGas is the gas of a plain value transfer.
	NativeTransferGas = 21000
	// DefaultTokenGas is the gas limit of an ERC-20 transfer unless the
	// node's estimate (+30%) is higher.
	DefaultTokenGas = 90000
	// MaxSweepGas bounds the gas limit a sweep transaction may carry.
	MaxSweepGas = 500000
)

// Plan is the input of a sweep: the addresses holding funds with their
// balances and nonces, the gas price and the destination. It holds no
// secret. cmd/cryptopay-sweep writes it as plan.json.
type Plan struct {
	ChainID   uint64       `json:"chain_id"`
	To        string       `json:"to"`
	GasPrice  string       `json:"gas_price_wei"`
	Tokens    []PlanToken  `json:"tokens,omitempty"`
	XPub      string       `json:"xpub,omitempty"`
	Addresses []PlanSource `json:"addresses"`
	CreatedAt time.Time    `json:"created_at"`

	// LegacyToken is the single "token" of plans written before multi-token
	// sweeps; Normalize folds it into Tokens.
	LegacyToken *PlanToken `json:"token,omitempty"`
}

// PlanToken is an ERC-20 swept before the native coin.
type PlanToken struct {
	Symbol   string `json:"symbol"`
	Contract string `json:"contract"`
	Decimals int    `json:"decimals"`
	Gas      uint64 `json:"gas_limit"`
}

// PlanSource is one deposit address with something on it.
type PlanSource struct {
	Index   int64  `json:"index"`
	Address string `json:"address"`
	Nonce   uint64 `json:"nonce"`
	Balance string `json:"balance_wei"`
	// TokenBalances maps a token contract (lower-case) to its raw balance.
	TokenBalances map[string]string `json:"token_balances,omitempty"`

	// LegacyTokenBalance belongs to Plan.LegacyToken (old plan files).
	LegacyTokenBalance string `json:"token_balance,omitempty"`
}

// Normalize lower-cases token contracts and folds an old single-token plan
// into the multi-token form.
func (p *Plan) Normalize() {
	if p.LegacyToken != nil {
		p.Tokens = append([]PlanToken{*p.LegacyToken}, p.Tokens...)
		for i := range p.Addresses {
			if b := p.Addresses[i].LegacyTokenBalance; b != "" {
				if p.Addresses[i].TokenBalances == nil {
					p.Addresses[i].TokenBalances = map[string]string{}
				}
				p.Addresses[i].TokenBalances[strings.ToLower(p.LegacyToken.Contract)] = b
			}
			p.Addresses[i].LegacyTokenBalance = ""
		}
		p.LegacyToken = nil
	}
	for i := range p.Tokens {
		p.Tokens[i].Contract = strings.ToLower(p.Tokens[i].Contract)
	}
	for i := range p.Addresses {
		if len(p.Addresses[i].TokenBalances) == 0 {
			continue
		}
		norm := make(map[string]string, len(p.Addresses[i].TokenBalances))
		for k, v := range p.Addresses[i].TokenBalances {
			norm[strings.ToLower(k)] = v
		}
		p.Addresses[i].TokenBalances = norm
	}
}

// PlannedTx is one unsigned transfer a plan implies.
type PlannedTx struct {
	Index    int64
	From     string
	Tx       LegacyTx
	Kind     string // "token" or "native"
	Symbol   string // token symbol; "" for the native coin
	Contract string // token contract; "" for the native coin
	Decimals int    // token decimals; 0 for the native coin
	Amount   *big.Int
	// Fee is the most this transaction can cost in native coin (gas limit x
	// gas price).
	Fee  *big.Int
	What string
}

func parseDec(s string) *big.Int {
	n, ok := new(big.Int).SetString(strings.TrimSpace(s), 10)
	if !ok || n.Sign() < 0 {
		return new(big.Int)
	}
	return n
}

// BuildTransfers turns a plan into transactions: per address, first every
// token it holds (when it can pay that transfer's gas), then all remaining
// native coin minus the gas of that last transfer. Dust smaller than the fee
// stays; a token without gas money is reported in the notes.
func BuildTransfers(p Plan) ([]PlannedTx, []string, error) {
	p.Normalize()
	gp := parseDec(p.GasPrice)
	if gp.Sign() <= 0 {
		return nil, nil, errors.New("plan: gas price must be positive")
	}
	to, err := AddressBytes(p.To)
	if err != nil {
		return nil, nil, fmt.Errorf("plan: destination: %w", err)
	}
	tokens := make([]PlanToken, 0, len(p.Tokens))
	for _, t := range p.Tokens {
		if _, err := AddressBytes(t.Contract); err != nil {
			return nil, nil, fmt.Errorf("plan: %s contract: %w", t.Symbol, err)
		}
		if t.Gas == 0 || t.Gas > MaxSweepGas {
			return nil, nil, fmt.Errorf("plan: %s gas limit out of range", t.Symbol)
		}
		tokens = append(tokens, t)
	}
	var out []PlannedTx
	var notes []string
	for _, src := range p.Addresses {
		bal := parseDec(src.Balance)
		nonce := src.Nonce
		for _, tok := range tokens {
			tb := parseDec(src.TokenBalances[tok.Contract])
			if tb.Sign() <= 0 {
				continue
			}
			cost := new(big.Int).Mul(gp, new(big.Int).SetUint64(tok.Gas))
			if bal.Cmp(cost) < 0 {
				notes = append(notes, fmt.Sprintf("index %d (%s) holds %s but needs %s wei for gas: send it a little native coin, then plan again",
					src.Index, src.Address, tok.Symbol, cost))
				continue
			}
			contract, _ := AddressBytes(tok.Contract)
			out = append(out, PlannedTx{
				Index: src.Index, From: src.Address, Kind: "token", Symbol: tok.Symbol, Contract: tok.Contract, Decimals: tok.Decimals,
				Amount: new(big.Int).Set(tb), Fee: cost,
				Tx: LegacyTx{Nonce: nonce, GasPrice: new(big.Int).Set(gp), Gas: tok.Gas, To: contract, Value: new(big.Int),
					Data: ERC20TransferData(to, tb)},
				What: fmt.Sprintf("%s raw units %s", tok.Symbol, tb),
			})
			nonce++
			bal.Sub(bal, cost)
		}
		fee := new(big.Int).Mul(gp, big.NewInt(NativeTransferGas))
		if bal.Cmp(fee) > 0 {
			value := new(big.Int).Sub(bal, fee)
			out = append(out, PlannedTx{
				Index: src.Index, From: src.Address, Kind: "native", Amount: value, Fee: fee,
				Tx:   LegacyTx{Nonce: nonce, GasPrice: new(big.Int).Set(gp), Gas: NativeTransferGas, To: append([]byte(nil), to...), Value: new(big.Int).Set(value)},
				What: "native wei " + value.String(),
			})
		} else if bal.Sign() > 0 {
			notes = append(notes, fmt.Sprintf("index %d (%s): %s wei is not worth the %s wei fee, left in place", src.Index, src.Address, bal, fee))
		}
	}
	return out, notes, nil
}

// SweepRPC is the JSON-RPC subset a sweep needs (Client implements it).
type SweepRPC interface {
	ChainID(ctx context.Context) (uint64, error)
	GasPrice(ctx context.Context) (*big.Int, error)
	Balance(ctx context.Context, addr string) (*big.Int, error)
	TokenBalance(ctx context.Context, contract, addr string) (*big.Int, error)
	NonceAt(ctx context.Context, addr string) (uint64, error)
	EstimateGas(ctx context.Context, from, to, data string) (uint64, error)
	SendRawTransaction(ctx context.Context, rawHex string) (string, error)
}

// SweepSource is a deposit address to look at.
type SweepSource struct {
	Index   int64
	Address string
}

// PlanOptions tunes PlanSweep.
type PlanOptions struct {
	// GasPrice overrides the node's gas price (+20%) when set.
	GasPrice *big.Int
}

// PlanSweep reads balances, token balances and nonces of sources over rpc
// and returns the plan of moving everything to to. Addresses without funds
// are left out. The endpoint must serve chainID.
func PlanSweep(ctx context.Context, rpc SweepRPC, chainID uint64, to string, sources []SweepSource, tokens []PlanToken, opts PlanOptions) (Plan, error) {
	if _, err := AddressBytes(to); err != nil {
		return Plan{}, fmt.Errorf("destination: %w", err)
	}
	gotID, err := rpc.ChainID(ctx)
	if err != nil {
		return Plan{}, err
	}
	if gotID != chainID {
		return Plan{}, fmt.Errorf("%w: the endpoint serves chain %d, not %d", ErrChainMismatch, gotID, chainID)
	}
	plan := Plan{ChainID: chainID, To: hdkey.ChecksumAddress(to), CreatedAt: time.Now().UTC()}
	gp := opts.GasPrice
	if gp == nil || gp.Sign() <= 0 {
		if gp, err = rpc.GasPrice(ctx); err != nil {
			return Plan{}, err
		}
		gp = new(big.Int).Mul(gp, big.NewInt(12))
		gp.Div(gp, big.NewInt(10))
		if gp.Sign() <= 0 {
			gp = big.NewInt(1)
		}
	}
	plan.GasPrice = gp.String()
	for _, t := range tokens {
		t.Contract = strings.ToLower(t.Contract)
		if t.Gas == 0 {
			t.Gas = DefaultTokenGas
		}
		plan.Tokens = append(plan.Tokens, t)
	}
	toBytes, _ := AddressBytes(to)
	for _, s := range sources {
		bal, err := rpc.Balance(ctx, s.Address)
		if err != nil {
			return Plan{}, err
		}
		src := PlanSource{Index: s.Index, Address: hdkey.ChecksumAddress(s.Address), Balance: bal.String()}
		anyToken := false
		for i := range plan.Tokens {
			tok := &plan.Tokens[i]
			tb, err := rpc.TokenBalance(ctx, tok.Contract, s.Address)
			if err != nil {
				return Plan{}, fmt.Errorf("%s balanceOf %s: %w", tok.Symbol, s.Address, err)
			}
			if tb.Sign() <= 0 {
				continue
			}
			anyToken = true
			if src.TokenBalances == nil {
				src.TokenBalances = map[string]string{}
			}
			src.TokenBalances[tok.Contract] = tb.String()
			if est, err := rpc.EstimateGas(ctx, s.Address, tok.Contract, "0x"+hex.EncodeToString(ERC20TransferData(toBytes, tb))); err == nil {
				if g := est * 13 / 10; g > tok.Gas && g <= MaxSweepGas {
					tok.Gas = g
				}
			}
		}
		if bal.Sign() == 0 && !anyToken {
			continue
		}
		if src.Nonce, err = rpc.NonceAt(ctx, s.Address); err != nil {
			return Plan{}, err
		}
		plan.Addresses = append(plan.Addresses, src)
	}
	return plan, nil
}

// ---------------------------------------------------------------------------
// Transactions (legacy, EIP-155)
// ---------------------------------------------------------------------------

// LegacyTx is an unsigned legacy transaction.
type LegacyTx struct {
	Nonce    uint64
	GasPrice *big.Int
	Gas      uint64
	To       []byte // 20 bytes
	Value    *big.Int
	Data     []byte
}

func (t LegacyTx) fields() []any {
	return []any{t.Nonce, t.GasPrice, t.Gas, t.To, t.Value, t.Data}
}

// SigningHash is keccak256(rlp([nonce, gasPrice, gas, to, value, data, chainId, 0, 0])) (EIP-155).
func (t LegacyTx) SigningHash(chainID uint64) []byte {
	return hdkey.Keccak256(RLPEncode(append(t.fields(), chainID, uint64(0), uint64(0))))
}

// EncodeSigned is the raw signed transaction for signature (recID, r, s):
// v = chainId*2 + 35 + recID.
func (t LegacyTx) EncodeSigned(chainID uint64, recID byte, r, s *big.Int) []byte {
	v := new(big.Int).SetUint64(chainID)
	v.Mul(v, big.NewInt(2)).Add(v, big.NewInt(35+int64(recID)))
	return RLPEncode(append(t.fields(), v, r, s))
}

// ERC20TransferData is transfer(address,uint256) calldata.
func ERC20TransferData(to []byte, amount *big.Int) []byte {
	out := []byte{0xa9, 0x05, 0x9c, 0xbb}
	out = append(out, make([]byte, 12)...)
	out = append(out, to...)
	return append(out, amount.FillBytes(make([]byte, 32))...)
}

// ParseERC20Transfer decodes transfer(address,uint256) calldata.
func ParseERC20Transfer(data []byte) (to []byte, amount *big.Int, ok bool) {
	if len(data) != 68 || !bytes.Equal(data[:4], []byte{0xa9, 0x05, 0x9c, 0xbb}) {
		return nil, nil, false
	}
	if !bytes.Equal(data[4:16], make([]byte, 12)) {
		return nil, nil, false
	}
	return append([]byte(nil), data[16:36]...), new(big.Int).SetBytes(data[36:68]), true
}

// AddressBytes parses a 0x address into its 20 bytes.
func AddressBytes(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if len(s) != 42 || (s[:2] != "0x" && s[:2] != "0X") {
		return nil, errors.New("not a 0x address")
	}
	b, err := hex.DecodeString(s[2:])
	if err != nil || len(b) != 20 {
		return nil, errors.New("not a 0x address")
	}
	return b, nil
}

// SignedTx is a decoded signed legacy transaction.
type SignedTx struct {
	Tx      LegacyTx
	ChainID uint64
	From    string // EIP-55 sender recovered from the signature
	Hash    string // 0x keccak256 of the raw transaction
}

// DecodeSigned parses a raw signed EIP-155 legacy transaction and recovers
// its sender. Typed (EIP-2718) and pre-EIP-155 transactions are refused.
func DecodeSigned(raw []byte) (SignedTx, error) {
	if len(raw) == 0 || raw[0] < 0xc0 {
		return SignedTx{}, errors.New("not a legacy transaction")
	}
	items, rest, err := rlpDecodeList(raw)
	if err != nil {
		return SignedTx{}, err
	}
	if len(rest) != 0 {
		return SignedTx{}, errors.New("trailing bytes after the transaction")
	}
	if len(items) != 9 {
		return SignedTx{}, fmt.Errorf("transaction has %d fields, want 9", len(items))
	}
	ints := make([]*big.Int, 9)
	for _, i := range []int{0, 1, 2, 4, 6, 7, 8} {
		if ints[i], err = rlpUint(items[i]); err != nil {
			return SignedTx{}, fmt.Errorf("field %d: %w", i, err)
		}
	}
	if len(items[3]) != 20 {
		return SignedTx{}, errors.New("contract creation is not a sweep")
	}
	if !ints[0].IsUint64() || !ints[2].IsUint64() {
		return SignedTx{}, errors.New("nonce or gas out of range")
	}
	tx := LegacyTx{Nonce: ints[0].Uint64(), GasPrice: ints[1], Gas: ints[2].Uint64(), To: items[3], Value: ints[4], Data: items[5]}
	v := ints[6]
	if v.Cmp(big.NewInt(35)) < 0 {
		return SignedTx{}, errors.New("transaction is not EIP-155 (no chain id)")
	}
	vm := new(big.Int).Sub(v, big.NewInt(35))
	recID := byte(vm.Bit(0))
	chain := new(big.Int).Rsh(vm, 1)
	if !chain.IsUint64() {
		return SignedTx{}, errors.New("chain id out of range")
	}
	r, s := ints[7], ints[8]
	if r.Sign() == 0 || s.Sign() == 0 || r.BitLen() > 256 || s.BitLen() > 256 {
		return SignedTx{}, errors.New("bad signature")
	}
	sig := make([]byte, 65)
	sig[0] = 27 + recID
	r.FillBytes(sig[1:33])
	s.FillBytes(sig[33:65])
	pub, _, err := ecdsa.RecoverCompact(sig, tx.SigningHash(chain.Uint64()))
	if err != nil {
		return SignedTx{}, fmt.Errorf("recover sender: %w", err)
	}
	return SignedTx{Tx: tx, ChainID: chain.Uint64(), From: hdkey.EthereumAddress(pub), Hash: "0x" + hex.EncodeToString(hdkey.Keccak256(raw))}, nil
}

// ---------------------------------------------------------------------------
// RLP
// ---------------------------------------------------------------------------

// RLPEncode encodes []byte, uint64, *big.Int and []any (lists).
func RLPEncode(v any) []byte {
	switch x := v.(type) {
	case []byte:
		if len(x) == 1 && x[0] < 0x80 {
			return []byte{x[0]}
		}
		return append(rlpLength(len(x), 0x80), x...)
	case uint64:
		return RLPEncode(new(big.Int).SetUint64(x))
	case *big.Int:
		if x == nil || x.Sign() == 0 {
			return []byte{0x80}
		}
		return RLPEncode(x.Bytes())
	case []any:
		var body []byte
		for _, item := range x {
			body = append(body, RLPEncode(item)...)
		}
		return append(rlpLength(len(body), 0xc0), body...)
	default:
		panic(fmt.Sprintf("rlp: unsupported %T", v))
	}
}

func rlpLength(n int, offset byte) []byte {
	if n < 56 {
		return []byte{offset + byte(n)}
	}
	b := new(big.Int).SetInt64(int64(n)).Bytes()
	return append([]byte{offset + 55 + byte(len(b))}, b...)
}

var errRLP = errors.New("malformed rlp")

// rlpItem splits the first item off b: isList, its payload, the rest.
func rlpItem(b []byte) (bool, []byte, []byte, error) {
	if len(b) == 0 {
		return false, nil, nil, errRLP
	}
	p := b[0]
	switch {
	case p < 0x80:
		return false, b[:1], b[1:], nil
	case p < 0xb8:
		n := int(p - 0x80)
		if len(b) < 1+n || (n == 1 && b[1] < 0x80) {
			return false, nil, nil, errRLP
		}
		return false, b[1 : 1+n], b[1+n:], nil
	case p < 0xc0:
		return rlpLong(b, int(p-0xb7), false)
	case p < 0xf8:
		n := int(p - 0xc0)
		if len(b) < 1+n {
			return false, nil, nil, errRLP
		}
		return true, b[1 : 1+n], b[1+n:], nil
	default:
		return rlpLong(b, int(p-0xf7), true)
	}
}

func rlpLong(b []byte, lenOfLen int, list bool) (bool, []byte, []byte, error) {
	if len(b) < 1+lenOfLen || lenOfLen > 4 || b[1] == 0 {
		return false, nil, nil, errRLP
	}
	n := 0
	for _, c := range b[1 : 1+lenOfLen] {
		n = n<<8 | int(c)
	}
	if n < 56 || len(b) < 1+lenOfLen+n {
		return false, nil, nil, errRLP
	}
	start := 1 + lenOfLen
	return list, b[start : start+n], b[start+n:], nil
}

// rlpDecodeList decodes a list of byte strings (no nested lists).
func rlpDecodeList(b []byte) ([][]byte, []byte, error) {
	isList, payload, rest, err := rlpItem(b)
	if err != nil {
		return nil, nil, err
	}
	if !isList {
		return nil, nil, errRLP
	}
	var items [][]byte
	for len(payload) > 0 {
		nested, item, next, err := rlpItem(payload)
		if err != nil {
			return nil, nil, err
		}
		if nested {
			return nil, nil, errors.New("unexpected nested list")
		}
		items = append(items, item)
		payload = next
	}
	return items, rest, nil
}

// rlpUint decodes a canonical big-endian integer (no leading zeros).
func rlpUint(b []byte) (*big.Int, error) {
	if len(b) > 32 {
		return nil, errors.New("integer too large")
	}
	if len(b) > 0 && b[0] == 0 {
		return nil, errors.New("non-canonical integer")
	}
	return new(big.Int).SetBytes(b), nil
}
