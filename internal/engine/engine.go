// Package engine installs, checks and rolls back yt-dlp versions without a new
// container image.
package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"

	"vidkomora/internal/apperr"
	"vidkomora/internal/proc"
)

//go:embed yt-dlp.key
var signingKey []byte

// Manager owns the versions in Dir and the one shipped with the image.
type Manager struct {
	Dir     string // <config>/engine
	Bundled string // folder with yt-dlp and VERSION
	API     string // release information
	Files   string // release downloads
	Key     []byte
	Client  *http.Client

	mu     sync.Mutex // one installation at a time
	st     sync.RWMutex
	state  state
	latest string
	checkT time.Time
}

type state struct {
	Active string `json:"active"` // "" means the bundled version
	Pinned bool   `json:"pinned"` // set by a rollback
}

// Status is shown in the UI.
type Status struct {
	Current   string   `json:"current"`
	Bundled   string   `json:"bundled"`
	Installed []string `json:"installed"`
	Latest    string   `json:"latest,omitempty"`
	CheckedAt int64    `json:"checked_at,omitempty"`
	Update    bool     `json:"update_available"`
	Rollback  string   `json:"rollback_to,omitempty"`
}

var versionRe = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{2}(\.\d{1,6})?$`)

// New reads the saved choice. A newer bundled version, from a newer image,
// replaces an older installed one unless the user rolled back on purpose.
func New(dir, bundled string) *Manager {
	m := &Manager{Dir: dir, Bundled: bundled, Key: signingKey, Client: &http.Client{Timeout: 10 * time.Minute},
		API:   "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest",
		Files: "https://github.com/yt-dlp/yt-dlp/releases/download"}
	if b, err := os.ReadFile(m.stateFile()); err == nil {
		_ = json.Unmarshal(b, &m.state)
	}
	if a := m.state.Active; a != "" {
		_, err := os.Stat(filepath.Join(dir, a, "yt-dlp"))
		if !versionRe.MatchString(a) || err != nil || !m.state.Pinned && a < m.bundledVersion() {
			m.state = state{}
		}
	}
	return m
}

func (m *Manager) stateFile() string { return filepath.Join(m.Dir, "active.json") }

func (m *Manager) bundledVersion() string {
	b, _ := os.ReadFile(filepath.Join(m.Bundled, "VERSION"))
	return strings.TrimSpace(string(b))
}

// Bin returns the program to run now.
func (m *Manager) Bin() string {
	m.st.RLock()
	defer m.st.RUnlock()
	if m.state.Active != "" {
		return filepath.Join(m.Dir, m.state.Active, "yt-dlp")
	}
	return filepath.Join(m.Bundled, exe("yt-dlp"))
}

func exe(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

func (m *Manager) installed() []string {
	out := []string{}
	d, _ := os.ReadDir(m.Dir)
	for _, e := range d {
		if e.IsDir() && versionRe.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

// Status describes the versions.
func (m *Manager) Status() Status {
	m.st.RLock()
	defer m.st.RUnlock()
	s := Status{Bundled: m.bundledVersion(), Installed: m.installed(), Latest: m.latest}
	s.Current = s.Bundled
	if m.state.Active != "" {
		s.Current = m.state.Active
	}
	if !m.checkT.IsZero() {
		s.CheckedAt = m.checkT.UnixMilli()
	}
	s.Update = s.Latest > s.Current
	for _, v := range append(s.Installed, s.Bundled) {
		if v < s.Current && v > s.Rollback {
			s.Rollback = v
		}
	}
	return s
}

func (m *Manager) save(s state) error {
	b, _ := json.Marshal(s)
	tmp := m.stateFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.stateFile()); err != nil {
		return err
	}
	m.st.Lock()
	m.state = s
	m.st.Unlock()
	return nil
}

func (m *Manager) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vidkomora")
	res, err := m.Client.Do(req)
	if err != nil {
		return nil, apperr.New("engine_download", err.Error())
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, apperr.New("engine_download", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, apperr.New("engine_download", err.Error())
	}
	if int64(len(b)) > limit {
		return nil, apperr.New("engine_download", "file is too large")
	}
	return b, nil
}

// Check asks GitHub for the newest version. Nothing about this installation is
// sent.
func (m *Manager) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b, err := m.get(ctx, m.API, 4<<20)
	if err != nil {
		return err
	}
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err = json.Unmarshal(b, &r); err != nil || !versionRe.MatchString(r.Tag) {
		return apperr.New("engine_download", "unexpected release information")
	}
	m.st.Lock()
	m.latest, m.checkT = r.Tag, time.Now()
	m.st.Unlock()
	return nil
}

// Watch checks once a day while enabled returns true.
func (m *Manager) Watch(ctx context.Context, enabled func() bool) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if enabled() {
				if err := m.Check(ctx); err != nil {
					slog.Info("yt-dlp update check failed", "error", err)
				}
			}
			t.Reset(24 * time.Hour)
		}
	}
}

func asset() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "yt-dlp_linux", nil
	case "linux/arm64":
		return "yt-dlp_linux_aarch64", nil
	}
	return "", apperr.New("engine_platform", runtime.GOOS+"/"+runtime.GOARCH)
}

// Install downloads the newest version, checks signature and checksum, runs it
// once and only then switches to it.
func (m *Manager) Install(ctx context.Context) error {
	if !m.mu.TryLock() {
		return apperr.New("engine_busy", "")
	}
	defer m.mu.Unlock()
	if err := m.Check(ctx); err != nil {
		return err
	}
	v := m.Status().Latest
	name, err := asset()
	if err != nil {
		return err
	}
	base := m.Files + "/" + v + "/"
	sums, err := m.get(ctx, base+"SHA2-256SUMS", 1<<20)
	if err != nil {
		return err
	}
	sig, err := m.get(ctx, base+"SHA2-256SUMS.sig", 1<<20)
	if err != nil {
		return err
	}
	if err = verify(m.Key, sums, sig); err != nil {
		return apperr.New("engine_signature", err.Error())
	}
	data, err := m.get(ctx, base+name+".zip", 300<<20)
	if err != nil {
		return err
	}
	h := sha256.Sum256(data)
	if !listed(sums, hex.EncodeToString(h[:]), name+".zip") {
		return apperr.New("engine_checksum", "")
	}
	if err = os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(m.Dir, "tmp-")
	if err != nil {
		return apperr.Classify("ERROR: " + err.Error())
	}
	defer os.RemoveAll(tmp)
	if err = unzip(data, tmp); err != nil {
		return apperr.New("engine_unpack", err.Error())
	}
	bin := filepath.Join(tmp, "yt-dlp")
	if err = os.Rename(filepath.Join(tmp, name), bin); err != nil {
		return apperr.New("engine_unpack", err.Error())
	}
	if got, err := version(ctx, bin); err != nil || got != v {
		return apperr.New("engine_broken", fmt.Sprintf("version %q, error %v", got, err))
	}
	if err = os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(m.Dir, v)
	if m.Status().Current != v {
		_ = os.RemoveAll(dst)
	}
	if err = os.Rename(tmp, dst); err != nil {
		return err
	}
	prev := m.Status().Current
	if err = m.save(state{Active: v}); err != nil {
		return err
	}
	for _, o := range m.installed() { // keep the previous one for a rollback
		if o != v && o != prev {
			_ = os.RemoveAll(filepath.Join(m.Dir, o))
		}
	}
	slog.Info("yt-dlp updated", "version", v, "previous", prev)
	return nil
}

// Rollback returns to the previous version and stays there.
func (m *Manager) Rollback(ctx context.Context) error {
	if !m.mu.TryLock() {
		return apperr.New("engine_busy", "")
	}
	defer m.mu.Unlock()
	s := m.Status()
	if s.Rollback == "" {
		return apperr.New("engine_no_rollback", "")
	}
	next := state{Active: s.Rollback, Pinned: true}
	if !slices.Contains(s.Installed, s.Rollback) {
		next = state{Pinned: true} // the bundled one
	}
	return m.save(next)
}

func version(ctx context.Context, bin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out := &proc.Capped{Max: 4096}
	err := proc.Run(ctx, proc.Spec{Path: bin, Args: []string{"--ignore-config", "--version"}, Env: []string{"PATH=" + os.Getenv("PATH"), "HOME=/tmp"}, Stdout: out})
	return strings.TrimSpace(out.String()), err
}

func verify(key, data, sig []byte) error {
	ring, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(key))
	if err != nil {
		return err
	}
	_, err = openpgp.CheckDetachedSignature(ring, bytes.NewReader(data), bytes.NewReader(sig), nil)
	return err
}

func listed(sums []byte, hash, name string) bool {
	for l := range strings.Lines(string(sums)) {
		if f := strings.Fields(l); len(f) == 2 && f[0] == hash && strings.TrimPrefix(f[1], "*") == name {
			return true
		}
	}
	return false
}

func unzip(data []byte, dir string) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir) // names from the archive cannot leave dir
	if err != nil {
		return err
	}
	defer root.Close()
	var total int64
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			if err = root.MkdirAll(strings.TrimSuffix(f.Name, "/"), 0o755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return errors.New("unexpected entry " + f.Name)
		}
		if err = root.MkdirAll(filepath.Dir(f.Name), 0o755); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := root.OpenFile(f.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			in.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(in, 1<<30))
		in.Close()
		if err = errors.Join(err, out.Close()); err != nil {
			return err
		}
		if total += n; total > 1<<30 {
			return errors.New("archive is too large")
		}
	}
	return nil
}
