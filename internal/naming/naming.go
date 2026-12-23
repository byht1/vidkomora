// Package naming builds safe relative paths from a user template and media
// metadata. Metadata is hostile input: it never adds folders by itself.
package naming

import (
	"errors"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Fields available in templates.
var Fields = []string{"title", "uploader", "id", "site", "date", "year", "quality", "codec", "playlist", "index", "profile"}

// Default is the initial template.
const Default = "{uploader}/{title} [{quality}]"

var (
	token    = regexp.MustCompile(`\{([a-z]+)\}`)
	reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)
	empties  = regexp.MustCompile(`\[\s*\]|\(\s*\)`)
	spaces   = regexp.MustCompile(`\s+`)
)

const maxPart = 180 // bytes; leaves room for suffixes within 255

// Check validates a template.
func Check(tmpl string) error {
	if strings.TrimSpace(tmpl) == "" || len(tmpl) > 500 {
		return errors.New("template must have 1 to 500 characters")
	}
	if strings.Count(tmpl, "/") > 8 {
		return errors.New("template has too many folders")
	}
	for _, m := range token.FindAllStringSubmatch(tmpl, -1) {
		if !contains(Fields, m[1]) {
			return errors.New("unknown field {" + m[1] + "}")
		}
	}
	if strings.ContainsAny(token.ReplaceAllString(tmpl, ""), "{}") {
		return errors.New("unbalanced { or }")
	}
	if !strings.Contains(tmpl, "{title}") && !strings.Contains(tmpl, "{id}") {
		return errors.New("template needs {title} or {id}")
	}
	return nil
}

// Render returns a slash-separated relative path without an extension.
func Render(tmpl string, v map[string]string) string {
	var parts []string
	for seg := range strings.SplitSeq(tmpl, "/") {
		s := token.ReplaceAllStringFunc(seg, func(t string) string { return clean(v[t[1:len(t)-1]]) })
		if s = Part(empties.ReplaceAllString(s, "")); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "video"
	}
	return path.Join(parts...)
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError || unicode.Is(unicode.Cf, r) && r != '\u200d' && r != '\u200c':
			return -1 // direction overrides can disguise an extension
		case unicode.IsControl(r):
			return ' '
		case strings.ContainsRune(`/\`, r):
			return '-'
		case strings.ContainsRune(`<>:"|?*`, r):
			return '_'
		}
		return r
	}, s)
}

// Part makes one path element safe on Linux, Windows shares and macOS.
func Part(s string) string {
	s = spaces.ReplaceAllString(clean(s), " ")
	s = strings.TrimLeft(s, ". ")
	if len(s) > maxPart {
		s = s[:maxPart]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	s = strings.TrimRight(s, ". ")
	if reserved.MatchString(s) {
		s = "_" + s
	}
	return s
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
