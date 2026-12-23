package ytdlp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/egress"
	"vidkomora/internal/faketools"
	"vidkomora/internal/media"
	"vidkomora/internal/proc"
)

func runner(t *testing.T) *Runner {
	t.Helper()
	dir := faketools.Build(t)
	p, err := egress.NewProxy(&egress.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return &Runner{Bin: func() string { return filepath.Join(dir, faketools.Exe("yt-dlp")) }, FFmpeg: dir, Proxy: p}
}

func TestAnalyzeAndErrors(t *testing.T) {
	r := runner(t)
	a, err := r.Analyze(context.Background(), "https://x.test/ok", false, "")
	if err != nil || a.Title != "Тестове відео" || len(a.Formats) != 4 {
		t.Fatalf("%+v %v", a, err)
	}
	for path, want := range map[string]string{"login": "login_required", "drm": "drm", "private": "private", "weird": "unknown"} {
		_, err := r.Analyze(context.Background(), "https://x.test/"+path, false, "")
		if code, _ := apperr.CodeOf(err); code != want {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestDownload(t *testing.T) {
	r := runner(t)
	cookies := filepath.Join(t.TempDir(), "c.txt")
	os.WriteFile(cookies, []byte("# Netscape HTTP Cookie File\n"), 0o600)
	j := Job{URL: "https://x.test/ok", Dir: t.TempDir(), Cookies: cookies, Option: media.Option{VideoID: "313", AudioID: "251", Container: "mkv", Action: media.Copy}}
	var parts, stages int
	res, err := r.Download(context.Background(), j, func(p Progress) {
		parts = max(parts, p.Part)
		if p.Stage != "" {
			stages++
		}
	})
	if err != nil || filepath.Base(res.File) != "media.mkv" || parts != 2 || stages != 1 {
		t.Errorf("%+v parts=%d stages=%d %v", res, parts, stages, err)
	}
	if _, err := os.Stat(filepath.Join(j.Dir, ".cookies")); err == nil {
		t.Error("cookie copy left behind")
	}
	j.URL, j.Option.VideoID = "https://x.test/gone", "137"
	_, err = r.Download(context.Background(), j, func(Progress) {})
	if code, _ := apperr.CodeOf(err); code != "format_unavailable" {
		t.Errorf("%v", err)
	}
}

func TestHangingDownloadIsCancelled(t *testing.T) {
	proc.Grace = 300 * time.Millisecond
	r := runner(t)
	ctx, cancel := context.WithCancel(context.Background())
	j := Job{URL: "https://x.test/hang", Dir: t.TempDir(), Option: media.Option{AudioID: "251", Container: "opus"}}
	time.AfterFunc(700*time.Millisecond, cancel)
	start := time.Now()
	_, err := r.Download(ctx, j, func(Progress) {})
	if !errors.Is(err, context.Canceled) || time.Since(start) > 6*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
}
