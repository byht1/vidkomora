package auth

import (
	"context"
	"errors"
	"testing"

	"vidkomora/internal/store"
)

func service(t *testing.T) *Service {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSetupCode(t *testing.T) {
	s, ctx := service(t), context.Background()
	old := s.code
	for range 5 {
		if err := s.CheckCode("WRONG"); !errors.Is(err, ErrSetupCode) {
			t.Fatal(err)
		}
	}
	if s.code == old {
		t.Error("code must change after five errors")
	}
	if _, err := s.Setup(ctx, s.code, "admin", "short", "uk"); !errors.Is(err, ErrWeak) {
		t.Errorf("weak: %v", err)
	}
	c := s.code
	if _, err := s.Setup(ctx, c[:4]+"-"+c[4:8]+"-"+c[8:], "admin", "correct horse", "uk"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Setup(ctx, c, "evil", "correct horse", "uk"); !errors.Is(err, ErrSetupDone) {
		t.Errorf("second setup: %v", err)
	}
}

func TestLoginLimitAndSessions(t *testing.T) {
	s, ctx := service(t), context.Background()
	if _, err := s.Setup(ctx, s.code, "admin", "correct horse", "uk"); err != nil {
		t.Fatal(err)
	}
	u, tok, err := s.Login(ctx, "1.1.1.1", "Admin", "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Session(ctx, tok); err != nil || got.ID != u.ID {
		t.Errorf("session: %v", err)
	}
	for range 5 {
		if _, _, err = s.Login(ctx, "2.2.2.2", "admin", "bad"); !errors.Is(err, ErrCredentials) {
			t.Fatal(err)
		}
	}
	var le *LimitError
	if _, _, err = s.Login(ctx, "2.2.2.2", "admin", "correct horse"); !errors.As(err, &le) {
		t.Errorf("not limited: %v", err)
	}
	if _, _, err = s.Login(ctx, "3.3.3.3", "admin", "correct horse"); err != nil {
		t.Errorf("the owner is locked out: %v", err)
	}
	if err = s.SetPassword(ctx, "admin", "another horse"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Session(ctx, tok); err == nil {
		t.Error("old session survived a password change")
	}
}
