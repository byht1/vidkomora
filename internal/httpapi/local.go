package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// localNames end in zones that nobody can register on the internet. This is the
// defence against DNS rebinding: a hostile page reaches us under its own name.
var localNames = []string{".home", ".lan", ".local", ".internal", ".home.arpa", ".localhost"}

func localName(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		return privateAddr(ip.Unmap())
	}
	if host == "localhost" {
		return true
	}
	for _, z := range localNames {
		if strings.HasSuffix(host, z) {
			return true
		}
	}
	return false
}

func privateAddr(ip netip.Addr) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

func inside(list []netip.Prefix, ip netip.Addr) bool {
	for _, p := range list {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// passwordless reports whether the visitor may enter without a password. Any
// doubt about the real address means no.
func (s *Server) passwordless(r *http.Request) bool {
	if len(s.NoLogin) == 0 || !localName(r.Host) {
		return false
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	proxied := false
	for _, h := range []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "Via", "Cf-Connecting-Ip"} {
		proxied = proxied || r.Header.Get(h) != ""
	}
	if proxied && !inside(s.Trusted, peer.Addr().Unmap()) {
		return false // an unknown proxy hides the visitor
	}
	ip, err := netip.ParseAddr(s.clientIP(r))
	if err != nil {
		return false
	}
	ip = ip.Unmap().WithZone("")
	// The address of the proxy itself says nothing about the visitor.
	return inside(s.NoLogin, ip) && !inside(s.Trusted, ip)
}
