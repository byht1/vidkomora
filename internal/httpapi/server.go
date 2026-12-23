// Package httpapi serves the REST API, live events and the interface.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/auth"
	"vidkomora/internal/diag"
	"vidkomora/internal/engine"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/queue"
	"vidkomora/internal/settings"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
)

// Server holds everything the handlers need.
type Server struct {
	DB       *store.DB
	Auth     *auth.Service
	Queue    *queue.Manager
	Settings *settings.Settings
	Engine   *engine.Manager
	Runner   *ytdlp.Runner
	Tools    *ffmpeg.Tools
	Diag     *diag.Service
	UI       fs.FS
	BasePath string         // "" or "/downloader"
	Trusted  []netip.Prefix // reverse proxies
	NoLogin  []netip.Prefix // home networks that enter without a password
	analyses cache
	mux      *http.ServeMux
	Routes   []string // for the contract test
}

const cookieName = "vidkomora_session"

type caller struct {
	user    *auth.User
	session string // "" for API tokens
	scope   string
}

type access int

const (
	open    access = iota // no login
	any_                  // session or API token
	session               // browser session only
)

type handler func(w http.ResponseWriter, r *http.Request, c *caller) error

// httpError is a failure with a chosen status.
type httpError struct {
	status       int
	code, detail string
}

func (e *httpError) Error() string { return e.code }

func bad(code, detail string) error { return &httpError{http.StatusBadRequest, code, detail} }

// Handler builds the router.
func (s *Server) Handler() http.Handler {
	s.mux = http.NewServeMux()
	s.routes()
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.DB.PingContext(ctx); err != nil {
			http.Error(w, "database", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	})
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, &httpError{http.StatusNotFound, "not_found", ""})
	})
	s.mux.HandleFunc("/", s.ui)
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, &httpError{http.StatusForbidden, "cross_origin", ""})
	}))
	inner := cop.Handler(s.mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		if s.BasePath != "" {
			// Works for proxies that keep the prefix and for those that strip it.
			if r.URL.Path == s.BasePath {
				http.Redirect(w, r, s.BasePath+"/", http.StatusPermanentRedirect)
				return
			}
			if strings.HasPrefix(r.URL.Path, s.BasePath+"/") {
				http.StripPrefix(s.BasePath, inner).ServeHTTP(w, r)
				return
			}
		}
		inner.ServeHTTP(w, r)
	})
}

func (s *Server) handle(pattern string, a access, h handler) {
	s.Routes = append(s.Routes, pattern)
	method, p, _ := strings.Cut(pattern, " ")
	s.mux.HandleFunc(method+" /api/v1"+p, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		c, err := s.authorize(r, a)
		if err == nil {
			err = h(w, r, c)
		}
		if err != nil {
			s.fail(w, r, err)
		}
	})
}

func (s *Server) authorize(r *http.Request, a access) (*caller, error) {
	if a == open {
		return &caller{}, nil
	}
	denied := &httpError{http.StatusUnauthorized, "login_needed", ""}
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		u, scope, err := s.Auth.Bearer(r.Context(), t)
		if err != nil {
			return nil, denied
		}
		if a == session || scope != "full" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			return nil, &httpError{http.StatusForbidden, "token_scope", ""}
		}
		return &caller{user: u, scope: scope}, nil
	}
	ck, err := r.Cookie(cookieName)
	if err != nil {
		return nil, denied
	}
	u, err := s.Auth.Session(r.Context(), ck.Value)
	if err != nil {
		return nil, denied
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !auth.CheckCSRF(ck.Value, r.Header.Get("X-CSRF-Token")) {
		return nil, &httpError{http.StatusForbidden, "csrf", ""}
	}
	return &caller{user: u, session: ck.Value, scope: "full"}, nil
}

// fail writes RFC 9457 problem details with a stable code.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	p := map[string]any{"type": "about:blank"}
	status, code, detail := http.StatusInternalServerError, "internal", ""
	var he *httpError
	var le *auth.LimitError
	var fe *settings.FieldError
	var ae *apperr.Error
	switch {
	case errors.As(err, &he):
		status, code, detail = he.status, he.code, he.detail
	case errors.As(err, &le):
		status, code = http.StatusTooManyRequests, le.Error()
		sec := int(le.Wait.Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(sec))
		p["retry_after"] = sec
	case errors.As(err, &fe):
		status, code, detail = http.StatusBadRequest, "bad_setting", fe.Err.Error()
		p["field"] = fe.Key
	case errors.Is(err, queue.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, queue.ErrState):
		status, code = http.StatusConflict, "wrong_state"
	case errors.Is(err, auth.ErrCredentials):
		status, code = http.StatusUnauthorized, "bad_credentials"
	case errors.Is(err, auth.ErrSetupCode), errors.Is(err, auth.ErrSetupDone), errors.Is(err, auth.ErrWeak), errors.Is(err, auth.ErrUsername):
		status, code = http.StatusBadRequest, err.Error()
	case errors.As(err, &ae):
		status, code, detail = http.StatusUnprocessableEntity, ae.Code, ae.Detail
	default:
		slog.Error("request failed", "method", r.Method, "route", r.Pattern, "error", apperr.Redact(err.Error()))
	}
	p["status"], p["code"], p["title"] = status, code, code
	if detail != "" {
		p["detail"] = detail
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}

func reply(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, v any) error { return reply(w, http.StatusOK, v) }

func done(w http.ResponseWriter) error { w.WriteHeader(http.StatusNoContent); return nil }

func read(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return bad("bad_request", err.Error())
	}
	return nil
}

// clientIP trusts X-Forwarded-For only from configured proxies.
func (s *Server) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	trusted := func(h string) bool {
		ip, err := netip.ParseAddr(h)
		if err != nil {
			return false
		}
		for _, p := range s.Trusted {
			if p.Contains(ip.Unmap()) {
				return true
			}
		}
		return false
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && trusted(host); i-- {
		h := strings.TrimSpace(hops[i])
		if _, err := netip.ParseAddr(h); err != nil {
			break
		}
		host = h
	}
	return host
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, token string) {
	c := &http.Cookie{Name: cookieName, Value: token, Path: s.BasePath + "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		// A forged header only restricts the forger's own cookie.
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", MaxAge: int(auth.SessionTTL.Seconds())}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *Server) ui(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" && name != "index.html" {
		if st, err := fs.Stat(s.UI, name); err == nil && !st.IsDir() && !strings.HasPrefix(path.Base(name), ".") {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFileFS(w, r, s.UI, name)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
	}
	b, err := fs.ReadFile(s.UI, "index.html")
	if err != nil {
		http.Error(w, "the interface is not built, run: npm run build", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, strings.Replace(string(b), "<head>", fmt.Sprintf("<head><base href=%q>", s.BasePath+"/"), 1))
}
