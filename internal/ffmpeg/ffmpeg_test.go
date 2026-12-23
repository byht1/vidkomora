package ffmpeg

import (
	"errors"
	"strings"
	"testing"

	"vidkomora/internal/media"
)

func TestMemoryTakesTheSmallerLimit(t *testing.T) {
	for want, files := range map[int64]map[string]string{
		1 << 30: {"/proc/meminfo": "MemTotal: 8388608 kB\nMemFree: 1 kB", "/sys/fs/cgroup/memory.max": "1073741824\n"},
		8 << 30: {"/proc/meminfo": "MemTotal: 8388608 kB\n", "/sys/fs/cgroup/memory.max": "max\n"},
		2 << 30: {"/proc/meminfo": "MemTotal: 2097152 kB\n", "/sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712"},
		0:       {},
	} {
		got := memory(func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, errors.New("absent")
		})
		if got != want {
			t.Errorf("%v: got %d, want %d", files, got, want)
		}
	}
}

func TestArgsBoundThreadsAndNeverScale(t *testing.T) {
	for codec, want := range map[string]string{"h264": "-threads 2 -rc-lookahead 10", "hevc": "pools=2:frame-threads=1:rc-lookahead=10", "vp9": "-threads 2", "av1": "lp=2"} {
		o := media.Option{Action: media.VideoTranscode, SourceV: "vp9", OutV: codec, SourceA: "opus", OutA: "aac", Container: "mkv"}
		s := strings.Join(Args(Job{In: "in.mkv", Out: "out.mkv", Option: o}, "", Limits{Threads: 2, Lean: true}), " ")
		if !strings.Contains(s, want) || !strings.Contains(s, "-threads 2 -i in.mkv") {
			t.Errorf("%s: %s", codec, s)
		}
		if strings.Contains(s, "scale=w") || strings.Contains(s, " -s ") {
			t.Errorf("%s changes the picture size: %s", codec, s)
		}
	}
}
