package ffmpeg

import (
	"bytes"
	"os"
	"runtime"
	"strconv"
)

// Limits keeps a conversion inside the container. ffmpeg itself counts the
// cores of the host, and every thread costs several uncompressed frames.
type Limits struct {
	Threads int
	Lean    bool // little memory: look at fewer frames at once
}

const leanBelow = 3 << 30

func currentLimits() Limits {
	// GOMAXPROCS follows the CPU limit of the container.
	l := Limits{Threads: min(runtime.GOMAXPROCS(0), 8)}
	if m := memory(os.ReadFile); m > 0 && m < leanBelow {
		l = Limits{Threads: min(l.Threads, 2), Lean: true}
	}
	return l
}

// memory returns the smaller of the container limit and the memory of the
// machine, or 0 when unknown.
func memory(read func(string) ([]byte, error)) (total int64) {
	if b, err := read("/proc/meminfo"); err == nil {
		if f := bytes.Fields(b); len(f) > 1 && string(f[0]) == "MemTotal:" {
			kb, _ := strconv.ParseInt(string(f[1]), 10, 64)
			total = kb << 10
		}
	}
	for _, p := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		b, err := read(p)
		if err != nil {
			continue
		}
		if n, err := strconv.ParseInt(string(bytes.TrimSpace(b)), 10, 64); err == nil && n > 0 && (total == 0 || n < total) {
			total = n
		}
	}
	return total
}
