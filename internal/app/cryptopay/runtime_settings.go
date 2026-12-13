package cryptopay

// Runtime settings: the admin panel can override five TELESRV_CRYPTOPAY_*
// values (enabled, xpub, chains, RPC URL, confirmations) without editing
// .env. Precedence, per field: a value saved in the panel (cryptopay_settings
// row) > the .env value > the built-in default. "Use .env" in the panel
// clears the field's override. A change is validated (private material is
// refused, the RPC endpoint must serve the configured chain, open invoices
// block an xpub change), saved, and applied in-process by Reconfigure: the
// watcher restarts its loop with the new drivers; no server restart.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/domain"
)

// Field change modes.
const (
	ChangeKeep = "keep" // leave the field as it is (also "")
	ChangeSet  = "set"  // override with Value
	ChangeEnv  = "env"  // drop the override: use .env / default
)

// FieldChange is one field of a SettingsChange.
type FieldChange struct {
	Mode  string `json:"mode,omitempty"`
	Value string `json:"value,omitempty"`
}

// SettingsChange is what the admin panel asks to change.
type SettingsChange struct {
	Enabled       FieldChange `json:"enabled"`
	XPub          FieldChange `json:"xpub"`
	Chains        FieldChange `json:"chains"`
	RPCURL        FieldChange `json:"rpc_url"`
	Confirmations FieldChange `json:"confirmations"`
	// ExpectedVersion is the settings version the panel showed (optimistic
	// locking; 0 = no panel settings saved yet).
	ExpectedVersion int64 `json:"expected_version"`
}

// Redacted is the change with the RPC URL masked (it may embed an API key),
// for the audit log.
func (c SettingsChange) Redacted() SettingsChange {
	out := c
	if out.RPCURL.Value != "" {
		out.RPCURL.Value = MaskRPCURL(out.RPCURL.Value)
	}
	return out
}

// SettingValue is one field as the panel shows it.
type SettingValue struct {
	// Value is the effective value (xpub and RPC URL masked).
	Value string `json:"value"`
	// Source is "panel", "env" or "default".
	Source string `json:"source"`
	// EnvValue is the .env value (masked like Value).
	EnvValue string `json:"env_value"`
}

// ChainView is one configured chain.
type ChainView struct {
	Key           string      `json:"key"`
	Name          string      `json:"name"`
	NetworkID     uint64      `json:"network_id"`
	Testnet       bool        `json:"testnet"`
	Kind          string      `json:"kind"`
	RPCURL        string      `json:"rpc_url"` // masked
	Confirmations int         `json:"confirmations"`
	ExplorerURL   string      `json:"explorer_url"`
	Native        AssetView   `json:"native"`
	Tokens        []AssetView `json:"tokens"`
}

// AssetView is one coin.
type AssetView struct {
	Symbol   string `json:"symbol"`
	Contract string `json:"contract,omitempty"`
	Decimals int    `json:"decimals"`
}

// KnownChain is a chain the receiver supports.
type KnownChain struct {
	Key           string `json:"key"`
	Name          string `json:"name"`
	NetworkID     uint64 `json:"network_id"`
	Testnet       bool   `json:"testnet"`
	DefaultRPC    bool   `json:"default_rpc"`
	Confirmations int    `json:"confirmations"`
}

// OpenInvoiceCount is domain.CryptoOpenInvoices for the panel.
type OpenInvoiceCount struct {
	Chain      string `json:"chain"`
	KeyID      string `json:"key_id"`
	CurrentKey bool   `json:"current_key"`
	Count      int64  `json:"count"`
}

// SettingsView is the receiver's settings for the admin panel.
type SettingsView struct {
	// Active: the receiver is running right now (enabled and applied).
	Active  bool `json:"active"`
	Testnet bool `json:"testnet"`

	Enabled       SettingValue `json:"enabled"`
	XPub          SettingValue `json:"xpub"`
	Chains        SettingValue `json:"chains"`
	RPCURL        SettingValue `json:"rpc_url"`
	Confirmations SettingValue `json:"confirmations"`

	// Wallet: the configured key and chains even while disabled.
	WalletReady bool        `json:"wallet_ready"`
	WalletError string      `json:"wallet_error,omitempty"`
	KeyID       string      `json:"key_id,omitempty"`
	KeyPath     string      `json:"key_path,omitempty"`
	XPubDepth   int         `json:"xpub_depth,omitempty"`
	Account     int         `json:"account"`
	Address0    string      `json:"address0,omitempty"`
	ChainList   []ChainView `json:"chain_list"`

	KnownChains  []KnownChain       `json:"known_chains"`
	OpenInvoices []OpenInvoiceCount `json:"open_invoices"`

	Version    int64      `json:"version"`
	UpdatedBy  string     `json:"updated_by,omitempty"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
	ApplyError string     `json:"apply_error,omitempty"`
}

// SettingsCheck is a validated change, ready to save.
type SettingsCheck struct {
	Override domain.CryptoPaySettingsOverride
	Settings Settings
	drivers  []Driver
	// KeyID is the wallet key after the change ("" when none is configured).
	KeyID      string
	KeyChanged bool
	Changed    []string
	Warnings   []string
}

// SetEnvSettings records the .env values the panel's overrides apply on top
// of (cmd/telesrv, before LoadOverride).
func (s *Service) SetEnvSettings(raw RawSettings) {
	s.cfgMu.Lock()
	s.env, s.envSet = raw, true
	s.cfgMu.Unlock()
}

// MergeOverride applies o on top of env.
func MergeOverride(env RawSettings, o domain.CryptoPaySettingsOverride) RawSettings {
	out := env
	if o.Enabled != nil {
		out.Enabled = *o.Enabled
	}
	if o.XPub != nil {
		out.XPub = *o.XPub
	}
	if o.Chains != nil {
		out.Chains = *o.Chains
	}
	if o.RPCURL != nil {
		out.RPCURL = *o.RPCURL
	}
	if o.Confirmations != nil {
		out.Confirmations = *o.Confirmations
	}
	return out
}

// ParseWalletSettings parses raw as if the receiver were enabled: the
// owner's wallet (balances, sweeps) works with the configured key and
// chains whether or not new invoices are being taken.
func ParseWalletSettings(raw RawSettings) (Settings, error) {
	raw.Enabled = true
	return ParseSettings(raw)
}

// LoadOverride reads the panel's saved settings and applies them on top of
// .env. Stored settings that no longer validate are reported (SettingsView
// ApplyError, the log) and the .env settings stay in effect.
func (s *Service) LoadOverride(ctx context.Context) error {
	if s == nil || s.store == nil {
		return nil
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	o, err := s.store.GetSettingsOverride(ctx)
	if err != nil {
		s.applyErr = "cannot read the panel settings: " + err.Error()
		return err
	}
	s.override = o
	if o.Version == 0 || !s.envSet {
		return nil
	}
	settings, err := ParseSettings(MergeOverride(s.env, o))
	if err != nil {
		s.applyErr = "the settings saved in the admin panel are invalid, the .env settings are used: " + err.Error()
		s.log.Error("cryptopay: panel settings rejected, using .env", zap.Error(err))
		return err
	}
	if err := s.Reconfigure(settings); err != nil {
		s.applyErr = "the settings saved in the admin panel could not be applied, the .env settings are used: " + err.Error()
		s.log.Error("cryptopay: panel settings not applied, using .env", zap.Error(err))
		return err
	}
	s.applyErr = ""
	s.log.Info("cryptopay: admin panel settings applied", zap.Int64("version", o.Version), zap.Bool("enabled", settings.Enabled))
	return nil
}

func (s *Service) mergedRawLocked() RawSettings {
	return MergeOverride(s.env, s.override)
}

// WalletSettings is the configured key and chains, parsed as enabled.
func (s *Service) WalletSettings() (Settings, error) {
	if s == nil {
		return Settings{}, errors.New("crypto payments are not configured")
	}
	if active := s.Settings(); active.Enabled {
		return active, nil
	}
	s.cfgMu.Lock()
	envSet := s.envSet
	raw := s.mergedRawLocked()
	s.cfgMu.Unlock()
	if !envSet {
		return Settings{}, errors.New("crypto payments are not configured")
	}
	return ParseWalletSettings(raw)
}

func strPtr(v string) *string { return &v }

func applyField(cur *string, ch FieldChange, name string) (*string, bool, error) {
	switch strings.TrimSpace(ch.Mode) {
	case "", ChangeKeep:
		return cur, false, nil
	case ChangeEnv:
		return nil, cur != nil, nil
	case ChangeSet:
		v := strings.TrimSpace(ch.Value)
		return strPtr(v), cur == nil || *cur != v, nil
	default:
		return nil, false, fmt.Errorf("%s: unknown change mode %q", name, ch.Mode)
	}
}

// nextOverride applies ch to cur. Private material in the xpub is refused
// first, without echoing it anywhere.
func nextOverride(cur domain.CryptoPaySettingsOverride, ch SettingsChange) (domain.CryptoPaySettingsOverride, []string, error) {
	if strings.TrimSpace(ch.XPub.Mode) == ChangeSet && hdkey.LooksLikePrivateMaterial(ch.XPub.Value) {
		return domain.CryptoPaySettingsOverride{}, nil, fmt.Errorf("xpub: %w", hdkey.ErrPrivateMaterial)
	}
	next := cur
	var changed []string
	switch strings.TrimSpace(ch.Enabled.Mode) {
	case "", ChangeKeep:
	case ChangeEnv:
		if cur.Enabled != nil {
			changed = append(changed, "enabled")
		}
		next.Enabled = nil
	case ChangeSet:
		v, err := strconv.ParseBool(strings.TrimSpace(ch.Enabled.Value))
		if err != nil {
			return domain.CryptoPaySettingsOverride{}, nil, errors.New("enabled: must be true or false")
		}
		if cur.Enabled == nil || *cur.Enabled != v {
			changed = append(changed, "enabled")
		}
		next.Enabled = &v
	default:
		return domain.CryptoPaySettingsOverride{}, nil, fmt.Errorf("enabled: unknown change mode %q", ch.Enabled.Mode)
	}
	fields := []struct {
		name string
		dst  **string
		ch   FieldChange
	}{
		{"xpub", &next.XPub, ch.XPub},
		{"chains", &next.Chains, ch.Chains},
		{"rpc_url", &next.RPCURL, ch.RPCURL},
		{"confirmations", &next.Confirmations, ch.Confirmations},
	}
	for _, f := range fields {
		v, diff, err := applyField(*f.dst, f.ch, f.name)
		if err != nil {
			return domain.CryptoPaySettingsOverride{}, nil, err
		}
		*f.dst = v
		if diff {
			changed = append(changed, f.name)
		}
	}
	return next, changed, nil
}

func touchesWallet(changed []string) bool {
	for _, c := range changed {
		if c != "enabled" {
			return true
		}
	}
	return false
}

// CheckSettings validates a change without saving it (the dry run).
func (s *Service) CheckSettings(ctx context.Context, ch SettingsChange) (SettingsCheck, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.checkLocked(ctx, ch)
}

func (s *Service) checkLocked(ctx context.Context, ch SettingsChange) (SettingsCheck, error) {
	if s == nil || s.store == nil {
		return SettingsCheck{}, errors.New("crypto payments are not wired")
	}
	if !s.envSet {
		return SettingsCheck{}, errors.New("crypto payment settings cannot change at runtime on this server")
	}
	cur, err := s.store.GetSettingsOverride(ctx)
	if err != nil {
		return SettingsCheck{}, err
	}
	if ch.ExpectedVersion != cur.Version {
		return SettingsCheck{}, domain.ErrCryptoPaySettingsConflict
	}
	next, changed, err := nextOverride(cur, ch)
	if err != nil {
		return SettingsCheck{}, err
	}
	raw := MergeOverride(s.env, next)
	settings, err := ParseSettings(raw)
	if err != nil {
		return SettingsCheck{}, err
	}
	out := SettingsCheck{Override: next, Settings: settings, Changed: changed}
	oldWallet, oldErr := ParseWalletSettings(MergeOverride(s.env, cur))
	newWallet, newErr := ParseWalletSettings(raw)
	if newErr == nil {
		out.KeyID = newWallet.KeyID
	} else if strings.TrimSpace(raw.XPub) != "" && touchesWallet(changed) {
		// Disabled settings are not fully validated by ParseSettings; the
		// wallet still uses them, so a key or chain change must parse.
		return SettingsCheck{}, newErr
	}
	oldKey := ""
	if oldErr == nil {
		oldKey = oldWallet.KeyID
	}
	out.KeyChanged = oldKey != "" && out.KeyID != oldKey

	open, err := s.store.CountOpenInvoicesByKey(ctx, s.now())
	if err != nil {
		return SettingsCheck{}, err
	}
	var openTotal int64
	for _, o := range open {
		openTotal += o.Count
		if out.KeyChanged && o.KeyID != out.KeyID && o.Count > 0 {
			return SettingsCheck{}, fmt.Errorf("%d invoice(s) on %s for the current xpub are still open (unpaid and not expired, or a payment is waiting for confirmations): "+
				"wait until they expire or are settled, then change the xpub", o.Count, o.Chain)
		}
	}
	if settings.Enabled {
		configured := map[string]bool{}
		for _, c := range settings.Chains {
			configured[c.Key] = true
		}
		for _, o := range open {
			if o.Count > 0 && !configured[o.Chain] {
				return SettingsCheck{}, fmt.Errorf("%d invoice(s) on %s are still open: keep %s in the chain list until they expire or are settled", o.Count, o.Chain, o.Chain)
			}
		}
		drivers, err := s.BuildDrivers(settings)
		if err != nil {
			return SettingsCheck{}, err
		}
		for _, d := range drivers {
			pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			_, err := d.Head(pctx)
			cancel()
			if errors.Is(err, ErrChainMismatch) {
				return SettingsCheck{}, fmt.Errorf("%s: %w", d.Chain().Key, err)
			}
			if err != nil {
				out.Warnings = append(out.Warnings, fmt.Sprintf("the RPC endpoint of %s is not reachable right now (%v); the watcher keeps retrying", d.Chain().Key, err))
			}
		}
		out.drivers = drivers
	} else if s.Enabled() && openTotal > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d open invoice(s) are not watched while crypto payments are off; enabling again picks them up (late payments within the late window are still credited)", openTotal))
	}
	if out.KeyChanged {
		out.Warnings = append(out.Warnings, "new invoices use addresses of the new xpub; coins on the old addresses can only be moved with the old seed")
	}
	return out, nil
}

// ApplySettings validates, saves and applies a change in-process.
func (s *Service) ApplySettings(ctx context.Context, ch SettingsChange, actor string) (SettingsCheck, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	check, err := s.checkLocked(ctx, ch)
	if err != nil {
		return SettingsCheck{}, err
	}
	next := check.Override
	next.UpdatedBy = actor
	next.UpdatedAt = s.now()
	saved, err := s.store.SaveSettingsOverride(ctx, next, ch.ExpectedVersion)
	if err != nil {
		return SettingsCheck{}, err
	}
	s.override = saved
	check.Override = saved
	state, err := s.newState(check.Settings, check.drivers)
	if err != nil {
		// Saved but not applicable (cannot happen after checkLocked); keep
		// the running configuration and say so.
		s.applyErr = "saved, but not applied: " + err.Error()
		return check, err
	}
	s.cur.Store(state)
	select {
	case s.reload <- struct{}{}:
	default:
	}
	s.applyErr = ""
	s.log.Info("cryptopay: settings changed in the admin panel", zap.String("actor", actor), zap.Int64("version", saved.Version),
		zap.Strings("changed", check.Changed), zap.Bool("enabled", check.Settings.Enabled), zap.String("key_id", check.KeyID))
	return check, nil
}

// SettingsView describes the settings for the admin panel.
func (s *Service) SettingsView(ctx context.Context) (SettingsView, error) {
	if s == nil {
		return SettingsView{}, errors.New("crypto payments are not wired")
	}
	s.cfgMu.Lock()
	env, o, applyErr, envSet := s.env, s.override, s.applyErr, s.envSet
	s.cfgMu.Unlock()
	active := s.Settings()
	v := SettingsView{Active: active.Enabled, Testnet: active.Enabled && active.Testnet(), Version: o.Version, UpdatedBy: o.UpdatedBy,
		ApplyError: applyErr, Account: -1}
	if !o.UpdatedAt.IsZero() {
		t := o.UpdatedAt
		v.UpdatedAt = &t
	}
	if envSet {
		v.Enabled = boolValue(o.Enabled, env.Enabled)
		v.XPub = stringValue(o.XPub, env.XPub, MaskXPub)
		v.Chains = stringValue(o.Chains, env.Chains, nil)
		v.RPCURL = stringValue(o.RPCURL, env.RPCURL, MaskRPCURL)
		v.Confirmations = stringValue(o.Confirmations, env.Confirmations, nil)
	}
	wallet, err := s.WalletSettings()
	if err != nil {
		v.WalletError = err.Error()
	} else {
		v.WalletReady = true
		v.KeyID, v.KeyPath, v.XPubDepth, v.Account = wallet.KeyID, wallet.KeyPath, wallet.XPubDepth, wallet.Account
		if c, err := wallet.KeyRoot.Child(0); err == nil {
			v.Address0 = hdkey.EthereumAddress(c.PublicKey())
		}
		for _, c := range wallet.Chains {
			v.ChainList = append(v.ChainList, chainView(c))
		}
	}
	keys := make([]string, 0, len(chainPresets))
	for k := range chainPresets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p := chainPresets[k]
		v.KnownChains = append(v.KnownChains, KnownChain{Key: k, Name: p.name, NetworkID: p.networkID, Testnet: p.testnet, DefaultRPC: p.rpcURL != "", Confirmations: p.confirmations})
	}
	if s.store != nil {
		open, err := s.store.CountOpenInvoicesByKey(ctx, s.now())
		if err != nil {
			return SettingsView{}, err
		}
		for _, oi := range open {
			v.OpenInvoices = append(v.OpenInvoices, OpenInvoiceCount{Chain: oi.Chain, KeyID: oi.KeyID, CurrentKey: oi.KeyID == v.KeyID, Count: oi.Count})
		}
	}
	return v, nil
}

func chainView(c ChainConfig) ChainView {
	cv := ChainView{Key: c.Key, Name: c.Name, NetworkID: c.NetworkID, Testnet: c.Testnet, Kind: c.Kind, RPCURL: MaskRPCURL(c.RPCURL),
		Confirmations: c.Confirmations, ExplorerURL: c.ExplorerURL,
		Native: AssetView{Symbol: c.Native.Symbol, Decimals: c.Native.Decimals}, Tokens: []AssetView{}}
	for _, t := range c.Tokens {
		cv.Tokens = append(cv.Tokens, AssetView{Symbol: t.Symbol, Contract: t.Contract, Decimals: t.Decimals})
	}
	return cv
}

func boolValue(o *bool, env bool) SettingValue {
	out := SettingValue{Value: strconv.FormatBool(env), Source: "env", EnvValue: strconv.FormatBool(env)}
	if o != nil {
		out.Value, out.Source = strconv.FormatBool(*o), "panel"
	}
	return out
}

func stringValue(o *string, env string, mask func(string) string) SettingValue {
	if mask == nil {
		mask = func(v string) string { return v }
	}
	out := SettingValue{Value: mask(env), Source: "env", EnvValue: mask(env)}
	if strings.TrimSpace(env) == "" {
		out.Source = "default"
	}
	if o != nil {
		out.Value, out.Source = mask(*o), "panel"
	}
	return out
}

// MaskXPub shows the start and end of an extended public key.
func MaskXPub(x string) string {
	x = strings.TrimSpace(x)
	if x == "" {
		return ""
	}
	if len(x) <= 20 {
		return "(set)"
	}
	return x[:8] + "…" + x[len(x)-6:]
}

// MaskRPCURL keeps only scheme and host of each URL (the path or query may
// carry an API key); a "chain=url" list keeps its chain keys.
func MaskRPCURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := splitList(raw)
	for i, p := range parts {
		prefix := ""
		if eq := strings.IndexByte(p, '='); eq > 0 && chainKeyRE.MatchString(p[:eq]) {
			prefix, p = p[:eq+1], strings.TrimSpace(p[eq+1:])
		}
		parts[i] = prefix + maskURL(p)
	}
	return strings.Join(parts, ",")
}

func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(set)"
	}
	out := u.Scheme + "://" + u.Host
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		out += "/…"
	}
	return out
}
