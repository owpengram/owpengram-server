// Package hdkey is the watch-only half of BIP32: it parses an extended
// public key (xpub/tpub), derives non-hardened children from it and turns a
// public key into an Ethereum address. It cannot hold, parse or derive a
// private key, and it refuses input that looks like private material (xprv,
// WIF, raw hex keys, BIP39 mnemonics). The receiver derives every deposit
// address with it from the server wallet's account xpub; the private half
// lives in package hotwallet.
//
// Dependencies are ones the server already had: decred's secp256k1 (point
// arithmetic) and golang.org/x/crypto (Keccak-256, RIPEMD-160).
package hdkey

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"golang.org/x/crypto/ripemd160" //nolint:staticcheck // BIP32 fingerprints are defined as RIPEMD-160.
	"golang.org/x/crypto/sha3"
)

// HardenedOffset is the first hardened child index (2^31).
const HardenedOffset uint32 = 0x80000000

var (
	versionXpub = [4]byte{0x04, 0x88, 0xB2, 0x1E}
	versionTpub = [4]byte{0x04, 0x35, 0x87, 0xCF}
	versionXprv = [4]byte{0x04, 0x88, 0xAD, 0xE4}
	versionTprv = [4]byte{0x04, 0x35, 0x83, 0x94}
)

// ErrPrivateMaterial is returned for anything that looks like a private key,
// an extended private key or a seed phrase. The server must only ever see
// public material.
var ErrPrivateMaterial = errors.New("private key material is not accepted: an extended PUBLIC key (xpub) is expected, never an xprv, private key or seed phrase")

// ErrHardenedChild: public derivation cannot produce hardened children.
var ErrHardenedChild = errors.New("hardened child cannot be derived from a public key")

// ErrInvalidChild is BIP32's "proceed with the next index" case (IL >= n or
// the point at infinity), astronomically rare but defined.
var ErrInvalidChild = errors.New("invalid child key at this index, use the next one")

// ExtendedPublicKey is a BIP32 extended public key.
type ExtendedPublicKey struct {
	Version           [4]byte
	Depth             byte
	ParentFingerprint [4]byte
	ChildNumber       uint32
	ChainCode         [32]byte
	Key               [33]byte // compressed SEC1 point
	pub               *secp256k1.PublicKey
}

// Parse decodes a base58check xpub/tpub. Private or unknown versions fail;
// private material fails with ErrPrivateMaterial.
func Parse(s string) (*ExtendedPublicKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("extended public key is empty")
	}
	if LooksLikePrivateMaterial(s) {
		return nil, ErrPrivateMaterial
	}
	raw, err := base58CheckDecode(s)
	if err != nil {
		return nil, fmt.Errorf("extended public key: %w", err)
	}
	if len(raw) != 78 {
		return nil, fmt.Errorf("extended public key: payload is %d bytes, want 78", len(raw))
	}
	var k ExtendedPublicKey
	copy(k.Version[:], raw[0:4])
	switch k.Version {
	case versionXpub, versionTpub:
	case versionXprv, versionTprv:
		return nil, ErrPrivateMaterial
	default:
		return nil, fmt.Errorf("extended public key: unsupported version %x (expected an xpub; ypub/zpub are Bitcoin-only formats)", k.Version)
	}
	k.Depth = raw[4]
	copy(k.ParentFingerprint[:], raw[5:9])
	k.ChildNumber = binary.BigEndian.Uint32(raw[9:13])
	copy(k.ChainCode[:], raw[13:45])
	copy(k.Key[:], raw[45:78])
	if k.Key[0] == 0x00 {
		return nil, ErrPrivateMaterial
	}
	pub, err := secp256k1.ParsePubKey(k.Key[:])
	if err != nil || (k.Key[0] != 0x02 && k.Key[0] != 0x03) {
		return nil, errors.New("extended public key: key is not a valid compressed secp256k1 point")
	}
	k.pub = pub
	return &k, nil
}

// New builds an extended public key from its parts (package hotwallet
// neuters the server wallet's account node with it).
func New(version [4]byte, depth byte, parentFP [4]byte, child uint32, chainCode [32]byte, pub *secp256k1.PublicKey) *ExtendedPublicKey {
	k := &ExtendedPublicKey{Version: version, Depth: depth, ParentFingerprint: parentFP, ChildNumber: child, ChainCode: chainCode, pub: pub}
	copy(k.Key[:], pub.SerializeCompressed())
	return k
}

// MainnetVersion is the xpub version bytes.
func MainnetVersion() [4]byte { return versionXpub }

// PublicKey returns the node's public key.
func (k *ExtendedPublicKey) PublicKey() *secp256k1.PublicKey { return k.pub }

// Fingerprint is the first 4 bytes of HASH160(key), the parent fingerprint
// of this node's children.
func (k *ExtendedPublicKey) Fingerprint() [4]byte {
	var fp [4]byte
	copy(fp[:], Hash160(k.Key[:])[:4])
	return fp
}

// Child derives the non-hardened child i (CKDpub).
func (k *ExtendedPublicKey) Child(i uint32) (*ExtendedPublicKey, error) {
	if i >= HardenedOffset {
		return nil, ErrHardenedChild
	}
	data := make([]byte, 37)
	copy(data, k.Key[:])
	binary.BigEndian.PutUint32(data[33:], i)
	mac := hmac.New(sha512.New, k.ChainCode[:])
	mac.Write(data)
	sum := mac.Sum(nil)
	var il secp256k1.ModNScalar
	if overflow := il.SetByteSlice(sum[:32]); overflow {
		return nil, ErrInvalidChild
	}
	var tweak, parent, child secp256k1.JacobianPoint
	secp256k1.ScalarBaseMultNonConst(&il, &tweak)
	k.pub.AsJacobian(&parent)
	secp256k1.AddNonConst(&tweak, &parent, &child)
	if (child.X.IsZero() && child.Y.IsZero()) || child.Z.IsZero() {
		return nil, ErrInvalidChild
	}
	child.ToAffine()
	pub := secp256k1.NewPublicKey(&child.X, &child.Y)
	out := &ExtendedPublicKey{
		Version:           k.Version,
		Depth:             k.Depth + 1,
		ParentFingerprint: k.Fingerprint(),
		ChildNumber:       i,
		pub:               pub,
	}
	copy(out.ChainCode[:], sum[32:])
	copy(out.Key[:], pub.SerializeCompressed())
	return out, nil
}

// String serialises the key as base58check.
func (k *ExtendedPublicKey) String() string {
	raw := make([]byte, 0, 78)
	raw = append(raw, k.Version[:]...)
	raw = append(raw, k.Depth)
	raw = append(raw, k.ParentFingerprint[:]...)
	var cn [4]byte
	binary.BigEndian.PutUint32(cn[:], k.ChildNumber)
	raw = append(raw, cn[:]...)
	raw = append(raw, k.ChainCode[:]...)
	raw = append(raw, k.Key[:]...)
	return base58CheckEncode(raw)
}

// ID is a short, stable, non-reversible name for the key (for the derivation
// index table): the hex SHA-256 of chain code and key, first 16 bytes.
func (k *ExtendedPublicKey) ID() string {
	h := sha256.New()
	h.Write(k.ChainCode[:])
	h.Write(k.Key[:])
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// ExternalChain resolves the node deposit addresses are derived under, from
// the key an operator exports:
//
//   - depth 3, the BIP44 account key m/44'/coin'/account' ("Account
//     Extended Public Key") -> its external chain child /0;
//   - depth 4, the external chain key m/44'/coin'/account'/0 ("BIP32
//     Extended Public Key" in BIP39 tools) -> used as is.
//
// Addresses are then <chain>/<index>, i.e. m/44'/coin'/account'/0/<index>.
// The returned path describes the resolved node for logs and docs.
func ExternalChain(k *ExtendedPublicKey) (*ExtendedPublicKey, string, error) {
	switch k.Depth {
	case 3:
		if k.ChildNumber < HardenedOffset {
			return nil, "", errors.New("extended public key: a depth-3 key must be a hardened BIP44 account key (m/44'/60'/0')")
		}
		chain, err := k.Child(0)
		if err != nil {
			return nil, "", err
		}
		return chain, fmt.Sprintf("m/44'/coin'/%d'/0", k.ChildNumber-HardenedOffset), nil
	case 4:
		if k.ChildNumber != 0 {
			return nil, "", errors.New("extended public key: a depth-4 key must be the external chain m/44'/60'/<account>'/0, not the change chain")
		}
		return k, "m/44'/coin'/<account>'/0", nil
	default:
		return nil, "", fmt.Errorf("extended public key: depth %d is not a BIP44 account key (depth 3, m/44'/60'/0') or its external chain (depth 4, m/44'/60'/0'/0)", k.Depth)
	}
}

// Hash160 is RIPEMD-160(SHA-256(b)).
func Hash160(b []byte) []byte {
	s := sha256.Sum256(b)
	r := ripemd160.New()
	r.Write(s[:])
	return r.Sum(nil)
}

// Keccak256 is Ethereum's (pre-NIST) Keccak-256.
func Keccak256(parts ...[]byte) []byte {
	h := sha3.NewLegacyKeccak256()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// EthereumAddress returns pub's address in EIP-55 checksum form.
func EthereumAddress(pub *secp256k1.PublicKey) string {
	unc := pub.SerializeUncompressed()
	return ChecksumAddress(hex.EncodeToString(Keccak256(unc[1:])[12:]))
}

// ChecksumAddress applies EIP-55 mixed-case checksumming to a 20-byte hex
// address (with or without 0x). Invalid input is returned lower-cased as is.
func ChecksumAddress(addr string) string {
	a := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(addr, "0x"), "0X"))
	if len(a) != 40 {
		return "0x" + a
	}
	if _, err := hex.DecodeString(a); err != nil {
		return "0x" + a
	}
	hash := hex.EncodeToString(Keccak256([]byte(a)))
	out := []byte(a)
	for i, c := range out {
		if c >= 'a' && c <= 'f' && hash[i] >= '8' {
			out[i] = c - 'a' + 'A'
		}
	}
	return "0x" + string(out)
}

// LooksLikePrivateMaterial reports whether s looks like a private key in any
// common encoding: an extended private key (xprv/tprv/yprv/zprv/...), a raw
// 32-byte hex key, a WIF key, or a BIP39 seed phrase (12+ words).
func LooksLikePrivateMaterial(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	for _, p := range []string{"xprv", "tprv", "yprv", "zprv", "uprv", "vprv"} {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	hexPart := strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if len(hexPart) == 64 {
		if _, err := hex.DecodeString(hexPart); err == nil {
			return true
		}
	}
	if words := strings.Fields(s); len(words) >= 12 {
		alpha := 0
		for _, w := range words {
			if strings.IndexFunc(w, func(r rune) bool { return !unicode.IsLetter(r) }) < 0 {
				alpha++
			}
		}
		if alpha >= 12 {
			return true
		}
	}
	// WIF: base58check of 0x80/0xEF || 32-byte key [|| 0x01].
	if len(s) == 51 || len(s) == 52 {
		if raw, err := base58CheckDecode(s); err == nil && (len(raw) == 33 || len(raw) == 34) && (raw[0] == 0x80 || raw[0] == 0xEF) {
			return true
		}
	}
	return false
}

// --- base58check -------------------------------------------------------------

const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

var base58Index = func() [256]int {
	var idx [256]int
	for i := range idx {
		idx[i] = -1
	}
	for i := 0; i < len(base58Alphabet); i++ {
		idx[base58Alphabet[i]] = i
	}
	return idx
}()

func base58Decode(s string) ([]byte, error) {
	n := new(big.Int)
	radix := big.NewInt(58)
	for i := 0; i < len(s); i++ {
		v := base58Index[s[i]]
		if v < 0 {
			return nil, fmt.Errorf("invalid base58 character %q", s[i])
		}
		n.Mul(n, radix)
		n.Add(n, big.NewInt(int64(v)))
	}
	out := n.Bytes()
	zeros := 0
	for zeros < len(s) && s[zeros] == '1' {
		zeros++
	}
	return append(make([]byte, zeros), out...), nil
}

func base58Encode(b []byte) string {
	n := new(big.Int).SetBytes(b)
	radix := big.NewInt(58)
	mod := new(big.Int)
	var out []byte
	for n.Sign() > 0 {
		n.DivMod(n, radix, mod)
		out = append(out, base58Alphabet[mod.Int64()])
	}
	for _, c := range b {
		if c != 0 {
			break
		}
		out = append(out, '1')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

func base58CheckDecode(s string) ([]byte, error) {
	raw, err := base58Decode(s)
	if err != nil {
		return nil, err
	}
	if len(raw) < 5 {
		return nil, errors.New("too short")
	}
	payload, sum := raw[:len(raw)-4], raw[len(raw)-4:]
	first := sha256.Sum256(payload)
	second := sha256.Sum256(first[:])
	if !bytes.Equal(second[:4], sum) {
		return nil, errors.New("bad checksum")
	}
	return payload, nil
}

func base58CheckEncode(payload []byte) string {
	first := sha256.Sum256(payload)
	second := sha256.Sum256(first[:])
	return base58Encode(append(append([]byte(nil), payload...), second[:4]...))
}
