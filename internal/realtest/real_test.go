//go:build real

// Package realtest checks the engine against the real yt-dlp, ffmpeg and Deno.
// It needs no internet: a local server offers generated videos.
package realtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/egress"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/media"
	"vidkomora/internal/ytdlp"
)

func sh(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command(args[0], args[1:]...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
}

func site(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	dir := t.TempDir()
	for _, v := range [][3]string{{"2160", "3840x2160", "libx265"}, {"1080", "1920x1080", "libx264"}} {
		os.Mkdir(filepath.Join(dir, v[0]), 0o755)
		sh(t, dir, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s="+v[1]+":r=30:d=2", "-f", "lavfi", "-i", "sine=d=2",
			"-c:v", v[2], "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "hls", "-hls_segment_type", "fmp4",
			"-hls_playlist_type", "vod", "-hls_time", "1", v[0]+"/v.m3u8")
	}
	os.WriteFile(filepath.Join(dir, "master.m3u8"), []byte(`#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=9000000,RESOLUTION=3840x2160,FRAME-RATE=30,CODECS="hvc1.1.6.L153.B0,mp4a.40.2"
2160/v.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1920x1080,FRAME-RATE=30,CODECS="avc1.640028,mp4a.40.2"
1080/v.m3u8
`), 0o644)
	var hits atomic.Int64
	fs := http.FileServer(http.Dir(dir))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jump" {
			http.Redirect(w, r, "http://[::1]:9/x.mp4", http.StatusFound)
			return
		}
		hits.Add(1)
		fs.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s, &hits
}

func tools(t *testing.T, allow ...string) (*ytdlp.Runner, *ffmpeg.Tools) {
	p, err := egress.NewProxy(&egress.Policy{AllowedHosts: func() []string { return allow }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return &ytdlp.Runner{Bin: func() string { return "/opt/yt-dlp/yt-dlp" }, Deno: "/usr/local/bin/deno", FFmpeg: "/usr/bin", Proxy: p},
		&ffmpeg.Tools{Dir: "/usr/bin"}
}

func TestChosen2160IsReally2160(t *testing.T) {
	s, _ := site(t)
	yd, ff := tools(t, "127.0.0.1")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	a, err := yd.Analyze(ctx, s.URL+"/master.m3u8", false, "")
	if err != nil {
		t.Fatal(err)
	}
	extras := ytdlp.Extras{Metadata: true, Chapters: true, Thumbnail: true, Subtitles: ytdlp.Subtitles{Langs: []string{"en"}, Mode: "embed"}}
	run := func(p media.Profile, container, action string, class int) {
		t.Helper()
		opts, err := media.Options(a, p, container)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range opts {
			if o.Class != class || o.Action != action {
				continue
			}
			dir := t.TempDir()
			seen := 0
			res, err := yd.Download(ctx, ytdlp.Job{URL: a.URL, Dir: dir, Option: o, Extras: extras}, func(ytdlp.Progress) { seen++ })
			if err != nil {
				t.Fatalf("%+v: %v", o, err)
			}
			if seen == 0 {
				t.Error("no progress reported")
			}
			file := res.File
			if o.Action != media.Copy && o.VideoID != "" {
				file = filepath.Join(dir, "final."+o.Container)
				cover := filepath.Join(dir, "cover.jpg")
				sh(t, dir, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=red:s=320x180:d=0.1", "-frames:v", "1", cover)
				if _, err := ff.Transcode(ctx, ffmpeg.Job{In: res.File, Out: file, Cover: cover, Option: o, Duration: 2}, func(float64, float64) {}); err != nil {
					t.Fatalf("%+v: %v", o, err)
				}
			}
			p, err := ff.Probe(ctx, file)
			if err != nil {
				t.Fatal(err)
			}
			if m := media.Mismatch(&o, p); len(m) != 0 {
				t.Errorf("mismatch %v\nwant %+v\ngot  %+v", m, o, p)
			}
			t.Logf("%s → %s %dx%d %s %s fps=%v", o.Action, p.Container, p.Width, p.Height, p.VCodec, p.ACodec, p.FPS)
			return
		}
		t.Errorf("no option %d/%s in %+v", class, action, opts)
	}
	run(media.Builtin[0], "", media.Copy, 2160) // HEVC into mp4
	run(media.Builtin[2], "", media.Copy, 2160) // mkv
	run(media.Builtin[3], "m4a", media.Copy, 0) // sound only
	run(media.Builtin[3], "mp3", media.AudioTranscode, 0)
	h264 := media.Builtin[0]
	h264.VideoCodecs, h264.TranscodeVideo = []string{"vp9"}, "h264"
	run(h264, "mp4", media.VideoTranscode, 1080)
	run(h264, "mkv", media.VideoTranscode, 1080)
	run(h264, "webm", media.VideoTranscode, 1080)
}

func TestPrivateAddressIsUnreachable(t *testing.T) {
	s, hits := site(t)
	yd, _ := tools(t) // nothing private is allowed
	_, err := yd.Analyze(context.Background(), s.URL+"/master.m3u8", false, "")
	if code, _ := apperr.CodeOf(err); code != "blocked_address" || hits.Load() != 0 {
		t.Errorf("err=%v hits=%d", err, hits.Load())
	}
	yd, _ = tools(t, "127.0.0.1") // the first hop is allowed, the redirect target is not
	_, err = yd.Analyze(context.Background(), s.URL+"/jump", false, "")
	if code, _ := apperr.CodeOf(err); code != "blocked_address" {
		t.Errorf("redirect: %v", err)
	}
}

func TestEngineAcceptsProxyForPublicHTTPSOnly(t *testing.T) {
	yd, _ := tools(t)
	for _, u := range []string{"http://localhost/", "http://169.254.169.254/latest/meta-data/", "http://[::ffff:127.0.0.1]/"} {
		_, err := yd.Analyze(context.Background(), u, false, "")
		if code, _ := apperr.CodeOf(err); code != "blocked_address" {
			t.Errorf("%s: %v", u, err)
		}
	}
}
