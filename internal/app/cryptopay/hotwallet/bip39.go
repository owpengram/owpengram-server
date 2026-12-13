// Package hotwallet is the server-held crypto wallet of the payment
// receiver: a BIP39 seed generated on the server, kept encrypted in the
// database (AES-256-GCM under TELESRV_CRYPTOPAY_WALLET_KEY), and the BIP32
// private derivation and transaction signing that let the server move the
// coins off its own deposit addresses (withdraw, auto-sweep).
//
// The owner chose a hot wallet for simplicity: one button in the admin panel
// creates it. Whoever controls both the database and the .env file of the
// server can move the funds, so the panel offers frequent (auto-)sweeps to
// a cold address and a one-time view of the recovery phrase for a paper
// backup. The seed is never logged and never sent anywhere except that
// explicit, audited reveal.
//
// The key code mirrors cmd/cryptopay-sweep (the offline signer, kept
// standalone on purpose); both are checked against the same test vectors
// (internal/app/cryptopay/testdata/wallet-vectors.json).
package hotwallet

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"

	"golang.org/x/text/unicode/norm"
)

//go:embed english.txt
var englishRaw string

var (
	wordsOnce sync.Once
	words     []string
	wordIndex map[string]int
)

func wordlist() ([]string, map[string]int) {
	wordsOnce.Do(func() {
		words = strings.Fields(englishRaw)
		wordIndex = make(map[string]int, len(words))
		for i, w := range words {
			wordIndex[w] = i
		}
	})
	return words, wordIndex
}

// ErrBadMnemonic: not a valid English BIP39 phrase (unknown word, wrong
// length or checksum).
var ErrBadMnemonic = errors.New("not a valid BIP39 recovery phrase")

// NewMnemonic encodes entropy (16..32 bytes, a multiple of 4) as an English
// BIP39 phrase: 32 bytes give 24 words.
func NewMnemonic(entropy []byte) (string, error) {
	n := len(entropy)
	if n < 16 || n > 32 || n%4 != 0 {
		return "", fmt.Errorf("entropy must be 16..32 bytes in steps of 4, got %d", n)
	}
	list, _ := wordlist()
	if len(list) != 2048 {
		return "", errors.New("bip39 word list is damaged")
	}
	sum := sha256.Sum256(entropy)
	csBits := n * 8 / 32
	// entropy || first csBits of the checksum, read 11 bits at a time.
	v := new(big.Int).SetBytes(entropy)
	v.Lsh(v, uint(csBits))
	v.Or(v, big.NewInt(int64(sum[0]>>(8-csBits))))
	count := (n*8 + csBits) / 11
	out := make([]string, count)
	mask := big.NewInt(2047)
	for i := count - 1; i >= 0; i-- {
		idx := new(big.Int).And(v, mask).Int64()
		out[i] = list[idx]
		v.Rsh(v, 11)
	}
	return strings.Join(out, " "), nil
}

// ValidateMnemonic checks the words and the checksum of an English phrase.
func ValidateMnemonic(mnemonic string) error {
	_, index := wordlist()
	fields := strings.Fields(strings.ToLower(norm.NFKD.String(mnemonic)))
	switch len(fields) {
	case 12, 15, 18, 21, 24:
	default:
		return ErrBadMnemonic
	}
	v := new(big.Int)
	for _, w := range fields {
		i, ok := index[w]
		if !ok {
			return ErrBadMnemonic
		}
		v.Lsh(v, 11)
		v.Or(v, big.NewInt(int64(i)))
	}
	totalBits := len(fields) * 11
	csBits := totalBits / 33
	entBits := totalBits - csBits
	cs := new(big.Int).And(v, big.NewInt(int64(1<<csBits-1))).Int64()
	ent := new(big.Int).Rsh(v, uint(csBits)).FillBytes(make([]byte, entBits/8))
	sum := sha256.Sum256(ent)
	if int64(sum[0]>>(8-csBits)) != cs {
		return ErrBadMnemonic
	}
	return nil
}

// Seed is the BIP39 seed: PBKDF2-HMAC-SHA512(NFKD(mnemonic),
// "mnemonic"+NFKD(passphrase), 2048 rounds, 64 bytes).
func Seed(mnemonic, passphrase string) ([]byte, error) {
	fields := strings.Fields(norm.NFKD.String(mnemonic))
	return pbkdf2.Key(sha512.New, strings.Join(fields, " "), []byte("mnemonic"+norm.NFKD.String(passphrase)), 2048, 64)
}
