package config

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// BanEvasionConfig is the ban-evasion protection (docs/ban-evasion.md):
// login history, linking new accounts to frozen ones, restricted mode,
// sign-up and member-add limits, and the real client address behind
// proxies. These are anti-abuse settings: a bad value fails startup instead
// of falling back (they are deliberately not "soft" keys).
type BanEvasionConfig struct {
	// TELESRV_LOGIN_HISTORY_ENABLE (default true).
	LoginHistoryEnabled bool
	// TELESRV_LOGIN_HISTORY_RETENTION (default 2160h = 90 days, 24h..87600h).
	// Frozen and restricted accounts keep their history indefinitely.
	LoginHistoryRetention time.Duration
	// TELESRV_EVASION_LINKING_ENABLE (default true).
	LinkingEnabled bool
	// TELESRV_EVASION_FLAG_SCORE (30), TELESRV_EVASION_RESTRICT_SCORE (50),
	// TELESRV_EVASION_FREEZE_SCORE (0 = automatic freeze off). 0..100.
	FlagScore     int
	RestrictScore int
	FreezeScore   int
	// TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS (20): an IP used by more accounts
	// in 30 days is "shared" and ignored (subnets: 5x).
	SharedIPMaxAccounts int
	// TELESRV_EVASION_IGNORE_NETWORKS: comma-separated IPs/CIDRs that are
	// never a signal nor rate-limited (front proxies). Default empty.
	IgnoreNetworks []netip.Prefix
	// TELESRV_SIGNUP_LIMIT_PER_IP_PER_DAY (10) and
	// TELESRV_SIGNUP_LIMIT_PER_SUBNET_PER_DAY (30); 0 = unlimited.
	SignupLimitPerIP     int
	SignupLimitPerSubnet int
	// TELESRV_MEMBER_ADD_LIMIT_PER_DAY (50; 0 = unlimited): people one account
	// may add to groups/channels per 24h who do not have it as a contact.
	MemberAddLimitPerDay int
	// TELESRV_PROXY_PROTOCOL_TRUSTED_NETWORKS: TCP forwarders allowed to send
	// a PROXY protocol v1/v2 header on the MTProto port. Empty = off.
	ProxyProtocolTrusted []netip.Prefix
	// TELESRV_WEBSOCKET_TRUSTED_PROXIES: HTTP reverse proxies whose
	// X-Real-IP / X-Forwarded-For is believed on the WebSocket port.
	// Empty = off.
	WebSocketTrustedProxies []netip.Prefix
}

func loadBanEvasionConfig(e envSource) (BanEvasionConfig, error) {
	var cfg BanEvasionConfig
	var err error
	cfg.LoginHistoryEnabled = e.envBoolOr("TELESRV_LOGIN_HISTORY_ENABLE", true)
	cfg.LinkingEnabled = e.envBoolOr("TELESRV_EVASION_LINKING_ENABLE", true)
	if cfg.LoginHistoryRetention, err = strictDuration(e, "TELESRV_LOGIN_HISTORY_RETENTION", 90*24*time.Hour, 24*time.Hour, 3650*24*time.Hour); err != nil {
		return cfg, err
	}
	ints := []struct {
		key      string
		def      int
		min, max int
		dst      *int
	}{
		{"TELESRV_EVASION_FLAG_SCORE", 30, 0, 100, &cfg.FlagScore},
		{"TELESRV_EVASION_RESTRICT_SCORE", 50, 0, 100, &cfg.RestrictScore},
		{"TELESRV_EVASION_FREEZE_SCORE", 0, 0, 100, &cfg.FreezeScore},
		{"TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS", 20, 2, 100000, &cfg.SharedIPMaxAccounts},
		{"TELESRV_SIGNUP_LIMIT_PER_IP_PER_DAY", 10, 0, 1000000, &cfg.SignupLimitPerIP},
		{"TELESRV_SIGNUP_LIMIT_PER_SUBNET_PER_DAY", 30, 0, 1000000, &cfg.SignupLimitPerSubnet},
		{"TELESRV_MEMBER_ADD_LIMIT_PER_DAY", 50, 0, 1000000, &cfg.MemberAddLimitPerDay},
	}
	for _, it := range ints {
		if *it.dst, err = strictInt(e, it.key, it.def, it.min, it.max); err != nil {
			return cfg, err
		}
	}
	if cfg.RestrictScore > 0 && cfg.FlagScore > 0 && cfg.RestrictScore < cfg.FlagScore {
		return cfg, fmt.Errorf("TELESRV_EVASION_RESTRICT_SCORE must be >= TELESRV_EVASION_FLAG_SCORE (or 0)")
	}
	if cfg.FreezeScore > 0 && cfg.FreezeScore < cfg.RestrictScore {
		return cfg, fmt.Errorf("TELESRV_EVASION_FREEZE_SCORE must be >= TELESRV_EVASION_RESTRICT_SCORE (or 0)")
	}
	if cfg.FreezeScore > 0 && cfg.FreezeScore < cfg.FlagScore {
		return cfg, fmt.Errorf("TELESRV_EVASION_FREEZE_SCORE must be >= TELESRV_EVASION_FLAG_SCORE (or 0)")
	}
	if cfg.LinkingEnabled && !cfg.LoginHistoryEnabled {
		return cfg, fmt.Errorf("TELESRV_EVASION_LINKING_ENABLE needs TELESRV_LOGIN_HISTORY_ENABLE=true")
	}
	nets := []struct {
		key string
		dst *[]netip.Prefix
	}{
		{"TELESRV_EVASION_IGNORE_NETWORKS", &cfg.IgnoreNetworks},
		{"TELESRV_PROXY_PROTOCOL_TRUSTED_NETWORKS", &cfg.ProxyProtocolTrusted},
		{"TELESRV_WEBSOCKET_TRUSTED_PROXIES", &cfg.WebSocketTrustedProxies},
	}
	for _, n := range nets {
		if *n.dst, err = parseNetworkList(e.envListOr(n.key, nil)); err != nil {
			return cfg, fmt.Errorf("%s: %w", n.key, err)
		}
	}
	return cfg, nil
}

func strictInt(e envSource, key string, def, min, max int) (int, error) {
	raw := strings.TrimSpace(e.envOr(key, ""))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%s must be an integer in [%d,%d]", key, min, max)
	}
	return n, nil
}

func strictDuration(e envSource, key string, def, min, max time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(e.envOr(key, ""))
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < min || d > max {
		return 0, fmt.Errorf("%s must be a duration in [%s,%s]", key, min, max)
	}
	return d, nil
}

// parseNetworkList parses IPs and CIDRs; a bare IP is a /32 or /128.
func parseNetworkList(items []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				return nil, fmt.Errorf("invalid network %q", item)
			}
			if p.Addr().Is4In6() && p.Bits() >= 96 {
				p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
			}
			out = append(out, p.Masked())
			continue
		}
		ip, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("invalid address %q", item)
		}
		ip = ip.Unmap()
		out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
	}
	return out, nil
}
