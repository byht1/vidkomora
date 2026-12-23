// Package diag reports the health of the installation and makes backups.
package diag

import (
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/engine"
	"vidkomora/internal/ffmpeg"
	"vidkomora/internal/library"
	"vidkomora/internal/settings"
	"vidkomora/internal/store"
)

// Service collects facts.
type Service struct {
	Version                string
	Config, Downloads, Tmp string
	DB                     *store.DB
	Settings               *settings.Settings
	Engine                 *engine.Manager
	Tools                  *ffmpeg.Tools
}

// Folder is the state of one volume.
type Folder struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
	Rename   bool   `json:"atomic_rename"`
	Free     int64  `json:"free_bytes"`
	Problem  string `json:"problem,omitempty"`
}

// Folders tests each volume by writing, syncing and renaming a file.
func (s *Service) Folders() []Folder {
	out := []Folder{}
	for _, v := range [][2]string{{"config", s.Config}, {"downloads", s.Downloads}, {"tmp", s.Tmp}} {
		f := Folder{Name: v[0], Path: v[1]}
		f.Free, _ = library.FreeBytes(v[1])
		if err := try(v[1], &f); err != nil {
			f.Problem = "file_permission"
			if e := apperr.Classify("ERROR: " + err.Error()); e.Code != "unknown" {
				f.Problem = e.Code
			}
		}
		out = append(out, f)
	}
	return out
}

func try(dir string, f *Folder) error {
	t, err := os.CreateTemp(dir, ".vidkomora-check-")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	_, err = t.WriteString("ok")
	if err = errors.Join(err, t.Sync(), t.Close()); err != nil {
		return err
	}
	f.Writable = true
	if err = os.Rename(t.Name(), t.Name()+".2"); err != nil {
		return err
	}
	f.Rename = true
	return os.Remove(t.Name() + ".2")
}

// Report is the diagnostics page.
type Report struct {
	Version   string         `json:"version"`
	Platform  string         `json:"platform"`
	CPUs      int            `json:"cpus"`
	Uptime    int            `json:"uptime_seconds"`
	Engine    engine.Status  `json:"engine"`
	FFmpeg    string         `json:"ffmpeg"`
	Encoders  []string       `json:"hardware_encoders"`
	Folders   []Folder       `json:"folders"`
	Jobs      map[string]int `json:"jobs"`
	Errors    map[string]int `json:"errors"`
	Overrides []string       `json:"changed_settings"`
}

var started = time.Now()

// Collect gathers the facts. It never reads titles, links, cookies or tokens.
func (s *Service) Collect(ctx context.Context) *Report {
	r := &Report{Version: s.Version, Platform: runtime.GOOS + "/" + runtime.GOARCH, CPUs: runtime.NumCPU(), Uptime: int(time.Since(started).Seconds()),
		Engine: s.Engine.Status(), FFmpeg: s.Tools.Version(ctx), Encoders: s.Tools.Encoders(ctx), Folders: s.Folders(), Overrides: []string{}}
	if r.Encoders == nil {
		r.Encoders = []string{}
	}
	r.Jobs = s.count(ctx, "SELECT state, count(*) FROM jobs GROUP BY 1")
	r.Errors = s.count(ctx, "SELECT data->>'error_code', count(*) FROM jobs WHERE data->>'error_code' IS NOT NULL GROUP BY 1")
	for _, i := range s.Settings.All() {
		if i.Source != "default" { // names only, values may be private
			r.Overrides = append(r.Overrides, i.Key+" ("+i.Source+")")
		}
	}
	return r
}

func (s *Service) count(ctx context.Context, q string) map[string]int {
	out := map[string]int{}
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if rows.Scan(&k, &n) == nil {
			out[k] = n
		}
	}
	return out
}

// Markdown formats the report for a GitHub issue.
func (r *Report) Markdown() string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	p("### VidKomora report\n")
	p("- Version: %s\n- Platform: %s, %d CPU\n- yt-dlp: %s (bundled %s, latest %s)\n- ffmpeg: %s", r.Version, r.Platform, r.CPUs, r.Engine.Current, r.Engine.Bundled, cmp.Or(r.Engine.Latest, "not checked"), r.FFmpeg)
	p("- Hardware encoders: %s\n- Changed settings: %s\n", list(r.Encoders), list(r.Overrides))
	p("| Folder | Writable | Rename | Free, GB | Problem |\n|---|---|---|---|---|")
	for _, f := range r.Folders {
		p("| %s | %v | %v | %.1f | %s |", f.Name, f.Writable, f.Rename, float64(f.Free)/1e9, f.Problem)
	}
	p("\nJobs: %s\nErrors: %s", counts(r.Jobs), counts(r.Errors))
	return b.String()
}

func list(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// Backup writes a zip with the database. Cookies and login sessions stay out.
func (s *Service) Backup(ctx context.Context, start func() http.ResponseWriter) error {
	dir, err := os.MkdirTemp(s.Config, ".backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, store.FileName)
	if err = s.DB.Copy(ctx, file); err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(start())
	w, err := z.Create(store.FileName)
	if err == nil {
		_, err = io.Copy(w, f)
	}
	return errors.Join(err, z.Close())
}

// Restore replaces the database in config with the one from a backup. The old
// one is kept. The application must be stopped.
func Restore(config, archive string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	in, err := z.Open(store.FileName)
	if err != nil {
		return errors.New("this is not a VidKomora backup")
	}
	defer in.Close()
	stage, err := os.MkdirTemp(config, ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	out, err := os.OpenFile(filepath.Join(stage, store.FileName), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	db, err := store.Open(stage) // proves the file works and migrates it
	if err != nil {
		return fmt.Errorf("the backup cannot be opened: %w", err)
	}
	if err = db.Close(); err != nil {
		return err
	}
	cur := filepath.Join(config, store.FileName)
	if _, err = os.Stat(cur); err == nil {
		old := cur + ".before-restore-" + time.Now().UTC().Format("20060102-150405")
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err = os.Rename(cur+suffix, old+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return os.Rename(filepath.Join(stage, store.FileName), cur)
}

func counts(m map[string]int) string {
	var l []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		l = append(l, fmt.Sprintf("%s %d", k, m[k]))
	}
	return cmp.Or(strings.Join(l, ", "), "none")
}
