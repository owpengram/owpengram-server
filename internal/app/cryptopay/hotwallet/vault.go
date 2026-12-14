package hotwallet

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// WalletKeyEnv is the .env setting holding the key that encrypts the seed.
const WalletKeyEnv = "TELESRV_CRYPTOPAY_WALLET_KEY"

const sealVersion byte = 1

// ErrWrongKey: the configured wallet key cannot decrypt the stored seed
// (another key, or the stored data was changed).
var ErrWrongKey = errors.New("the wallet key (" + WalletKeyEnv + ") does not decrypt the stored wallet: it was changed or belongs to another server")

// GenerateWalletKey returns a new random 32-byte key, base64url encoded.
func GenerateWalletKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ParseWalletKey decodes a 32-byte key (base64url or standard base64, with
// or without padding, or 64 hex characters).
func ParseWalletKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New(WalletKeyEnv + " is not set")
	}
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != 32 {
				return nil, fmt.Errorf("%s must be 32 bytes, got %d", WalletKeyEnv, len(b))
			}
			return b, nil
		}
	}
	return nil, errors.New(WalletKeyEnv + " is not base64 or hex")
}

// KeyCheck is a short public digest of the wallet key, stored next to the
// encrypted seed so a wrong key is reported clearly.
func KeyCheck(key []byte) string {
	sum := sha256.Sum256(append([]byte("owpengram-cryptopay-wallet-key-check|"), key...))
	return hex.EncodeToString(sum[:8])
}

func aad(keyID string) []byte { return []byte("owpengram-cryptopay-wallet-seed|v1|" + keyID) }

// Seal encrypts the recovery phrase with AES-256-GCM. The key id is bound as
// additional data, so a sealed seed cannot be moved to another wallet row.
func Seal(key []byte, mnemonic, keyID string) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte{sealVersion}, nonce...)
	return gcm.Seal(out, nonce, []byte(mnemonic), aad(keyID)), nil
}

// Open decrypts a sealed recovery phrase.
func Open(key, sealed []byte, keyID string) (string, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	if len(sealed) < 1+gcm.NonceSize()+gcm.Overhead() || sealed[0] != sealVersion {
		return "", errors.New("the stored wallet is damaged")
	}
	nonce := sealed[1 : 1+gcm.NonceSize()]
	plain, err := gcm.Open(nil, nonce, sealed[1+gcm.NonceSize():], aad(keyID))
	if err != nil {
		return "", ErrWrongKey
	}
	return string(plain), nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("wallet key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func secretAAD(label string) []byte { return []byte("owpengram-cryptopay-secret|v1|" + label) }

// SealSecret encrypts another secret the server keeps under the wallet key
// (a payment provider's API key or IPN secret) with AES-256-GCM. The label
// is bound as additional data, so a sealed value cannot be swapped for
// another one (or for the recovery phrase).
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
