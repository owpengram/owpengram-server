package hotwallet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestWordlistIsTheCanonicalEnglishList(t *testing.T) {
	list, index := wordlist()
	if len(list) != 2048 || len(index) != 2048 {
		t.Fatalf("words = %d / %d", len(list), len(index))
	}
	sum := sha256.Sum256([]byte(strings.Join(list, "\n") + "\n"))
	if got := hex.EncodeToString(sum[:]); got != "2f5eed53a4727b4bf8880d8f3f199efc90e58503646d9ff8eff3a2ed3b24dbda" {
		t.Fatalf("wordlist sha256 = %s", got)
	}
}

// BIP39 reference vectors (trezor/python-mnemonic vectors.json, passphrase
// "TREZOR").
func TestBIP39Vectors(t *testing.T) {
	cases := []struct{ entropy, mnemonic, seed string }{
		{"00000000000000000000000000000000",
			"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about",
			"c55257c360c07c72029aebc1b53c05ed0362ada38ead3e3e9efa3708e53495531f09a6987599d18264c1e1c92f2cf141630c7a3c4ab7c81b2f001698e7463b04"},
		{"7f7f7f7f7f7f7f7f7f7f7f7f7f7f7f7f",
			"legal winner thank year wave sausage worth useful legal winner thank yellow",
			"2e8905819b8723fe2c1d161860e5ee1830318dbf49a83bd451cfb8440c28bd6fa457fe1296106559a3c80937a1c1069be3a3a5bd381ee6260e8d9739fce1f607"},
		{"0000000000000000000000000000000000000000000000000000000000000000",
			"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art",
			"bda85446c68413707090a52022edd26a1c9462295029f2e60cd7c4f2bbd3097170af7a4d73245cafa9c3cca8d561a7c3de6f5d4a10be8ed2a5e608d68f92fcc8"},
		{"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
			"zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo vote",
			"dd48c104698c30cfe2b6142103248622fb7bb0ff692eebb00089b32d22484e1613912f0a5b694407be899ffd31ed3992c456cdf60f5d4564b8ba3f05a69890ad"},
	}
	for _, c := range cases {
		ent, _ := hex.DecodeString(c.entropy)
		m, err := NewMnemonic(ent)
		if err != nil || m != c.mnemonic {
			t.Fatalf("NewMnemonic(%s) = %q, %v", c.entropy, m, err)
		}
		if err := ValidateMnemonic(m); err != nil {
			t.Fatalf("ValidateMnemonic(%q) = %v", m, err)
		}
		seed, err := Seed(m, "TREZOR")
		if err != nil || hex.EncodeToString(seed) != c.seed {
			t.Fatalf("Seed(%q) = %x, %v", m, seed, err)
		}
	}
	if ValidateMnemonic("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon") == nil {
		t.Fatal("bad checksum accepted")
	}
	if ValidateMnemonic("abandon abandon abandon") == nil {
		t.Fatal("short phrase accepted")
	}
}

type vectorFile struct {
	Accounts []struct {
		Mnemonic     string   `json:"mnemonic"`
		Passphrase   string   `json:"passphrase"`
		Account      uint32   `json:"account"`
		Seed         string   `json:"seed"`
		AccountXPub  string   `json:"account_xpub"`
		ExternalXPub string   `json:"external_xpub"`
		KeyID        string   `json:"key_id"`
		Addresses    []string `json:"addresses"`
	} `json:"accounts"`
	Sweep struct {
		Mnemonic     string `json:"mnemonic"`
		Account      uint32 `json:"account"`
		ChainID      uint64 `json:"chain_id"`
		Transactions []struct {
			Index    int64  `json:"index"`
			From     string `json:"from"`
			Nonce    uint64 `json:"nonce"`
			GasPrice string `json:"gas_price"`
			Gas      uint64 `json:"gas"`
			To       string `json:"to"`
			Value    string `json:"value"`
			Data     string `json:"data"`
			Raw      string `json:"raw"`
		} `json:"transactions"`
	} `json:"sweep"`
}

func loadVectors(t *testing.T) vectorFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "wallet-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vectorFile
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The server wallet derives exactly what cmd/cryptopay-sweep (and any BIP44
// wallet) derives, and signs byte-identical transactions.
func TestDerivationAndSigningMatchVectors(t *testing.T) {
	v := loadVectors(t)
	for _, a := range v.Accounts {
		seed, err := Seed(a.Mnemonic, a.Passphrase)
		if err != nil || hex.EncodeToString(seed) != a.Seed {
			t.Fatalf("seed of %q: %x %v", a.Mnemonic, seed, err)
		}
		acct, err := AccountKey(seed, a.Account)
		if err != nil {
			t.Fatal(err)
		}
		if got := acct.Public().String(); got != a.AccountXPub {
			t.Fatalf("account xpub = %s, want %s", got, a.AccountXPub)
		}
		ext, _ := acct.Child(0)
		if got := ext.Public().String(); got != a.ExternalXPub {
			t.Fatalf("external xpub = %s", got)
		}
		if a.Passphrase == "" && a.Account == 0 {
			xpub, keyID, err := accountXPub(a.Mnemonic)
			if err != nil || xpub != a.AccountXPub || keyID != a.KeyID {
				t.Fatalf("accountXPub = %s %s %v", xpub, keyID, err)
			}
		}
		for i, want := range a.Addresses {
			c, _ := ext.Child(uint32(i))
			if c.Address() != want {
				t.Fatalf("address %d = %s, want %s", i, c.Address(), want)
			}
		}
	}

	seed, _ := Seed(v.Sweep.Mnemonic, "")
	acct, _ := AccountKey(seed, v.Sweep.Account)
	ext, _ := acct.Child(0)
	s := &Signer{ext: ext}
	if len(v.Sweep.Transactions) == 0 {
		t.Fatal("no sweep vectors")
	}
	for _, tx := range v.Sweep.Transactions {
		to, _ := evm.AddressBytes(tx.To)
		gp, _ := new(big.Int).SetString(tx.GasPrice, 10)
		val, _ := new(big.Int).SetString(tx.Value, 10)
		data, _ := hex.DecodeString(strings.TrimPrefix(tx.Data, "0x"))
		raw, err := s.Sign(tx.Index, tx.From, evm.LegacyTx{Nonce: tx.Nonce, GasPrice: gp, Gas: tx.Gas, To: to, Value: val, Data: data}, v.Sweep.ChainID)
		if err != nil {
			t.Fatal(err)
		}
		if "0x"+hex.EncodeToString(raw) != tx.Raw {
			t.Fatalf("index %d nonce %d: raw = 0x%x, want %s", tx.Index, tx.Nonce, raw, tx.Raw)
		}
	}
	if _, err := s.Sign(0, "0x000000000000000000000000000000000000dEaD", evm.LegacyTx{GasPrice: big.NewInt(1), Value: big.NewInt(1)}, 1); err == nil {
		t.Fatal("signed for an address that is not the index's")
	}
	s.Close()
	if _, err := s.Sign(0, "", evm.LegacyTx{}, 1); err == nil {
		t.Fatal("closed signer signed")
	}
}

func TestSealOpen(t *testing.T) {
	keyText, err := GenerateWalletKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := ParseWalletKey(keyText)
	if err != nil || len(key) != 32 {
		t.Fatalf("parse: %v", err)
	}
	const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	sealed, err := Seal(key, phrase, "evm:1")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("abandon")) {
		t.Fatal("phrase visible in the sealed data")
	}
	got, err := Open(key, sealed, "evm:1")
	if err != nil || got != phrase {
		t.Fatalf("open = %q %v", got, err)
	}
	if _, err := Open(key, sealed, "evm:2"); err == nil {
		t.Fatal("opened under another key id")
	}
	other, _ := GenerateWalletKey()
	otherKey, _ := ParseWalletKey(other)
	if _, err := Open(otherKey, sealed, "evm:1"); err == nil {
		t.Fatal("opened with another key")
	}
	if KeyCheck(key) == KeyCheck(otherKey) {
		t.Fatal("key checks collide")
	}
	if _, err := ParseWalletKey("short"); err == nil {
		t.Fatal("short key accepted")
	}
	if _, err := ParseWalletKey(strings.Repeat("ab", 32)); err != nil {
		t.Fatalf("hex key: %v", err)
	}
}

func TestManagerCreatesWalletAndWritesKeyOnce(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("TELESRV_LISTEN=0.0.0.0:2398\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	m := NewManager(st, "", envFile, nil)

	info, err := m.Info(ctx)
	if err != nil || info.Exists {
		t.Fatalf("info before create = %+v %v", info, err)
	}
	preview, notes, err := m.PreviewXPub(ctx)
	if err != nil || preview == "" || len(notes) == 0 {
		t.Fatalf("preview = %q %v %v", preview, notes, err)
	}
	if b, _ := os.ReadFile(envFile); strings.Contains(string(b), WalletKeyEnv) {
		t.Fatal("dry run wrote the key")
	}
	if w, ok, _ := st.GetHotWallet(ctx); ok {
		t.Fatalf("dry run stored a wallet: %+v", w.KeyID)
	}

	xpub, err := m.Create(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if xpub == preview {
		t.Fatal("the dry run's throw-away wallet was kept")
	}
	b, _ := os.ReadFile(envFile)
	text := string(b)
	if strings.Count(text, WalletKeyEnv+"=") != 1 || !strings.HasPrefix(text, "TELESRV_LISTEN=0.0.0.0:2398\r\n") || strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
		t.Fatalf("env file = %q", text)
	}
	keyLine := text[strings.Index(text, WalletKeyEnv+"="):]
	keyText := strings.TrimSpace(strings.TrimPrefix(keyLine, WalletKeyEnv+"="))
	w, ok, _ := st.GetHotWallet(ctx)
	if !ok || w.XPub != xpub || w.CreatedBy != "owner" || !strings.HasPrefix(w.KeyID, "evm:") {
		t.Fatalf("stored wallet = %+v", w.KeyID)
	}
	key, _ := ParseWalletKey(keyText)
	phrase, err := Open(key, w.SealedSeed, w.KeyID)
	if err != nil || len(strings.Fields(phrase)) != 24 || ValidateMnemonic(phrase) != nil {
		t.Fatalf("sealed phrase: %d words %v", len(strings.Fields(phrase)), err)
	}

	// A second create returns the same wallet and writes nothing.
	again, err := m.Create(ctx, "other")
	if err != nil || again != xpub {
		t.Fatalf("second create = %q %v", again, err)
	}
	if b2, _ := os.ReadFile(envFile); string(b2) != text {
		t.Fatal("env file changed on the second create")
	}
	got, err := m.RecoveryPhrase(ctx)
	if err != nil || got != phrase {
		t.Fatalf("recovery phrase: %v", err)
	}
	info, _ = m.Info(ctx)
	if !info.Exists || !info.KeyReady || info.KeyID != w.KeyID {
		t.Fatalf("info = %+v", info)
	}

	// After a restart the key comes from the config file.
	m2 := NewManager(st, keyText, envFile, nil)
	sg, err := m2.Signer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := hdkey.Parse(xpub)
	root, _, _ := hdkey.ExternalChain(pub)
	c0, _ := root.Child(0)
	if _, err := sg.Sign(0, hdkey.EthereumAddress(c0.PublicKey()), evm.LegacyTx{GasPrice: big.NewInt(1), Gas: 21000, To: make([]byte, 20), Value: big.NewInt(1)}, 11155111); err != nil {
		t.Fatalf("sign with address 0: %v", err)
	}
	sg.Close()

	// A missing or wrong key: receiving still works (the xpub is public),
	// moving funds and showing the phrase do not.
	for _, k := range []string{"", strings.Repeat("ab", 32)} {
		m3 := NewManager(st, k, "", nil)
		if _, err := m3.RecoveryPhrase(ctx); err == nil {
			t.Fatalf("key %q opened the wallet", k)
		}
		info, err := m3.Info(ctx)
		if err != nil || info.KeyReady || info.KeyProblem == "" {
			t.Fatalf("info with key %q = %+v %v", k, info, err)
		}
		if x, _ := m3.XPub(ctx); x != xpub {
			t.Fatal("xpub not available without the key")
		}
	}
	if _, err := NewManager(st, strings.Repeat("ab", 32), "", nil).Signer(ctx); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("wrong key: %v", err)
	}
}

func TestManagerWithoutConfigFileNeedsAKey(t *testing.T) {
	ctx := context.Background()
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	if _, _, err := NewManager(st, "", "", nil).PreviewXPub(ctx); err == nil {
		t.Fatal("dry run passed with nowhere to store the key")
	}
	if _, err := NewManager(st, "", "", nil).Create(ctx, "x"); err == nil {
		t.Fatal("created a wallet whose key could not be stored")
	}
	if _, ok, _ := st.GetHotWallet(ctx); ok {
		t.Fatal("wallet stored")
	}
	key, _ := GenerateWalletKey()
	if _, err := NewManager(st, key, "", nil).Create(ctx, "x"); err != nil {
		t.Fatalf("configured key: %v", err)
	}
	if _, err := st.CreateHotWallet(ctx, domain.CryptoHotWallet{KeyID: "k", XPub: "x", SealedSeed: []byte{1}, KeyCheck: "c"}); !errors.Is(err, domain.ErrCryptoHotWalletExists) {
		t.Fatalf("second wallet row: %v", err)
	}
}
