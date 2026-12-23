// Package proc runs external programs in their own process group, so that a
// cancel also stops everything they started.
package proc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"time"
)

// Grace is the time between the polite stop and the forced one.
var Grace = 5 * time.Second

// Spec describes one run. There is no shell: Args go to the program as they are.
type Spec struct {
	Path   string
	Args   []string
	Env    []string // complete environment, nothing is inherited
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// Run starts the program and waits for it and its group to end.
func Run(ctx context.Context, s Spec) error {
	cmd := exec.CommandContext(ctx, s.Path, s.Args...)
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = s.Env, s.Dir, s.Stdout, s.Stderr
	if cmd.Env == nil {
		cmd.Env = []string{}
	}
	setGroup(cmd)
	done := make(chan struct{})
	cmd.Cancel = func() error {
		pid := cmd.Process.Pid
		terminateGroup(pid)
		go func() {
			select {
			case <-done:
			case <-time.After(Grace):
				killGroup(pid)
			}
		}()
		return nil
	}
	cmd.WaitDelay = Grace + 2*time.Second
	if err := cmd.Start(); err != nil {
		close(done)
		return err
	}
	err := cmd.Wait()
	killGroup(cmd.Process.Pid) // leftovers that outlived the parent
	close(done)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

// Lines is an io.Writer that calls Fn for each complete line.
type Lines struct {
	Fn  func(string)
	buf []byte
}

const maxLine = 1 << 20

func (l *Lines) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexAny(l.buf, "\r\n")
		if i < 0 {
			break
		}
		if i > 0 {
			l.Fn(string(l.buf[:i]))
		}
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > maxLine {
		l.buf = nil
	}
	return len(p), nil
}

// Flush reports a last line that had no newline.
func (l *Lines) Flush() {
	if len(l.buf) > 0 {
		l.Fn(string(l.buf))
		l.buf = nil
	}
}

// Capped keeps at most Max bytes and fails the run beyond that.
type Capped struct {
	bytes.Buffer
	Max int
}

func (c *Capped) Write(p []byte) (int, error) {
	if c.Len()+len(p) > c.Max {
		return 0, errors.New("program output is too large")
	}
	return c.Buffer.Write(p)
}
