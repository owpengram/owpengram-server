package hotwallet

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"math/big"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"

	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/app/cryptopay/hdkey"
)

// Node is a BIP32 private node.
type Node struct {
	key       *secp256k1.PrivateKey
	chainCode [32]byte
	depth     byte
	parentFP  [4]byte
	child     uint32
}

// Master is the BIP32 master node of seed.
func Master(seed []byte) (*Node, error) {
	mac := hmac.New(sha512.New, []byte("Bitcoin seed"))
	mac.Write(seed)
	sum := mac.Sum(nil)
	var k secp256k1.ModNScalar
	if overflow := k.SetByteSlice(sum[:32]); overflow || k.IsZero() {
		return nil, errors.New("invalid master key")
	}
	out := &Node{key: secp256k1.NewPrivateKey(&k)}
	copy(out.chainCode[:], sum[32:])
	return out, nil
}

func (x *Node) fingerprint() [4]byte {
	var fp [4]byte
	copy(fp[:], hdkey.Hash160(x.key.PubKey().SerializeCompressed())[:4])
	return fp
}

// Child is CKDpriv (i >= hdkey.HardenedOffset derives a hardened child).
func (x *Node) Child(i uint32) (*Node, error) {
	data := make([]byte, 0, 37)
	if i >= hdkey.HardenedOffset {
		data = append(data, 0)
		data = append(data, x.key.Serialize()...)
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
	out := &Node{key: secp256k1.NewPrivateKey(&il), depth: x.depth + 1, parentFP: x.fingerprint(), child: i}
	copy(out.chainCode[:], sum[32:])
	return out, nil
}

// Path derives a chain of children.
func (x *Node) Path(indexes ...uint32) (*Node, error) {
	cur := x
	for _, i := range indexes {
		next, err := cur.Child(i)
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// Public is the extended public key of x.
func (x *Node) Public() *hdkey.ExtendedPublicKey {
	return hdkey.New(hdkey.MainnetVersion(), x.depth, x.parentFP, x.child, x.chainCode, x.key.PubKey())
}

// Address is the Ethereum address of x.
func (x *Node) Address() string { return hdkey.EthereumAddress(x.key.PubKey()) }

// Zero wipes the private scalar (best effort: Go may have copied it).
func (x *Node) Zero() {
	if x != nil && x.key != nil {
		x.key.Zero()
	}
}

// AccountKey is m/44'/60'/<account>' of seed.
func AccountKey(seed []byte, account uint32) (*Node, error) {
	m, err := Master(seed)
	if err != nil {
		return nil, err
	}
	defer m.Zero()
	h := hdkey.HardenedOffset
	return m.Path(44+h, 60+h, account+h)
}

// Sign signs a legacy EIP-155 transaction for chainID with x (RFC 6979
// deterministic, low-S) and returns the raw signed transaction.
func (x *Node) Sign(tx evm.LegacyTx, chainID uint64) []byte {
	sig := ecdsa.SignCompact(x.key, tx.SigningHash(chainID), false) // [27+recid] || R || S
	r := new(big.Int).SetBytes(sig[1:33])
	s := new(big.Int).SetBytes(sig[33:65])
	return tx.EncodeSigned(chainID, sig[0]-27, r, s)
}
