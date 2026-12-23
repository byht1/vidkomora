// Package faketools builds the fake yt-dlp, ffmpeg and ffprobe for tests.
package faketools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// Exe adds the platform suffix.
func Exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

var build = sync.OnceValues(func() (string, error) {
	_, file, _, _ := runtime.Caller(0)
	dir, err := os.MkdirTemp("", "vidkomora-faketools-")
	if err != nil {
		return "", err
	}
	first := filepath.Join(dir, Exe("yt-dlp"))
	c := exec.Command("go", "build", "-o", first, "./testdata/faketools")
	c.Dir = filepath.Join(filepath.Dir(file), "..", "..")
	if out, err := c.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w: %s", err, out)
	}
	b, err := os.ReadFile(first)
	if err != nil {
		return "", err
	}
	for _, n := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(dir, Exe(n)), b, 0o755); err != nil {
			return "", err
		}
	}
	return dir, nil
})

// Build compiles the fakes once per test program and returns their folder.
func Build(t testing.TB) string {
	t.Helper()
	dir, err := build()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
