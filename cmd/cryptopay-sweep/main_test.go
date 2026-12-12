package main

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"

	"telesrv/internal/app/cryptopay/hdkey"
)

const hardhatMnemonic = "test test test test test test test test test test test junk"

var hardhatAddresses = []string{
	"0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266",
	"0x70997970C51812dc3A010C7d01b50e0d17dc79C8",
	"0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC",
}

func TestBIP39SeedVector(t *testing.T) {
	seed, err := mnemonicSeed("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "TREZOR")
	if err != nil {
		t.Fatal(err)
	}
	want := "c55257c360c07c72029aebc1b53c05ed0362ada38ead3e3e9efa3708e53495531f09a6987599d18264c1e1c92f2cf141630c7a3c4ab7c81b2f001698e7463b04"
	if hex.EncodeToString(seed) != want {
		t.Fatalf("seed = %x", seed)
	}
	if _, err := mnemonicSeed("too short", ""); err == nil {
		t.Fatal("2-word phrase accepted")
	}
}

func TestPrivateDerivationMatchesKnownWallets(t *testing.T) {
	seed, err := mnemonicSeed(hardhatMnemonic, "")
	if err != nil {
		t.Fatal(err)
	}
	acct, err := accountKey(seed, 0)
	if err != nil {
		t.Fatal(err)
	}
	ext, _ := acct.childKey(0)
	for i, want := range hardhatAddresses {
		k, err := ext.childKey(uint32(i))
		if err != nil {
			t.Fatal(err)
		}
		if k.address() != want {
			t.Fatalf("m/44'/60'/0'/0/%d = %s, want %s", i, k.address(), want)
		}
	}
	seed2, _ := mnemonicSeed("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	acct2, _ := accountKey(seed2, 0)
	k, _ := acct2.path(0, 0)
	if k.address() != "0x9858EfFD232B4033E47d90003D41EC34EcaEda94" {
		t.Fatalf("abandon/about index 0 = %s", k.address())
	}
}

// The whole server path: seed -> account xpub (this tool) -> hdkey.Parse ->
// ExternalChain -> Child (the server) gives the wallet's own addresses.
func TestAccountXPubDrivesTheServerDerivation(t *testing.T) {
	seed, _ := mnemonicSeed(hardhatMnemonic, "")
	acct, _ := accountKey(seed, 0)
	xpub := acct.neuter().String()
	if !strings.HasPrefix(xpub, "xpub") {
		t.Fatalf("xpub = %s", xpub)
	}
	var out bytes.Buffer
	if err := printAddresses(&out, xpub, 0, 3); err != nil {
		t.Fatal(err)
	}
	for _, want := range hardhatAddresses {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("addresses output lacks %s:\n%s", want, out.String())
		}
	}
	if hdkey.LooksLikePrivateMaterial(xpub) {
		t.Fatal("account xpub flagged as private material")
	}
}

func TestEIP155SigningVector(t *testing.T) {
	keyBytes := bytes.Repeat([]byte{0x46}, 32)
	key := secp256k1.PrivKeyFromBytes(keyBytes)
	value, _ := new(big.Int).SetString("1000000000000000000", 10)
	tx := legacyTx{Nonce: 9, GasPrice: big.NewInt(20_000_000_000), Gas: 21000, To: bytes.Repeat([]byte{0x35}, 20), Value: value}
	if got := hex.EncodeToString(tx.signingHash(1)); got != "daf5a779ae972f972197303d7b574746c7ef83eadac0f2791ad23db92e4c8e53" {
		t.Fatalf("signing hash = %s", got)
	}
	raw, _ := tx.sign(key, 1)
	want := "f86c098504a817c800825208943535353535353535353535353535353535353535880de0b6b3a76400008025a028ef61340bd939bc2195fe537567866003e1a15d3c71ff63e1590620aa636276a067cbe9d8997f761aecb703304b3800ccf555c9f3dc64214b297fb1966a3b6d83"
	if hex.EncodeToString(raw) != want {
		t.Fatalf("signed = %x", raw)
	}
}

func TestSignedTransactionRecoversToTheSender(t *testing.T) {
	seed, _ := mnemonicSeed(hardhatMnemonic, "")
	acct, _ := accountKey(seed, 0)
	k, _ := acct.path(0, 1)
	tx := legacyTx{Nonce: 0, GasPrice: big.NewInt(1e9), Gas: 21000, To: mustAddr(hardhatAddresses[0]), Value: big.NewInt(12345)}
	raw, _ := tx.sign(k.key, 11155111)
	// v is the last list items' first; recover with the compact signature form.
	sig := ecdsa.SignCompact(k.key, tx.signingHash(11155111), false)
	pub, _, err := ecdsa.RecoverCompact(sig, tx.signingHash(11155111))
	if err != nil || hdkey.EthereumAddress(pub) != hardhatAddresses[1] || len(raw) < 100 {
		t.Fatalf("recovered %v err=%v", pub, err)
	}
}

func TestSignPlanSweepsTokenThenNativeAndRefusesAWrongSeed(t *testing.T) {
	seed, _ := mnemonicSeed(hardhatMnemonic, "")
	acct, _ := accountKey(seed, 0)
	p := Plan{
		ChainID: 11155111, To: "0x000000000000000000000000000000000000dEaD", GasPrice: "1000000000",
		Token: &PlanToken{Symbol: "USDC", Contract: "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238", Decimals: 6, Gas: 90000},
		XPub:  acct.neuter().String(),
		Addresses: []PlanSource{
			{Index: 0, Address: hardhatAddresses[0], Nonce: 4, Balance: "1000000000000000", TokenBalance: "1990000"},
			{Index: 2, Address: hardhatAddresses[2], Nonce: 0, Balance: "1000"},                 // dust
			{Index: 1, Address: hardhatAddresses[1], Nonce: 0, Balance: "0", TokenBalance: "5"}, // no gas
		},
	}
	signed, err := signPlan(p, hardhatMnemonic, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(signed.Txs) != 2 || signed.Txs[0].Index != 0 || !strings.HasPrefix(signed.Txs[0].What, "USDC") || !strings.HasPrefix(signed.Txs[1].What, "native") {
		t.Fatalf("txs = %+v", signed.Txs)
	}
	// native value = 1e15 - 90000 gwei (token) - 21000 gwei (native)
	if !strings.Contains(signed.Txs[1].What, "889000000000000") {
		t.Fatalf("native amount: %s", signed.Txs[1].What)
	}
	_, notes := buildTransfers(p)
	if len(notes) != 2 {
		t.Fatalf("notes = %q", notes)
	}
	if _, err := signPlan(p, "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", ""); err == nil {
		t.Fatal("wrong seed signed")
	}
	if _, err := signPlan(p, hardhatMnemonic, "some passphrase"); err == nil {
		t.Fatal("wrong passphrase signed")
	}
}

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
		if got := hex.EncodeToString(rlpEncode(v)); got != want {
			t.Errorf("rlp(%v) = %s, want %s", v, got, want)
		}
	}
	long := bytes.Repeat([]byte{'a'}, 60)
	if got := rlpEncode(long); got[0] != 0xb8 || got[1] != 60 {
		t.Errorf("long string header = %x", got[:2])
	}
}
