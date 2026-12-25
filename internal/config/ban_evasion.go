package config

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// BanEvasionConfig holds the login history, the linked-accounts hint in the
// admin panel and the real client address behind proxies
// (docs/login-history-and-ip-bans.md). Nothing here turns on an automatic
// action. A bad value fails startup instead of falling back (these are
// deliberately not "soft" keys).
type BanEvasionConfig struct {
	// TELESRV_LOGIN_HISTORY_ENABLE (default true).
	LoginHistoryEnabled bool
	// TELESRV_LOGIN_HISTORY_RETENTION (default 2160h = 90 days, 24h..87600h).
	// Frozen accounts keep their history while frozen.
	LoginHistoryRetention time.Duration
	// TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS (20): an IP used by more accounts
	// in 30 days is "shared" and ignored by the linked-accounts scan (subnets: 5x).
	SharedIPMaxAccounts int
	// TELESRV_EVASION_IGNORE_NETWORKS: comma-separated IPs/CIDRs that are
	// never a signal in the linked-accounts scan (front proxies). Default empty.
	IgnoreNetworks []netip.Prefix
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
	if cfg.LoginHistoryRetention, err = strictDuration(e, "TELESRV_LOGIN_HISTORY_RETENTION", 90*24*time.Hour, 24*time.Hour, 3650*24*time.Hour); err != nil {
		return cfg, err
	}
	if cfg.SharedIPMaxAccounts, err = strictInt(e, "TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS", 20, 2, 100000); err != nil {
		return cfg, err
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
