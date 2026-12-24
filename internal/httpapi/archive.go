package httpapi

import (
	"archive/zip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxLinks   = 200 // in one request
	maxArchive = 200 // videos in one archive; the address names each of them
)

type packed struct {
	path string // in the library
	name string // in the archive
	size int64
	mod  time.Time
}

// archive sends several library files as one zip. The files are only stored,
// because video does not compress, and nothing is written to the disk.
func (s *Server) archive(w http.ResponseWriter, r *http.Request, c *caller) error {
	ids := strings.FieldsFunc(r.URL.Query().Get("ids"), func(r rune) bool { return r == ',' })
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 || len(ids) > maxArchive {
		return bad("bad_request", fmt.Sprintf("ids: 1 to %d files are expected", maxArchive))
	}
	var files []packed
	taken := map[string]bool{}
	for _, id := range ids {
		m, err := s.Queue.MediaByID(c.user.ID, id)
		if err != nil {
			return err
		}
		base := path.Base(m.Path)
		stem := strings.TrimSuffix(base, path.Ext(base))
		label := stem
		for n := 2; taken[strings.ToLower(label)]; n++ {
			label = fmt.Sprintf("%s (%d)", stem, n)
		}
		taken[strings.ToLower(label)] = true
		for i, p := range append([]string{m.Path}, m.Subtitles...) {
			st, err := s.Queue.Library.Stat(p)
			if errors.Is(err, fs.ErrNotExist) {
				if i > 0 {
					continue // a video without its subtitles is still useful
				}
				return &httpError{http.StatusNotFound, "file_missing", base}
			}
			if err != nil {
				return err
			}
			files = append(files, packed{p, label + strings.TrimPrefix(path.Base(p), stem), st.Size(), st.ModTime()})
		}
	}
	// The same writer without the contents gives the exact length, so the
	// browser can show the progress and notice a broken transfer.
	var total counter
	if err := pack(&total, files, func(w io.Writer, f packed) (uint32, error) { return 0, zeros(w, f.size) }); err != nil {
		return err
	}
	name := "VidKomora " + time.Now().Format("2006-01-02 15-04") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Length", strconv.FormatInt(int64(total), 10))
	if r.Method == http.MethodHead {
		return nil
	}
	err := pack(w, files, func(w io.Writer, f packed) (uint32, error) {
		src, err := s.Queue.Library.Open(f.path)
		if err != nil {
			return 0, err
		}
		defer src.Close()
		sum := crc32.NewIEEE()
		n, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(src, f.size))
		if err == nil && n != f.size {
			err = io.ErrUnexpectedEOF
		}
		return sum.Sum32(), err
	})
	if err != nil {
		if r.Context().Err() == nil {
			slog.Error("cannot send the archive", "error", err)
		}
		panic(http.ErrAbortHandler) // the browser must not keep half an archive as a good one
	}
	return nil
}

func pack(w io.Writer, files []packed, body func(io.Writer, packed) (uint32, error)) error {
	z := zip.NewWriter(w)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Store, Flags: 0x8 | 0x800, // sizes follow the data, UTF-8 names
			CompressedSize64: uint64(f.size), UncompressedSize64: uint64(f.size), ReaderVersion: 20}
		if f.size >= 1<<32-1 {
			h.ReaderVersion = 45 // zip64
		}
		h.SetMode(0o644)
		//lint:ignore SA1019 CreateRaw does not fill the date from Modified
		h.SetModTime(f.mod)
		e, err := z.CreateRaw(h)
		if err != nil {
			return err
		}
		// The sum is written after the data and in the directory.
		if h.CRC32, err = body(e, f); err != nil {
			return err
		}
	}
	return z.Close()
}

type counter int64

func (c *counter) Write(p []byte) (int, error) { *c += counter(len(p)); return len(p), nil }

var blank [1 << 20]byte

func zeros(w io.Writer, n int64) error {
	for n > 0 {
		k, err := w.Write(blank[:min(n, int64(len(blank)))])
		if err != nil {
			return err
		}
		n -= int64(k)
	}
	return nil
}
