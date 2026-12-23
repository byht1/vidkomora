package queue

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"time"

	"vidkomora/internal/store"
)

// File is a finished file that waits for the browser. It never enters the
// library and is deleted after the time in the setting device_file_minutes.
type File struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (m *Manager) outDir(id string) string { return filepath.Join(m.dir(id), "out") }

func (m *Manager) keepMillis() int64 {
	return (time.Duration(m.Settings.Int("device_file_minutes")) * time.Minute).Milliseconds()
}

// handOver keeps only the finished files of a job, under their final names.
func (m *Manager) handOver(j *Job, file, base string, subs map[string]string) error {
	out := m.outDir(j.ID)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	var files []File
	move := func(src, name string) error {
		dst := filepath.Join(out, name)
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		st, err := os.Stat(dst)
		if err == nil {
			files = append(files, File{Name: name, Size: st.Size()})
		}
		return err
	}
	if err := move(file, path.Base(base)+filepath.Ext(file)); err != nil {
		return err
	}
	for lang, src := range subs {
		if err := move(src, path.Base(base)+lang+".srt"); err != nil {
			slog.Warn("subtitle was not saved", "job", j.ID, "error", err)
		}
	}
	rest, _ := os.ReadDir(m.dir(j.ID))
	for _, e := range rest {
		if e.Name() != "out" {
			_ = os.RemoveAll(filepath.Join(m.dir(j.ID), e.Name()))
		}
	}
	j.Files, j.KeptSince, j.Ready, j.Expired = files, store.Now(), "", false
	return nil
}

// OpenFile opens a waiting file. The file stays while somebody reads it, and
// the time starts again when release is called.
func (m *Manager) OpenFile(user int64, id string, n int) (f *os.File, name string, release func(), err error) {
	j, err := m.Get(user, id)
	if err != nil {
		return nil, "", nil, err
	}
	if n < 0 || n >= len(j.Files) {
		return nil, "", nil, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	name = j.Files[n].Name
	if f, err = os.Open(filepath.Join(m.outDir(id), filepath.Base(name))); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = ErrNotFound
		}
		return nil, "", nil, err
	}
	m.reading[id]++
	return f, name, func() {
		_ = f.Close()
		m.mu.Lock()
		if m.reading[id]--; m.reading[id] == 0 {
			delete(m.reading, id)
		}
		_, err := m.DB.Exec(`UPDATE jobs SET data=json_set(data,'$.kept_since',?) WHERE id=? AND state=? AND json_extract(data,'$.kept_since')>0`, store.Now(), id, Completed)
		m.mu.Unlock()
		if err != nil {
			slog.Error("cannot save job", "job", id, "error", err)
		}
		m.refresh(user, id)
	}, nil
}

func (m *Manager) refresh(user int64, id string) {
	if j, err := m.Get(user, id); err == nil {
		m.publish(j)
	}
}

// reap deletes waiting files whose time is over.
func (m *Manager) reap(now int64) {
	type key struct {
		id   string
		user int64
	}
	var old []key
	m.mu.Lock()
	rows, err := m.DB.Query(`SELECT id,user_id FROM jobs WHERE state=? AND json_extract(data,'$.kept_since')>0 AND json_extract(data,'$.kept_since')<=?`, Completed, now-m.keepMillis())
	if err != nil {
		m.mu.Unlock()
		slog.Error("cannot read the queue", "error", err)
		return
	}
	for rows.Next() {
		var k key
		if rows.Scan(&k.id, &k.user) == nil && m.reading[k.id] == 0 {
			old = append(old, k)
		}
	}
	rows.Close()
	done := old[:0]
	for _, k := range old {
		if err := os.RemoveAll(m.dir(k.id)); err != nil {
			slog.Warn("cannot delete a temporary file", "job", k.id, "error", err)
			continue // the next round tries again
		}
		if _, err := m.DB.Exec(`UPDATE jobs SET data=json_remove(json_set(data,'$.expired',json('true')),'$.files','$.kept_since') WHERE id=? AND state=?`, k.id, Completed); err != nil {
			slog.Error("cannot save job", "job", k.id, "error", err)
			continue
		}
		done = append(done, k)
	}
	m.mu.Unlock()
	for _, k := range done {
		m.refresh(k.user, k.id)
	}
}

func (m *Manager) reapLoop() {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		m.reap(store.Now())
		select {
		case <-m.quit:
			return
		case <-t.C:
		}
	}
}
