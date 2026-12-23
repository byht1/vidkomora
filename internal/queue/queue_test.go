package queue

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vidkomora/internal/egress"
	"vidkomora/internal/faketools"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/library"
	"vidkomora/internal/media"
	"vidkomora/internal/proc"
	"vidkomora/internal/settings"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
)

func TestMain(m *testing.M) {
	proc.Grace = 300 * time.Millisecond
	os.Setenv("VIDKOMORA_MIN_FREE_SPACE_MB", "0")
	os.Exit(m.Run())
}

type world struct {
	t                  *testing.T
	tools, config, tmp string
	downloads          string
	db                 *store.DB
	m                  *Manager
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	w := &world{t: t, tools: faketools.Build(t), config: t.TempDir(), tmp: t.TempDir(), downloads: t.TempDir()}
	w.start(0)
	if _, err := w.db.Exec("INSERT INTO users VALUES(1,'a','x','admin','en',0)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.stop() })
	return w
}

func (w *world) start(stall time.Duration) {
	w.t.Helper()
	var err error
	must := func() {
		if err != nil {
			w.t.Fatal(err)
		}
	}
	w.db, err = store.Open(w.config)
	must()
	s, err := settings.Load(w.db)
	must()
	p, err := egress.NewProxy(&egress.Policy{})
	must()
	w.t.Cleanup(func() { p.Close() })
	lib, err := library.Open(w.downloads)
	must()
	w.m = &Manager{DB: w.db, Settings: s, Library: lib, Tmp: w.tmp, Config: w.config, Fetch: http.DefaultClient, Stall: stall,
		Engine: &ytdlp.Runner{Bin: func() string { return filepath.Join(w.tools, faketools.Exe("yt-dlp")) }, FFmpeg: w.tools, Proxy: p},
		Tools:  &ffmpeg.Tools{Dir: w.tools}}
	err = w.m.Start()
	must()
}

func (w *world) stop() {
	w.m.Stop()
	w.m.Library.Close()
	w.db.Close()
}

func (w *world) add(path string, change func(*Request)) string {
	w.t.Helper()
	r := Request{URL: "https://x.test/" + path, Profile: media.Builtin[2], Height: 2160}
	if change != nil {
		change(&r)
	}
	jobs, err := w.m.Add(1, []Request{r}, []Info{{Title: path}}, []string{""})
	if err != nil {
		w.t.Fatal(err)
	}
	return jobs[0].ID
}

func (w *world) wait(id string, ok func(*Job) bool) *Job {
	w.t.Helper()
	var j *Job
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		var err error
		if j, err = w.m.Get(1, id); err != nil {
			w.t.Fatal(err)
		}
		if ok(j) {
			return j
		}
	}
	w.t.Fatalf("timeout: %+v", j)
	return nil
}

func state(s string) func(*Job) bool { return func(j *Job) bool { return j.State == s } }

func (w *world) files() []string {
	var out []string
	filepath.Walk(w.downloads, func(p string, i os.FileInfo, _ error) error {
		if !i.IsDir() {
			r, _ := filepath.Rel(w.downloads, p)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	return out
}

func (w *world) noTemp(id string) {
	w.t.Helper()
	if _, err := os.Stat(w.m.dir(id)); err == nil {
		w.t.Error("temporary folder left behind")
	}
}

func TestDownloadToLibrary(t *testing.T) {
	w := newWorld(t)
	id := w.add("ok", func(r *Request) { r.Extras.Subtitles = ytdlp.Subtitles{Langs: []string{"uk"}, Mode: "file"} })
	w.wait(id, state(Completed))
	x, err := w.m.MediaByID(1, id)
	if err != nil || x.Actual.Height != 2160 || x.Missing || x.Path != "Автор/Тестове відео [2160p].mkv" {
		t.Fatalf("%+v %v", x, err)
	}
	if f := w.files(); len(f) != 2 || f[1] != "Автор/Тестове відео [2160p].uk.srt" {
		t.Errorf("files %q", f)
	}
	w.noTemp(id)
	for q, n := range map[string]int{"тест": 1, "ВІДЕО автор": 1, "нема": 0, `" OR *`: 0, "": 1} {
		if _, total, err := w.m.Search(1, q, 10, 0); err != nil || total != n {
			t.Errorf("search %q: %d %v", q, total, err)
		}
	}
	if _, err := w.m.MediaByID(2, id); err != ErrNotFound {
		t.Errorf("another user sees the file: %v", err)
	}
	if err := w.m.DeleteMedia(1, id, true); err != nil || len(w.files()) != 0 {
		t.Errorf("delete: %v %v", err, w.files())
	}
}

func TestQualityIsNeverLoweredSilently(t *testing.T) {
	w := newWorld(t)
	id := w.add("lower", nil) // the site delivers 720p instead of 2160p
	j := w.wait(id, state(NeedsDecision))
	if j.ErrorCode != "mismatch" || j.Mismatch[0] != "resolution" || len(w.files()) != 0 {
		t.Fatalf("%+v %v", j, w.files())
	}
	if err := w.m.Accept(1, id); err != nil {
		t.Fatal(err)
	}
	w.wait(id, state(Completed))
	if x, _ := w.m.MediaByID(1, id); len(x.Mismatch) != 1 || x.Actual.Class != 720 || !strings.Contains(x.Path, "[720p]") {
		t.Errorf("%+v", x)
	}
	id = w.add("gone", nil)
	if j = w.wait(id, state(NeedsDecision)); j.ErrorCode != "quality_gone" {
		t.Errorf("%+v", j)
	}
	id = w.add("ok", func(r *Request) { r.Height = 4320 })
	if j = w.wait(id, state(NeedsDecision)); j.ErrorCode != "quality_unavailable" {
		t.Errorf("%+v", j)
	}
}

func TestConversionNeedsPermission(t *testing.T) {
	w := newWorld(t)
	id := w.add("ok", func(r *Request) { r.Profile = media.Builtin[1] })
	if j := w.wait(id, state(NeedsDecision)); j.ErrorCode != "transcode_needed" {
		t.Fatalf("%+v", j)
	}
	id = w.add("ok", func(r *Request) { r.Profile, r.AllowTranscode = media.Builtin[1], true })
	w.wait(id, state(Completed))
	if x, _ := w.m.MediaByID(1, id); x.Actual.VCodec != "hevc" || x.Actual.Height != 2160 || x.Encoder != "cpu" {
		t.Errorf("%+v", x)
	}
}

func TestCancelRemovesEverything(t *testing.T) {
	w := newWorld(t)
	id := w.add("hang", nil)
	w.wait(id, func(j *Job) bool {
		_, err := os.Stat(filepath.Join(w.m.dir(id), "child.pid"))
		return err == nil && j.Progress != nil && j.Progress.Percent > 0
	})
	if err := w.m.Cancel(1, id); err != nil {
		t.Fatal(err)
	}
	if j, _ := w.m.Get(1, id); j.State != Canceled {
		t.Errorf("%+v", j)
	}
	w.noTemp(id)
	if len(w.files()) != 0 {
		t.Error("files published")
	}
}

func TestRestartContinues(t *testing.T) {
	w := newWorld(t)
	id := w.add("slow", nil)
	queued := []string{w.add("slow", nil), w.add("ok", nil)}
	w.wait(id, func(j *Job) bool { return j.Progress != nil && j.Progress.Percent > 5 })
	w.stop()
	if _, err := os.Stat(filepath.Join(w.tmp, "jobs", id, "media.f313.part")); err != nil {
		t.Fatalf("partial file is lost: %v", err)
	}
	w.start(0)
	w.wait(id, func(j *Job) bool {
		_, err := os.Stat(filepath.Join(w.m.dir(id), "resumed"))
		return err == nil && j.State == Running
	})
	if j := w.wait(queued[1], state(Completed)); j.Attempts != 1 {
		t.Errorf("%+v", j)
	}
	if j := w.wait(id, state(Completed)); j.Attempts != 2 {
		t.Errorf("attempts %d", j.Attempts)
	}
}

func TestCrashAfterPublishDoesNotDuplicate(t *testing.T) {
	w := newWorld(t)
	id := w.add("ok", nil)
	w.wait(id, state(Completed))
	// The state on disk if the process died before the final write.
	w.stop()
	db, _ := store.Open(w.config)
	db.Exec("DELETE FROM media")
	db.Exec("UPDATE jobs SET state='running'")
	db.Close()
	w.start(0)
	w.wait(id, state(Completed))
	if f := w.files(); len(f) != 1 {
		t.Errorf("duplicate download: %q", f)
	}
	if _, n, _ := w.m.Search(1, "", 10, 0); n != 1 {
		t.Errorf("library has %d entries", n)
	}
}

func TestStalledDownloadFails(t *testing.T) {
	w := newWorld(t)
	w.stop()
	w.start(600 * time.Millisecond)
	id := w.add("hang", nil)
	if j := w.wait(id, state(Failed)); j.ErrorCode != "stalled" {
		t.Errorf("%+v", j)
	}
}

func TestErrorsAndRetry(t *testing.T) {
	w := newWorld(t)
	id := w.add("login", nil)
	if j := w.wait(id, state(Failed)); j.ErrorCode != "login_required" {
		t.Errorf("%+v", j)
	}
	if err := w.m.Retry(1, id); err != nil {
		t.Fatal(err)
	}
	if j := w.wait(id, func(j *Job) bool { return j.State == Failed && j.Attempts == 2 }); j.ErrorCode == "" {
		t.Error("no code")
	}
	id = w.add("weird", nil)
	if j := w.wait(id, state(Failed)); j.ErrorCode != "unknown" || strings.Contains(j.ErrorDetail, "x.test") {
		t.Errorf("%+v", j)
	}
}

func TestParallelLimit(t *testing.T) {
	w := newWorld(t)
	for range 4 {
		w.add("slow", nil)
	}
	time.Sleep(700 * time.Millisecond)
	n := 0
	jobs, _ := w.m.List(1)
	for _, j := range jobs {
		if j.State == Running {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d jobs run, want 2", n)
	}
}
