package naming

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRender(t *testing.T) {
	for _, c := range []struct{ tmpl, title, up, want string }{
		{Default, "Моє відео", "Автор", "Автор/Моє відео [1080p]"},
		{Default, "../../etc/passwd", "..", "-..-etc-passwd [1080p]"},
		{"{title}", "a/b\\c:d?\n", "", "a-b-c_d_"},
		{"{title}", "CON", "", "_CON"},
		{"{title}", "nul.txt", "", "_nul.txt"},
		{"{title}", "...", "", "video"},
		{"{title}", "evil\u202egpj.exe", "", "evilgpj.exe"},
		{"../{title}", "x", "", "x"},
		{"/abs//{title}", "x", "", "abs/x"},
		{"{title} ({date})", "x", "", "x"},
	} {
		if got := Render(c.tmpl, map[string]string{"title": c.title, "uploader": c.up, "quality": "1080p"}); got != c.want {
			t.Errorf("Render(%q, %q) = %q, want %q", c.tmpl, c.title, got, c.want)
		}
	}
	long := Render("{title}", map[string]string{"title": strings.Repeat("ї", 500)})
	if len(long) > maxPart || !utf8.ValidString(long) {
		t.Errorf("bad cut: %d bytes", len(long))
	}
}

func FuzzRenderStaysLocal(f *testing.F) {
	f.Add("{uploader}/{title}", "../x", "..")
	f.Add("{title}/../{uploader}", "\x00", "C:\\")
	f.Fuzz(func(t *testing.T, tmpl, title, up string) {
		got := Render(tmpl, map[string]string{"title": title, "uploader": up})
		if !filepath.IsLocal(got) || strings.ContainsAny(got, "\x00\\") {
			t.Errorf("Render(%q,%q,%q) = %q", tmpl, title, up, got)
		}
	})
}

func TestCheck(t *testing.T) {
	for tmpl, ok := range map[string]bool{Default: true, "{title}": true, "": false, "{nope}{title}": false, "{title": false, "fixed": false} {
		if (Check(tmpl) == nil) != ok {
			t.Errorf("Check(%q)", tmpl)
		}
	}
}
