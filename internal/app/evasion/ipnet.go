package evasion

import (
	"fmt"
	"net/netip"
	"strings"
)

// NormalizeIP returns the canonical text of an IP (IPv4-mapped IPv6 unmapped)
// or "" if s is not an IP.
func NormalizeIP(s string) string {
	addr, ok := parseIP(s)
	if !ok {
		return ""
	}
	return addr.String()
}

func parseIP(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Addr{}, false
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	if i := strings.IndexByte(s, '%'); i >= 0 {
		s = s[:i]
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// SubnetOf returns the /24 (IPv4) or /48 (IPv6) network of ip as text
// ("203.0.113.0/24"), or "" if ip is not an IP. Same result as the SQL helper
// login_history_subnet used by the migration backfill.
func SubnetOf(ip string) string {
	addr, ok := parseIP(ip)
	if !ok {
		return ""
	}
	bits := 48
	if addr.Is4() {
		bits = 24
	}
	p, err := addr.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

// IsPublicIP reports whether ip is a routable unicast address: loopback,
// private, link-local, CGNAT shared space (100.64/10) and the unspecified
// address say nothing about a person.
func IsPublicIP(ip string) bool {
	addr, ok := parseIP(ip)
	if !ok {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalMulticast() {
		return false
	}
	if addr.Is4() && cgnatPrefix.Contains(addr) {
		return false
	}
	return true
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// ParseNetworks parses a list of IPs and CIDRs ("1.2.3.4", "10.0.0.0/8",
// "2001:db8::/32"). A bare IP becomes a /32 or /128.
func ParseNetworks(items []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(items))
	for _, raw := range items {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		p, err := ParseNetwork(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// ParseNetwork parses one IP or CIDR into its masked network prefix.
func ParseNetwork(raw string) (netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "/") {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("invalid network %q: %w", raw, err)
		}
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		return p.Masked(), nil
	}
	addr, ok := parseIP(raw)
	if !ok {
		return netip.Prefix{}, fmt.Errorf("invalid IP %q", raw)
	}
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// NetworksContain reports whether ip falls in any of nets.
func NetworksContain(nets []netip.Prefix, ip string) bool {
	if len(nets) == 0 {
		return false
	}
	addr, ok := parseIP(ip)
	if !ok {
		return false
	}
	for _, p := range nets {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
