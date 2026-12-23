//go:build unix

package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCancelKillsWholeGroup(t *testing.T) {
	Grace = 300 * time.Millisecond
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan error, 1)
	go func() {
		// The grandchild ignores SIGTERM and holds stdout open.
		res <- Run(ctx, Spec{Path: "/bin/sh", Env: []string{"PATH=/usr/bin:/bin"},
			Args:   []string{"-c", `sh -c 'trap "" TERM; echo $$ > "$0"; while :; do sleep 0.1; done' "$0" & wait`, pidFile},
			Stdout: &Capped{Max: 100}})
	}()
	var pid int
	for range 100 {
		b, _ := os.ReadFile(pidFile)
		if pid, _ = strconv.Atoi(strings.TrimSpace(string(b))); pid > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("grandchild did not start")
	}
	cancel()
	select {
	case err := <-res:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	for range 50 {
		if gone(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("grandchild survived the cancel")
}

func gone(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return true
	}
	// A zombie waits for init and no longer runs.
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err != nil || strings.Contains(string(b), ") Z ")
}

func TestEnvironmentIsNotInherited(t *testing.T) {
	t.Setenv("no_proxy", "*")
	out := &Capped{Max: 1000}
	if err := Run(context.Background(), Spec{Path: "/usr/bin/env", Env: []string{"A=1"}, Stdout: out}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "A=1\n" {
		t.Errorf("env = %q", out.String())
	}
}
