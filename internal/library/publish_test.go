package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func setup(t *testing.T) (*Store, func(string) string) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	src := t.TempDir()
	return s, func(body string) string {
		p := filepath.Join(src, "media.mkv")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
}

func TestPublishKeepsExistingFiles(t *testing.T) {
	s, file := setup(t)
	var claimed []string
	claim := func(r string) error { claimed = append(claimed, r); return nil }
	for i, want := range []string{"a/b.mkv", "a/b (2).mkv"} {
		rel, err := s.Publish(context.Background(), "1", file(string(rune('A'+i))), "a/b", ".mkv", claim)
		if err != nil || rel != want || claimed[i] != want {
			t.Fatalf("got %q %v", rel, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(s.Dir, "a", "b.mkv")); string(b) != "A" {
		t.Errorf("first file changed: %q", b)
	}
	for _, r := range claimed {
		if err := s.Remove(r); err != nil {
			t.Fatal(err)
		}
	}
	if e, _ := os.ReadDir(s.Dir); len(e) != 0 {
		t.Errorf("left behind: %v", e)
	}
}

func TestCopyAcrossFileSystemsIsAtomic(t *testing.T) {
	s, file := setup(t)
	if err := s.copyIn(context.Background(), file("X"), partial+"9.mkv"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.copyIn(ctx, file("X"), partial+"10.mkv"); !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
	again, err := Open(s.Dir) // a restart removes interrupted copies
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if e, _ := os.ReadDir(s.Dir); len(e) != 0 {
		t.Errorf("left behind: %v", e)
	}
}

func TestStoreRefusesToLeaveFolder(t *testing.T) {
	s, file := setup(t)
	if _, err := s.Publish(context.Background(), "1", file("X"), "../out", ".mkv", nil); err == nil {
		t.Error("publish outside the folder succeeded")
	}
	if _, err := s.Open("../../etc/passwd"); err == nil {
		t.Error("open outside the folder succeeded")
	}
	outside := t.TempDir()
	if os.Symlink(outside, filepath.Join(s.Dir, "link")) == nil {
		if _, err := s.Publish(context.Background(), "2", file("X"), "link/x", ".mkv", nil); err == nil {
			t.Error("publish through a symlink succeeded")
		}
	}
}
