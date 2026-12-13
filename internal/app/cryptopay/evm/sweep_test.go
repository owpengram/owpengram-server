package evm

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"testing"
)

func TestRLPEncoding(t *testing.T) {
	cases := map[string]any{
		"80":                 []byte{},
		"0f":                 []byte{0x0f},
		"820400":             []byte{0x04, 0x00},
		"c0":                 []any{},
		"83646f67":           []byte("dog"),
		"c88363617483646f67": []any{[]byte("cat"), []byte("dog")},
		"80 zero":            uint64(0),
	}
	for want, v := range cases {
		want = strings.Fields(want)[0]
		if got := hex.EncodeToString(RLPEncode(v)); got != want {
			t.Errorf("rlp(%v) = %s, want %s", v, got, want)
		}
	}
	long := bytes.Repeat([]byte{'a'}, 60)
	if got := RLPEncode(long); got[0] != 0xb8 || got[1] != 60 {
		t.Errorf("long string header = %x", got[:2])
	}
	items, rest, err := rlpDecodeList(RLPEncode([]any{[]byte("cat"), long, []byte{}}))
	if err != nil || len(rest) != 0 || len(items) != 3 || string(items[0]) != "cat" || !bytes.Equal(items[1], long) || len(items[2]) != 0 {
		t.Fatalf("decode = %q rest=%x err=%v", items, rest, err)
	}
}

// The well-known EIP-155 example transaction (private key 0x4646...46).
const eip155Raw = "f86c098504a817c800825208943535353535353535353535353535353535353535880de0b6b3a76400008025a028ef61340bd939bc2195fe537567866003e1a15d3c71ff63e1590620aa636276a067cbe9d8997f761aecb703304b3800ccf555c9f3dc64214b297fb1966a3b6d83"

func TestDecodeSignedRecoversTheSender(t *testing.T) {
	raw, _ := hex.DecodeString(eip155Raw)
	tx, err := DecodeSigned(raw)
	if err != nil {
		t.Fatal(err)
	}
	if tx.ChainID != 1 || tx.Tx.Nonce != 9 || tx.Tx.Gas != 21000 || tx.Tx.Value.String() != "1000000000000000000" ||
		!bytes.Equal(tx.Tx.To, bytes.Repeat([]byte{0x35}, 20)) {
		t.Fatalf("decoded %+v", tx)
	}
	// Address of private key 0x4646...46.
	if tx.From != "0x9d8A62f656a8d1615C1294fd71e9CFb3E4855A4F" {
		t.Fatalf("from = %s", tx.From)
	}
	if !strings.HasPrefix(tx.Hash, "0x") || len(tx.Hash) != 66 {
		t.Fatalf("hash = %s", tx.Hash)
	}
	// Re-encoding the decoded fields gives the same signing hash.
	if got := hex.EncodeToString(tx.Tx.SigningHash(1)); got != "daf5a779ae972f972197303d7b574746c7ef83eadac0f2791ad23db92e4c8e53" {
		t.Fatalf("signing hash = %s", got)
	}

	bad := map[string][]byte{
		"empty":    nil,
		"typed":    append([]byte{0x02}, raw...),
		"trailing": append(append([]byte(nil), raw...), 0x00),
		"short":    raw[:len(raw)-3],
	}
	// Pre-EIP-155 (v = 27): same fields, no chain id.
	pre := RLPEncode([]any{uint64(9), big.NewInt(20_000_000_000), uint64(21000), bytes.Repeat([]byte{0x35}, 20), big.NewInt(1), []byte{}, uint64(27), big.NewInt(1), big.NewInt(1)})
	bad["pre-eip155"] = pre
	for name, b := range bad {
		if _, err := DecodeSigned(b); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
}

func TestERC20TransferDataRoundTrip(t *testing.T) {
	to, _ := AddressBytes("0x000000000000000000000000000000000000dEaD")
	data := ERC20TransferData(to, big.NewInt(1990000))
	gotTo, amount, ok := ParseERC20Transfer(data)
	if !ok || !bytes.Equal(gotTo, to) || amount.Int64() != 1990000 {
		t.Fatalf("parse = %x %v %v", gotTo, amount, ok)
	}
	if _, _, ok := ParseERC20Transfer(data[:60]); ok {
		t.Fatal("short calldata parsed")
	}
	approve := append([]byte{0x09, 0x5e, 0xa7, 0xb3}, data[4:]...)
	if _, _, ok := ParseERC20Transfer(approve); ok {
		t.Fatal("approve() parsed as transfer")
	}
}

func TestBuildTransfersTokensFirstThenNative(t *testing.T) {
	usdc, eurc := "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238", "0x08210f9170f89ab7658f0b5e3ff39b0e03c594d4"
	p := Plan{
		ChainID: 11155111, To: "0x000000000000000000000000000000000000dEaD", GasPrice: "1000000000",
		Tokens: []PlanToken{{Symbol: "USDC", Contract: strings.ToUpper(usdc[:2]) + usdc[2:], Decimals: 6, Gas: 90000}, {Symbol: "EURC", Contract: eurc, Decimals: 6, Gas: 70000}},
		Addresses: []PlanSource{
			{Index: 7, Address: "0x00000000000000000000000000000000000000a7", Nonce: 3, Balance: "1000000000000000",
				TokenBalances: map[string]string{usdc: "5", eurc: "6"}},
			{Index: 8, Address: "0x00000000000000000000000000000000000000a8", Nonce: 0, Balance: "100000000000000", // 0.0001 ETH: only one token's gas
				TokenBalances: map[string]string{usdc: "1", eurc: "2"}},
		},
	}
	txs, notes, err := BuildTransfers(p)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tx := range txs {
		got = append(got, tx.Kind+":"+tx.Symbol+":"+tx.Amount.String()+":"+big.NewInt(int64(tx.Tx.Nonce)).String())
	}
	want := []string{
		"token:USDC:5:3", "token:EURC:6:4", "native::819000000000000:5", // 1e15 - 90000 gwei - 70000 gwei - 21000 gwei
		"token:USDC:1:0", // 1e14 - 9e13 = 1e13 left: not enough for EURC (7e13), native 1e13 - 2.1e13 < 0 left
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("txs = %v\nwant %v", got, want)
	}
	if len(notes) != 2 {
		t.Fatalf("notes = %q", notes)
	}
	if _, _, err := BuildTransfers(Plan{To: "0xdead", GasPrice: "1"}); err == nil {
		t.Fatal("bad destination accepted")
	}
}

type fakeRPC struct {
	chainID  uint64
	balances map[string]*big.Int
	tokens   map[string]*big.Int // contract|addr
	nonces   map[string]uint64
	sent     []string
	estimate uint64
}

func (f *fakeRPC) ChainID(context.Context) (uint64, error)    { return f.chainID, nil }
func (f *fakeRPC) GasPrice(context.Context) (*big.Int, error) { return big.NewInt(1_000_000_000), nil }
func (f *fakeRPC) NonceAt(_ context.Context, a string) (uint64, error) {
	return f.nonces[strings.ToLower(a)], nil
}
func (f *fakeRPC) Balance(_ context.Context, a string) (*big.Int, error) {
	if b := f.balances[strings.ToLower(a)]; b != nil {
		return new(big.Int).Set(b), nil
	}
	return new(big.Int), nil
}
func (f *fakeRPC) TokenBalance(_ context.Context, c, a string) (*big.Int, error) {
	if b := f.tokens[strings.ToLower(c)+"|"+strings.ToLower(a)]; b != nil {
		return new(big.Int).Set(b), nil
	}
	return new(big.Int), nil
}
func (f *fakeRPC) EstimateGas(context.Context, string, string, string) (uint64, error) {
	if f.estimate == 0 {
		return 0, errors.New("no estimate")
	}
	return f.estimate, nil
}
func (f *fakeRPC) SendRawTransaction(_ context.Context, raw string) (string, error) {
	f.sent = append(f.sent, raw)
	return "0x" + strings.Repeat("ab", 32), nil
}

func TestPlanSweepReadsBalancesAndSkipsEmptyAddresses(t *testing.T) {
	usdc := "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238"
	a0, a1, a2 := "0x00000000000000000000000000000000000000a0", "0x00000000000000000000000000000000000000a1", "0x00000000000000000000000000000000000000a2"
	rpc := &fakeRPC{chainID: 11155111,
		balances: map[string]*big.Int{a0: big.NewInt(5e15)},
		tokens:   map[string]*big.Int{usdc + "|" + a2: big.NewInt(42)},
		nonces:   map[string]uint64{a0: 2, a2: 7},
		estimate: 100000,
	}
	sources := []SweepSource{{Index: 0, Address: a0}, {Index: 1, Address: a1}, {Index: 2, Address: a2}}
	plan, err := PlanSweep(context.Background(), rpc, 11155111, "0x000000000000000000000000000000000000dEaD", sources,
		[]PlanToken{{Symbol: "USDC", Contract: usdc, Decimals: 6}}, PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.GasPrice != "1200000000" || len(plan.Addresses) != 2 || plan.Addresses[0].Nonce != 2 || plan.Addresses[1].Nonce != 7 ||
		plan.Addresses[1].TokenBalances[usdc] != "42" || plan.Tokens[0].Gas != 130000 {
		t.Fatalf("plan = %+v", plan)
	}
	if _, err := PlanSweep(context.Background(), rpc, 1, "0x000000000000000000000000000000000000dEaD", sources, nil, PlanOptions{}); !errors.Is(err, ErrChainMismatch) {
		t.Fatalf("chain mismatch err = %v", err)
	}
}
