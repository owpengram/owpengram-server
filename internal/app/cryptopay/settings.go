package cryptopay

import (
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/app/cryptopay/hdkey"
)

// RawSettings are the TELESRV_CRYPTOPAY_* values as read from the
// environment (internal/config fills it; ParseSettings validates it).
type RawSettings struct {
	Enabled       bool
	Chains        string // comma list of chain keys, e.g. "sepolia"
	RPCURL        string // one URL for every chain, or "chain=url,chain=url"
	XPub          string // account (or external chain) extended PUBLIC key
	Confirmations string // "" = chain default, "3", or "chain=3,chain=12"
	ExplorerURL   string // "" = chain default, a URL, or "chain=url,..."
	Tokens        string // "chain:SYMBOL:contract:decimals,..."
	Packages      string // "stars:usd,..."
	Rates         string // "SYMBOL:usd,..." or "chain:SYMBOL:usd,..."
	InvoiceTTL    time.Duration
	PollInterval  time.Duration
	LateWindow    time.Duration
}

// DefaultPackages are PLACEHOLDER prices the owner must replace with their
// own (TELESRV_CRYPTOPAY_PACKAGES).
const DefaultPackages = "100:1.99,500:8.99,1000:16.99,2500:39.99"

// DefaultRates is a PLACEHOLDER testnet rate (USD per whole coin): Sepolia
// ETH has no market price, so any fixed number works for testing.
const DefaultRates = "ETH:3000"

// Package is one Stars bundle and its USD price.
type Package struct {
	Stars    int64
	USDCents int64
}

// USD formats the price as "$8.99".
func (p Package) USD() string { return FormatUSD(p.USDCents) }

// Asset identifies one payable coin on one chain.
type Asset struct {
	Chain    string
	Symbol   string
	Decimals int
	// Contract is the token contract (driver-specific id); "" is the chain's
	// native coin.
	Contract string
}

// Key is "<chain>:<SYMBOL>", the coin's stable name in callbacks and config.
func (a Asset) Key() string { return a.Chain + ":" + a.Symbol }

// Native reports whether a is the chain's native coin.
func (a Asset) Native() bool { return a.Contract == "" }

// Precision is how many decimals quotes are rounded up to.
func (a Asset) Precision() int {
	if a.Decimals < 6 {
		return a.Decimals
	}
	return 6
}

// ChainConfig is one configured chain.
type ChainConfig struct {
	Key           string
	Kind          string // driver kind, "evm"
	Name          string
	NetworkID     uint64 // EVM chain id
	Testnet       bool
	RPCURL        string
	Confirmations int
	ExplorerURL   string // base URL, no trailing slash
	Native        Asset
	Tokens        []Asset
}

// Assets lists the native coin followed by the tokens.
func (c ChainConfig) Assets() []Asset {
	return append([]Asset{c.Native}, c.Tokens...)
}

// TxURLTemplate is the explorer link for a transaction ("{tx}").
func (c ChainConfig) TxURLTemplate() string {
	if c.ExplorerURL == "" {
		return ""
	}
	return c.ExplorerURL + "/tx/{tx}"
}

// AddressURLTemplate is the explorer link for an address ("{address}").
func (c ChainConfig) AddressURLTemplate() string {
	if c.ExplorerURL == "" {
		return ""
	}
	return c.ExplorerURL + "/address/{address}"
}

// Coin is one asset offered in the bot, with its locked-in USD rate.
type Coin struct {
	Asset   Asset
	Chain   ChainConfig
	RateUSD *big.Rat
}

// Label is "ETH · Sepolia".
func (c Coin) Label() string { return c.Asset.Symbol + " · " + c.Chain.Name }

// Settings is the validated configuration.
type Settings struct {
	Enabled bool
	Chains  []ChainConfig
	// KeyRoot is the node addresses are derived under (the external chain
	// m/44'/60'/0'/0); KeyID names it for the derivation index; KeyPath
	// describes it for logs.
	KeyRoot *hdkey.ExtendedPublicKey
	KeyID   string
	KeyPath string
	// XPub is the configured extended public key as given (public, but
	// private: it reveals every deposit address); XPubDepth is its BIP32
	// depth (3 account key, 4 external chain) and Account its BIP44 account
	// number (-1 when the key does not say: a depth-4 key).
	XPub         string
	XPubDepth    int
	Account      int
	Packages     []Package
	Coins        []Coin
	InvoiceTTL   time.Duration
	PollInterval time.Duration
	LateWindow   time.Duration
}

// Testnet reports whether every configured chain is a testnet.
func (s Settings) Testnet() bool {
	if len(s.Chains) == 0 {
		return false
	}
	for _, c := range s.Chains {
		if !c.Testnet {
			return false
		}
	}
	return true
}

type chainPreset struct {
	kind          string
	name          string
	networkID     uint64
	testnet       bool
	nativeSymbol  string
	decimals      int
	confirmations int
	rpcURL        string
	explorerURL   string
}

// chainPresets are the chains the receiver knows. Only Sepolia has a default
// RPC endpoint (a public one); a mainnet chain must be listed explicitly in
// TELESRV_CRYPTOPAY_CHAINS and given its own RPC URL.
var chainPresets = map[string]chainPreset{
	"sepolia":  {kind: "evm", name: "Sepolia", networkID: 11155111, testnet: true, nativeSymbol: "ETH", decimals: 18, confirmations: 3, rpcURL: "https://ethereum-sepolia-rpc.publicnode.com", explorerURL: "https://sepolia.etherscan.io"},
	"ethereum": {kind: "evm", name: "Ethereum", networkID: 1, nativeSymbol: "ETH", decimals: 18, confirmations: 12, explorerURL: "https://etherscan.io"},
	"base":     {kind: "evm", name: "Base", networkID: 8453, nativeSymbol: "ETH", decimals: 18, confirmations: 12, explorerURL: "https://basescan.org"},
	"bsc":      {kind: "evm", name: "BNB Smart Chain", networkID: 56, nativeSymbol: "BNB", decimals: 18, confirmations: 15, explorerURL: "https://bscscan.com"},
	"polygon":  {kind: "evm", name: "Polygon", networkID: 137, nativeSymbol: "POL", decimals: 18, confirmations: 64, explorerURL: "https://polygonscan.com"},
}

var (
	chainKeyRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	symbolRE    = regexp.MustCompile(`^[A-Z0-9]{1,12}$`)
	evmAddrRE   = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)
	usdAmountRE = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,2})?$`)
)

// ParseSettings validates raw. Private key material in the xpub setting is
// refused even when the feature is disabled, so a secret never silently sits
// in a running server's configuration.
func ParseSettings(raw RawSettings) (Settings, error) {
	xpub := strings.TrimSpace(raw.XPub)
	if xpub != "" && hdkey.LooksLikePrivateMaterial(xpub) {
		return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_XPUB: %w", hdkey.ErrPrivateMaterial)
	}
	if !raw.Enabled {
		return Settings{}, nil
	}
	out := Settings{Enabled: true, InvoiceTTL: raw.InvoiceTTL, PollInterval: raw.PollInterval, LateWindow: raw.LateWindow}
	if xpub == "" {
		return Settings{}, errors.New("TELESRV_CRYPTOPAY_XPUB is required when TELESRV_CRYPTOPAY_ENABLED=true")
	}
	key, err := hdkey.Parse(xpub)
	if err != nil {
		return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_XPUB: %w", err)
	}
	root, path, err := hdkey.ExternalChain(key)
	if err != nil {
		return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_XPUB: %w", err)
	}
	out.KeyRoot, out.KeyID, out.KeyPath = root, "evm:"+root.ID(), path
	out.XPub, out.XPubDepth, out.Account = xpub, int(key.Depth), -1
	if key.Depth == 3 {
		out.Account = int(key.ChildNumber - hdkey.HardenedOffset)
	}

	if out.InvoiceTTL < 5*time.Minute || out.InvoiceTTL > 24*time.Hour {
		return Settings{}, errors.New("TELESRV_CRYPTOPAY_INVOICE_TTL must be between 5m and 24h")
	}
	if out.PollInterval < time.Second || out.PollInterval > 10*time.Minute {
		return Settings{}, errors.New("TELESRV_CRYPTOPAY_POLL_INTERVAL must be between 1s and 10m")
	}
	if out.LateWindow < 0 || out.LateWindow > 30*24*time.Hour {
		return Settings{}, errors.New("TELESRV_CRYPTOPAY_LATE_WINDOW must be between 0 and 720h")
	}

	keys := splitList(raw.Chains)
	if len(keys) == 0 {
		return Settings{}, errors.New("TELESRV_CRYPTOPAY_CHAINS is empty")
	}
	rpcs, err := perChain("TELESRV_CRYPTOPAY_RPC_URL", raw.RPCURL, keys)
	if err != nil {
		return Settings{}, err
	}
	confs, err := perChain("TELESRV_CRYPTOPAY_CONFIRMATIONS", raw.Confirmations, keys)
	if err != nil {
		return Settings{}, err
	}
	explorers, err := perChain("TELESRV_CRYPTOPAY_EXPLORER_URL", raw.ExplorerURL, keys)
	if err != nil {
		return Settings{}, err
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_CHAINS lists %q twice", k)
		}
		seen[k] = true
		p, ok := chainPresets[k]
		if !ok {
			return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_CHAINS: unknown chain %q (known: %s)", k, strings.Join(knownChains(), ", "))
		}
		c := ChainConfig{
			Key: k, Kind: p.kind, Name: p.name, NetworkID: p.networkID, Testnet: p.testnet,
			RPCURL: p.rpcURL, Confirmations: p.confirmations, ExplorerURL: p.explorerURL,
			Native: Asset{Chain: k, Symbol: p.nativeSymbol, Decimals: p.decimals},
		}
		if v := rpcs[k]; v != "" {
			c.RPCURL = v
		}
		if err := validateHTTPURL(c.RPCURL, false); err != nil {
			return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_RPC_URL for %s: %w", k, err)
		}
		if v := confs[k]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000 {
				return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_CONFIRMATIONS for %s must be 1..1000", k)
			}
			c.Confirmations = n
		}
		if v := explorers[k]; v != "" {
			if err := validateHTTPURL(v, true); err != nil {
				return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_EXPLORER_URL for %s: %w", k, err)
			}
			c.ExplorerURL = strings.TrimRight(v, "/")
		}
		out.Chains = append(out.Chains, c)
	}

	if err := parseTokens(raw.Tokens, out.Chains); err != nil {
		return Settings{}, err
	}
	pkgs, err := ParsePackages(raw.Packages)
	if err != nil {
		return Settings{}, err
	}
	out.Packages = pkgs
	rates, err := parseRates(raw.Rates)
	if err != nil {
		return Settings{}, err
	}
	for _, c := range out.Chains {
		for _, a := range c.Assets() {
			rate := rates[a.Key()]
			if rate == nil {
				rate = rates[a.Symbol]
			}
			if rate == nil {
				return Settings{}, fmt.Errorf("TELESRV_CRYPTOPAY_RATES has no USD rate for %s (add %s:<usd> or %s:<usd>)", a.Key(), a.Symbol, a.Key())
			}
			out.Coins = append(out.Coins, Coin{Asset: a, Chain: c, RateUSD: rate})
		}
	}
	return out, nil
}

func knownChains() []string {
	out := make([]string, 0, len(chainPresets))
	for k := range chainPresets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// perChain parses a setting that is either one value for every chain or a
// "chain=value,chain=value" list. A URL never parses as a pair: its scheme's
// ":" comes before any "=".
func perChain(name, raw string, chains []string) (map[string]string, error) {
	out := map[string]string{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out, nil
	}
	parts := splitList(raw)
	pairs := 0
	for _, p := range parts {
		eq := strings.IndexByte(p, '=')
		if eq > 0 && chainKeyRE.MatchString(p[:eq]) {
			pairs++
		}
	}
	if pairs == 0 {
		if len(parts) != 1 {
			return nil, fmt.Errorf("%s: use one value, or chain=value pairs", name)
		}
		for _, c := range chains {
			out[c] = parts[0]
		}
		return out, nil
	}
	if pairs != len(parts) {
		return nil, fmt.Errorf("%s: mixes a plain value with chain=value pairs", name)
	}
	known := map[string]bool{}
	for _, c := range chains {
		known[c] = true
	}
	for _, p := range parts {
		eq := strings.IndexByte(p, '=')
		k, v := p[:eq], strings.TrimSpace(p[eq+1:])
		if !known[k] {
			return nil, fmt.Errorf("%s: chain %q is not in TELESRV_CRYPTOPAY_CHAINS", name, k)
		}
		out[k] = v
	}
	return out, nil
}

func validateHTTPURL(raw string, httpsOnly bool) error {
	if raw == "" {
		return errors.New("is empty (this chain has no default endpoint)")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("is not a valid URL")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if httpsOnly {
			return errors.New("must use https")
		}
	default:
		return errors.New("must be an http(s) URL")
	}
	return nil
}

func parseTokens(raw string, chains []ChainConfig) error {
	idx := map[string]int{}
	for i, c := range chains {
		idx[c.Key] = i
	}
	for _, item := range splitList(raw) {
		f := strings.Split(item, ":")
		if len(f) != 4 {
			return fmt.Errorf("TELESRV_CRYPTOPAY_TOKENS: %q must be chain:SYMBOL:contract:decimals", item)
		}
		chain, sym, contract, decStr := strings.TrimSpace(f[0]), strings.TrimSpace(f[1]), strings.TrimSpace(f[2]), strings.TrimSpace(f[3])
		i, ok := idx[chain]
		if !ok {
			return fmt.Errorf("TELESRV_CRYPTOPAY_TOKENS: chain %q is not in TELESRV_CRYPTOPAY_CHAINS", chain)
		}
		if !symbolRE.MatchString(sym) {
			return fmt.Errorf("TELESRV_CRYPTOPAY_TOKENS: bad symbol %q (A-Z, 0-9)", sym)
		}
		if chains[i].Kind == "evm" && !evmAddrRE.MatchString(contract) {
			return fmt.Errorf("TELESRV_CRYPTOPAY_TOKENS: %s contract %q is not a 0x address", sym, contract)
		}
		dec, err := strconv.Atoi(decStr)
		if err != nil || dec < 0 || dec > 36 {
			return fmt.Errorf("TELESRV_CRYPTOPAY_TOKENS: %s decimals must be 0..36", sym)
		}
		for _, a := range chains[i].Assets() {
			if a.Symbol == sym {
				return fmt.Errorf("TELESRV_CRYPTOPAY_TOKENS: %s is listed twice on %s", sym, chain)
			}
		}
		chains[i].Tokens = append(chains[i].Tokens, Asset{Chain: chain, Symbol: sym, Decimals: dec, Contract: strings.ToLower(contract)})
	}
	return nil
}

// ParsePackages parses "stars:usd,..." (USD with up to 2 decimals).
func ParsePackages(raw string) ([]Package, error) {
	items := splitList(raw)
	if len(items) == 0 {
		return nil, errors.New("TELESRV_CRYPTOPAY_PACKAGES is empty")
	}
	seen := map[int64]bool{}
	out := make([]Package, 0, len(items))
	for _, item := range items {
		stars, usd, ok := strings.Cut(item, ":")
		n, err := strconv.ParseInt(strings.TrimSpace(stars), 10, 64)
		if !ok || err != nil || n <= 0 || n > 1_000_000_000 {
			return nil, fmt.Errorf("TELESRV_CRYPTOPAY_PACKAGES: %q must be stars:usd", item)
		}
		cents, err := parseUSDCents(strings.TrimSpace(usd))
		if err != nil || cents <= 0 {
			return nil, fmt.Errorf("TELESRV_CRYPTOPAY_PACKAGES: %q has a bad USD price", item)
		}
		if seen[n] {
			return nil, fmt.Errorf("TELESRV_CRYPTOPAY_PACKAGES lists %d Stars twice", n)
		}
		seen[n] = true
		out = append(out, Package{Stars: n, USDCents: cents})
	}
	if len(out) > 8 {
		return nil, errors.New("TELESRV_CRYPTOPAY_PACKAGES: at most 8 packages")
	}
	return out, nil
}

func parseUSDCents(s string) (int64, error) {
	if !usdAmountRE.MatchString(s) {
		return 0, errors.New("bad amount")
	}
	whole, frac, _ := strings.Cut(s, ".")
	for len(frac) < 2 {
		frac += "0"
	}
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	return w*100 + f, nil
}

func parseRates(raw string) (map[string]*big.Rat, error) {
	out := map[string]*big.Rat{}
	for _, item := range splitList(raw) {
		i := strings.LastIndexByte(item, ':')
		if i <= 0 {
			return nil, fmt.Errorf("TELESRV_CRYPTOPAY_RATES: %q must be SYMBOL:usd or chain:SYMBOL:usd", item)
		}
		name, val := strings.TrimSpace(item[:i]), strings.TrimSpace(item[i+1:])
		if chain, sym, ok := strings.Cut(name, ":"); ok {
			if !chainKeyRE.MatchString(chain) || !symbolRE.MatchString(sym) {
				return nil, fmt.Errorf("TELESRV_CRYPTOPAY_RATES: bad coin %q", name)
			}
		} else if !symbolRE.MatchString(name) {
			return nil, fmt.Errorf("TELESRV_CRYPTOPAY_RATES: bad symbol %q", name)
		}
		r, ok := new(big.Rat).SetString(val)
		if !ok || r.Sign() <= 0 || strings.ContainsAny(val, "eE/") {
			return nil, fmt.Errorf("TELESRV_CRYPTOPAY_RATES: %q is not a positive decimal", val)
		}
		out[name] = r
	}
	return out, nil
}
