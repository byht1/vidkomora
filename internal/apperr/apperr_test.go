package apperr

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	for msg, want := range map[string]string{
		"ERROR: [youtube] x: Sign in to confirm you’re not a bot. Use --cookies":                                "bot_check",
		"ERROR: [youtube] x: Sign in to confirm your age. This video may be inappropriate":                      "age_restricted",
		"ERROR: [youtube] x: Private video. Sign in if you've been granted access":                              "private",
		"ERROR: [youtube] x: Video unavailable. The uploader has not made this video available in your country": "geo_blocked",
		"ERROR: [x] This video is DRM protected":                                                                "drm",
		"ERROR: [generic] Unsupported URL: https://example.com/":                                                "unsupported_url",
		"ERROR: [youtube] x: Requested format is not available. Use --list-formats":                             "format_unavailable",
		"ERROR: unable to download video data: HTTP Error 403: Forbidden":                                       "forbidden",
		"ERROR: Unable to download webpage: HTTP Error 429: Too Many Requests":                                  "rate_limited",
		"ERROR: unable to write data: [Errno 28] No space left on device":                                       "disk_full",
		"WARNING: login required maybe\nERROR: something new":                                                   "unknown",
	} {
		if got := Classify(msg); got.Code != want {
			t.Errorf("%q → %s, want %s", msg, got.Code, want)
		}
	}
}

func TestRedact(t *testing.T) {
	in := "GET https://secret.example/v?token=abc from 192.168.1.5 Cookie: SID=1 vk_AbC123 me@mail.com sig=zzz"
	out := Redact(in)
	for _, leak := range []string{"secret.example", "abc", "192.168", "SID", "AbC123", "mail.com", "zzz"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaked in %q", leak, out)
		}
	}
}
