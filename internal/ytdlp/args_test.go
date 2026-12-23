package ytdlp

import (
	"slices"
	"strings"
	"testing"

	"vidkomora/internal/media"
)

func has(a []string, want ...string) bool {
	for i := range a {
		if i+len(want) <= len(a) && slices.Equal(a[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

func TestURLIsAlwaysLastAfterSeparator(t *testing.T) {
	r := &Runner{Deno: "/d"}
	evil := "--exec=touch /tmp/x"
	a := r.analyzeArgs(evil, false, "http://p", "")
	b, err := r.downloadArgs(Job{URL: evil, Dir: "/t", Option: media.Option{VideoID: "1", Container: "mkv", Action: media.Copy}}, "http://p", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range [][]string{a, b} {
		if n := len(x); x[n-2] != "--" || x[n-1] != evil || slices.Index(x, "--") != n-2 {
			t.Errorf("%v", x)
		}
		for _, must := range []string{"--ignore-config", "--no-plugin-dirs", "--no-exec", "--no-remote-components", "--no-cookies-from-browser"} {
			if !slices.Contains(x, must) {
				t.Errorf("missing %s", must)
			}
		}
		if !has(x, "--proxy", "http://p") {
			t.Error("no proxy")
		}
	}
}

func TestDownloadArgs(t *testing.T) {
	r := &Runner{}
	all := Extras{Subtitles: Subtitles{Langs: []string{"uk", "en"}, Mode: "embed"}, Thumbnail: true, Metadata: true, Chapters: true}
	a, _ := r.downloadArgs(Job{Dir: "/t", Extras: all, Option: media.Option{VideoID: "313", AudioID: "251", Container: "mp4", Action: media.Copy}}, "", "/c")
	if !has(a, "--format", "313+251") || !has(a, "--merge-output-format", "mp4") || !has(a, "--sub-langs", "uk,en") ||
		!slices.Contains(a, "--embed-thumbnail") || !has(a, "--cookies", "/c") {
		t.Errorf("%v", a)
	}
	if strings.Contains(strings.Join(a, " "), "best/") || slices.Contains(a, "--recode-video") {
		t.Error("fallback or recode present")
	}
	// A conversion is ours: yt-dlp only prepares an mkv.
	a, _ = r.downloadArgs(Job{Dir: "/t", Extras: all, Option: media.Option{VideoID: "313", AudioID: "251", Container: "mp4", Action: media.VideoTranscode}}, "", "")
	if !has(a, "--merge-output-format", "mkv") || slices.Contains(a, "--embed-thumbnail") || !slices.Contains(a, "--write-thumbnail") {
		t.Errorf("%v", a)
	}
	a, _ = r.downloadArgs(Job{Dir: "/t", Extras: all, Option: media.Option{AudioID: "251", Container: "mp3"}}, "", "")
	if !has(a, "--extract-audio", "--audio-format", "mp3") || slices.Contains(a, "--embed-subs") {
		t.Errorf("%v", a)
	}
}

func TestSelectorInjectionIsRefused(t *testing.T) {
	r := &Runner{}
	for _, id := range []string{"best", "bv*", "b", "all", "1/best", "1+2", "1[height<1]", "a b", "worst", "bestvideo"} {
		if _, err := r.downloadArgs(Job{Dir: "/t", Option: media.Option{VideoID: id}}, "", ""); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
	for _, l := range []string{".*", "-live_chat", "en,uk", "", "all,.*"} {
		if (Subtitles{Langs: []string{l}}).CheckLangs() == nil {
			t.Errorf("language %q accepted", l)
		}
	}
}
