//go:build unix

package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

func id(name string) (int, error) {
	v := os.Getenv(name)
	if v == "" {
		return 1000, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a number above 0", name)
	}
	return n, nil
}

// dropRoot gives up root before any work is done. When the container already
// runs as another user, nothing changes.
func dropRoot(dirs ...string) error {
	if u := os.Getenv("UMASK"); u != "" {
		n, err := strconv.ParseUint(u, 8, 9)
		if err != nil {
			return fmt.Errorf("UMASK: %w", err)
		}
		syscall.Umask(int(n))
	}
	if os.Getuid() != 0 {
		return nil
	}
	uid, err := id("PUID")
	if err != nil {
		return err
	}
	gid, err := id("PGID")
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if err = own(d, uid, gid); err != nil {
			slog.Warn("cannot change the owner of a folder", "folder", d, "error", err)
		}
	}
	groups := []int{gid}
	devices, _ := filepath.Glob("/dev/dri/render*") // group of the video card
	for _, d := range devices {
		var st syscall.Stat_t
		if syscall.Stat(d, &st) == nil && st.Gid != 0 {
			groups = append(groups, int(st.Gid))
		}
	}
	if err = syscall.Setgroups(groups); err != nil {
		return fmt.Errorf("cannot drop root: %w", err)
	}
	if err = syscall.Setgid(gid); err != nil {
		return fmt.Errorf("cannot drop root: %w", err)
	}
	if err = syscall.Setuid(uid); err != nil {
		return fmt.Errorf("cannot drop root: %w", err)
	}
	if syscall.Setuid(0) == nil {
		return fmt.Errorf("root rights are still available")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(self, os.Args, os.Environ()) // a clean start without capabilities
}

// own changes the owner of a fresh, empty volume created by root. Anything else
// belongs to the user and stays as it is.
func own(dir string, uid, gid int) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var st syscall.Stat_t
	if err := syscall.Stat(dir, &st); err != nil {
		return err
	}
	if st.Uid != 0 { // chosen by the owner of the host
		return nil
	}
	if l, err := os.ReadDir(dir); err != nil || len(l) > 0 {
		return err // an existing library keeps its owner
	}
	return os.Chown(dir, uid, gid)
}
