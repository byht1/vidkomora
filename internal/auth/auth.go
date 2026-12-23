// Package auth handles passwords, sessions, API tokens and the first-run code.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"vidkomora/internal/store"
)

// Errors shown to the user as codes.
var (
	ErrCredentials = errors.New("bad_credentials")
	ErrSetupCode   = errors.New("bad_setup_code")
	ErrSetupDone   = errors.New("setup_done")
	ErrWeak        = errors.New("weak_password")
	ErrUsername    = errors.New("bad_username")
)

// LimitError asks the client to wait.
type LimitError struct{ Wait time.Duration }

func (e *LimitError) Error() string { return "too_many_attempts" }

// User is an account.
type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Locale   string `json:"locale"`
}

// SessionTTL is the life of a login.
const SessionTTL = 30 * 24 * time.Hour

// Service is the entry point of the package.
type Service struct {
	db      *store.DB
	hashing chan struct{} // argon2 memory stays small on a 1 GB machine
	limiter limiter
	mu      sync.Mutex
	code    string
	tries   int
}

// New prepares the service. When no user exists, it prints the setup code.
func New(db *store.DB) (*Service, error) {
	s := &Service{db: db, hashing: make(chan struct{}, 2)}
	need, err := s.NeedsSetup()
	if err == nil && need {
		s.newCode()
	}
	return s, err
}

func (s *Service) newCode() {
	s.code, s.tries = rand.Text()[:12], 0
	c := s.code
	slog.Warn("First start. Open the web page and enter this setup code.", "setup_code", c[:4]+"-"+c[4:8]+"-"+c[8:])
}

// NeedsSetup reports whether no account exists yet.
func (s *Service) NeedsSetup() (bool, error) {
	var n int
	err := s.db.QueryRow("SELECT count(*) FROM users").Scan(&n)
	return n == 0, err
}

// CheckCode verifies the one-time code. Five errors replace it.
func (s *Service) CheckCode(code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkCode(code)
}

func (s *Service) checkCode(code string) error {
	if s.code == "" {
		return ErrSetupDone
	}
	code = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.code)) == 1 {
		return nil
	}
	if s.tries++; s.tries >= 5 {
		s.newCode()
	}
	return ErrSetupCode
}

func checkAccount(name, password string) error {
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 || strings.TrimSpace(name) != name {
		return ErrUsername
	}
	if utf8.RuneCountInString(password) < 10 || len(password) > 1024 || strings.EqualFold(name, password) {
		return ErrWeak
	}
	return nil
}

// Setup creates the first administrator and burns the code.
func (s *Service) Setup(ctx context.Context, code, name, password, locale string) (*User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkCode(code); err != nil {
		return nil, err
	}
	if err := checkAccount(name, password); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, "INSERT INTO users(username,password_hash,role,locale,created_at) VALUES(?,?,'admin',?,?)",
		name, s.hash(password), locale, store.Now())
	if err != nil {
		return nil, err
	}
	s.code = ""
	id, _ := res.LastInsertId()
	return &User{ID: id, Username: name, Role: "admin", Locale: locale}, nil
}

const argonParams = "m=19456,t=2,p=1"

func (s *Service) derive(password string, salt []byte) []byte {
	s.hashing <- struct{}{}
	defer func() { <-s.hashing }()
	return argon2.IDKey([]byte(password), salt, 2, 19456, 1, 32)
}

func (s *Service) hash(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	e := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$%s$%s$%s", argonParams, e.EncodeToString(salt), e.EncodeToString(s.derive(password, salt)))
}

func (s *Service) verify(hash, password string) bool {
	p := strings.Split(hash, "$")
	if len(p) != 6 || p[3] != argonParams {
		s.derive(password, make([]byte, 16)) // same time for unknown users
		return false
	}
	salt, _ := base64.RawStdEncoding.DecodeString(p[4])
	want, _ := base64.RawStdEncoding.DecodeString(p[5])
	return subtle.ConstantTimeCompare(want, s.derive(password, salt)) == 1
}

// Login checks a password and opens a session.
func (s *Service) Login(ctx context.Context, ip, name, password string) (*User, string, error) {
	keys := []string{"ip:" + ip, "name:" + strings.ToLower(name)}
	if w := s.limiter.wait(keys); w > 0 {
		return nil, "", &LimitError{w}
	}
	var u User
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT id,username,role,locale,password_hash FROM users WHERE username=?", name).
		Scan(&u.ID, &u.Username, &u.Role, &u.Locale, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	if len(password) > 1024 || !s.verify(hash, password) {
		s.limiter.fail(keys)
		slog.Warn("failed login", "ip", ip)
		return nil, "", ErrCredentials
	}
	s.limiter.reset(keys)
	token, err := s.Open(ctx, u.ID)
	return &u, token, err
}

// LocalLogin opens a session of the first account without a password. The caller
// must have checked the network of the visitor.
func (s *Service) LocalLogin(ctx context.Context) (*User, string, error) {
	var u User
	err := s.db.QueryRowContext(ctx, "SELECT id,username,role,locale FROM users ORDER BY id LIMIT 1").
		Scan(&u.ID, &u.Username, &u.Role, &u.Locale)
	if err != nil {
		return nil, "", err
	}
	t, err := s.Open(ctx, u.ID)
	return &u, t, err
}

func digest(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Open creates a session and returns its secret.
func (s *Service) Open(ctx context.Context, user int64) (string, error) {
	t, now := rand.Text()+rand.Text(), store.Now()
	_, _ = s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at < ?", now)
	_, err := s.db.ExecContext(ctx, "INSERT INTO sessions VALUES(?,?,?,?)", digest(t), user, now, now+SessionTTL.Milliseconds())
	return t, err
}

// CSRF derives the anti-forgery token of a session.
func CSRF(session string) string { return digest("csrf:" + session) }

// CheckCSRF compares in constant time.
func CheckCSRF(session, got string) bool {
	return subtle.ConstantTimeCompare([]byte(CSRF(session)), []byte(got)) == 1
}

// Session returns the user of a session secret.
func (s *Service) Session(ctx context.Context, token string) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT u.id,u.username,u.role,u.locale FROM sessions s JOIN users u ON u.id=s.user_id
		WHERE s.token_hash=? AND s.expires_at>?`, digest(token), store.Now()).Scan(&u.ID, &u.Username, &u.Role, &u.Locale)
	return &u, err
}

// Logout closes a session.
func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash=?", digest(token))
	return err
}

// SetPassword replaces a password and closes all sessions of the user.
func (s *Service) SetPassword(ctx context.Context, name, password string) error {
	if err := checkAccount(name, password); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE users SET password_hash=? WHERE username=?", s.hash(password), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUsername
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=(SELECT id FROM users WHERE username=?)", name)
	return err
}

// ChangePassword needs the current password.
func (s *Service) ChangePassword(ctx context.Context, ip string, u *User, old, password string) error {
	_, t, err := s.Login(ctx, ip, u.Username, old)
	if err != nil {
		return err
	}
	if err = s.SetPassword(ctx, u.Username, password); err != nil {
		_ = s.Logout(ctx, t)
	}
	return err
}

// SetLocale saves the interface language.
func (s *Service) SetLocale(ctx context.Context, user int64, locale string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE users SET locale=? WHERE id=?", locale, user)
	return err
}

// Token is an API token without its secret.
type Token struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Scope     string `json:"scope"` // read or full
	CreatedAt int64  `json:"created_at"`
	LastUsed  *int64 `json:"last_used_at"`
}

// NewToken creates a token. The secret is returned once.
func (s *Service) NewToken(ctx context.Context, user int64, name, scope string) (*Token, string, error) {
	t := &Token{ID: rand.Text()[:12], Name: name, Scope: scope, CreatedAt: store.Now()}
	secret := "vk_" + rand.Text() + rand.Text()
	_, err := s.db.ExecContext(ctx, "INSERT INTO api_tokens(id,user_id,name,token_hash,scope,created_at) VALUES(?,?,?,?,?,?)",
		t.ID, user, name, digest(secret), scope, t.CreatedAt)
	return t, secret, err
}

// Tokens lists the tokens of a user.
func (s *Service) Tokens(ctx context.Context, user int64) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,scope,created_at,last_used_at FROM api_tokens WHERE user_id=? ORDER BY created_at DESC", user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		if err = rows.Scan(&t.ID, &t.Name, &t.Scope, &t.CreatedAt, &t.LastUsed); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteToken revokes a token.
func (s *Service) DeleteToken(ctx context.Context, user int64, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM api_tokens WHERE id=? AND user_id=?", id, user)
	return err
}

// Bearer returns the user and the scope of an API token.
func (s *Service) Bearer(ctx context.Context, secret string) (*User, string, error) {
	var u User
	var id, scope string
	err := s.db.QueryRowContext(ctx, `SELECT u.id,u.username,u.role,u.locale,t.id,t.scope FROM api_tokens t JOIN users u ON u.id=t.user_id
		WHERE t.token_hash=?`, digest(secret)).Scan(&u.ID, &u.Username, &u.Role, &u.Locale, &id, &scope)
	if err == nil {
		now := store.Now()
		_, _ = s.db.ExecContext(ctx, "UPDATE api_tokens SET last_used_at=? WHERE id=? AND coalesce(last_used_at,0) < ?", now, id, now-60_000)
	}
	return &u, scope, err
}

// limiter slows down guessing. An address waits up to 15 minutes. A user name
// waits at most 30 seconds, so a stranger cannot lock the owner out.
type limiter struct {
	mu sync.Mutex
	m  map[string]*attempt
}

type attempt struct {
	n     int
	until time.Time
}

func (l *limiter) wait(keys []string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	var w time.Duration
	for _, k := range keys {
		if a := l.m[k]; a != nil {
			w = max(w, time.Until(a.until))
		}
	}
	return w
}

func (l *limiter) fail(keys []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil || len(l.m) > 10_000 {
		l.m = map[string]*attempt{}
	}
	for i, k := range keys {
		a := l.m[k]
		if a == nil || time.Since(a.until) > time.Hour && a.n > 0 && !a.until.IsZero() {
			a = &attempt{}
			l.m[k] = a
		}
		a.n++
		free, top := 5, 15*time.Minute
		if i == 1 {
			free, top = 10, 30*time.Second
		}
		if a.n >= free {
			a.until = time.Now().Add(min(time.Second<<min(a.n-free+1, 12), top))
		}
	}
}

func (l *limiter) reset(keys []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		delete(l.m, k)
	}
}
