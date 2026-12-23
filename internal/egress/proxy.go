package egress

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Proxy is a loopback HTTP proxy that applies a Policy. Each task gets its own
// credentials, so other local processes cannot use it.
type Proxy struct {
	policy   *Policy
	ln       net.Listener
	srv      *http.Server
	rt       http.RoundTripper
	mu       sync.Mutex
	sessions map[string]*Session
}

// Session is the network permit of one task.
type Session struct {
	URL     string // proxy URL with credentials
	key     string
	proxy   *Proxy
	mu      sync.Mutex
	blocked string
}

// NewProxy starts the proxy on a random loopback port.
func NewProxy(policy *Policy) (*Proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &Proxy{policy: policy, ln: ln, sessions: map[string]*Session{}}
	p.rt = &http.Transport{
		DialContext:           func(ctx context.Context, _, addr string) (net.Conn, error) { return policy.Dial(ctx, addr) },
		DisableCompression:    true,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
	p.srv = &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
	go p.srv.Serve(ln)
	return p, nil
}

// Close stops the proxy.
func (p *Proxy) Close() error { return p.srv.Close() }

// Open issues credentials for one task.
func (p *Proxy) Open() *Session {
	key := rand.Text()
	s := &Session{key: key, proxy: p, URL: "http://vk:" + key + "@" + p.ln.Addr().String()}
	p.mu.Lock()
	p.sessions[key] = s
	p.mu.Unlock()
	return s
}

// Close revokes the credentials.
func (s *Session) Close() {
	s.proxy.mu.Lock()
	delete(s.proxy.sessions, s.key)
	s.proxy.mu.Unlock()
}

// Blocked returns the last destination the policy refused, or "".
func (s *Session) Blocked() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blocked
}

func (p *Proxy) session(r *http.Request) *Session {
	enc, ok := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Basic ")
	if !ok {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil
	}
	_, key, _ := strings.Cut(string(raw), ":")
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sessions[key]
}

func (p *Proxy) fail(w http.ResponseWriter, s *Session, host string, err error) {
	if errors.Is(err, ErrBlocked) {
		s.mu.Lock()
		s.blocked = host
		s.mu.Unlock()
		http.Error(w, "blocked by egress policy", http.StatusForbidden)
		return
	}
	http.Error(w, "upstream connection failed", http.StatusBadGateway)
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s := p.session(r)
	if s == nil {
		w.Header().Set("Proxy-Authenticate", `Basic realm="vidkomora"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	if r.Method == http.MethodConnect {
		p.tunnel(w, r, s)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		http.Error(w, "only http proxying is supported", http.StatusBadRequest)
		return
	}
	rp := httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = &url.URL{}
			*pr.Out.URL = *pr.In.URL
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Del("Proxy-Authorization")
		},
		Transport:     p.rt,
		FlushInterval: -1,
		ErrorHandler:  func(w http.ResponseWriter, r *http.Request, err error) { p.fail(w, s, r.URL.Host, err) },
	}
	rp.ServeHTTP(w, r)
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, s *Session) {
	up, err := p.policy.Dial(r.Context(), r.Host)
	if err != nil {
		p.fail(w, s, r.Host, err)
		return
	}
	defer up.Close()
	down, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer down.Close()
	_ = down.SetDeadline(time.Time{})
	if _, err = io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, buf); closeWrite(up); done <- struct{}{} }()
	go func() { _, _ = io.Copy(down, up); closeWrite(down); done <- struct{}{} }()
	<-done
	// Give the other direction time to finish, then release both sockets.
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

func closeWrite(c net.Conn) {
	if t, ok := c.(*net.TCPConn); ok {
		_ = t.CloseWrite()
	}
}

// Client returns an HTTP client for the app's own fetches of remote content
// (thumbnails). It uses the same policy and never follows a system proxy.
func (p *Policy) Client() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext:     func(ctx context.Context, _, addr string) (net.Conn, error) { return p.Dial(ctx, addr) },
			IdleConnTimeout: 30 * time.Second,
		},
	}
}
