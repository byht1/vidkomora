// Package ytdlp runs yt-dlp. Option names were checked against the README of
// yt-dlp 2026.12.12.
package ytdlp

import (
	"errors"
	"regexp"
	"slices"
	"strconv"

	"vidkomora/internal/media"
)

// Subtitles selects subtitle tracks.
type Subtitles struct {
	Langs []string `json:"langs,omitempty"`
	Auto  bool     `json:"auto,omitempty"`
	Mode  string   `json:"mode,omitempty"` // embed, file, none
}

// Extras are the optional parts written into the file.
type Extras struct {
	Subtitles Subtitles `json:"subtitles"`
	Thumbnail bool      `json:"thumbnail"`
	Metadata  bool      `json:"metadata"`
	Chapters  bool      `json:"chapters"`
}

var (
	formatID = regexp.MustCompile(`^[^\s,/+\[\]()]{1,200}$`)
	langRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,34}$`)
	// Words with a meaning of their own in the selector language.
	keyword = regexp.MustCompile(`^(all|mergeall|b|w|best|worst|(b|w)(v|a|\*)?\*?|(best|worst)(video|audio)?\*?)(\.\d+)?$`)
)

// CheckLangs validates subtitle languages, because yt-dlp reads them as regular
// expressions.
func (s Subtitles) CheckLangs() error {
	if len(s.Langs) > 30 {
		return errors.New("too many subtitle languages")
	}
	for _, l := range s.Langs {
		if !langRe.MatchString(l) {
			return errors.New("bad subtitle language")
		}
	}
	if !slices.Contains([]string{"", "embed", "file", "none"}, s.Mode) {
		return errors.New("bad subtitle mode")
	}
	return nil
}

func (r *Runner) common(proxy, cookies string) []string {
	a := []string{
		"--ignore-config", "--no-plugin-dirs", "--no-exec", "--no-cookies-from-browser", "--no-remote-components",
		"--no-cache-dir", "--color", "no_color", "--proxy", proxy,
		"--socket-timeout", "30", "--retries", "5", "--fragment-retries", "10", "--extractor-retries", "2",
	}
	if r.Deno != "" {
		a = append(a, "--js-runtimes", "deno:"+r.Deno)
	}
	if cookies != "" {
		a = append(a, "--cookies", cookies)
	}
	return a
}

func (r *Runner) analyzeArgs(url string, playlist bool, proxy, cookies string) []string {
	a := append(r.common(proxy, cookies), "--dump-single-json", "--flat-playlist")
	if playlist {
		a = append(a, "--yes-playlist")
	} else {
		a = append(a, "--no-playlist")
	}
	return append(a, "--playlist-items", "1:"+strconv.Itoa(media.MaxEntries), "--", url)
}

// Job describes one download.
type Job struct {
	URL     string
	Dir     string // private working folder
	Option  media.Option
	Extras  Extras
	Cookies string // source file, copied for this run
	MaxSize int64
}

func (r *Runner) downloadArgs(j Job, proxy, cookies string) ([]string, error) {
	for _, id := range []string{j.Option.VideoID, j.Option.AudioID} {
		if id != "" && (!formatID.MatchString(id) || keyword.MatchString(id)) {
			return nil, errors.New("bad format id")
		}
	}
	if j.Option.Selector() == "" {
		return nil, errors.New("no format selected")
	}
	if err := j.Extras.Subtitles.CheckLangs(); err != nil {
		return nil, err
	}
	o := j.Option
	a := append(r.common(proxy, cookies),
		"--no-playlist", "--no-simulate", "--newline", "--progress", "--progress-delta", "0.5",
		"--progress-template", "download:"+progressTag+"%(progress)j",
		"--progress-template", "postprocess:"+stageTag+"%(progress.postprocessor)s %(progress.status)s",
		"--print", "after_move:"+fileTag+"%(filepath)s",
		"--paths", "home:"+j.Dir, "--output", "media.%(ext)s", "--output", "thumbnail:cover.%(ext)s",
		"--continue", "--no-mtime", "--abort-on-unavailable-fragments", "--format", o.Selector())
	if r.FFmpeg != "" {
		a = append(a, "--ffmpeg-location", r.FFmpeg)
	}
	if j.MaxSize > 0 {
		a = append(a, "--max-filesize", strconv.FormatInt(j.MaxSize, 10))
	}
	audioOnly := o.VideoID == ""
	ours := !audioOnly && o.Action != media.Copy // our own ffmpeg step follows
	container := o.Container
	switch {
	case audioOnly:
		a = append(a, "--extract-audio", "--audio-format", o.Container, "--audio-quality", "0")
	case ours:
		container = "mkv"
		fallthrough
	default:
		a = append(a, "--merge-output-format", container, "--remux-video", container)
	}
	if s := j.Extras.Subtitles; !audioOnly && len(s.Langs) > 0 && s.Mode != "none" {
		a = append(a, "--write-subs", "--sub-langs", join(s.Langs), "--sub-format", "vtt/srt/best")
		if s.Auto {
			a = append(a, "--write-auto-subs")
		}
		if s.Mode == "file" {
			a = append(a, "--convert-subs", "srt")
		} else {
			a = append(a, "--embed-subs")
		}
	}
	if j.Extras.Metadata {
		a = append(a, "--embed-metadata", "--no-embed-info-json")
	}
	if j.Extras.Chapters {
		a = append(a, "--embed-chapters")
	} else {
		a = append(a, "--no-embed-chapters")
	}
	if j.Extras.Thumbnail && container != "webm" {
		a = append(a, "--convert-thumbnails", "jpg")
		if ours {
			a = append(a, "--write-thumbnail")
		} else {
			a = append(a, "--embed-thumbnail")
		}
	}
	return append(a, "--", j.URL), nil
}

func join(l []string) string {
	s := ""
	for i, x := range l {
		if i > 0 {
			s += ","
		}
		s += x
	}
	return s
}
