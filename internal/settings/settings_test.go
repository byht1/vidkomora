package settings

import (
	"errors"
	"testing"

	"vidkomora/internal/store"
)

func TestPrecedence(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, _ := Load(db)
	if s.Int("max_downloads") != 2 {
		t.Error("default")
	}
	if err = s.Update(map[string]any{"max_downloads": float64(5), "allowed_private_hosts": []any{"nas.local", "10.0.0.0/8"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Update(map[string]any{"max_downloads": float64(1), "max_transcodes": float64(99)}); err == nil || s.Int("max_downloads") != 5 {
		t.Error("a partly wrong update was applied")
	}
	t.Setenv("VIDKOMORA_MAX_DOWNLOADS", "7")
	if s, err = Load(db); err != nil || s.Int("max_downloads") != 7 || len(s.List("allowed_private_hosts")) != 2 {
		t.Errorf("env must win: %v", err)
	}
	if err = s.Update(map[string]any{"max_downloads": 1}); !errors.Is(err, ErrLocked) {
		t.Errorf("locked: %v", err)
	}
	t.Setenv("VIDKOMORA_MAX_DOWNLOADS", "many")
	if _, err = Load(db); err == nil {
		t.Error("bad environment value accepted")
	}
}
