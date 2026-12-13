// Package evm is the cryptopay chain driver for Ethereum-compatible chains
// (Sepolia today; Ethereum, Base, BSC, Polygon by configuration), plus the
// small JSON-RPC client it and the offline sweep tool share.
package evm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const maxResponseBytes = 32 << 20

// Client is a minimal Ethereum JSON-RPC client. Errors never include the
// endpoint URL, which may carry an API key.
type Client struct {
	url  string
	http *http.Client
	id   atomic.Int64
}

// NewClient returns a client for endpoint with a per-call timeout.
func NewClient(endpoint string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Client{url: endpoint, http: &http.Client{Timeout: timeout}}
}

// RPCError is a JSON-RPC error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *RPCError       `json:"error"`
}

// Call invokes method and decodes the result into out (nil to discard).
func (c *Client) Call(ctx context.Context, method string, params []any, out any) error {
	if params == nil {
		params = []any{}
	}
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: c.id.Add(1), Method: method, Params: params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: bad endpoint", method)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("%s: %w", method, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("%s: read response: %w", method, err)
	}
	if len(data) > maxResponseBytes {
		return fmt.Errorf("%s: response too large", method)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: http status %d", method, resp.StatusCode)
	}
	var r rpcResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return fmt.Errorf("%s: decode response: %w", method, err)
	}
	if r.Error != nil {
		return fmt.Errorf("%s: %w", method, r.Error)
	}
	if out == nil {
		return nil
	}
	if len(r.Result) == 0 {
		return fmt.Errorf("%s: empty result", method)
	}
	if err := json.Unmarshal(r.Result, out); err != nil {
		return fmt.Errorf("%s: decode result: %w", method, err)
	}
	return nil
}

// --- typed helpers -----------------------------------------------------------

// ChainID returns eth_chainId.
func (c *Client) ChainID(ctx context.Context) (uint64, error) {
	var s string
	if err := c.Call(ctx, "eth_chainId", nil, &s); err != nil {
		return 0, err
	}
	return ParseQuantity(s)
}

// BlockNumber returns eth_blockNumber.
func (c *Client) BlockNumber(ctx context.Context) (int64, error) {
	var s string
	if err := c.Call(ctx, "eth_blockNumber", nil, &s); err != nil {
		return 0, err
	}
	n, err := ParseQuantity(s)
	return int64(n), err
}

// Block is the subset of an eth_getBlockByNumber result the driver reads.
type Block struct {
	Number       string            `json:"number"`
	Hash         string            `json:"hash"`
	ParentHash   string            `json:"parentHash"`
	Transactions []json.RawMessage `json:"transactions"`
}

// Tx is the subset of a transaction object the driver reads.
type Tx struct {
	Hash  string `json:"hash"`
	To    string `json:"to"`
	Value string `json:"value"`
}

// BlockByNumber returns a block, with full transactions when fullTx is set;
// nil when the node does not have it.
func (c *Client) BlockByNumber(ctx context.Context, n int64, fullTx bool) (*Block, error) {
	var b *Block
	if err := c.Call(ctx, "eth_getBlockByNumber", []any{Quantity(uint64(n)), fullTx}, &b); err != nil {
		return nil, err
	}
	return b, nil
}

// Log is an event log.
type Log struct {
	Address         string   `json:"address"`
	Topics          []string `json:"topics"`
	Data            string   `json:"data"`
	BlockNumber     string   `json:"blockNumber"`
	BlockHash       string   `json:"blockHash"`
	TransactionHash string   `json:"transactionHash"`
	LogIndex        string   `json:"logIndex"`
	Removed         bool     `json:"removed"`
}

// LogFilter is an eth_getLogs filter.
type LogFilter struct {
	FromBlock string   `json:"fromBlock"`
	ToBlock   string   `json:"toBlock"`
	Address   []string `json:"address,omitempty"`
	Topics    []any    `json:"topics,omitempty"`
}

// Logs returns eth_getLogs.
func (c *Client) Logs(ctx context.Context, f LogFilter) ([]Log, error) {
	var logs []Log
	if err := c.Call(ctx, "eth_getLogs", []any{f}, &logs); err != nil {
		return nil, err
	}
	return logs, nil
}

// Receipt is the subset of a transaction receipt the driver reads.
type Receipt struct {
	Status      string `json:"status"`
	BlockNumber string `json:"blockNumber"`
	BlockHash   string `json:"blockHash"`
	Logs        []Log  `json:"logs"`
}

// TransactionReceipt returns the receipt, nil when the tx is not mined (or
// was reorged out).
func (c *Client) TransactionReceipt(ctx context.Context, hash string) (*Receipt, error) {
	var r *Receipt
	if err := c.Call(ctx, "eth_getTransactionReceipt", []any{hash}, &r); err != nil {
		return nil, err
	}
	return r, nil
}

// Balance returns eth_getBalance at "latest".
func (c *Client) Balance(ctx context.Context, addr string) (*big.Int, error) {
	var s string
	if err := c.Call(ctx, "eth_getBalance", []any{addr, "latest"}, &s); err != nil {
		return nil, err
	}
	return ParseBig(s)
}

// NonceAt returns eth_getTransactionCount at "pending".
func (c *Client) NonceAt(ctx context.Context, addr string) (uint64, error) {
	var s string
	if err := c.Call(ctx, "eth_getTransactionCount", []any{addr, "pending"}, &s); err != nil {
		return 0, err
	}
	return ParseQuantity(s)
}

// GasPrice returns eth_gasPrice.
func (c *Client) GasPrice(ctx context.Context) (*big.Int, error) {
	var s string
	if err := c.Call(ctx, "eth_gasPrice", nil, &s); err != nil {
		return nil, err
	}
	return ParseBig(s)
}

// CallContract runs eth_call at "latest".
func (c *Client) CallContract(ctx context.Context, to, data string) (string, error) {
	var s string
	err := c.Call(ctx, "eth_call", []any{map[string]string{"to": to, "data": data}, "latest"}, &s)
	return s, err
}

var _ SweepRPC = (*Client)(nil)

// TokenBalance returns an ERC-20 balanceOf(addr) at "latest".
func (c *Client) TokenBalance(ctx context.Context, contract, addr string) (*big.Int, error) {
	a := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(addr), "0x"), "0X"))
	if len(a) != 40 {
		return nil, fmt.Errorf("balanceOf: bad address")
	}
	res, err := c.CallContract(ctx, contract, "0x70a08231"+strings.Repeat("0", 24)+a)
	if err != nil {
		return nil, err
	}
	return ParseBig(res)
}

// EstimateGas runs eth_estimateGas.
func (c *Client) EstimateGas(ctx context.Context, from, to, data string) (uint64, error) {
	var s string
	if err := c.Call(ctx, "eth_estimateGas", []any{map[string]string{"from": from, "to": to, "data": data}}, &s); err != nil {
		return 0, err
	}
	return ParseQuantity(s)
}

// SendRawTransaction broadcasts a signed transaction and returns its hash.
func (c *Client) SendRawTransaction(ctx context.Context, rawHex string) (string, error) {
	var s string
	err := c.Call(ctx, "eth_sendRawTransaction", []any{rawHex}, &s)
	return s, err
}

// --- hex quantities ----------------------------------------------------------

// Quantity encodes n as a JSON-RPC hex quantity.
func Quantity(n uint64) string { return "0x" + strconv.FormatUint(n, 16) }

// BigQuantity encodes n as a JSON-RPC hex quantity.
func BigQuantity(n *big.Int) string {
	if n == nil || n.Sign() == 0 {
		return "0x0"
	}
	return "0x" + n.Text(16)
}

// ParseQuantity decodes a hex quantity into uint64.
func ParseQuantity(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "0x") && !strings.HasPrefix(s, "0X") {
		return 0, fmt.Errorf("bad quantity %q", s)
	}
	if len(s) == 2 {
		return 0, nil
	}
	return strconv.ParseUint(s[2:], 16, 64)
}

// ParseBig decodes a hex quantity (or 32-byte data word) into a big.Int.
func ParseBig(s string) (*big.Int, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "0x") && !strings.HasPrefix(s, "0X") {
		return nil, fmt.Errorf("bad quantity %q", s)
	}
	if len(s) == 2 {
		return new(big.Int), nil
	}
	n, ok := new(big.Int).SetString(s[2:], 16)
	if !ok {
		return nil, fmt.Errorf("bad quantity %q", s)
	}
	return n, nil
}
