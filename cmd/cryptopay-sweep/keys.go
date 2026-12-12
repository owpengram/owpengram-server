package main

// Private-key half of the sweep tool: BIP39 seed, BIP32 private derivation
// and Ethereum transaction signing. It lives only in this command: the
// server packages never derive or hold a private key.

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"golang.org/x/text/unicode/norm"

	"telesrv/internal/app/cryptopay/hdkey"
)

// mnemonicSeed is the BIP39 seed: PBKDF2-HMAC-SHA512(NFKD(mnemonic),
// "mnemonic"+NFKD(passphrase), 2048 rounds, 64 bytes). Word list checksums
// are not verified (no word list is bundled); a typo is caught instead by
// comparing the derived addresses with the ones the server used.
func mnemonicSeed(mnemonic, passphrase string) ([]byte, error) {
	words := strings.Fields(norm.NFKD.String(mnemonic))
	switch len(words) {
	case 12, 15, 18, 21, 24:
	default:
		return nil, fmt.Errorf("a seed phrase has 12, 15, 18, 21 or 24 words, got %d", len(words))
	}
	return pbkdf2.Key(sha512.New, strings.Join(words, " "), []byte("mnemonic"+norm.NFKD.String(passphrase)), 2048, 64)
}

// xprv is a BIP32 private node.
type xprv struct {
	key       *secp256k1.PrivateKey
	chainCode [32]byte
	depth     byte
	parentFP  [4]byte
	child     uint32
}

func masterKey(seed []byte) (*xprv, error) {
	mac := hmac.New(sha512.New, []byte("Bitcoin seed"))
	mac.Write(seed)
	sum := mac.Sum(nil)
	var k secp256k1.ModNScalar
	if overflow := k.SetByteSlice(sum[:32]); overflow || k.IsZero() {
		return nil, errors.New("invalid master key (try another seed)")
	}
	out := &xprv{key: secp256k1.NewPrivateKey(&k)}
	copy(out.chainCode[:], sum[32:])
	return out, nil
}

func (x *xprv) fingerprint() [4]byte {
	var fp [4]byte
	copy(fp[:], hdkey.Hash160(x.key.PubKey().SerializeCompressed())[:4])
	return fp
}

// child is CKDpriv.
func (x *xprv) childKey(i uint32) (*xprv, error) {
	data := make([]byte, 0, 37)
	if i >= hdkey.HardenedOffset {
		data = append(data, 0)
		b := x.key.Serialize()
		data = append(data, b...)
	} else {
		data = append(data, x.key.PubKey().SerializeCompressed()...)
	}
	data = binary.BigEndian.AppendUint32(data, i)
	mac := hmac.New(sha512.New, x.chainCode[:])
	mac.Write(data)
	sum := mac.Sum(nil)
	var il secp256k1.ModNScalar
	if overflow := il.SetByteSlice(sum[:32]); overflow {
		return nil, hdkey.ErrInvalidChild
	}
	il.Add(&x.key.Key)
	if il.IsZero() {
		return nil, hdkey.ErrInvalidChild
	}
	out := &xprv{key: secp256k1.NewPrivateKey(&il), depth: x.depth + 1, parentFP: x.fingerprint(), child: i}
	copy(out.chainCode[:], sum[32:])
	return out, nil
}

func (x *xprv) path(indexes ...uint32) (*xprv, error) {
	cur := x
	for _, i := range indexes {
		next, err := cur.childKey(i)
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// neuter is the extended public key of x.
func (x *xprv) neuter() *hdkey.ExtendedPublicKey {
	return hdkey.New(hdkey.MainnetVersion(), x.depth, x.parentFP, x.child, x.chainCode, x.key.PubKey())
}

func (x *xprv) address() string { return hdkey.EthereumAddress(x.key.PubKey()) }

const h = hdkey.HardenedOffset

// accountKey is m/44'/60'/<account>'.
func accountKey(seed []byte, account uint32) (*xprv, error) {
	m, err := masterKey(seed)
	if err != nil {
		return nil, err
	}
	return m.path(44+h, 60+h, account+h)
}

// ---------------------------------------------------------------------------
// Transactions (legacy, EIP-155)
// ---------------------------------------------------------------------------

type legacyTx struct {
	Nonce    uint64
	GasPrice *big.Int
	Gas      uint64
	To       []byte // 20 bytes
	Value    *big.Int
	Data     []byte
}

func (t legacyTx) fields() []any {
	return []any{t.Nonce, t.GasPrice, t.Gas, t.To, t.Value, t.Data}
}

// signingHash is keccak256(rlp([nonce, gasPrice, gas, to, value, data, chainId, 0, 0])).
func (t legacyTx) signingHash(chainID uint64) []byte {
	return hdkey.Keccak256(rlpEncode(append(t.fields(), chainID, uint64(0), uint64(0))))
}

// sign returns the raw signed transaction and its hash.
func (t legacyTx) sign(key *secp256k1.PrivateKey, chainID uint64) (raw []byte, hash []byte) {
	sig := ecdsa.SignCompact(key, t.signingHash(chainID), false) // [27+recid] || R || S
	recID := uint64(sig[0] - 27)
	v := new(big.Int).SetUint64(chainID)
	v.Mul(v, big.NewInt(2)).Add(v, new(big.Int).SetUint64(35+recID))
	r := new(big.Int).SetBytes(sig[1:33])
	s := new(big.Int).SetBytes(sig[33:65])
	raw = rlpEncode(append(t.fields(), v, r, s))
	return raw, hdkey.Keccak256(raw)
}

// erc20TransferData is transfer(address,uint256) calldata.
func erc20TransferData(to []byte, amount *big.Int) []byte {
	out := []byte{0xa9, 0x05, 0x9c, 0xbb}
	out = append(out, make([]byte, 12)...)
	out = append(out, to...)
	return append(out, amount.FillBytes(make([]byte, 32))...)
}

// ---------------------------------------------------------------------------
// RLP
// ---------------------------------------------------------------------------

func rlpEncode(v any) []byte {
	switch x := v.(type) {
	case []byte:
		if len(x) == 1 && x[0] < 0x80 {
			return []byte{x[0]}
		}
		return append(rlpLength(len(x), 0x80), x...)
	case uint64:
		return rlpEncode(new(big.Int).SetUint64(x))
	case *big.Int:
		if x == nil || x.Sign() == 0 {
			return []byte{0x80}
		}
		return rlpEncode(x.Bytes())
	case []any:
		var body []byte
		for _, item := range x {
			body = append(body, rlpEncode(item)...)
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
