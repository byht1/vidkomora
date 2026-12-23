// Package ffmpeg converts and inspects finished downloads. It only ever reads
// local files.
package ffmpeg

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"vidkomora/internal/apperr"
	"vidkomora/internal/media"
	"vidkomora/internal/proc"
)

// Tools locates ffmpeg and remembers which hardware encoders work.
type Tools struct {
	Dir      string      // folder with ffmpeg and ffprobe
	Hardware func() bool // user setting
	mu       sync.Mutex
	working  map[string]bool
	detected bool
}

func (t *Tools) bin(name string) string {
	if t.Dir == "" {
		return name
	}
	return filepath.Join(t.Dir, name)
}

func env() []string {
	e := []string{"LANG=C.UTF-8", "HOME=" + os.TempDir()}
	for _, k := range []string{"PATH", "LD_LIBRARY_PATH", "LIBVA_DRIVER_NAME", "NVIDIA_VISIBLE_DEVICES", "NVIDIA_DRIVER_CAPABILITIES", "SystemRoot"} {
		if v := os.Getenv(k); v != "" {
			e = append(e, k+"="+v)
		}
	}
	return e
}

// Probe reports what the file really contains.
func (t *Tools) Probe(ctx context.Context, path string) (*media.Probe, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, errs := &proc.Capped{Max: 8 << 20}, &tail{}
	if err := proc.Run(ctx, proc.Spec{Path: t.bin("ffprobe"), Args: media.ProbeArgs(path), Env: env(), Stdout: out, Stderr: errs}); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, apperr.New("probe_failed", errs.String())
	}
	return media.ParseProbe(out.Bytes())
}

// Families in order of preference.
var hardware = []string{"nvenc", "qsv", "vaapi"}

const vaapiDevice = "/dev/dri/renderD128"

// Encoders runs a tiny encode with every hardware encoder once. A listed
// encoder says nothing about a present device; a working one does.
func (t *Tools) Encoders(ctx context.Context) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.detected {
		t.working = map[string]bool{}
		var wg sync.WaitGroup
		var m sync.Mutex
		for _, hw := range hardware {
			wg.Go(func() { // one family at a time keeps the device free
				for _, c := range []string{"h264", "hevc", "av1"} {
					name := c + "_" + hw
					ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
					pre, enc := hwArgs(name)
					args := slices.Concat([]string{"-v", "error", "-nostdin"}, pre,
						[]string{"-f", "lavfi", "-i", "color=black:s=640x360:d=0.2:r=25"}, enc, []string{"-f", "null", "-"})
					if proc.Run(ctx, proc.Spec{Path: t.bin("ffmpeg"), Args: args, Env: env()}) == nil {
						m.Lock()
						t.working[name] = true
						m.Unlock()
					}
					cancel()
				}
			})
		}
		wg.Wait()
		t.detected = ctx.Err() == nil
	}
	var l []string
	for n := range t.working {
		l = append(l, n)
	}
	slices.Sort(l)
	return l
}

func hwArgs(name string) (pre, enc []string) {
	switch {
	case strings.HasSuffix(name, "_vaapi"):
		return []string{"-vaapi_device", vaapiDevice}, []string{"-vf", "format=nv12,hwupload", "-c:v", name, "-qp", "22"}
	case strings.HasSuffix(name, "_qsv"):
		return nil, []string{"-pix_fmt", "nv12", "-c:v", name, "-global_quality", "22"}
	default:
		return nil, []string{"-pix_fmt", "yuv420p", "-c:v", name, "-preset", "p5", "-rc", "vbr", "-cq", "22", "-b:v", "0"}
	}
}

func cpuArgs(codec string, keepHDR, toneMap bool, lim Limits) []string {
	n := strconv.Itoa(max(lim.Threads, 1))
	pix := []string{"-pix_fmt", "yuv420p"}
	if keepHDR {
		pix = []string{"-pix_fmt", "yuv420p10le"}
	}
	if toneMap {
		pix = []string{"-vf", "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p"}
	}
	switch codec {
	case "hevc":
		x265 := "log-level=error:pools=" + n
		if lim.Lean {
			x265 += ":frame-threads=1:rc-lookahead=10"
		}
		return append(pix, "-c:v", "libx265", "-preset", "medium", "-crf", "20", "-x265-params", x265)
	case "vp9":
		return append(pix, "-c:v", "libvpx-vp9", "-crf", "28", "-b:v", "0", "-row-mt", "1", "-deadline", "good", "-cpu-used", "2", "-threads", n)
	case "av1":
		return append(pix, "-c:v", "libsvtav1", "-preset", "7", "-crf", "28", "-svtav1-params", "lp="+n)
	default:
		pix = append(pix, "-c:v", "libx264", "-preset", "medium", "-crf", "18", "-threads", n)
		if lim.Lean {
			pix = append(pix, "-rc-lookahead", "10")
		}
		return pix
	}
}

// Job is one conversion. The picture size never changes.
type Job struct {
	In, Out  string
	Cover    string
	Option   media.Option
	Duration float64
	// SourceHDR is the HDR kind of the input, "" for SDR.
	SourceHDR string
}

// Args builds the command. hw is an encoder name, or "" for the CPU.
func Args(j Job, hw string, lim Limits) []string {
	o := j.Option
	a := []string{"-hide_banner", "-nostdin", "-y", "-v", "error", "-progress", "pipe:1", "-nostats", "-protocol_whitelist", "file"}
	var enc []string
	if o.Action == media.VideoTranscode {
		if hw != "" {
			var pre []string
			pre, enc = hwArgs(hw)
			a = append(a, pre...)
		} else {
			enc = cpuArgs(o.OutV, j.SourceHDR != "" && o.HDR != "", j.SourceHDR != "" && o.HDR == "", lim)
		}
		if o.OutV == "hevc" && o.Container == "mp4" {
			enc = append(enc, "-tag:v", "hvc1") // Apple players need this tag
		}
	} else {
		enc = []string{"-c:v", "copy"}
	}
	n := strconv.Itoa(max(lim.Threads, 1))
	a = append(a, "-filter_threads", n, "-threads", n, "-i", j.In)
	cover := j.Cover != "" && o.Container == "mp4"
	if cover {
		a = append(a, "-i", j.Cover)
	}
	a = append(a, "-map", "0:V:0", "-map", "0:a:0?", "-map", "0:s?", "-map_metadata", "0", "-map_chapters", "0")
	a = append(a, enc...)
	switch {
	case o.OutA == o.SourceA:
		a = append(a, "-c:a", "copy")
	case o.OutA == "opus":
		a = append(a, "-c:a", "libopus", "-b:a", "160k")
	default:
		a = append(a, "-c:a", "aac", "-b:a", "256k")
	}
	a = append(a, "-c:s", map[string]string{"mp4": "mov_text", "webm": "webvtt", "mkv": "copy"}[o.Container])
	if cover {
		// The filter chain of the main picture must not touch the cover.
		a = append(a, "-map", "1:v:0", "-c:v:1", "copy", "-disposition:v:1", "attached_pic")
	} else if j.Cover != "" && o.Container == "mkv" {
		a = append(a, "-attach", j.Cover, "-metadata:s:t:0", "mimetype=image/jpeg", "-metadata:s:t:0", "filename=cover.jpg")
	}
	if o.Container == "mp4" {
		a = append(a, "-movflags", "+faststart")
	}
	if cover {
		for i, x := range a {
			if x == "-vf" {
				a[i] = "-filter:v:0"
			}
			if x == "-c:v" {
				a[i] = "-c:v:0"
			}
		}
	}
	return append(a, "file:"+j.Out)
}

// Transcode runs the conversion. A hardware failure falls back to the CPU: the
// result is the same kind of file, only slower.
func (t *Tools) Transcode(ctx context.Context, j Job, on func(fraction, speed float64)) (encoder string, err error) {
	hw := ""
	if j.Option.Action == media.VideoTranscode && j.SourceHDR == "" && (t.Hardware == nil || t.Hardware()) {
		have := t.Encoders(ctx)
		for _, f := range hardware {
			if n := j.Option.OutV + "_" + f; slices.Contains(have, n) {
				hw = n
				break
			}
		}
	}
	if err = t.transcode(ctx, j, hw, on); err != nil && hw != "" && ctx.Err() == nil {
		hw = ""
		err = t.transcode(ctx, j, hw, on)
	}
	return first(hw, "cpu"), err
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (t *Tools) transcode(ctx context.Context, j Job, hw string, on func(fraction, speed float64)) error {
	var pos, speed float64
	out := &proc.Lines{Fn: func(l string) {
		k, v, _ := strings.Cut(l, "=")
		switch k {
		case "out_time_us":
			n, _ := strconv.ParseFloat(v, 64)
			pos = n / 1e6
		case "speed":
			speed, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "x"), 64)
		case "progress":
			if j.Duration > 0 {
				on(min(pos/j.Duration, 1), speed)
			}
		}
	}}
	errs := &tail{}
	err := proc.Run(ctx, proc.Spec{Path: t.bin("ffmpeg"), Args: Args(j, hw, currentLimits()), Env: env(), Stdout: out, Stderr: errs})
	if err != nil && ctx.Err() == nil {
		if strings.Contains(err.Error(), "signal: killed") { // nobody else sends it
			return apperr.New("out_of_memory", "")
		}
		e := apperr.Classify(errs.String())
		if e.Code != "disk_full" && e.Code != "file_permission" {
			e.Code = "transcode_failed"
		}
		return e
	}
	return err
}

// Version returns the first words of `ffmpeg -version`.
func (t *Tools) Version(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out := &proc.Capped{Max: 1 << 20}
	if err := proc.Run(ctx, proc.Spec{Path: t.bin("ffmpeg"), Args: []string{"-version"}, Env: env(), Stdout: out}); err != nil {
		return fmt.Sprint("unavailable: ", apperr.Redact(err.Error()))
	}
	w := strings.Fields(out.String())
	if len(w) < 3 {
		return "unknown"
	}
	return w[2]
}

// tail keeps the end of an output stream.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 8192 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}
func (t *tail) String() string { return strings.ToValidUTF8(string(t.b), "") }
