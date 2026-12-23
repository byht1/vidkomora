package media

import (
	"slices"
	"testing"

	"vidkomora/internal/apperr"
)

// A shape close to what YouTube returns: 2160p only in VP9 and AV1.
const sample = `{"id":"x1","title":"T","duration":100,"extractor_key":"Youtube","subtitles":{"uk":[],"en":[],"live_chat":[]},"formats":[
{"format_id":"sb0","vcodec":"none","acodec":"none","protocol":"mhtml"},
{"format_id":"rt","vcodec":"avc1","acodec":"mp4a","width":1920,"height":1080,"protocol":"rtmp"},
{"format_id":"140","ext":"m4a","vcodec":"none","acodec":"mp4a.40.2","tbr":128,"protocol":"https","language":"en","language_preference":10},
{"format_id":"251","ext":"webm","vcodec":"none","acodec":"opus","tbr":140,"protocol":"https","language":"en","language_preference":10},
{"format_id":"251-de","ext":"webm","vcodec":"none","acodec":"opus","tbr":160,"protocol":"https","language":"de","language_preference":-1},
{"format_id":"137","ext":"mp4","vcodec":"avc1.640028","acodec":"none","width":1920,"height":1080,"fps":30,"tbr":4000,"protocol":"https"},
{"format_id":"303","ext":"webm","vcodec":"vp9","acodec":"none","width":1920,"height":1080,"fps":60,"tbr":3000,"protocol":"https"},
{"format_id":"313","ext":"webm","vcodec":"vp9","acodec":"none","width":3840,"height":2160,"fps":30,"tbr":12000,"protocol":"https"},
{"format_id":"337","ext":"webm","vcodec":"vp9.2","acodec":"none","width":3840,"height":2160,"fps":60,"dynamic_range":"HDR10","tbr":15000,"protocol":"https"}
]}`

func analysis(t *testing.T) *Analysis {
	t.Helper()
	a, err := ParseAnalysis("https://x/", []byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func find(t *testing.T, opts []Option, class int, hdr, action string) Option {
	t.Helper()
	for _, o := range opts {
		if o.Class == class && o.HDR == hdr && o.Action == action {
			return o
		}
	}
	t.Fatalf("no option %d %s %s in %+v", class, hdr, action, opts)
	return Option{}
}

func TestParseAnalysis(t *testing.T) {
	a := analysis(t)
	if len(a.Formats) != 7 {
		t.Errorf("%d formats; storyboard and rtmp must be dropped", len(a.Formats))
	}
	if !slices.Equal(a.Subtitles, []string{"en", "uk"}) {
		t.Errorf("subtitles %v", a.Subtitles)
	}
	_, err := ParseAnalysis("", []byte(`{"formats":[{"format_id":"1","vcodec":"avc1","has_drm":true,"protocol":"https"}]}`))
	if c, _ := apperr.CodeOf(err); c != "drm" {
		t.Errorf("drm: %v", err)
	}
	_, err = ParseAnalysis("", []byte(`{"is_live":true}`))
	if c, _ := apperr.CodeOf(err); c != "live_stream" {
		t.Errorf("live: %v", err)
	}
}

func TestClass(t *testing.T) {
	for _, c := range [][3]int{{3840, 2160, 2160}, {3840, 1600, 2160}, {1920, 800, 1080}, {1080, 1920, 1080}, {1440, 1080, 1080}, {640, 360, 360}, {0, 720, 720}, {0, 0, 0}} {
		if got := Class(c[0], c[1]); got != c[2] {
			t.Errorf("Class(%d,%d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
}

func TestTVOffersHonestChoice(t *testing.T) {
	opts, err := Options(analysis(t), Builtin[0], "")
	if err != nil {
		t.Fatal(err)
	}
	o := find(t, opts, 2160, "", Copy)
	if o.Compatible || o.Selector() != "313+251" || !slices.Contains(o.Warnings, "codec_not_in_profile") {
		t.Errorf("2160p copy: %+v", o)
	}
	o = find(t, opts, 2160, "", VideoTranscode)
	if o.OutV != "hevc" || o.OutA != "aac" || o.Height != 2160 || !o.NeedsConfirm() {
		t.Errorf("2160p conversion: %+v", o)
	}
	o = find(t, opts, 1080, "", Copy)
	if o.Selector() != "137+140" || !o.Compatible || !slices.Contains(o.Warnings, "lower_fps") {
		t.Errorf("1080p: %+v", o)
	}
}

func TestArchiveNeverTranscodes(t *testing.T) {
	opts, _ := Options(analysis(t), Builtin[2], "")
	for _, o := range opts {
		if o.Action != Copy || o.Container != "mkv" {
			t.Errorf("%+v", o)
		}
	}
	if o := find(t, opts, 1080, "", Copy); o.Selector() != "303+251" {
		t.Errorf("wanted 60 fps VP9, got %s", o.Selector())
	}
}

func TestContainerOverride(t *testing.T) {
	a := &Analysis{Formats: []Format{{ID: "1", VCodec: "h264", ACodec: "aac", Width: 1280, Height: 720}}}
	opts, err := Options(a, Builtin[2], "webm")
	if err != nil {
		t.Fatal(err)
	}
	if o := find(t, opts, 720, "", Copy); o.Container != "mkv" || !slices.Contains(o.Warnings, "container_changed") {
		t.Errorf("%+v", o)
	}
	if o := find(t, opts, 720, "", VideoTranscode); o.OutV != "vp9" || o.OutA != "opus" || o.Container != "webm" {
		t.Errorf("%+v", o)
	}
	if _, err := Options(a, Builtin[2], "exe"); err == nil {
		t.Error("unknown container accepted")
	}
}

func TestEveryOptionFitsItsContainer(t *testing.T) {
	a := analysis(t)
	for _, p := range Builtin[:3] {
		for _, c := range []string{"", "mkv", "mp4", "webm"} {
			opts, err := Options(a, p, c)
			if err != nil || len(opts) == 0 {
				t.Fatalf("%s/%s: %v", p.Slug, c, err)
			}
			for _, o := range opts {
				if !slices.Contains(canHoldV[o.Container], o.OutV) || !slices.Contains(canHoldA[o.Container], o.OutA) {
					t.Errorf("%s/%s: %+v", p.Slug, c, o)
				}
				if o.Action == Copy && (o.OutV != o.SourceV || o.OutA != o.SourceA) {
					t.Errorf("copy changes streams: %+v", o)
				}
			}
		}
	}
}

func TestAudio(t *testing.T) {
	a := analysis(t)
	for f, want := range map[string][2]string{"opus": {"251", Copy}, "m4a": {"140", Copy}, "mp3": {"251", AudioTranscode}, "flac": {"251", AudioTranscode}} {
		o, err := Options(a, Builtin[3], f)
		if err != nil || o[0].AudioID != want[0] || o[0].Action != want[1] {
			t.Errorf("%s: %+v %v", f, o, err)
		}
	}
}

func TestPickNeverLowersSilently(t *testing.T) {
	opts, _ := Options(analysis(t), Builtin[2], "")
	if o, why := Pick(opts, 2160, false, false); why != "" || o.Class != 2160 {
		t.Errorf("%+v %s", o, why)
	}
	if _, why := Pick(opts, 4320, false, false); why != "quality_unavailable" {
		t.Errorf("got %q", why)
	}
	if o, why := Pick(opts, 4320, true, false); why != "" || o.Class != 2160 {
		t.Errorf("allowed lower: %+v %s", o, why)
	}
	tv, _ := Options(analysis(t), Builtin[0], "")
	if _, why := Pick(tv, 2160, false, false); why != "transcode_needed" {
		t.Errorf("got %q", why)
	}
	if o, why := Pick(tv, 2160, false, true); why != "" || o.Action != VideoTranscode {
		t.Errorf("%+v %q", o, why)
	}
}

func TestProbeAndMismatch(t *testing.T) {
	p, err := ParseProbe([]byte(`{"streams":[
	{"codec_type":"video","codec_name":"mjpeg","width":100,"height":100,"disposition":{"attached_pic":1}},
	{"codec_type":"video","codec_name":"vp9","width":1920,"height":1080,"avg_frame_rate":"30000/1001","color_transfer":"smpte2084"},
	{"codec_type":"audio","codec_name":"opus"}],"format":{"format_name":"matroska,webm","duration":"9.5"}}`))
	if err != nil || p.VCodec != "vp9" || p.FPS != 29.97 || p.HDR != "HDR10" || p.Class != 1080 {
		t.Fatalf("%+v %v", p, err)
	}
	o := &Option{VideoID: "1", Class: 1080, Width: 1920, Height: 1080, FPS: 30, HDR: "HDR10", OutV: "vp9", OutA: "opus"}
	if m := Mismatch(o, p); len(m) != 0 {
		t.Errorf("false alarm: %v", m)
	}
	o = &Option{VideoID: "1", Class: 2160, Width: 3840, Height: 2160, FPS: 60, OutV: "av1", OutA: "aac"}
	if m := Mismatch(o, p); !slices.Equal(m, []string{"resolution", "video_codec", "fps", "audio_codec"}) {
		t.Errorf("%v", m)
	}
}

func TestProfileValidate(t *testing.T) {
	for _, p := range Builtin {
		if err := p.Validate(); err != nil {
			t.Errorf("%s: %v", p.Slug, err)
		}
	}
	p := Builtin[0]
	p.VideoCodecs = []string{"h264", "--exec"}
	if p.Validate() == nil {
		t.Error("bad codec accepted")
	}
	p = Builtin[0]
	p.Slug = "../x"
	if p.Validate() == nil {
		t.Error("bad slug accepted")
	}
}
