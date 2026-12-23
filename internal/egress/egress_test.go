package egress

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestIsPublic(t *testing.T) {
	for ip, want := range map[string]bool{
		"8.8.8.8": true, "1.1.1.1": true, "2606:4700:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.20.0.1": false, "192.168.1.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "255.255.255.255": false,
		"224.0.0.1": false, "::1": false, "::": false, "fe80::1": false, "fd00::1": false,
		"::ffff:127.0.0.1": false, "::ffff:8.8.8.8": true, "64:ff9b::7f00:1": false,
		"2002:7f00:1::": false, "2001:db8::1": false, "fec0::1": false,
	} {
		if got := IsPublic(netip.MustParseAddr(ip)); got != want {
			t.Errorf("IsPublic(%s) = %v, want %v", ip, got, want)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for _, bad := range []string{"", "file:///etc/passwd", "ftp://a/b", "--exec=id", "javascript:alert(1)",
		"http://", "http://user:pw@host/", "http://a/\nb", "ytsearch:cats", "//host/x"} {
		if _, err := CheckURL(bad); err == nil {
			t.Errorf("CheckURL(%q) accepted", bad)
		}
	}
	for _, ok := range []string{"https://example.com/watch?v=1&list=2", " http://example.com ", "HTTPS://example.com/відео"} {
		if _, err := CheckURL(ok); err != nil {
			t.Errorf("CheckURL(%q): %v", ok, err)
		}
	}
}

type rebinding struct{ calls int }

func (r *rebinding) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.calls++
	if r.calls == 1 {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

func proxyClient(s *Session) *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(s.URL) }}}
}

func TestProxyBlocksPrivateAndRebinding(t *testing.T) {
	p, err := NewProxy(&Policy{Resolver: &rebinding{}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := p.Open()
	defer s.Close()
	c := proxyClient(s)
	for _, u := range []string{"http://127.0.0.1:9000/", "http://mixed.test/", "http://rebound.test/"} {
		res, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", u, res.StatusCode)
		}
	}
	if _, err := c.Get("https://169.254.169.254/"); err == nil {
		t.Error("CONNECT to metadata address succeeded")
	}
	if !strings.HasPrefix(s.Blocked(), "169.254.169.254") {
		t.Errorf("Blocked() = %q", s.Blocked())
	}
}

func TestProxyRedirectToPrivateIsBlocked(t *testing.T) {
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "secret") }))
	defer secret.Close()
	open := httptest.NewServer(http.RedirectHandler(secret.URL, http.StatusFound))
	defer open.Close()
	// Only the first host name is allowed; the redirect target is not.
	host := "front.test"
	p, _ := NewProxy(&Policy{Resolver: static("127.0.0.1"), AllowedHosts: func() []string { return []string{host} }})
	defer p.Close()
	s := p.Open()
	front := strings.Replace(open.URL, "127.0.0.1", host, 1)
	res, err := proxyClient(s).Get(front)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusForbidden || strings.Contains(string(body), "secret") {
		t.Errorf("redirect reached private host: %d %q", res.StatusCode, body)
	}
}

type static string

func (s static) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(string(s))}, nil
}

func TestProxyNeedsCredentialsAndTunnels(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	defer up.Close()
	p, _ := NewProxy(&Policy{AllowedHosts: func() []string { return []string{"127.0.0.0/8"} }})
	defer p.Close()
	s := p.Open()
	tr := up.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = func(*http.Request) (*url.URL, error) { return url.Parse(s.URL) }
	res, err := (&http.Client{Transport: tr}).Get(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(res.Body); string(b) != "ok" {
		t.Errorf("body %q", b)
	}
	s.Close()
	res, err = proxyClient(s).Get("http://127.0.0.1:9/")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("revoked session: %d, want 407", res.StatusCode)
	}
}
