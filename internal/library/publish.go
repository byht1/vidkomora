// Package library puts finished files into the downloads folder.
package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"vidkomora/internal/apperr"
)

// Store is the downloads folder. os.Root keeps every operation inside it, also
// when somebody plants a symbolic link.
type Store struct {
	Dir  string
	root *os.Root
	mu   sync.Mutex
}

const partial = ".vidkomora-partial-"

// Open opens the folder and removes leftovers of interrupted copies.
func Open(dir string) (*Store, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{Dir: dir, root: r}
	if d, err := r.Open("."); err == nil {
		names, _ := d.Readdirnames(-1)
		d.Close()
		for _, n := range names {
			if strings.HasPrefix(n, partial) {
				_ = r.Remove(n)
			}
		}
	}
	return s, nil
}

// Close releases the folder.
func (s *Store) Close() error { return s.root.Close() }

func fsErr(err error) error {
	if err == nil {
		return nil
	}
	return apperr.Classify("ERROR: " + err.Error())
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if c.ctx.Err() != nil {
		return 0, context.Cause(c.ctx)
	}
	return c.r.Read(p)
}

// Publish moves src to base+ext. The final name appears only when the whole
// file is in place, also across file systems. An existing file is never
// replaced: the new one gets " (2)". The chosen name is passed to claim before
// it becomes visible, so a crash cannot lead to a second download.
func (s *Store) Publish(ctx context.Context, id, src, base, ext string, claim func(rel string) error) (string, error) {
	tmp := partial + filepath.Base(id) + ext
	_ = s.root.Remove(tmp)
	if os.Rename(src, filepath.Join(s.Dir, tmp)) != nil {
		if err := s.copyIn(ctx, src, tmp); err != nil {
			_ = s.root.Remove(tmp)
			if ctx.Err() != nil {
				return "", context.Cause(ctx)
			}
			return "", fsErr(err)
		}
	}
	rel, err := s.commit(tmp, base, ext, claim)
	if err != nil {
		_ = s.root.Remove(tmp)
		return "", err
	}
	_ = os.Remove(src)
	return rel, nil
}

func (s *Store) copyIn(ctx context.Context, src, tmp string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := s.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, ctxReader{ctx, in}); err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

func (s *Store) commit(tmp, base, ext string, claim func(string) error) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dir := path.Dir(base); dir != "." {
		if err := s.root.MkdirAll(dir, 0o755); err != nil {
			return "", fsErr(err)
		}
	}
	for n := 1; n < 1000; n++ {
		rel := base + ext
		if n > 1 {
			rel = fmt.Sprintf("%s (%d)%s", base, n, ext)
		}
		if _, err := s.root.Lstat(rel); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fsErr(err)
		}
		if claim != nil {
			if err := claim(rel); err != nil {
				return "", err
			}
		}
		// A hard link fails when the name exists, so it cannot overwrite.
		// Shares without links fall back to rename; the lock and the check
		// above protect against our own files.
		err := s.root.Link(tmp, rel)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err == nil {
			err = s.root.Remove(tmp)
		} else {
			err = s.root.Rename(tmp, rel)
		}
		if err != nil {
			return "", fsErr(err)
		}
		if d, err := s.root.Open(path.Dir(rel)); err == nil {
			_ = d.Sync()
			d.Close()
		}
		return rel, nil
	}
	return "", apperr.New("name_taken", "")
}

// Open returns a file of the library.
func (s *Store) Open(rel string) (*os.File, error) { return s.root.Open(filepath.FromSlash(rel)) }

// Stat describes a file of the library.
func (s *Store) Stat(rel string) (fs.FileInfo, error) { return s.root.Stat(filepath.FromSlash(rel)) }

// Remove deletes a file and the folders that became empty.
func (s *Store) Remove(rel string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.root.Remove(filepath.FromSlash(rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fsErr(err)
	}
	for d := path.Dir(rel); d != "." && d != "/"; d = path.Dir(d) {
		if s.root.Remove(filepath.FromSlash(d)) != nil {
			break
		}
	}
	return nil
}
