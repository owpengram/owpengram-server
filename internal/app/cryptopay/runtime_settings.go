package cryptopay

// Runtime settings: crypto payments are configured only in the admin panel
// (Economy > Crypto payments). The NOWPayments section (provider.go) turns
// them on and off and holds the credentials; the one other setting is the
// Stars packages list (cryptopay_settings row; "Default" in the panel
// clears it to DefaultPackages). A change is validated, saved and applied
// in-process: no server restart.
//
// A crypto payment configuration problem never stops the messenger server:
// at startup (LoadOverride) settings that cannot be used turn crypto
// payments off, with an ERROR log line and the reason in the admin panel.
// The table's columns of the removed server wallet (chains, RPC URLs, coin
// rates, invoice timing, auto-sweep) are left as they are and never read.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Field change modes.
const (
	ChangeKeep    = "keep"    // leave the field as it is (also "")
	ChangeSet     = "set"     // save Value in the panel
	ChangeDefault = "default" // clear the field: the built-in default
	// changeEnvLegacy is ChangeDefault as panels built before the .env
	// settings were removed send it ("Use .env").
	changeEnvLegacy = "env"
)

// FieldChange is one field of a SettingsChange.
type FieldChange struct {
	Mode  string `json:"mode,omitempty"`
	Value string `json:"value,omitempty"`
}

// SettingsChange is what the admin panel asks to change: the Stars
// packages.
type SettingsChange struct {
	Packages FieldChange `json:"packages"`
	// ExpectedVersion is the settings version the panel showed (optimistic
	// locking; 0 = no panel settings saved yet).
	ExpectedVersion int64 `json:"expected_version"`
}

// SettingValue is one field as the panel shows it.
type SettingValue struct {
	// Value is the effective value.
	Value string `json:"value"`
	// Source is "panel" or "default".
	Source string `json:"source"`
	// Default is the built-in default.
	Default string `json:"default"`
}

// SettingsCheck is a validated change, ready to save.
type SettingsCheck struct {
	Override domain.CryptoPaySettingsOverride
	Packages []Package
	Changed  []string
	Warnings []string
}

// SetStartupProblems records configuration problems found while the server
// loaded its configuration (e.g. a bad checkout URL): LoadOverride logs
// them and the admin panel shows them.
func (s *Service) SetStartupProblems(problems ...string) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	s.startupProblems = append([]string(nil), problems...)
	s.cfgMu.Unlock()
}

// packagesRaw is the packages setting in effect ("" = DefaultPackages).
func packagesRaw(o domain.CryptoPaySettingsOverride) string {
	if o.Packages == nil {
		return ""
	}
	return *o.Packages
}

// LoadOverride works out the configuration at startup: the settings saved
// in the admin panel on top of the built-in defaults, and NOWPayments. It
// never stops the server: settings that cannot be used turn crypto payments
// off, log an ERROR line and show the reason in the admin panel; the
// returned error is only informative.
func (s *Service) LoadOverride(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			// Never take the messenger down over crypto payments.
			s.applyErr = fmt.Sprintf("crypto payments are off: the settings could not be loaded: %v", r)
			s.np.Store(&npRuntime{})
			s.log.Error("cryptopay: " + s.applyErr)
		}
	}()
	notes := append([]string(nil), s.startupProblems...)
	for _, p := range s.startupProblems {
		s.log.Error("cryptopay: configuration problem: " + p)
	}
	s.override = domain.CryptoPaySettingsOverride{}
	if s.store != nil {
		o, err := s.store.GetSettingsOverride(ctx)
		if err != nil {
			notes = append(notes, "cannot read the settings saved in the admin panel: "+err.Error())
			s.log.Error("cryptopay: cannot read the admin panel settings", zap.Error(err))
		} else {
			s.override = o
		}
	}
	// NOWPayments reports its own problems in its section of the panel.
	s.loadProviderLocked(ctx)
	s.applyErr = strings.Join(notes, " ")
	if s.override.Version > 0 {
		s.log.Info("cryptopay: admin panel settings loaded", zap.Int64("version", s.override.Version))
	}
	if s.applyErr != "" {
		return errors.New(s.applyErr)
	}
	return nil
}

func strPtr(v string) *string { return &v }

func applyField(cur *string, ch FieldChange, name string) (*string, bool, error) {
	switch strings.TrimSpace(ch.Mode) {
	case "", ChangeKeep:
		return cur, false, nil
	case ChangeDefault, changeEnvLegacy:
		return nil, cur != nil, nil
	case ChangeSet:
		v := strings.TrimSpace(ch.Value)
		return strPtr(v), cur == nil || *cur != v, nil
	default:
		return nil, false, fmt.Errorf("%s: unknown change mode %q", name, ch.Mode)
	}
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
	return s.checkLocked(ctx, ch)
}

func (s *Service) checkLocked(ctx context.Context, ch SettingsChange) (SettingsCheck, error) {
	if s == nil || s.store == nil {
		return SettingsCheck{}, errors.New("crypto payments are not wired")
	}
	cur, err := s.store.GetSettingsOverride(ctx)
	if err != nil {
		return SettingsCheck{}, err
	}
	if ch.ExpectedVersion != cur.Version {
		return SettingsCheck{}, domain.ErrCryptoPaySettingsConflict
	}
	next := cur
	var changed []string
	v, diff, err := applyField(cur.Packages, ch.Packages, "packages")
	if err != nil {
		return SettingsCheck{}, err
	}
	next.Packages = v
	if diff {
		changed = append(changed, "packages")
	}
	pkgs, err := ParsePackages(orDefault(packagesRaw(next), DefaultPackages))
	if err != nil {
		return SettingsCheck{}, err
	}
	out := SettingsCheck{Override: next, Packages: pkgs, Changed: changed}
	if rt := s.np.Load(); rt != nil && rt.selected {
		if m := s.npFloorInForce(rt); m != nil {
			if shaped, _ := npShapePackages(pkgs, m.cents); len(shaped) == 0 {
				out.Warnings = append(out.Warnings, fmt.Sprintf("every package is below NOWPayments' minimum payment (%s): none can be bought", FormatUSD(m.cents)))
			}
		}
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
	s.rebuildProviderLocked()
	s.applyErr = strings.Join(s.startupProblems, " ")
	s.log.Info("cryptopay: settings changed in the admin panel", zap.String("actor", actor), zap.Int64("version", saved.Version),
		zap.Strings("changed", check.Changed))
	return check, nil
}

// packagesSettingLocked is the packages setting as the panel shows it
// (cfgMu held).
func (s *Service) packagesSettingLocked() SettingValue {
	out := SettingValue{Value: DefaultPackages, Source: "default", Default: DefaultPackages}
	if v := s.override.Packages; v != nil {
		out.Source = "panel"
		if strings.TrimSpace(*v) != "" {
			out.Value = *v // an empty panel value means the built-in default
		}
	}
	return out
}
