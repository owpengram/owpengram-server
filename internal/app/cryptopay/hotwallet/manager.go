package hotwallet

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/domain"
)

// Store is the part of store.CryptoPayStore the manager uses.
type Store interface {
	GetHotWallet(ctx context.Context) (domain.CryptoHotWallet, bool, error)
	CreateHotWallet(ctx context.Context, w domain.CryptoHotWallet) (domain.CryptoHotWallet, error)
}

// Account is the BIP44 account of the server wallet (m/44'/60'/0').
const Account = 0

// ErrNoWallet: the server wallet was not created yet.
var ErrNoWallet = errors.New("the server crypto wallet has not been created yet")

// Manager owns the server-held wallet: it creates it (recovery phrase from
// crypto/rand, sealed with the .env wallet key), reports its public part,
// and opens it only to sign a withdrawal or for the audited "show recovery
// phrase". The phrase and the private keys are never logged.
type Manager struct {
	store   Store
	envFile string
	log     *zap.Logger
	rand    io.Reader
	now     func() time.Time

	mu      sync.Mutex
	keyText string // the wallet key as configured or generated ("" = none)
}

// NewManager wires the manager. walletKey is TELESRV_CRYPTOPAY_WALLET_KEY
// as configured ("" = none yet); envFile is where a generated key is
// written ("" = nowhere: the key must then be configured by hand).
func NewManager(st Store, walletKey, envFile string, log *zap.Logger) *Manager {
	if log == nil {
		log = zap.NewNop()
	}
	return &Manager{store: st, envFile: strings.TrimSpace(envFile), log: log, rand: rand.Reader, now: time.Now,
		keyText: strings.TrimSpace(walletKey)}
}

// WithRandom replaces the randomness source (tests).
func (m *Manager) WithRandom(r io.Reader) *Manager {
	m.rand = r
	return m
}

// Info is the public state of the server wallet.
type Info struct {
	Exists    bool      `json:"exists"`
	KeyID     string    `json:"key_id,omitempty"`
	XPub      string    `json:"-"`
	Account   int       `json:"account"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	// KeyReady: the wallet key is configured and opens the stored wallet
	// (withdrawals and "show recovery phrase" work).
	KeyReady bool `json:"key_ready"`
	// KeyProblem says, in plain English, why the key is not ready.
	KeyProblem string `json:"key_problem,omitempty"`
	// EnvFile is where a generated key is (or would be) written.
	EnvFile string `json:"env_file,omitempty"`
}

// Info reports the wallet's public state.
func (m *Manager) Info(ctx context.Context) (Info, error) {
	if m == nil || m.store == nil {
		return Info{}, errors.New("the server wallet is not wired")
	}
	w, ok, err := m.store.GetHotWallet(ctx)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	keyText := m.keyText
	m.mu.Unlock()
	out := Info{Exists: ok, EnvFile: m.envFile, Account: Account}
	if !ok {
		return out, nil
	}
	out.KeyID, out.XPub, out.Account, out.CreatedBy, out.CreatedAt = w.KeyID, w.XPub, w.Account, w.CreatedBy, w.CreatedAt
	if _, err := m.openKey(keyText, w); err != nil {
		out.KeyProblem = err.Error()
	} else {
		out.KeyReady = true
	}
	return out, nil
}

// XPub is the account xpub of the server wallet ("" when none exists).
func (m *Manager) XPub(ctx context.Context) (string, error) {
	if m == nil || m.store == nil {
		return "", nil
	}
	w, ok, err := m.store.GetHotWallet(ctx)
	if err != nil || !ok {
		return "", err
	}
	return w.XPub, nil
}

// openKey parses keyText and checks it against the stored wallet.
func (m *Manager) openKey(keyText string, w domain.CryptoHotWallet) ([]byte, error) {
	if keyText == "" {
		return nil, fmt.Errorf("%s is not set, so the server cannot move the wallet's funds: restore it from your backup of the "+
			"server's .env, or recover the funds with the recovery phrase", WalletKeyEnv)
	}
	key, err := ParseWalletKey(keyText)
	if err != nil {
		return nil, err
	}
	if KeyCheck(key) != w.KeyCheck {
		return nil, ErrWrongKey
	}
	return key, nil
}

// PreviewXPub checks that a wallet can be created (the key is configured
// or can be written to the env file) and returns the xpub of a throw-away
// wallet, for the dry run of "Enable crypto payments". The existing
// wallet's xpub is returned when there is one.
func (m *Manager) PreviewXPub(ctx context.Context) (xpub string, notes []string, err error) {
	if m == nil || m.store == nil {
		return "", nil, errors.New("the server wallet is not wired")
	}
	w, ok, err := m.store.GetHotWallet(ctx)
	if err != nil {
		return "", nil, err
	}
	if ok {
		return w.XPub, nil, nil
	}
	m.mu.Lock()
	keyText := m.keyText
	m.mu.Unlock()
	if keyText != "" {
		if _, err := ParseWalletKey(keyText); err != nil {
			return "", nil, err
		}
	} else {
		if err := m.checkEnvFileWritable(); err != nil {
			return "", nil, err
		}
		notes = append(notes, fmt.Sprintf("a new wallet key (%s) will be written to %s: back it up together with the database", WalletKeyEnv, m.envFile))
	}
	notes = append(notes, "the server creates its own wallet and keeps it encrypted in the database; the server can move its funds")
	_, xpub, _, err = m.newWallet()
	return xpub, notes, err
}

// newWallet makes a recovery phrase from crypto/rand and its account xpub.
func (m *Manager) newWallet() (mnemonic, xpub, keyID string, err error) {
	entropy := make([]byte, 32)
	if _, err := io.ReadFull(m.rand, entropy); err != nil {
		return "", "", "", fmt.Errorf("random: %w", err)
	}
	defer clear(entropy)
	mnemonic, err = NewMnemonic(entropy)
	if err != nil {
		return "", "", "", err
	}
	xpub, keyID, err = accountXPub(mnemonic)
	if err != nil {
		return "", "", "", err
	}
	return mnemonic, xpub, keyID, nil
}

// accountXPub is the m/44'/60'/0' xpub of mnemonic and the receiver's key
// id of it ("evm:" + the external chain's id, as cryptopay.ParseSettings).
func accountXPub(mnemonic string) (xpub, keyID string, err error) {
	seed, err := Seed(mnemonic, "")
	if err != nil {
		return "", "", err
	}
	defer clear(seed)
	acct, err := AccountKey(seed, Account)
	if err != nil {
		return "", "", err
	}
	defer acct.Zero()
	pub := acct.Public()
	root, _, err := hdkey.ExternalChain(pub)
	if err != nil {
		return "", "", err
	}
	return pub.String(), "evm:" + root.ID(), nil
}

// Create makes the server wallet once (an existing one is returned as is):
// it makes sure the wallet key exists (generating it and writing it to the
// env file when needed), generates the recovery phrase, seals it and stores
// it. It returns the account xpub.
func (m *Manager) Create(ctx context.Context, actor string) (string, error) {
	if m == nil || m.store == nil {
		return "", errors.New("the server wallet is not wired")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, ok, err := m.store.GetHotWallet(ctx); err != nil {
		return "", err
	} else if ok {
		return w.XPub, nil
	}
	if m.keyText == "" {
		gen, err := GenerateWalletKey()
		if err != nil {
			return "", err
		}
		if err := m.appendKeyToEnvFile(gen); err != nil {
			return "", err
		}
		m.keyText = gen
		m.log.Warn("cryptopay: a new server wallet key was written to the config file; back it up with the database",
			zap.String("file", m.envFile), zap.String("setting", WalletKeyEnv))
	}
	key, err := ParseWalletKey(m.keyText)
	if err != nil {
		return "", err
	}
	defer clear(key)
	mnemonic, xpub, keyID, err := m.newWallet()
	if err != nil {
		return "", err
	}
	sealed, err := Seal(key, mnemonic, keyID)
	mnemonic = ""
	if err != nil {
		return "", err
	}
	w, err := m.store.CreateHotWallet(ctx, domain.CryptoHotWallet{KeyID: keyID, XPub: xpub, Account: Account, SealedSeed: sealed,
		KeyCheck: KeyCheck(key), CreatedBy: actor, CreatedAt: m.now().UTC()})
	if errors.Is(err, domain.ErrCryptoHotWalletExists) {
		existing, ok, gerr := m.store.GetHotWallet(ctx)
		if gerr == nil && ok {
			return existing.XPub, nil
		}
	}
	if err != nil {
		return "", err
	}
	m.log.Info("cryptopay: server wallet created", zap.String("key_id", w.KeyID), zap.String("actor", actor))
	return w.XPub, nil
}

// open decrypts the stored recovery phrase.
func (m *Manager) open(ctx context.Context) (string, domain.CryptoHotWallet, error) {
	if m == nil || m.store == nil {
		return "", domain.CryptoHotWallet{}, errors.New("the server wallet is not wired")
	}
	w, ok, err := m.store.GetHotWallet(ctx)
	if err != nil {
		return "", domain.CryptoHotWallet{}, err
	}
	if !ok {
		return "", domain.CryptoHotWallet{}, ErrNoWallet
	}
	m.mu.Lock()
	keyText := m.keyText
	m.mu.Unlock()
	key, err := m.openKey(keyText, w)
	if err != nil {
		return "", domain.CryptoHotWallet{}, err
	}
	defer clear(key)
	mnemonic, err := Open(key, w.SealedSeed, w.KeyID)
	if err != nil {
		return "", domain.CryptoHotWallet{}, err
	}
	// The stored public key must be the phrase's (a swapped row is refused).
	xpub, keyID, err := accountXPub(mnemonic)
	if err != nil || xpub != w.XPub || keyID != w.KeyID {
		return "", domain.CryptoHotWallet{}, errors.New("the stored server wallet is inconsistent (its public key does not match its recovery phrase)")
	}
	return mnemonic, w, nil
}

// RecoveryPhrase decrypts the recovery phrase (the audited "show recovery
// phrase" only).
func (m *Manager) RecoveryPhrase(ctx context.Context) (string, error) {
	mnemonic, _, err := m.open(ctx)
	return mnemonic, err
}

// Signer signs withdrawals from the deposit addresses of the server wallet
// (m/44'/60'/0'/0/<index>). Close it when done.
type Signer struct {
	KeyID string
	ext   *Node
}

// Signer opens the wallet for signing.
func (m *Manager) Signer(ctx context.Context) (*Signer, error) {
	mnemonic, w, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	seed, err := Seed(mnemonic, "")
	if err != nil {
		return nil, err
	}
	defer clear(seed)
	acct, err := AccountKey(seed, uint32(w.Account))
	if err != nil {
		return nil, err
	}
	defer acct.Zero()
	ext, err := acct.Child(0)
	if err != nil {
		return nil, err
	}
	return &Signer{KeyID: w.KeyID, ext: ext}, nil
}

// Sign signs tx for chainID with deposit address #index, which must be
// wantFrom (the address the receiver stored for that index).
func (s *Signer) Sign(index int64, wantFrom string, tx evm.LegacyTx, chainID uint64) ([]byte, error) {
	if s == nil || s.ext == nil {
		return nil, errors.New("signer closed")
	}
	if index < 0 || index >= int64(hdkey.HardenedOffset) {
		return nil, errors.New("bad derivation index")
	}
	node, err := s.ext.Child(uint32(index))
	if err != nil {
		return nil, err
	}
	defer node.Zero()
	if !strings.EqualFold(node.Address(), wantFrom) {
		return nil, fmt.Errorf("deposit address #%d is not %s", index, wantFrom)
	}
	return node.Sign(tx, chainID), nil
}

// Close wipes the signing key.
func (s *Signer) Close() {
	if s != nil {
		s.ext.Zero()
		s.ext = nil
	}
}

func (m *Manager) checkEnvFileWritable() error {
	if m.envFile == "" {
		return fmt.Errorf("the server has no config file to store the wallet key in: set %s (32 random bytes, base64) yourself and restart", WalletKeyEnv)
	}
	f, err := os.OpenFile(m.envFile, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		return f.Close()
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("the wallet key cannot be written to %s (%v): set %s there yourself and restart", m.envFile, err, WalletKeyEnv)
	}
	dir := filepath.Dir(m.envFile)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("the wallet key cannot be written to %s: its directory does not exist", m.envFile)
	}
	return nil
}

// appendKeyToEnvFile writes the generated key to the env file (created with
// mode 0600 when missing), in the file's own line endings.
func (m *Manager) appendKeyToEnvFile(key string) error {
	if err := m.checkEnvFileWritable(); err != nil {
		return err
	}
	existing, err := os.ReadFile(m.envFile)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", m.envFile, err)
	}
	nl := "\n"
	if bytes.Contains(existing, []byte("\r\n")) {
		nl = "\r\n"
	}
	var b strings.Builder
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		b.WriteString(nl)
	}
	b.WriteString(nl)
	b.WriteString("# Server crypto wallet key, written by the admin panel (Enable crypto payments) on " + m.now().UTC().Format("2006-01-02") + "." + nl)
	b.WriteString("# It decrypts the wallet's recovery phrase stored in the database. BACK IT UP with the database." + nl)
	b.WriteString(WalletKeyEnv + "=" + key + nl)
	f, err := os.OpenFile(m.envFile, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("the wallet key cannot be written to %s: %w", m.envFile, err)
	}
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		return fmt.Errorf("write the wallet key to %s: %w", m.envFile, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("write the wallet key to %s: %w", m.envFile, err)
	}
	return f.Close()
}

// SealSecret seals a payment provider secret under the wallet key, creating
// that key first when none is configured (written to the config file, as
// "Enable crypto payments" does). It returns the sealed value and the key's
// check digest (stored next to it, so a changed key is reported clearly).
func (m *Manager) SealSecret(label, plaintext string) ([]byte, string, error) {
	if m == nil {
		return nil, "", errors.New("the server wallet key is not available")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.keyText == "" {
		// A wallet sealed under a key that is missing now needs that key
		// back, not a second one.
		if m.store != nil {
			if _, ok, err := m.store.GetHotWallet(context.Background()); err != nil {
				return nil, "", err
			} else if ok {
				return nil, "", fmt.Errorf("%s is missing although the server wallet exists: restore it from your backup of the server's .env first", WalletKeyEnv)
			}
		}
		gen, err := GenerateWalletKey()
		if err != nil {
			return nil, "", err
		}
		if err := m.appendKeyToEnvFile(gen); err != nil {
			return nil, "", err
		}
		m.keyText = gen
		m.log.Warn("cryptopay: a new server wallet key was written to the config file; back it up with the database",
			zap.String("file", m.envFile), zap.String("setting", WalletKeyEnv))
	}
	key, err := ParseWalletKey(m.keyText)
	if err != nil {
		return nil, "", err
	}
	defer clear(key)
	sealed, err := SealSecret(key, plaintext, label)
	if err != nil {
		return nil, "", err
	}
	return sealed, KeyCheck(key), nil
}

// OpenSecret opens a value sealed by SealSecret. keyCheck is the digest
// stored with it ("" = do not check).
func (m *Manager) OpenSecret(label string, sealed []byte, keyCheck string) (string, error) {
	if m == nil {
		return "", errors.New("the server wallet key is not available")
	}
	m.mu.Lock()
	keyText := m.keyText
	m.mu.Unlock()
	if keyText == "" {
		return "", fmt.Errorf("%s is not set, so the stored payment provider credentials cannot be opened: restore it from your "+
			"backup of the server's .env, or enter the credentials again", WalletKeyEnv)
	}
	key, err := ParseWalletKey(keyText)
	if err != nil {
		return "", err
	}
	defer clear(key)
	if keyCheck != "" && KeyCheck(key) != keyCheck {
		return "", ErrWrongKey
	}
	return OpenSecret(key, sealed, label)
}
