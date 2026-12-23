package httpapi

import (
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestPasswordless(t *testing.T) {
	s := &Server{
		NoLogin: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("172.18.0.0/16")},
		Trusted: []netip.Prefix{netip.MustParsePrefix("172.18.0.2/32")},
	}
	for _, c := range []struct {
		name, peer, host, header, value string
		want                            bool
	}{
		{"direct", "192.168.1.7:5", "192.168.1.2:8080", "", "", true},
		{"mapped address", "[::ffff:192.168.1.7]:5", "vidkomora.home", "", "", true},
		{"through the proxy", "172.18.0.2:5", "vidkomora.home", "X-Forwarded-For", "192.168.1.7", true},
		{"other network", "10.0.0.7:5", "vidkomora.home", "", "", false},
		{"internet through the proxy", "172.18.0.2:5", "vidkomora.home", "X-Forwarded-For", "9.9.9.9", false},
		{"forged first hop", "172.18.0.2:5", "vidkomora.home", "X-Forwarded-For", "192.168.1.7, 9.9.9.9", false},
		{"proxy without a header", "172.18.0.2:5", "vidkomora.home", "", "", false},
		{"proxy with a broken header", "172.18.0.2:5", "vidkomora.home", "X-Forwarded-For", "unknown", false},
		{"unknown proxy", "172.18.0.9:5", "vidkomora.home", "X-Forwarded-For", "192.168.1.7", false},
		{"unknown proxy, other header", "192.168.1.9:5", "vidkomora.home", "X-Real-IP", "192.168.1.7", false},
		{"DNS rebinding", "192.168.1.7:5", "evil.example", "", "", false},
		{"look-alike name", "192.168.1.7:5", "vidkomora.home.evil.example", "", "", false},
		{"public address as a name", "192.168.1.7:5", "9.9.9.9", "", "", false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr, r.Host = c.peer, c.host
		if c.header != "" {
			r.Header.Set(c.header, c.value)
		}
		if got := s.passwordless(r); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	s.NoLogin = nil
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr, r.Host = "192.168.1.7:5", "vidkomora.home"
	if s.passwordless(r) {
		t.Error("must be off by default")
	}
}

func TestLocalLogin(t *testing.T) {
	c := start(t)
	c.s.NoLogin = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	c.expect(401, "GET", "/auth/me", nil, "login_needed") // no account yet
	c.setup()
	c.http.Jar, c.csrf = nil, ""
	c.expect(401, "GET", "/jobs", nil, "login_needed")
	c.bearer = "wrong"
	c.expect(401, "GET", "/auth/me", nil, "login_needed")
	c.bearer = ""
	var out struct {
		CSRF string `json:"csrf_token"`
		User struct{ Username string }
	}
	if st := c.do("GET", "/auth/me", nil, &out); st != 200 || out.CSRF == "" || out.User.Username != "admin" {
		t.Errorf("%d %+v", st, out)
	}
}

func TestRemoveOldCovers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir) // Windows
	for _, n := range []string{coverPrefix + "A", "other"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	RemoveOldCovers()
	if e, _ := os.ReadDir(dir); len(e) != 1 || e[0].Name() != "other" {
		t.Errorf("%v", e)
	}
}
