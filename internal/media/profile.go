package media

import (
	"fmt"
	"regexp"
	"slices"
)

// ProfileSchema is the version of the shared JSON format.
const ProfileSchema = 1

// Profile says what a device plays. It holds no yt-dlp arguments, so a profile
// from a stranger cannot run anything.
type Profile struct {
	Schema         int      `json:"schema"`
	Slug           string   `json:"slug"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"` // video or audio
	Containers     []string `json:"containers,omitempty"`
	VideoCodecs    []string `json:"video_codecs,omitempty"`
	AudioCodecs    []string `json:"audio_codecs,omitempty"`
	MaxHeight      int      `json:"max_height,omitempty"`
	HDR            bool     `json:"hdr,omitempty"`
	TranscodeVideo string   `json:"transcode_video,omitempty"` // "" never offers it
	AudioFormat    string   `json:"audio_format,omitempty"`    // audio profiles
	Subtitles      string   `json:"subtitles,omitempty"`       // embed, file, none
}

var (
	allVideo = []string{"av1", "vp9", "hevc", "h264", "vp8"}
	allAudio = []string{"opus", "aac", "flac", "eac3", "ac3", "mp3", "vorbis", "alac"}
	canHoldV = map[string][]string{"mkv": allVideo, "mp4": {"h264", "hevc", "av1", "vp9"}, "webm": {"vp9", "av1", "vp8"}}
	canHoldA = map[string][]string{"mkv": allAudio, "mp4": {"aac", "mp3", "ac3", "eac3", "opus", "flac", "alac"}, "webm": {"opus", "vorbis"}}
	encoders = []string{"h264", "hevc", "vp9", "av1"}
	// AudioFormats are the audio-only targets and the codec inside.
	AudioFormats = map[string]string{"mp3": "mp3", "m4a": "aac", "opus": "opus", "flac": "flac"}
)

// Builtin profiles. The UI translates their names by slug.
var Builtin = []Profile{
	{Schema: 1, Slug: "tv", Name: "TV", Kind: "video", Containers: []string{"mp4", "mkv"}, VideoCodecs: []string{"hevc", "h264"},
		AudioCodecs: []string{"aac", "eac3", "ac3", "mp3"}, MaxHeight: 2160, HDR: true, TranscodeVideo: "hevc", Subtitles: "file"},
	{Schema: 1, Slug: "iphone", Name: "iPhone", Kind: "video", Containers: []string{"mp4"}, VideoCodecs: []string{"hevc", "h264"},
		AudioCodecs: []string{"aac"}, MaxHeight: 2160, HDR: true, TranscodeVideo: "hevc", Subtitles: "embed"},
	{Schema: 1, Slug: "archive", Name: "Archive", Kind: "video", Containers: []string{"mkv"}, VideoCodecs: allVideo,
		AudioCodecs: allAudio, HDR: true, Subtitles: "embed"},
	{Schema: 1, Slug: "audio", Name: "Audio only", Kind: "audio", AudioFormat: "m4a"},
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Validate checks a profile that came from a user or a file.
func (p *Profile) Validate() error {
	subset := func(name string, have, known []string) error {
		if len(have) == 0 {
			return fmt.Errorf("%s is empty", name)
		}
		for _, x := range have {
			if !slices.Contains(known, x) {
				return fmt.Errorf("%s: %q is not supported", name, x)
			}
		}
		return nil
	}
	switch {
	case p.Schema != ProfileSchema:
		return fmt.Errorf("schema must be %d", ProfileSchema)
	case !slugRe.MatchString(p.Slug):
		return fmt.Errorf("slug may use a-z, 0-9 and -")
	case p.Name == "" || len(p.Name) > 80:
		return fmt.Errorf("name must have 1 to 80 characters")
	case p.MaxHeight < 0 || p.MaxHeight > 8640:
		return fmt.Errorf("max_height is out of range")
	}
	if p.Kind == "audio" {
		if AudioFormats[p.AudioFormat] == "" {
			return fmt.Errorf("audio_format: %q is not supported", p.AudioFormat)
		}
		return nil
	}
	if p.Kind != "video" {
		return fmt.Errorf("kind must be video or audio")
	}
	if err := subset("containers", p.Containers, []string{"mp4", "mkv", "webm"}); err != nil {
		return err
	}
	if err := subset("video_codecs", p.VideoCodecs, allVideo); err != nil {
		return err
	}
	if err := subset("audio_codecs", p.AudioCodecs, allAudio); err != nil {
		return err
	}
	if p.TranscodeVideo != "" && !slices.Contains(encoders, p.TranscodeVideo) {
		return fmt.Errorf("transcode_video: %q is not supported", p.TranscodeVideo)
	}
	if !slices.Contains([]string{"", "embed", "file", "none"}, p.Subtitles) {
		return fmt.Errorf("subtitles must be embed, file or none")
	}
	return nil
}
