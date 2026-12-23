// Package apperr turns failures into stable codes. The UI translates a code
// into an explanation and a next step.
package apperr

import (
	"errors"
	"regexp"
	"strings"
)

// Error is a failure with a stable code.
type Error struct {
	Code   string
	Detail string // technical text, already redacted
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

// New builds an Error and redacts its detail.
func New(code, detail string) *Error { return &Error{Code: code, Detail: Redact(detail)} }

// CodeOf returns the code of err, or "internal".
func CodeOf(err error) (code, detail string) {
	var e *Error
	if errors.As(err, &e) {
		return e.Code, e.Detail
	}
	return "internal", Redact(err.Error())
}

type rule struct {
	code string
	re   *regexp.Regexp
}

// Order matters: specific causes come before generic HTTP failures.
var rules = []rule{
	{"drm", regexp.MustCompile(`(?i)drm.protected|known to use drm|uses? drm`)},
	{"bot_check", regexp.MustCompile(`(?i)confirm you.?re not a bot|captcha|cloudflare anti-bot`)},
	{"age_restricted", regexp.MustCompile(`(?i)confirm your age|age.restricted|inappropriate for some users`)},
	{"members_only", regexp.MustCompile(`(?i)members.only|join this channel|premium (members|users|subscri)|requires? (a )?(payment|purchase|subscription)|only available to .*subscribers`)},
	{"geo_blocked", regexp.MustCompile(`(?i)not (made this video )?available (in|from) your (country|location|region)|geo.?restrict|not available in your country`)},
	{"private", regexp.MustCompile(`(?i)private video|video is private|this (post|video|content) is private`)},
	{"login_required", regexp.MustCompile(`(?i)login required|log ?in to|sign in to|only available for registered users|requires? (authentication|login)|use --cookies|account cookies|HTTP Error 401`)},
	{"format_unavailable", regexp.MustCompile(`(?i)requested format is not available`)},
	{"not_started", regexp.MustCompile(`(?i)premieres? in|live event will begin|this live event`)},
	{"unavailable", regexp.MustCompile(`(?i)video (is )?(unavailable|not available|no longer available)|has been removed|account .*terminated|HTTP Error 4(04|10)|does not exist`)},
	{"rate_limited", regexp.MustCompile(`(?i)HTTP Error 429|too many requests|rate.?limit`)},
	{"js_runtime", regexp.MustCompile(`(?i)no supported javascript runtime|challenge solving failed`)},
	{"unsupported_url", regexp.MustCompile(`(?i)unsupported url|is not a valid url|no video (formats )?found|no media found`)},
	{"disk_full", regexp.MustCompile(`(?i)no space left on device|disk quota exceeded`)},
	{"file_permission", regexp.MustCompile(`(?i)permission denied|read-only file system`)},
	{"too_large", regexp.MustCompile(`(?i)larger than max-filesize`)},
	{"forbidden", regexp.MustCompile(`(?i)HTTP Error 403`)},
	{"network", regexp.MustCompile(`(?i)timed? ?out|connection (reset|refused|aborted)|name or service not known|temporary failure in name resolution|unable to connect|remote end closed|HTTP Error 5\d\d|502|tunnel connection failed`)},
	{"postprocess", regexp.MustCompile(`(?i)postprocessing:|conversion failed|ffmpeg`)},
}

// Classify maps the error output of yt-dlp or ffmpeg to an Error. An unknown
// failure stays honestly unknown.
func Classify(stderr string) *Error {
	var lines []string
	for l := range strings.Lines(stderr) {
		if strings.HasPrefix(l, "ERROR:") {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	text := strings.Join(lines, "\n")
	if text == "" {
		text = tail(strings.TrimSpace(stderr), 1500)
	}
	for _, r := range rules {
		if r.re.MatchString(text) {
			return New(r.code, tail(text, 1500))
		}
	}
	return New("unknown", tail(text, 1500))
}

func tail(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

var redactions = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`), "<url>"},
	{regexp.MustCompile(`(?i)\b(authorization|cookie|set-cookie|proxy-authorization)\s*[:=].*`), "$1: <hidden>"},
	{regexp.MustCompile(`\bvk_[A-Za-z0-9_-]+`), "<token>"},
	{regexp.MustCompile(`(?i)\b(token|key|password|passwd|secret|sig|signature|session)=[^\s&]+`), "$1=<hidden>"},
	{regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.-]+`), "<email>"},
	{regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`), "<ip>"},
	{regexp.MustCompile(`(?i)\b(?:[a-z0-9-]+\.)+[a-z]{2,24}:\d{2,5}\b`), "<host>"},
	{regexp.MustCompile(`(?i)(host=')[^']*'`), "$1<host>'"},
}

// Redact removes links, addresses and secrets from technical text.
func Redact(s string) string {
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}
