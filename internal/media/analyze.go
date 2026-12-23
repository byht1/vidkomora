// Package media holds the decisions about streams: what a site offers, what a
// device can play, whether a copy is enough, and what the result really is.
package media

import (
	"encoding/json"
	"math"
	"strings"

	"vidkomora/internal/apperr"
)

// Format is one stream offered by a site.
type Format struct {
	ID       string  `json:"id"`
	Ext      string  `json:"ext"`
	VCodec   string  `json:"vcodec"` // family such as h264; "" none; "unknown"
	ACodec   string  `json:"acodec"`
	Width    int     `json:"width,omitempty"`
	Height   int     `json:"height,omitempty"`
	FPS      float64 `json:"fps,omitempty"`
	HDR      string  `json:"hdr,omitempty"` // "", HDR10, HLG, DV
	Bitrate  float64 `json:"bitrate,omitempty"`
	Size     int64   `json:"size,omitempty"` // estimate, 0 unknown
	Language string  `json:"language,omitempty"`
	LangPref int     `json:"lang_pref,omitempty"`
}

// Entry is one element of a playlist.
type Entry struct {
	Index    int     `json:"index"`
	URL      string  `json:"url"`
	Title    string  `json:"title"`
	Duration float64 `json:"duration,omitempty"`
}

// Analysis is what the user sees before the download.
type Analysis struct {
	URL        string   `json:"url"`
	Kind       string   `json:"kind"` // video or playlist
	VideoID    string   `json:"video_id"`
	Title      string   `json:"title"`
	Uploader   string   `json:"uploader,omitempty"`
	Site       string   `json:"site,omitempty"`
	UploadDate string   `json:"upload_date,omitempty"`
	Duration   float64  `json:"duration,omitempty"`
	Thumbnail  string   `json:"-"` // remote URL, served through the app
	Subtitles  []string `json:"subtitles"`
	AutoSubs   bool     `json:"auto_subtitles"`
	Chapters   int      `json:"chapters"`
	Formats    []Format `json:"formats"` // worst first, in the order of yt-dlp
	Entries    []Entry  `json:"entries"`
	Truncated  bool     `json:"truncated,omitempty"`
}

// MaxEntries limits how much of a playlist is listed.
const MaxEntries = 1000

type rawFormat struct {
	FormatID     string   `json:"format_id"`
	Ext          string   `json:"ext"`
	VCodec       *string  `json:"vcodec"`
	ACodec       *string  `json:"acodec"`
	Width        *float64 `json:"width"`
	Height       *float64 `json:"height"`
	FPS          *float64 `json:"fps"`
	DynamicRange *string  `json:"dynamic_range"`
	TBR          *float64 `json:"tbr"`
	Filesize     *float64 `json:"filesize"`
	FilesizeApx  *float64 `json:"filesize_approx"`
	Protocol     string   `json:"protocol"`
	Language     *string  `json:"language"`
	LangPref     *float64 `json:"language_preference"`
	HasDRM       any      `json:"has_drm"`
}

type rawThumb struct {
	URL string `json:"url"`
}

type rawInfo struct {
	Type       string                     `json:"_type"`
	ID         string                     `json:"id"`
	Title      string                     `json:"title"`
	URL        string                     `json:"url"`
	WebpageURL string                     `json:"webpage_url"`
	Uploader   string                     `json:"uploader"`
	Channel    string                     `json:"channel"`
	Extractor  string                     `json:"extractor_key"`
	UploadDate string                     `json:"upload_date"`
	Duration   float64                    `json:"duration"`
	Thumbnail  string                     `json:"thumbnail"`
	Thumbnails []rawThumb                 `json:"thumbnails"`
	Subtitles  map[string]json.RawMessage `json:"subtitles"`
	AutoSubs   map[string]json.RawMessage `json:"automatic_captions"`
	Chapters   []json.RawMessage          `json:"chapters"`
	Formats    []rawFormat                `json:"formats"`
	Entries    []*rawInfo                 `json:"entries"`
	IsLive     bool                       `json:"is_live"`
	LiveStatus string                     `json:"live_status"`
}

// Protocols that yt-dlp and ffmpeg send through the egress proxy. Others, such
// as rtmp, would bypass it.
var protocols = map[string]bool{
	"http": true, "https": true, "m3u8": true, "m3u8_native": true, "http_dash_segments": true, "ism": true, "f4m": true,
}

var audioExt = map[string]bool{"m4a": true, "weba": true, "mp3": true, "opus": true, "ogg": true, "oga": true, "aac": true, "flac": true, "wav": true}

func f(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// ParseAnalysis reads the output of `yt-dlp -J`.
func ParseAnalysis(url string, data []byte) (*Analysis, error) {
	var r rawInfo
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, apperr.New("bad_engine_output", err.Error())
	}
	a := &Analysis{URL: url, Kind: "video", VideoID: r.ID, Title: first(r.Title, r.ID, "video"),
		Uploader: first(r.Uploader, r.Channel), Site: r.Extractor, UploadDate: r.UploadDate, Duration: r.Duration,
		Thumbnail: r.Thumbnail, Chapters: len(r.Chapters), AutoSubs: len(r.AutoSubs) > 0,
		Subtitles: []string{}, Formats: []Format{}, Entries: []Entry{}}
	if a.Thumbnail == "" && len(r.Thumbnails) > 0 {
		a.Thumbnail = r.Thumbnails[len(r.Thumbnails)-1].URL
	}
	if r.Type == "playlist" || r.Type == "multi_video" {
		a.Kind = "playlist"
		for i, e := range r.Entries {
			if e == nil {
				continue
			}
			u := first(e.WebpageURL, e.URL)
			if u == "" {
				continue
			}
			a.Entries = append(a.Entries, Entry{Index: i + 1, URL: u, Title: first(e.Title, e.ID, u), Duration: e.Duration})
		}
		if len(a.Entries) == 0 {
			return nil, apperr.New("empty_playlist", "")
		}
		a.Truncated = len(r.Entries) >= MaxEntries
		return a, nil
	}
	if r.IsLive || r.LiveStatus == "is_live" {
		return nil, apperr.New("live_stream", "")
	}
	for l := range r.Subtitles {
		if l != "live_chat" {
			a.Subtitles = append(a.Subtitles, l)
		}
	}
	sortStrings(a.Subtitles)
	drm := false
	for _, x := range r.Formats {
		if x.HasDRM != nil && x.HasDRM != false {
			drm = true
			continue
		}
		if !protocols[x.Protocol] || x.FormatID == "" {
			continue
		}
		o := Format{ID: x.FormatID, Ext: x.Ext, VCodec: codec(x.VCodec), ACodec: codec(x.ACodec),
			Width: int(f(x.Width)), Height: int(f(x.Height)), FPS: f(x.FPS), Bitrate: f(x.TBR),
			Size: int64(first(f(x.Filesize), f(x.FilesizeApx))), LangPref: -1}
		if x.LangPref != nil { // yt-dlp uses -1 for "nothing is known" too
			o.LangPref = int(*x.LangPref)
		}
		if x.VCodec == nil && o.Height == 0 && audioExt[x.Ext] {
			o.VCodec = "" // a codec yt-dlp has no name for, not a hidden picture
		}
		if x.Language != nil {
			o.Language = *x.Language
		}
		if x.DynamicRange != nil {
			o.HDR = hdrName(*x.DynamicRange)
		}
		if o.VCodec == "" && o.ACodec == "" {
			continue // storyboards
		}
		if o.VCodec == "" {
			o.Width, o.Height, o.FPS = 0, 0, 0
		}
		if o.Size == 0 && o.Bitrate > 0 && r.Duration > 0 {
			o.Size = int64(o.Bitrate * 125 * r.Duration)
		}
		a.Formats = append(a.Formats, o)
	}
	if len(a.Formats) == 0 {
		if drm {
			return nil, apperr.New("drm", "")
		}
		return nil, apperr.New("no_formats", "")
	}
	return a, nil
}

func hdrName(s string) string {
	switch s = strings.ToUpper(s); {
	case s == "" || s == "SDR":
		return ""
	case strings.HasPrefix(s, "DV"):
		return "DV"
	case s == "HLG":
		return "HLG"
	default:
		return "HDR10"
	}
}

// codec maps a site's codec string to a family name.
func codec(p *string) string {
	if p == nil || *p == "" {
		return "unknown"
	}
	c := strings.ToLower(*p)
	if c == "none" {
		return ""
	}
	for _, m := range [][2]string{
		{"avc", "h264"}, {"h264", "h264"}, {"hev", "hevc"}, {"hvc", "hevc"}, {"h265", "hevc"}, {"dvh", "hevc"},
		{"vp9", "vp9"}, {"vp09", "vp9"}, {"vp8", "vp8"}, {"vp08", "vp8"}, {"av01", "av1"}, {"av1", "av1"},
		{"mp4a.40.34", "mp3"}, {"mp4a.6b", "mp3"}, {"mp4a.69", "mp3"}, {"mp4a", "aac"}, {"aac", "aac"},
		{"opus", "opus"}, {"vorbis", "vorbis"}, {"mp3", "mp3"}, {"ec-3", "eac3"}, {"eac3", "eac3"},
		{"ac-3", "ac3"}, {"ac3", "ac3"}, {"flac", "flac"}, {"alac", "alac"},
	} {
		if strings.HasPrefix(c, m[0]) {
			return m[1]
		}
	}
	name, _, _ := strings.Cut(c, ".")
	return name
}

var classes = []int{144, 240, 360, 480, 720, 1080, 1440, 2160, 4320}

// Class returns the resolution name people use ("1080" for 1920x800 or for a
// vertical 1080x1920 video), or 0 when the size is unknown.
func Class(w, h int) int {
	if h <= 0 {
		return 0
	}
	if w <= 0 {
		w = h
	}
	v := math.Max(float64(min(w, h)), float64(max(w, h))*9/16)
	for _, c := range classes {
		if math.Abs(v-float64(c)) <= float64(c)*0.05 {
			return c
		}
	}
	return int(v)
}

func first[T comparable](v ...T) T {
	var zero T
	for _, x := range v {
		if x != zero {
			return x
		}
	}
	return zero
}
