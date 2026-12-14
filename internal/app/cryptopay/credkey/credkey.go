// Package credkey seals the crypto payment provider's credentials (the
// NOWPayments API key and IPN secret) for storage in the database, with a
// 32-byte key kept in the server's .env.
//
// The setting keeps its historic name, TELESRV_CRYPTOPAY_WALLET_KEY: it
// also sealed the server wallet of the removed self-hosted receiver, and
// the credentials already stored on a server are sealed under it. When it
// is not configured, the first credential saved in the admin panel
// generates one and appends it to the config file.
package credkey

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// EnvKey is the .env setting holding the key.
const EnvKey = "TELESRV_CRYPTOPAY_WALLET_KEY"

const sealVersion byte = 1

// ErrWrongKey: the configured key cannot open the stored value (another key,
// or the stored data was changed).
var ErrWrongKey = errors.New("the credentials key (" + EnvKey + ") does not open the stored value: it was changed or belongs to another server")

// Generate returns a new random 32-byte key, base64url encoded.
func Generate() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Parse decodes a 32-byte key (base64url or standard base64, with or
// without padding, or 64 hex characters).
func Parse(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New(EnvKey + " is not set")
	}
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != 32 {
				return nil, fmt.Errorf("%s must be 32 bytes, got %d", EnvKey, len(b))
			}
			return b, nil
		}
	}
	return nil, errors.New(EnvKey + " is not base64 or hex")
}

// Check is a short public digest of the key, stored next to the sealed
// values so a wrong key is reported clearly. (The digest's label is the one
// the stored values were written with.)
func Check(key []byte) string {
	sum := sha256.Sum256(append([]byte("owpengram-cryptopay-wallet-key-check|"), key...))
	return hex.EncodeToString(sum[:8])
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("the credentials key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func secretAAD(label string) []byte { return []byte("owpengram-cryptopay-secret|v1|" + label) }

// SealSecret encrypts a secret with AES-256-GCM. The label is bound as
// additional data, so a sealed value cannot be swapped for another one.
func SealSecret(key []byte, plaintext, label string) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte{sealVersion}, nonce...)
	return gcm.Seal(out, nonce, []byte(plaintext), secretAAD(label)), nil
}

// OpenSecret decrypts a value sealed by SealSecret.
func OpenSecret(key, sealed []byte, label string) (string, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	if len(sealed) < 1+gcm.NonceSize()+gcm.Overhead() || sealed[0] != sealVersion {
		return "", errors.New("the stored secret is damaged")
	}
	nonce := sealed[1 : 1+gcm.NonceSize()]
	plain, err := gcm.Open(nil, nonce, sealed[1+gcm.NonceSize():], secretAAD(label))
	if err != nil {
		return "", ErrWrongKey
	}
	return string(plain), nil
}

// Vault seals and opens the provider credentials with the configured key
// (cryptopay.SecretSealer). Nothing it handles is ever logged.
type Vault struct {
	envFile string
	log     *zap.Logger
	now     func() time.Time

	mu      sync.Mutex
	keyText string // the key as configured or generated ("" = none)
}

// NewVault wires the vault. keyText is TELESRV_CRYPTOPAY_WALLET_KEY as
// configured ("" = none yet; an unusable value is reported when a stored
// credential is opened, never at startup); envFile is where a generated key
// is written ("" = nowhere: the key must then be configured by hand).
func NewVault(keyText, envFile string, log *zap.Logger) *Vault {
	if log == nil {
		log = zap.NewNop()
	}
	return &Vault{envFile: strings.TrimSpace(envFile), log: log, now: time.Now, keyText: strings.TrimSpace(keyText)}
}

// SealSecret seals a provider secret under the key, creating the key first
// when none is configured (appended to the config file). It returns the
// sealed value and the key's check digest (stored next to it).
func (v *Vault) SealSecret(label, plaintext string) ([]byte, string, error) {
	if v == nil {
		return nil, "", errors.New("the credentials key is not available")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.keyText == "" {
		gen, err := Generate()
		if err != nil {
			return nil, "", err
		}
		if err := v.appendKeyToEnvFile(gen); err != nil {
			return nil, "", err
		}
		v.keyText = gen
		v.log.Warn("cryptopay: a new credentials key was written to the config file; back it up with the database",
			zap.String("file", v.envFile), zap.String("setting", EnvKey))
	}
	key, err := Parse(v.keyText)
	if err != nil {
		return nil, "", err
	}
	defer clear(key)
	sealed, err := SealSecret(key, plaintext, label)
	if err != nil {
		return nil, "", err
	}
	return sealed, Check(key), nil
}

// OpenSecret opens a value sealed by SealSecret. keyCheck is the digest
// stored with it ("" = do not check).
func (v *Vault) OpenSecret(label string, sealed []byte, keyCheck string) (string, error) {
	if v == nil {
		return "", errors.New("the credentials key is not available")
	}
	v.mu.Lock()
	keyText := v.keyText
	v.mu.Unlock()
	if keyText == "" {
		return "", fmt.Errorf("%s is not set, so the stored payment provider credentials cannot be opened: restore it from your "+
			"backup of the server's .env, or enter the credentials again", EnvKey)
	}
	key, err := Parse(keyText)
	if err != nil {
		return "", err
	}
	defer clear(key)
	if keyCheck != "" && Check(key) != keyCheck {
		return "", ErrWrongKey
	}
	return OpenSecret(key, sealed, label)
}

func (v *Vault) checkEnvFileWritable() error {
	if v.envFile == "" {
		return fmt.Errorf("the server has no config file to store the credentials key in: set %s (32 random bytes, base64) yourself and restart", EnvKey)
	}
	f, err := os.OpenFile(v.envFile, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		return f.Close()
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("the credentials key cannot be written to %s (%v): set %s there yourself and restart", v.envFile, err, EnvKey)
	}
	dir := filepath.Dir(v.envFile)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("the credentials key cannot be written to %s: its directory does not exist", v.envFile)
	}
	return nil
}

// appendKeyToEnvFile writes the generated key to the env file (created with
// mode 0600 when missing), in the file's own line endings.
func (v *Vault) appendKeyToEnvFile(key string) error {
	if err := v.checkEnvFileWritable(); err != nil {
		return err
	}
	existing, err := os.ReadFile(v.envFile)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", v.envFile, err)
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
	b.WriteString("# Crypto payment provider credentials key, written by the admin panel on " + v.now().UTC().Format("2006-01-02") + "." + nl)
	b.WriteString("# It opens the NOWPayments credentials stored in the database. BACK IT UP with the database." + nl)
	b.WriteString(EnvKey + "=" + key + nl)
	f, err := os.OpenFile(v.envFile, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("the credentials key cannot be written to %s: %w", v.envFile, err)
	}
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		return fmt.Errorf("write the credentials key to %s: %w", v.envFile, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("write the credentials key to %s: %w", v.envFile, err)
	}
	return f.Close()
}
