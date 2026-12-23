package media

import (
	"os"
	"strings"
	"testing"
)

// The formats of a real video, saved from yt-dlp -J without links.
func TestRealYouTubeFormats(t *testing.T) {
	b, err := os.ReadFile("testdata/youtube.json")
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseAnalysis("https://example.com", b)
	if err != nil {
		t.Fatal(err)
	}
	profiles := map[string]Profile{}
	for _, p := range Builtin {
		profiles[p.Slug] = p
	}
	for slug, want := range map[string]string{ // the best row of each profile
		"archive": "401+258", // AV1 2160p60 and the best AAC
		"tv":      "",
		"iphone":  "",
		"audio":   "258",
	} {
		opts, err := Options(a, profiles[slug], "")
		if err != nil || len(opts) == 0 {
			t.Fatal(slug, err)
		}
		if want != "" && opts[0].Selector() != want {
			t.Errorf("%s: %s, want %s", slug, opts[0].Selector(), want)
		}
		for _, o := range opts {
			if o.SourceA == "unknown" || strings.Contains(o.AudioID, "drc") {
				t.Errorf("%s %dp: sound %s (%s)", slug, o.Class, o.AudioID, o.SourceA)
			}
			if o.VideoID != "" && (o.Class == 0 || o.Size == 0) {
				t.Errorf("%s: nameless row %+v", slug, o)
			}
		}
		if slug != "audio" && opts[0].Class != 2160 {
			t.Errorf("%s: best is %dp", slug, opts[0].Class)
		}
	}
}
