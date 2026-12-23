package media

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// What happens to the streams.
const (
	Copy           = "copy"            // streams stay bit for bit
	AudioTranscode = "audio_transcode" // picture stays, sound is re-encoded
	VideoTranscode = "video_transcode"
)

// Option is one choice shown to the user. The worker runs the same Option, so
// what is shown and what is done cannot differ.
type Option struct {
	ID         string   `json:"id"`
	Class      int      `json:"class"` // 2160, 1080 …; 0 for audio or unknown
	Width      int      `json:"width,omitempty"`
	Height     int      `json:"height,omitempty"`
	FPS        float64  `json:"fps,omitempty"`
	HDR        string   `json:"hdr,omitempty"`
	VideoID    string   `json:"video_format,omitempty"`
	AudioID    string   `json:"audio_format,omitempty"`
	SourceV    string   `json:"source_vcodec,omitempty"`
	SourceA    string   `json:"source_acodec,omitempty"`
	OutV       string   `json:"vcodec,omitempty"`
	OutA       string   `json:"acodec,omitempty"`
	Container  string   `json:"container"`
	Action     string   `json:"action"`
	Compatible bool     `json:"compatible"`
	Warnings   []string `json:"warnings"`
	Size       int64    `json:"size,omitempty"` // download estimate
}

// NeedsConfirm reports whether the user has to agree first.
func (o *Option) NeedsConfirm() bool { return o.Action != Copy }

// Selector is the exact yt-dlp format selector. It has no fallback.
func (o *Option) Selector() string {
	return strings.Trim(o.VideoID+"+"+o.AudioID, "+")
}

func (o *Option) finish() Option {
	if o.Warnings == nil {
		o.Warnings = []string{}
	}
	o.ID = fmt.Sprintf("%s:%s:%s:%s", o.Selector(), o.Container, o.OutV, o.OutA)
	return *o
}

func intersect(want, have []string) []string {
	var out []string
	for _, w := range want {
		if slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}

func rank(list []string, x string) int {
	if i := slices.Index(list, x); i >= 0 {
		return i
	}
	return len(list)
}

// Options lists the real choices for an analysis and a profile. An empty
// container means the profile decides.
func Options(a *Analysis, p Profile, container string) ([]Option, error) {
	if p.Kind == "audio" {
		return audioOptions(a, first(container, p.AudioFormat))
	}
	if container != "" && canHoldV[container] == nil {
		return nil, fmt.Errorf("container %q is not supported", container)
	}
	type key struct {
		class int
		hdr   string
	}
	groups := map[key][]Format{}
	for _, x := range a.Formats {
		if x.VCodec != "" {
			k := key{Class(x.Width, x.Height), x.HDR}
			groups[k] = append(groups[k], x)
		}
	}
	out := []Option{}
	for k, g := range groups {
		out = append(out, groupOptions(a, p, container, k.class, g)...)
	}
	slices.SortStableFunc(out, func(x, y Option) int {
		return cmp.Or(cmp.Compare(y.Class, x.Class), cmp.Compare(y.HDR, x.HDR), cmp.Compare(btoi(y.Compatible), btoi(x.Compatible)),
			cmp.Compare(x.Action, y.Action), cmp.Compare(x.ID, y.ID))
	})
	return out, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// bestFirst reverses the order of yt-dlp. That order knows more than a bitrate:
// HLS lists peak values, and "DRC" sound has a changed volume.
func bestFirst(g []Format) []Format {
	g = slices.Clone(g)
	slices.Reverse(g)
	return g
}

// best picks by codec order, then frame rate, then the order of yt-dlp.
func best(g []Format, order []string) Format {
	return slices.MinFunc(bestFirst(g), func(x, y Format) int {
		return cmp.Or(cmp.Compare(rank(order, x.VCodec), rank(order, y.VCodec)), cmp.Compare(y.FPS, x.FPS),
			cmp.Compare(btoi(x.ACodec != ""), btoi(y.ACodec != "")))
	})
}

func groupOptions(a *Analysis, p Profile, container string, class int, g []Format) []Option {
	topFPS := slices.MaxFunc(g, func(x, y Format) int { return cmp.Compare(x.FPS, y.FPS) }).FPS
	build := func(v Format, c string, okA []string) Option {
		o := Option{Class: class, Width: v.Width, Height: v.Height, FPS: v.FPS, HDR: v.HDR, VideoID: v.ID,
			SourceV: v.VCodec, OutV: v.VCodec, Container: c, Action: Copy, Size: v.Size}
		if v.FPS > 0 && v.FPS < topFPS*0.9 {
			o.Warnings = append(o.Warnings, "lower_fps")
		}
		addAudio(&o, a, v, okA)
		return o
	}
	containers := p.Containers
	if container != "" {
		containers = []string{container}
	}
	limited := p.MaxHeight > 0 && class > p.MaxHeight
	hdrOK := p.HDR || g[0].HDR == ""

	if !limited && hdrOK {
		for _, c := range containers {
			okV := intersect(p.VideoCodecs, canHoldV[c])
			if container != "" && len(okV) == 0 {
				okV = canHoldV[c]
			}
			var fit []Format
			for _, x := range g {
				if slices.Contains(okV, x.VCodec) {
					fit = append(fit, x)
				}
			}
			if len(fit) == 0 {
				continue
			}
			okA := intersect(p.AudioCodecs, canHoldA[c])
			if len(okA) == 0 {
				okA = canHoldA[c]
			}
			o := build(best(fit, okV), c, okA)
			o.Compatible = true
			return []Option{o.finish()}
		}
	}

	// Nothing fits the profile. Offer the original as it is, and a conversion
	// when it can help. The user decides.
	v := best(g, allVideo)
	c := "mkv"
	for _, x := range containers {
		if slices.Contains(canHoldV[x], v.VCodec) {
			c = x
			break
		}
	}
	keep := build(v, c, canHoldA[c])
	switch {
	case v.VCodec == "unknown":
		keep.Warnings = append(keep.Warnings, "unknown_codec")
	case limited:
		keep.Warnings = append(keep.Warnings, "above_device_limit")
	case !hdrOK:
		keep.Warnings = append(keep.Warnings, "hdr_not_supported")
	default:
		keep.Warnings = append(keep.Warnings, "codec_not_in_profile")
	}
	if container != "" && c != container {
		keep.Warnings = append(keep.Warnings, "container_changed")
	}
	out := []Option{keep.finish()}

	if limited || v.VCodec == "unknown" || v.HDR == "DV" || p.TranscodeVideo == "" && container == "" {
		return out
	}
	c = containers[0]
	target := p.TranscodeVideo
	if !slices.Contains(canHoldV[c], target) {
		target = intersect([]string{"vp9", "h264"}, canHoldV[c])[0]
	}
	if !hdrOK {
		target = "h264"
		if c == "webm" {
			return out
		}
	}
	okA := intersect(p.AudioCodecs, canHoldA[c])
	if len(okA) == 0 {
		okA = canHoldA[c]
	}
	conv := build(v, c, okA)
	conv.OutV, conv.Action, conv.Compatible = target, VideoTranscode, true
	conv.Warnings = slices.DeleteFunc(conv.Warnings, func(w string) bool { return w == "audio_quality_loss" })
	conv.Warnings = append(conv.Warnings, "slow", "quality_loss")
	if v.HDR != "" && (target == "h264" || target == "vp9") {
		conv.HDR = ""
		conv.Warnings = append(conv.Warnings, "hdr_lost")
	} else if v.HDR != "" {
		conv.Warnings = append(conv.Warnings, "hdr_metadata")
	}
	return append(out, conv.finish())
}

// addAudio chooses the sound track for video v and sets the audio action.
func addAudio(o *Option, a *Analysis, v Format, ok []string) {
	src := v
	if v.ACodec == "" {
		tracks := audioTracks(a)
		if len(tracks) == 0 {
			o.Warnings = append(o.Warnings, "no_audio")
			return
		}
		src = tracks[0]
		for _, t := range tracks {
			if t.LangPref == src.LangPref && slices.Contains(ok, t.ACodec) {
				src = t
				break
			}
		}
		o.AudioID = src.ID
		o.Size += src.Size
	}
	o.SourceA, o.OutA = src.ACodec, src.ACodec
	if src.ACodec != "unknown" && !slices.Contains(ok, src.ACodec) {
		o.OutA = intersect([]string{"aac", "opus"}, ok)[0]
		o.Action = AudioTranscode
		o.Warnings = append(o.Warnings, "audio_quality_loss")
	}
}

// audioTracks lists audio-only formats, best first, original language first.
func audioTracks(a *Analysis) []Format {
	var t []Format
	for _, x := range bestFirst(a.Formats) {
		if x.VCodec == "" && x.ACodec != "" {
			t = append(t, x)
		}
	}
	slices.SortStableFunc(t, func(x, y Format) int {
		return cmp.Or(cmp.Compare(btoi(x.ACodec == "unknown"), btoi(y.ACodec == "unknown")), cmp.Compare(y.LangPref, x.LangPref))
	})
	return t
}

func audioOptions(a *Analysis, format string) ([]Option, error) {
	want := AudioFormats[format]
	if want == "" {
		return nil, fmt.Errorf("audio format %q is not supported", format)
	}
	tracks := audioTracks(a)
	if len(tracks) == 0 { // take the sound out of a complete file
		for _, x := range bestFirst(a.Formats) {
			if x.ACodec != "" {
				tracks = append(tracks, x)
			}
		}
	}
	if len(tracks) == 0 {
		return []Option{}, nil
	}
	src := tracks[0]
	for _, t := range tracks {
		if t.LangPref == src.LangPref && t.ACodec == want {
			src = t
			break
		}
	}
	o := Option{AudioID: src.ID, SourceA: src.ACodec, OutA: want, Container: format, Action: Copy, Compatible: true, Size: src.Size}
	if src.ACodec != want {
		o.Action = AudioTranscode
		if want == "flac" {
			o.Warnings = append(o.Warnings, "flac_no_gain")
		} else {
			o.Warnings = append(o.Warnings, "audio_quality_loss")
		}
	}
	return []Option{o.finish()}, nil
}

// Pick chooses an option without a person: for playlists and API calls.
// height 0 means the best available. It never goes below height silently:
// lower is only allowed with allowLower.
func Pick(opts []Option, height int, allowLower, allowTranscode bool) (o Option, reason string) {
	if len(opts) == 0 {
		return o, "no_formats"
	}
	if opts[0].Class == 0 && opts[0].VideoID == "" { // audio
		if opts[0].NeedsConfirm() && !allowTranscode {
			return o, "transcode_needed"
		}
		return opts[0], ""
	}
	var usable []Option
	top := 0
	for _, x := range opts {
		if height == 0 || x.Class <= height {
			usable = append(usable, x)
			top = max(top, x.Class)
		}
	}
	if len(usable) == 0 || height > 0 && top < height && !allowLower {
		return o, "quality_unavailable"
	}
	reason = "not_compatible"
	for _, x := range usable {
		if x.Class != top {
			continue
		}
		if !x.Compatible {
			if x.OutV == "unknown" {
				return x, ""
			}
			continue
		}
		if x.NeedsConfirm() && !allowTranscode {
			reason = "transcode_needed"
			continue
		}
		return x, ""
	}
	return o, reason
}
