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

// RawSettings is the receiver's configuration before validation: the
// values saved in the admin panel (Economy > Crypto payments, MergeOverride)
// on top of the built-in defaults, plus the server wallet's public key.
// Every string field is "" for its built-in default.
type RawSettings struct {
	Enabled bool
	// WalletXPub is the account extended PUBLIC key (m/44'/60'/0') of the
	// server's own wallet (package hotwallet), filled in by the Service; it
	// is never configured by hand. "" = no wallet yet.
	WalletXPub    string
	Chains        string // comma list of chain keys, e.g. "sepolia"
	RPCURL        string // one URL for every chain, or "chain=url,chain=url"
	Confirmations string // "" = chain default, "3", or "chain=3,chain=12"
	ExplorerURL   string // "" = chain default, a URL, or "chain=url,..."
	Tokens        string // "chain:SYMBOL:contract:decimals,..."
	Packages      string // "stars:usd,..."
	Rates         string // "SYMBOL:usd,..." or "chain:SYMBOL:usd,..."
	InvoiceTTL    string // Go duration, "" = DefaultInvoiceTTL
	PollInterval  string // Go duration, "" = DefaultPollInterval
	LateWindow    string // Go duration, "" = DefaultLateWindow
	// AutoSweepTo / AutoSweepMin: move the server wallet's funds to
	// AutoSweepTo once a chain's native balance reaches AutoSweepMin whole
	// coins. "" = off.
	AutoSweepTo  string
	AutoSweepMin string
}

// DefaultChains is the chain list used when the admin panel sets none: the
// Ethereum Sepolia testnet.
const DefaultChains = "sepolia"

// DefaultPackages are the Stars packages used when the admin panel sets
// none: Telegram's own fifteen Top Up packages at a quarter of the USD
// prices Telegram shows (rounded to cents). They are real default prices,
// not placeholders: a server sells at them on mainnet unless its owner sets
// their own.
const DefaultPackages = "100:0.51,150:0.75,250:1.21,350:1.67,500:2.37,750:3.50,1000:4.70,1500:7.00," +
	"2500:11.75,5000:23.25,10000:46.75,25000:117.25,50000:232.25,100000:464.75,150000:699.75"

// MaxPackages is how many Stars packages the list may hold.
const MaxPackages = 20

// DefaultRates is a PLACEHOLDER testnet rate (USD per whole coin), used when
// the admin panel sets no rates: Sepolia ETH has no market price, so any
// fixed number works for testing. A mainnet chain is refused while the rates
// are this default.
const DefaultRates = "ETH:3000"

// Invoice timing defaults (admin panel: Advanced).
const (
	// DefaultInvoiceTTL is how long a new invoice stays payable.
	DefaultInvoiceTTL = "1h"
	// DefaultPollInterval is how often the watcher polls each chain.
	DefaultPollInterval = "5s"
	// DefaultLateWindow is how long after expiry a payment is still watched
	// and credited.
	DefaultLateWindow = "72h"
)

// SettingsError lists every problem that keeps enabled settings from being
// used, in plain English (the admin panel shows them as they are).
type SettingsError struct {
	Problems []string
}

func (e *SettingsError) Error() string {
	if len(e.Problems) == 1 {
		return "crypto payments cannot be enabled: " + e.Problems[0]
	}
	var b strings.Builder
	b.WriteString("crypto payments cannot be enabled, fix these first: ")
	for i, p := range e.Problems {
		if i > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "(%d) %s", i+1, p)
	}
	return b.String()
}

// SettingsProblems returns the problems an error of ParseSettings lists (one
// item for any other error, none for nil).
func SettingsProblems(err error) []string {
	if err == nil {
		return nil
	}
	var se *SettingsError
	if errors.As(err, &se) {
		return append([]string(nil), se.Problems...)
	}
	return []string{err.Error()}
}

type problems []string

func (p *problems) add(format string, args ...any) { *p = append(*p, fmt.Sprintf(format, args...)) }

func (p *problems) addErr(err error) {
	if err != nil {
		*p = append(*p, err.Error())
	}
}

// Package is one Stars bundle and its USD price.
type Package struct {
	Stars    int64
	USDCents int64
}

// USD formats the price as "$2.37".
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
	// m/44'/60'/0'/0 of the server wallet); KeyID names it for the
	// derivation index; KeyPath describes it for logs; Account is the BIP44
	// account number.
	KeyRoot      *hdkey.ExtendedPublicKey
	KeyID        string
	KeyPath      string
	Account      int
	Packages     []Package
	Coins        []Coin
	InvoiceTTL   time.Duration
	PollInterval time.Duration
	LateWindow   time.Duration
	// AutoSweepTo is the auto-sweep destination ("" = off); AutoSweepMin
	// the native balance (whole coins) that triggers it.
	AutoSweepTo  string
	AutoSweepMin *big.Rat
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
// the admin panel's chain list and given its own RPC URL.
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

// ParseSettings validates raw: the admin panel's settings on top of the
// built-in defaults (MergeOverride) with the server wallet's key. Disabled
// settings need nothing. Enabled settings that cannot be used return a
// *SettingsError listing every problem at once, in plain English.
//
// Empty fields mean the built-in defaults (DefaultChains, DefaultPackages,
// DefaultRates, the chain presets, DefaultInvoiceTTL, ...); the default
// rates are testnet placeholders and are refused for a mainnet chain (the
// default packages are real prices).
func ParseSettings(raw RawSettings) (Settings, error) {
	return parseSettings(raw, true)
}

// ParseWalletSettings parses raw as if the receiver were enabled: the
// server wallet (balances, withdrawals) works with its key and the
// configured chains whether or not new invoices are being taken. What only
// invoices need (packages, rates, invoice timing) is not checked, and
// Packages/Coins are left empty.
func ParseWalletSettings(raw RawSettings) (Settings, error) {
	raw.Enabled = true
	return parseSettings(raw, false)
}

// timing is one invoice timing setting with its allowed range.
type timing struct {
	name     string
	raw, def string
	min, max time.Duration
	dst      *time.Duration
}

func parseSettings(raw RawSettings, invoices bool) (Settings, error) {
	if !raw.Enabled {
		return Settings{}, nil
	}
	var p problems
	out := Settings{Enabled: true}
	xpub := strings.TrimSpace(raw.WalletXPub)
	if xpub == "" {
		p.add("no wallet yet: press \"Enable crypto payments\" in the admin panel (Economy > Crypto payments), " +
			"which creates the server wallet")
	} else if key, err := hdkey.Parse(xpub); err != nil {
		p.add("the server wallet's public key is not valid: %v", err)
	} else if root, path, err := hdkey.ExternalChain(key); err != nil {
		p.add("the server wallet's public key cannot be used: %v", err)
	} else {
		out.KeyRoot, out.KeyID, out.KeyPath, out.Account = root, "evm:"+root.ID(), path, -1
		if key.Depth == 3 {
			out.Account = int(key.ChildNumber - hdkey.HardenedOffset)
		}
	}

	if invoices {
		p = append(p, out.parseTiming(raw)...)
	}

	keys := splitList(raw.Chains)
	if len(keys) == 0 {
		keys = splitList(DefaultChains)
	}
	rpcs, err := perChain("RPC URL", raw.RPCURL, keys)
	p.addErr(err)
	confs, err := perChain("Confirmations", raw.Confirmations, keys)
	p.addErr(err)
	explorers, err := perChain("Explorer URL", raw.ExplorerURL, keys)
	p.addErr(err)
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			p.add("the chain list names %q twice", k)
			continue
		}
		seen[k] = true
		cp, ok := chainPresets[k]
		if !ok {
			p.add("the chain list names an unknown chain %q (known: %s)", k, strings.Join(knownChains(), ", "))
			continue
		}
		c := ChainConfig{
			Key: k, Kind: cp.kind, Name: cp.name, NetworkID: cp.networkID, Testnet: cp.testnet,
			RPCURL: cp.rpcURL, Confirmations: cp.confirmations, ExplorerURL: cp.explorerURL,
			Native: Asset{Chain: k, Symbol: cp.nativeSymbol, Decimals: cp.decimals},
		}
		if v := rpcs[k]; v != "" {
			c.RPCURL = v
		}
		if c.RPCURL == "" {
			p.add("no RPC URL for %s: %s has no public default endpoint; set the RPC URL (e.g. %s=https://...) "+
				"in the admin panel (Economy > Crypto payments > Advanced)", k, cp.name, k)
		} else if err := validateHTTPURL(c.RPCURL, false); err != nil {
			p.add("the RPC URL for %s %v", k, err)
		}
		if v := confs[k]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000 {
				p.add("confirmations for %s must be a number from 1 to 1000", k)
			} else {
				c.Confirmations = n
			}
		}
		if v := explorers[k]; v != "" {
			if err := validateHTTPURL(v, true); err != nil {
				p.add("the explorer URL for %s %v", k, err)
			} else {
				c.ExplorerURL = strings.TrimRight(v, "/")
			}
		}
		out.Chains = append(out.Chains, c)
	}

	p.addErr(parseTokens(raw.Tokens, out.Chains))
	if to, min, err := parseAutoSweep(raw.AutoSweepTo, raw.AutoSweepMin); err != nil {
		p.addErr(err)
	} else {
		out.AutoSweepTo, out.AutoSweepMin = to, min
	}
	if invoices {
		p = append(p, out.parsePricing(raw)...)
	}
	if len(p) > 0 {
		return Settings{}, &SettingsError{Problems: p}
	}
	return out, nil
}

// parseTiming fills InvoiceTTL, PollInterval and LateWindow.
func (out *Settings) parseTiming(raw RawSettings) problems {
	var p problems
	for _, t := range []timing{
		{"the invoice lifetime", raw.InvoiceTTL, DefaultInvoiceTTL, 5 * time.Minute, 24 * time.Hour, &out.InvoiceTTL},
		{"the poll interval", raw.PollInterval, DefaultPollInterval, time.Second, 10 * time.Minute, &out.PollInterval},
		{"the late-payment window", raw.LateWindow, DefaultLateWindow, 0, 30 * 24 * time.Hour, &out.LateWindow},
	} {
		d, err := ParseTiming(t.raw, t.def)
		if err != nil || d < t.min || d > t.max {
			p.add("%s must be a duration between %s and %s (e.g. %s)", t.name, fmtDuration(t.min), fmtDuration(t.max), t.def)
			continue
		}
		*t.dst = d
	}
	return p
}

// ValidateTiming checks the invoice timing values of raw (empty = the
// built-in default) without the rest of the settings: the admin panel
// validates a change even while crypto payments are off.
func ValidateTiming(raw RawSettings) error {
	var s Settings
	if p := s.parseTiming(raw); len(p) > 0 {
		return &SettingsError{Problems: p}
	}
	return nil
}

// parsePricing fills Packages and Coins (out.Chains must be parsed).
func (out *Settings) parsePricing(raw RawSettings) problems {
	var p problems
	pkgs, err := ParsePackages(orDefault(raw.Packages, DefaultPackages))
	p.addErr(err)
	out.Packages = pkgs

	defaultRates := placeholderList(raw.Rates, DefaultRates)
	rates, err := parseRates(orDefault(raw.Rates, DefaultRates))
	if err != nil {
		return append(p, err.Error())
	}
	var mainnet, mainnetCoins []string
	for _, c := range out.Chains {
		if c.Testnet {
			continue
		}
		mainnet = append(mainnet, c.Key)
		for _, a := range c.Assets() {
			mainnetCoins = append(mainnetCoins, a.Key())
		}
	}
	if defaultRates && len(mainnet) > 0 {
		p.add("the USD rates are the built-in testnet placeholders (%s): set real USD rates for %s "+
			"(admin panel: Coin rates) before enabling the mainnet chain(s) %s",
			DefaultRates, strings.Join(mainnetCoins, ", "), strings.Join(mainnet, ", "))
	}
	for _, c := range out.Chains {
		if defaultRates && !c.Testnet {
			continue // reported above
		}
		for _, a := range c.Assets() {
			rate := rates[a.Key()]
			if rate == nil {
				rate = rates[a.Symbol]
			}
			if rate == nil {
				p.add("no USD rate for %s on %s: add %s:<usd> (or %s:<usd>) to the USD rates", a.Symbol, c.Name, a.Symbol, a.Key())
				continue
			}
			out.Coins = append(out.Coins, Coin{Asset: a, Chain: c, RateUSD: rate})
		}
	}
	return p
}

func orDefault(v, def string) string {
	if len(splitList(v)) == 0 {
		return def
	}
	return v
}

// ValidatePricing checks the syntax of a packages and a rates value (empty =
// the built-in default) without the rest of the settings: the admin panel
// validates a price change even while crypto payments are off.
func ValidatePricing(packages, rates string) error {
	var p problems
	_, err := ParsePackages(orDefault(packages, DefaultPackages))
	p.addErr(err)
	_, err = parseRates(orDefault(rates, DefaultRates))
	p.addErr(err)
	if len(p) > 0 {
		return &SettingsError{Problems: p}
	}
	return nil
}

// RatesArePlaceholders reports whether raw uses the built-in placeholder
// coin rates (DefaultRates), which a mainnet chain refuses. The default
// Stars packages are real prices and never placeholders.
func RatesArePlaceholders(raw RawSettings) bool {
	return placeholderList(raw.Rates, DefaultRates)
}

// placeholderList: v is empty (the default applies) or exactly the built-in
// placeholder list.
func placeholderList(v, def string) bool {
	items := splitList(v)
	if len(items) == 0 {
		return true
	}
	return strings.Join(items, ",") == def
}

// parseAutoSweep validates the auto-sweep destination and threshold (both
// empty = off; a destination without a threshold sweeps any amount worth
// its fee).
func parseAutoSweep(to, min string) (string, *big.Rat, error) {
	to, min = strings.TrimSpace(to), strings.TrimSpace(min)
	if to == "" {
		if min != "" {
			return "", nil, errors.New("auto-sweep: a minimum is set but no destination address")
		}
		return "", nil, nil
	}
	if !evmAddrRE.MatchString(to) {
		return "", nil, errors.New("auto-sweep: the destination must be a 0x address (40 hex digits)")
	}
	if strings.ToLower(to) != to && strings.ToUpper(to[2:]) != to[2:] && hdkey.ChecksumAddress(to) != to {
		return "", nil, errors.New("auto-sweep: the destination's checksum (upper/lower case letters) is wrong: check for a typo")
	}
	threshold := new(big.Rat)
	if min != "" {
		r, ok := new(big.Rat).SetString(min)
		if !ok || r.Sign() < 0 || strings.ContainsAny(min, "eE/") {
			return "", nil, errors.New("auto-sweep: the minimum must be a decimal amount of the chain's coin, e.g. 0.05")
		}
		threshold = r
	}
	return hdkey.ChecksumAddress(to), threshold, nil
}

// ParseTiming parses a Go duration ("90s", "1h"); "" is def.
func ParseTiming(v, def string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		v = def
	}
	return time.ParseDuration(v)
}

// fmtDuration is a short duration ("5m", "24h", "0") for messages.
func fmtDuration(d time.Duration) string {
	switch {
	case d == 0:
		return "0"
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	default:
		return d.String()
	}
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
			return nil, fmt.Errorf("%s: chain %q is not in the chain list", name, k)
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
			return fmt.Errorf("Tokens: %q must be chain:SYMBOL:contract:decimals", item)
		}
		chain, sym, contract, decStr := strings.TrimSpace(f[0]), strings.TrimSpace(f[1]), strings.TrimSpace(f[2]), strings.TrimSpace(f[3])
		i, ok := idx[chain]
		if !ok {
			return fmt.Errorf("Tokens: chain %q is not in the chain list", chain)
		}
		if !symbolRE.MatchString(sym) {
			return fmt.Errorf("Tokens: bad symbol %q (A-Z, 0-9)", sym)
		}
		if chains[i].Kind == "evm" && !evmAddrRE.MatchString(contract) {
			return fmt.Errorf("Tokens: %s contract %q is not a 0x address", sym, contract)
		}
		dec, err := strconv.Atoi(decStr)
		if err != nil || dec < 0 || dec > 36 {
			return fmt.Errorf("Tokens: %s decimals must be 0..36", sym)
		}
		for _, a := range chains[i].Assets() {
			if a.Symbol == sym {
				return fmt.Errorf("Tokens: %s is listed twice on %s", sym, chain)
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
		return nil, errors.New("Stars packages: the list is empty")
	}
	seen := map[int64]bool{}
	out := make([]Package, 0, len(items))
	for _, item := range items {
		stars, usd, ok := strings.Cut(item, ":")
		n, err := strconv.ParseInt(strings.TrimSpace(stars), 10, 64)
		if !ok || err != nil || n <= 0 || n > 1_000_000_000 {
			return nil, fmt.Errorf("Stars packages: %q must be stars:usd (e.g. 500:2.37)", item)
		}
		cents, err := parseUSDCents(strings.TrimSpace(usd))
		if err != nil || cents <= 0 {
			return nil, fmt.Errorf("Stars packages: %q has a bad USD price (a positive amount with up to 2 decimals)", item)
		}
		if seen[n] {
			return nil, fmt.Errorf("Stars packages: %d Stars is listed twice", n)
		}
		seen[n] = true
		out = append(out, Package{Stars: n, USDCents: cents})
	}
	if len(out) > MaxPackages {
		return nil, fmt.Errorf("Stars packages: at most %d packages", MaxPackages)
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
			return nil, fmt.Errorf("USD rates: %q must be SYMBOL:usd or chain:SYMBOL:usd (e.g. ETH:3000)", item)
		}
		name, val := strings.TrimSpace(item[:i]), strings.TrimSpace(item[i+1:])
		if chain, sym, ok := strings.Cut(name, ":"); ok {
			if !chainKeyRE.MatchString(chain) || !symbolRE.MatchString(sym) {
				return nil, fmt.Errorf("USD rates: bad coin %q", name)
			}
		} else if !symbolRE.MatchString(name) {
			return nil, fmt.Errorf("USD rates: bad symbol %q (A-Z, 0-9)", name)
		}
		r, ok := new(big.Rat).SetString(val)
		if !ok || r.Sign() <= 0 || strings.ContainsAny(val, "eE/") {
			return nil, fmt.Errorf("USD rates: %q is not a positive decimal number", val)
		}
		out[name] = r
	}
	return out, nil
}
