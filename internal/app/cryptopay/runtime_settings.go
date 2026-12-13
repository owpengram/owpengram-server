package cryptopay

// Runtime settings: the admin panel turns crypto payments on with one
// button (EnableWithServerWallet: the server creates its own wallet) and can
// override the TELESRV_CRYPTOPAY_* values enabled, chains, RPC URL,
// confirmations, packages, rates and the auto-sweep without editing .env.
// Precedence, per field: a value saved in the panel (cryptopay_settings
// row) > the .env value > the built-in default. "Use .env" in the panel
// clears the field's override. The receiving key is the server wallet's
// once it exists, else a watch-only xpub (an older panel value, or .env).
// A change is validated against the merged result (private material is
// refused, the RPC endpoint must serve the configured chain), saved, and
// applied in-process by Reconfigure: the watcher restarts its loop with the
// new drivers; no server restart. Invoices of an older key stay watched and
// are credited (the watcher scans by invoice address).
//
// A crypto payment configuration problem never stops the messenger server:
// at startup (LoadOverride) settings that cannot be used turn crypto
// payments off, with an ERROR log line and the reason in the admin panel.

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
	Packages      FieldChange `json:"packages"`
	Rates         FieldChange `json:"rates"`
	AutoSweepTo   FieldChange `json:"auto_sweep_to"`
	AutoSweepMin  FieldChange `json:"auto_sweep_min"`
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
	Packages      SettingValue `json:"packages"`
	Rates         SettingValue `json:"rates"`
	AutoSweepTo   SettingValue `json:"auto_sweep_to"`
	AutoSweepMin  SettingValue `json:"auto_sweep_min"`
	// PlaceholderPrices: the packages and/or USD rates in effect are the
	// built-in placeholders.
	PlaceholderPackages bool `json:"placeholder_packages"`
	PlaceholderRates    bool `json:"placeholder_rates"`

	// ServerWallet: the server's own wallet exists and is the receiving
	// key. WatchOnlyXPub is an older watch-only xpub (admin panel or .env,
	// masked) that new invoices no longer use; its addresses are swept
	// offline with cmd/cryptopay-sweep.
	ServerWallet  bool   `json:"server_wallet"`
	WatchOnlyXPub string `json:"watch_only_xpub,omitempty"`

	// EnableProblems lists, in plain English, what is missing or invalid
	// before crypto payments can be turned on (empty when they are on, or
	// when turning them on would work).
	EnableProblems []string `json:"enable_problems"`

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
// of (cmd/telesrv, before LoadOverride). envProblems are .env problems that
// were already dealt with while loading the configuration (e.g. private key
// material dropped from TELESRV_CRYPTOPAY_XPUB): they are logged by
// LoadOverride and shown in the admin panel.
func (s *Service) SetEnvSettings(raw RawSettings, envProblems ...string) {
	s.cfgMu.Lock()
	s.env, s.envSet = raw, true
	s.envProblems = append([]string(nil), envProblems...)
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
	if o.Packages != nil {
		out.Packages = *o.Packages
	}
	if o.Rates != nil {
		out.Rates = *o.Rates
	}
	if o.AutoSweepTo != nil {
		out.AutoSweepTo = *o.AutoSweepTo
	}
	if o.AutoSweepMin != nil {
		out.AutoSweepMin = *o.AutoSweepMin
	}
	return out
}

// LoadOverride works out the receiver's configuration at startup: the
// settings saved in the admin panel on top of .env, validated together (so
// e.g. TELESRV_CRYPTOPAY_ENABLED=true with the xpub saved only in the panel
// is fine). It never stops the server: settings that cannot be used turn
// crypto payments off, log an ERROR line and show the reason in the admin
// panel (SettingsView.ApplyError); the returned error is only informative.
// If the merged settings are invalid but .env alone is a working enabled
// configuration, .env is used.
func (s *Service) LoadOverride(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if !s.envSet {
		return nil
	}
	notes := append([]string(nil), s.envProblems...)
	for _, p := range s.envProblems {
		s.log.Error("cryptopay: .env problem: " + p)
	}
	s.override = domain.CryptoPaySettingsOverride{}
	if s.serverWallet != nil {
		xpub, err := s.serverWallet.XPub(ctx)
		if err != nil {
			notes = append(notes, "cannot read the server wallet: "+err.Error())
			s.log.Error("cryptopay: cannot read the server wallet", zap.Error(err))
		} else {
			s.hotXPub = xpub
		}
	}
	if s.store != nil {
		o, err := s.store.GetSettingsOverride(ctx)
		if err != nil {
			notes = append(notes, "cannot read the settings saved in the admin panel, only .env is used: "+err.Error())
			s.log.Error("cryptopay: cannot read the admin panel settings, using .env only", zap.Error(err))
		} else {
			s.override = o
		}
	}
	settings, err := ParseSettings(s.rawLocked(s.override))
	if err != nil && s.override.Version > 0 {
		if envOnly, envErr := ParseSettings(s.rawLocked(domain.CryptoPaySettingsOverride{})); envErr == nil && envOnly.Enabled {
			notes = append(notes, "the settings saved in the admin panel cannot be used, the .env settings are used instead: "+err.Error())
			s.log.Error("cryptopay: admin panel settings rejected, using .env", zap.Error(err))
			settings, err = envOnly, nil
		}
	}
	if err != nil {
		notes = append(notes, "crypto payments are off: "+err.Error())
		s.log.Error("cryptopay: crypto payments are disabled because their settings cannot be used; the messenger keeps running. "+
			"Fix them in the admin panel (Economy > Crypto payments) or .env", zap.Error(err))
		settings = Settings{}
	}
	if err := s.Reconfigure(settings); err != nil {
		notes = append(notes, "crypto payments are off: the settings could not be applied: "+err.Error())
		s.log.Error("cryptopay: crypto payments are disabled because their settings could not be applied", zap.Error(err))
		_ = s.Reconfigure(Settings{})
		settings = Settings{}
	}
	s.applyErr = strings.Join(notes, " ")
	if s.override.Version > 0 {
		s.log.Info("cryptopay: admin panel settings loaded", zap.Int64("version", s.override.Version), zap.Bool("enabled", settings.Enabled))
	}
	if s.applyErr != "" {
		return errors.New(s.applyErr)
	}
	return nil
}

func (s *Service) mergedRawLocked() RawSettings {
	return s.rawLocked(s.override)
}

// rawLocked is o on top of .env, with the server wallet's key when it
// exists.
func (s *Service) rawLocked(o domain.CryptoPaySettingsOverride) RawSettings {
	return withXPub(MergeOverride(s.env, o), s.hotXPub)
}

func withXPub(raw RawSettings, xpub string) RawSettings {
	if xpub != "" {
		raw.XPub = xpub
	}
	return raw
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
	if strings.TrimSpace(ch.XPub.Mode) == ChangeSet {
		if hdkey.LooksLikePrivateMaterial(ch.XPub.Value) {
			return domain.CryptoPaySettingsOverride{}, nil, fmt.Errorf("xpub: %w", hdkey.ErrPrivateMaterial)
		}
		// The panel creates the server's own wallet instead; a watch-only
		// key is an .env setting now. "Use .env" still clears an older
		// panel value.
		return domain.CryptoPaySettingsOverride{}, nil, errors.New("xpub: the admin panel no longer takes a watch-only xpub: use \"Enable crypto payments\" " +
			"(the server creates its own wallet), or set TELESRV_CRYPTOPAY_XPUB in .env")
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
		{"packages", &next.Packages, ch.Packages},
		{"rates", &next.Rates, ch.Rates},
		{"auto_sweep_to", &next.AutoSweepTo, ch.AutoSweepTo},
		{"auto_sweep_min", &next.AutoSweepMin, ch.AutoSweepMin},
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

// touchesWallet: the change affects the key or the chains the wallet uses.
func touchesWallet(changed []string) bool {
	for _, c := range changed {
		switch c {
		case "xpub", "chains", "rpc_url", "confirmations":
			return true
		}
	}
	return false
}

func containsAny(list []string, names ...string) bool {
	for _, v := range list {
		for _, n := range names {
			if v == n {
				return true
			}
		}
	}
	return false
}

// CheckSettings validates a change without saving it (the dry run).
func (s *Service) CheckSettings(ctx context.Context, ch SettingsChange) (SettingsCheck, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.checkLocked(ctx, ch, s.hotXPub)
}

// checkLocked validates ch with hotXPub as the server wallet's key ("" =
// none; the dry run of "Enable crypto payments" passes a throw-away one).
func (s *Service) checkLocked(ctx context.Context, ch SettingsChange, hotXPub string) (SettingsCheck, error) {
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
	raw := withXPub(MergeOverride(s.env, next), hotXPub)
	if containsAny(changed, "packages", "rates") {
		// Checked even while crypto payments are off.
		if err := ValidatePricing(raw.Packages, raw.Rates); err != nil {
			return SettingsCheck{}, err
		}
	}
	if containsAny(changed, "auto_sweep_to", "auto_sweep_min") {
		if _, _, err := parseAutoSweep(raw.AutoSweepTo, raw.AutoSweepMin); err != nil {
			return SettingsCheck{}, err
		}
	}
	// The merged result is what counts: an .env value and a panel value
	// together may be valid where neither is alone. Every problem is
	// listed at once (SettingsError).
	settings, err := ParseSettings(raw)
	if err != nil {
		return SettingsCheck{}, err
	}
	out := SettingsCheck{Override: next, Settings: settings, Changed: changed}
	oldWallet, oldErr := ParseWalletSettings(withXPub(MergeOverride(s.env, cur), s.hotXPub))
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
	var openOldKey int64
	for _, o := range open {
		openTotal += o.Count
		if out.KeyChanged && o.KeyID != out.KeyID {
			openOldKey += o.Count
		}
	}
	if openOldKey > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d open invoice(s) of the previous key stay watched and are credited as usual; "+
			"their coins arrive on that key's addresses", openOldKey))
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
		if hotXPub != "" {
			out.Warnings = append(out.Warnings, "new invoices use the server wallet; coins already on the previous watch-only key's addresses stay there "+
				"(move them with cmd/cryptopay-sweep and that key's seed)")
		} else {
			out.Warnings = append(out.Warnings, "new invoices use addresses of the new xpub; coins on the old addresses can only be moved with the old seed")
		}
	}
	if raw.AutoSweepTo != "" && hotXPub == "" && containsAny(changed, "auto_sweep_to", "auto_sweep_min") {
		out.Warnings = append(out.Warnings, "auto-sweep only moves the server wallet's funds; it does nothing until crypto payments are enabled with the server wallet")
	}
	if settings.Enabled {
		defPackages, defRates := PricesArePlaceholders(raw)
		switch {
		case defPackages && !settings.Testnet():
			out.Warnings = append(out.Warnings, "the Stars packages are the built-in placeholder prices ("+DefaultPackages+"): set your own prices before selling on a mainnet chain")
		case defPackages || defRates:
			out.Warnings = append(out.Warnings, "the prices in effect are the built-in testnet placeholders; set your own packages and real USD rates before enabling a mainnet chain")
		}
	}
	return out, nil
}

// ApplySettings validates, saves and applies a change in-process.
func (s *Service) ApplySettings(ctx context.Context, ch SettingsChange, actor string) (SettingsCheck, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	check, err := s.checkLocked(ctx, ch, s.hotXPub)
	if err != nil {
		return SettingsCheck{}, err
	}
	return s.applyLocked(ctx, check, ch.ExpectedVersion, actor)
}

// EnableWithServerWallet is the admin panel's one button: it creates the
// server's own wallet when there is none (the dry run only checks that it
// can, with a throw-away key) and turns crypto payments on, validated like
// any settings change.
func (s *Service) EnableWithServerWallet(ctx context.Context, expectedVersion int64, actor string, dryRun bool) (SettingsCheck, error) {
	if s == nil {
		return SettingsCheck{}, errors.New("crypto payments are not wired")
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.serverWallet == nil {
		return SettingsCheck{}, errors.New("the server wallet is not available on this server")
	}
	ch := SettingsChange{Enabled: FieldChange{Mode: ChangeSet, Value: "true"}, ExpectedVersion: expectedVersion}
	hot := s.hotXPub
	var notes []string
	if hot == "" {
		preview, n, err := s.serverWallet.PreviewXPub(ctx)
		if err != nil {
			return SettingsCheck{}, err
		}
		hot, notes = preview, n
	}
	check, err := s.checkLocked(ctx, ch, hot)
	if err != nil {
		return SettingsCheck{}, err
	}
	if dryRun {
		check.Warnings = append(notes, check.Warnings...)
		return check, nil
	}
	if s.hotXPub == "" {
		xpub, err := s.serverWallet.Create(ctx, actor)
		if err != nil {
			return SettingsCheck{}, err
		}
		s.hotXPub = xpub
		// The real wallet's key differs from the dry run's throw-away one.
		if check, err = s.checkLocked(ctx, ch, xpub); err != nil {
			return SettingsCheck{}, fmt.Errorf("the server wallet was created, but crypto payments could not be turned on: %w", err)
		}
	}
	check.Warnings = append(notes, check.Warnings...)
	return s.applyLocked(ctx, check, expectedVersion, actor)
}

func (s *Service) applyLocked(ctx context.Context, check SettingsCheck, expectedVersion int64, actor string) (SettingsCheck, error) {
	next := check.Override
	next.UpdatedBy = actor
	next.UpdatedAt = s.now()
	saved, err := s.store.SaveSettingsOverride(ctx, next, expectedVersion)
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
	s.applyErr = strings.Join(s.envProblems, " ")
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
	env, o, applyErr, envSet, hot := s.env, s.override, s.applyErr, s.envSet, s.hotXPub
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
		v.XPub = stringValue(o.XPub, env.XPub, "", MaskXPub)
		v.Chains = stringValue(o.Chains, env.Chains, DefaultChains, nil)
		v.RPCURL = stringValue(o.RPCURL, env.RPCURL, "", MaskRPCURL)
		v.Confirmations = stringValue(o.Confirmations, env.Confirmations, "", nil)
		v.Packages = stringValue(o.Packages, env.Packages, DefaultPackages, nil)
		v.Rates = stringValue(o.Rates, env.Rates, DefaultRates, nil)
		v.AutoSweepTo = stringValue(o.AutoSweepTo, env.AutoSweepTo, "", nil)
		v.AutoSweepMin = stringValue(o.AutoSweepMin, env.AutoSweepMin, "", nil)
		merged := MergeOverride(env, o)
		v.PlaceholderPackages, v.PlaceholderRates = PricesArePlaceholders(merged)
		if hot != "" {
			v.ServerWallet = true
			if strings.TrimSpace(merged.XPub) != "" && strings.TrimSpace(merged.XPub) != hot {
				v.WatchOnlyXPub = MaskXPub(merged.XPub)
			}
			v.XPub = SettingValue{Value: MaskXPub(hot), Source: "wallet", EnvValue: MaskXPub(env.XPub)}
		}
		if !active.Enabled {
			raw := withXPub(merged, hot)
			raw.Enabled = true
			_, err := ParseSettings(raw)
			v.EnableProblems = SettingsProblems(err)
			if hot == "" && strings.TrimSpace(raw.XPub) == "" {
				// "Enable crypto payments" creates the wallet: not a problem.
				v.EnableProblems = dropWalletProblem(v.EnableProblems)
			}
		}
	}
	if v.EnableProblems == nil {
		v.EnableProblems = []string{}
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

func dropWalletProblem(list []string) []string {
	out := list[:0]
	for _, p := range list {
		if !strings.HasPrefix(p, "no wallet yet") {
			out = append(out, p)
		}
	}
	return out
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

// stringValue: the panel's value, else .env's, else def ("" when the
// default depends on the chain).
func stringValue(o *string, env, def string, mask func(string) string) SettingValue {
	if mask == nil {
		mask = func(v string) string { return v }
	}
	out := SettingValue{Value: mask(env), Source: "env", EnvValue: mask(env)}
	if strings.TrimSpace(env) == "" {
		out.Value, out.Source = mask(def), "default"
	}
	if o != nil {
		v := *o
		if strings.TrimSpace(v) == "" {
			v = def // an empty panel value means the built-in default
		}
		out.Value, out.Source = mask(v), "panel"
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
