// Package egress is the only way out to the network for yt-dlp and ffmpeg.
// It resolves names itself and dials the exact address it has checked, so
// redirects and DNS rebinding meet the same rule as the first request.
package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrBlocked marks a destination refused by the policy.
var ErrBlocked = errors.New("destination is not a public address")

// ErrBadURL marks a URL that is not a plain http or https link.
var ErrBadURL = errors.New("not a valid http or https URL")

var reserved = prefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
	// Inside 2000::/3 but able to carry an embedded IPv4 or not routable.
	"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
)

var globalV6 = netip.MustParsePrefix("2000::/3")

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// IsPublic reports whether ip is a globally routable unicast address.
func IsPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !globalV6.Contains(ip) {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// Resolver looks up addresses. net.DefaultResolver implements it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Policy decides which destinations may be reached.
type Policy struct {
	Resolver Resolver
	// AllowedHosts returns host names, IPs or CIDRs that may be private.
	AllowedHosts func() []string
}

func (p *Policy) allowed(host string, ip netip.Addr) bool {
	if IsPublic(ip) {
		return true
	}
	if p.AllowedHosts == nil {
		return false
	}
	for _, a := range p.AllowedHosts() {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "" {
			continue
		}
		if a == host {
			return true
		}
		if pfx, err := netip.ParsePrefix(a); err == nil && pfx.Contains(ip.Unmap()) {
			return true
		}
		if one, err := netip.ParseAddr(a); err == nil && one == ip.Unmap() {
			return true
		}
	}
	return false
}

func portAllowed(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && (n == 80 || n == 443 || n >= 1024 && n <= 65535)
}

// Dial connects to addr only when every resolved address passes the policy.
func (p *Policy) Dial(ctx context.Context, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !portAllowed(port) {
		return nil, fmt.Errorf("%w: port %s", ErrBlocked, port)
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		r := p.Resolver
		if r == nil {
			r = net.DefaultResolver
		}
		if ips, err = r.LookupNetIP(ctx, "ip", host); err != nil {
			return nil, err
		}
	}
	for _, ip := range ips {
		if !p.allowed(host, ip) {
			return nil, fmt.Errorf("%w: %s", ErrBlocked, host)
		}
	}
	err = fmt.Errorf("no addresses for %s", host)
	d := net.Dialer{Timeout: 8 * time.Second}
	for _, ip := range ips {
		var c net.Conn
		if c, err = d.DialContext(ctx, "tcp", net.JoinHostPort(ip.Unmap().String(), port)); err == nil {
			return c, nil
		}
	}
	return nil, err
}

// CheckURL validates the shape of a user-supplied link. Addresses are checked
// later, at connect time.
func CheckURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x21 || r == 0x7f }) {
		return "", ErrBadURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", ErrBadURL
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		return "", ErrBadURL
	}
	return u.String(), nil
}
