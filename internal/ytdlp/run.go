package ytdlp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"vidkomora/internal/apperr"
	"vidkomora/internal/egress"
	"vidkomora/internal/media"
	"vidkomora/internal/proc"
)

const (
	progressTag = "VKP "
	stageTag    = "VKS "
	fileTag     = "VKF "
)

// Runner starts yt-dlp with a clean environment behind the egress proxy.
type Runner struct {
	Bin    func() string // active version
	Deno   string
	FFmpeg string // folder with ffmpeg and ffprobe
	Proxy  *egress.Proxy
}

// Progress is one update of a running download.
type Progress struct {
	Part       int     // 1 for the first stream, 2 for the second
	Downloaded int64   // bytes of this part
	Total      int64   // bytes of this part, 0 unknown
	Fraction   float64 // of this part, -1 unknown
	Speed      float64
	ETA        float64
	Stage      string // postprocessor name when set
}

// Result lists the files of a finished download.
type Result struct {
	File  string
	Subs  []string
	Cover string
}

func env(dir, proxy string) []string {
	// no_proxy is absent on purpose: ffmpeg would bypass the egress proxy.
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir, "XDG_CACHE_HOME=" + dir,
		"LANG=C.UTF-8", "PYTHONUTF8=1", "DENO_DIR=" + filepath.Join(dir, ".deno"), "DENO_NO_UPDATE_CHECK=1",
		"http_proxy=" + proxy, "https_proxy=" + proxy, "all_proxy=" + proxy,
		"HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy, "ALL_PROXY=" + proxy,
		"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + dir, "TMP=" + dir, // development on Windows
	}
}

// jar copies the cookie file, because yt-dlp writes to the file it is given.
func jar(src, dir string) (path string, cleanup func(), err error) {
	if src == "" {
		return "", func() {}, nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return "", nil, apperr.New("cookies_missing", "")
	}
	path = filepath.Join(dir, ".cookies")
	_ = os.Remove(path)
	if err = os.WriteFile(path, b, 0o600); err != nil {
		return "", nil, err
	}
	return path, func() { _ = os.Remove(path) }, nil
}

func (r *Runner) run(ctx context.Context, dir string, s *egress.Session, args []string, out io.Writer, line func(string)) error {
	var errs strings.Builder
	el := &proc.Lines{Fn: func(l string) {
		if line != nil {
			line(l)
		}
		if !strings.HasPrefix(l, progressTag) && errs.Len() < 64<<10 {
			errs.WriteString(l + "\n")
		}
	}}
	err := proc.Run(ctx, proc.Spec{Path: r.Bin(), Args: args, Env: env(dir, s.URL), Dir: dir, Stdout: out, Stderr: el})
	el.Flush()
	if err == nil || ctx.Err() != nil {
		return err
	}
	if _, statErr := os.Stat(r.Bin()); statErr != nil {
		return apperr.New("engine_missing", "")
	}
	e := apperr.Classify(errs.String())
	// Only a network-looking failure is explained by a refused destination.
	if s.Blocked() != "" && (e.Code == "network" || e.Code == "forbidden" || e.Code == "unknown") {
		return apperr.New("blocked_address", "")
	}
	if errs.Len() == 0 {
		return apperr.New("unknown", err.Error())
	}
	return e
}

// Analyze asks yt-dlp what the link offers. Nothing is downloaded.
func (r *Runner) Analyze(ctx context.Context, url string, playlist bool, cookies string) (*media.Analysis, error) {
	dir, err := os.MkdirTemp("", "vidkomora-analyze-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	c, cleanup, err := jar(cookies, dir)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	s := r.Proxy.Open()
	defer s.Close()
	out := &proc.Capped{Max: 128 << 20}
	if err = r.run(ctx, dir, s, r.analyzeArgs(url, playlist, s.URL, c), out, nil); err != nil {
		return nil, err
	}
	return media.ParseAnalysis(url, out.Bytes())
}

// Download fetches exactly the chosen formats into j.Dir. A second call with
// the same folder continues partial files.
func (r *Runner) Download(ctx context.Context, j Job, on func(Progress)) (*Result, error) {
	c, cleanup, err := jar(j.Cookies, j.Dir)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	s := r.Proxy.Open()
	defer s.Close()
	args, err := r.downloadArgs(j, s.URL, c)
	if err != nil {
		return nil, apperr.New("bad_request", err.Error())
	}
	res, tooLarge := &Result{}, false
	parts := map[string]int{}
	line := func(l string) {
		if p, ok := strings.CutPrefix(l, progressTag); ok {
			if u, ok := parseProgress(p, parts); ok {
				on(u)
			}
		} else if p, ok := strings.CutPrefix(l, stageTag); ok {
			name, status, _ := strings.Cut(p, " ")
			if status == "started" {
				on(Progress{Stage: name})
			}
		} else if p, ok := strings.CutPrefix(l, fileTag); ok {
			res.File = p
		} else if strings.Contains(l, "larger than max-filesize") {
			tooLarge = true
		}
	}
	ol := &proc.Lines{Fn: line}
	err = r.run(ctx, j.Dir, s, args, ol, line)
	ol.Flush()
	if tooLarge && ctx.Err() == nil {
		return nil, apperr.New("too_large", "")
	}
	if err != nil {
		return nil, err
	}
	if res.File == "" || filepath.Dir(res.File) != filepath.Clean(j.Dir) {
		return nil, apperr.New("bad_engine_output", "no output file reported")
	}
	res.Subs, _ = filepath.Glob(filepath.Join(j.Dir, "media.*.srt"))
	if _, err := os.Stat(filepath.Join(j.Dir, "cover.jpg")); err == nil {
		res.Cover = filepath.Join(j.Dir, "cover.jpg")
	}
	return res, nil
}

func parseProgress(s string, parts map[string]int) (Progress, bool) {
	var p struct {
		Status   string  `json:"status"`
		File     string  `json:"filename"`
		Done     float64 `json:"downloaded_bytes"`
		Total    float64 `json:"total_bytes"`
		Estimate float64 `json:"total_bytes_estimate"`
		Speed    float64 `json:"speed"`
		ETA      float64 `json:"eta"`
		Frag     float64 `json:"fragment_index"`
		Frags    float64 `json:"fragment_count"`
	}
	if json.Unmarshal([]byte(s), &p) != nil {
		return Progress{}, false
	}
	// Subtitles and covers report progress too; they are not the media.
	if ext := filepath.Ext(p.File); ext == ".vtt" || ext == ".srt" || ext == ".jpg" || ext == ".webp" || ext == ".png" {
		return Progress{}, false
	}
	if parts[p.File] == 0 {
		parts[p.File] = len(parts) + 1
	}
	u := Progress{Part: parts[p.File], Downloaded: int64(p.Done), Total: int64(max(p.Total, p.Estimate)), Speed: p.Speed, ETA: p.ETA, Fraction: -1}
	switch {
	case p.Status == "finished":
		u.Fraction = 1
	case p.Total > 0:
		u.Fraction = p.Done / p.Total
	case p.Frags > 0:
		u.Fraction = p.Frag / p.Frags
	case p.Estimate > 0:
		u.Fraction = p.Done / p.Estimate
	}
	u.Fraction = min(u.Fraction, 1)
	return u, true
}
