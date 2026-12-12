package cryptopay

import (
	"context"
	"math/big"
)

// Driver is one chain's watch-only connection. The core (invoices, watcher,
// crediting) talks to chains only through this interface; nothing in it is
// EVM-specific. A chain kind (EVM today; TON, TRON later) is one driver
// implementation.
type Driver interface {
	// Chain returns the chain's configuration.
	Chain() ChainConfig
	// DeriveAddress returns the deposit address for derivation index i,
	// derived from the operator's extended public key. hdkey.ErrInvalidChild
	// means "skip this index".
	DeriveAddress(i uint32) (string, error)
	// NormalizeAddress returns the form addresses are compared in.
	NormalizeAddress(addr string) string
	// Head returns the current chain height.
	Head(ctx context.Context) (int64, error)
	// Scan reports transfers to the watched addresses since the opaque
	// cursor it returned last time (nil = start from the watches'
	// FromHeight). A Fresh watch asks for its range from FromHeight to be
	// covered even when the cursor is already past it. Transfers may repeat
	// across calls (after a reorg rewind); the core deduplicates them.
	Scan(ctx context.Context, cursor []byte, watches []Watch) (ScanResult, error)
	// Check re-reads previously seen transfers: whether each is still in the
	// canonical chain, its depth and (for tokens) its amount.
	Check(ctx context.Context, head int64, refs []TransferRef) ([]TransferState, error)
	// PaymentURI is the wallet deep link (and QR content) paying amount of
	// asset to address, e.g. an EIP-681 "ethereum:" URI.
	PaymentURI(asset Asset, address string, amount *big.Int) string
}

// Watch is one invoice address the scanner looks at.
type Watch struct {
	InvoiceID  int64
	Address    string
	Asset      Asset
	FromHeight int64
	Fresh      bool // never scanned yet: cover [FromHeight, cursor] too
}

// Transfer is one incoming transfer to a watched address.
type Transfer struct {
	Address   string
	Asset     Asset
	TxHash    string
	TxIndex   int // ordinal among this tx's matching transfers (0 native)
	LogIndex  int // -1 native
	Amount    *big.Int
	Height    int64
	BlockHash string
}

// ScanResult is one Scan step.
type ScanResult struct {
	Cursor    []byte
	Head      int64
	ScannedTo int64
	Transfers []Transfer
}

// TransferRef names a transfer to re-check.
type TransferRef struct {
	TxHash  string
	TxIndex int
	Address string
	Asset   Asset
}

// TransferState is Check's answer for one TransferRef.
type TransferState struct {
	Found         bool // in the canonical chain
	Failed        bool // mined but reverted
	Height        int64
	BlockHash     string
	Confirmations int64
	Amount        *big.Int // nil = unchanged
}
