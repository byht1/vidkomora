package queue

import (
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"vidkomora/internal/media"
	"vidkomora/internal/store"
	"vidkomora/internal/ytdlp"
)

func toDevice(r *Request) { r.ToDevice = true }

const hour = int64(time.Hour / time.Millisecond)

func TestDeviceFileWaitsAndExpires(t *testing.T) {
	w := newWorld(t)
	id := w.add("ok", func(r *Request) {
		r.ToDevice = true
		r.Extras.Subtitles = ytdlp.Subtitles{Langs: []string{"uk"}, Mode: "file"}
	})
	j := w.wait(id, state(Completed))
	if len(j.Files) != 2 || j.Files[0].Name != "Тестове відео [2160p].mkv" || j.Files[1].Name != "Тестове відео [2160p].uk.srt" || j.MediaID != "" {
		t.Fatalf("%+v", j)
	}
	if d := j.ExpiresAt - j.KeptSince; d != hour {
		t.Errorf("kept for %d ms", d)
	}
	if f := w.files(); len(f) != 0 {
		t.Errorf("library has %q", f)
	}
	if _, err := w.m.MediaByID(1, id); !errors.Is(err, ErrNotFound) {
		t.Error("the file is in the library")
	}
	if e, _ := os.ReadDir(w.m.dir(id)); len(e) != 1 {
		t.Errorf("parts were left: %v", e)
	}
	if _, _, _, err := w.m.OpenFile(2, id, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("another user: %v", err)
	}

	// The files and the clock survive a restart.
	w.stop()
	w.start(0)
	f, _, release, err := w.m.OpenFile(1, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	w.m.reap(store.Now() + 5*hour)
	if b, err := io.ReadAll(f); err != nil || len(b) == 0 {
		t.Errorf("a file in use was deleted: %v", err)
	}
	release()
	w.m.reap(store.Now() + hour - 5000)
	if j, _ = w.m.Get(1, id); len(j.Files) != 2 {
		t.Error("deleted too early")
	}
	w.m.reap(store.Now() + hour + 1000)
	if j, _ = w.m.Get(1, id); len(j.Files) != 0 || !j.Expired || j.ExpiresAt != 0 {
		t.Errorf("%+v", j)
	}
	w.noTemp(id)
	if _, _, _, err = w.m.OpenFile(1, id, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("%v", err)
	}
	if err = w.m.Retry(1, id); err != nil {
		t.Fatal(err)
	}
	if j = w.wait(id, state(Completed)); len(j.Files) != 2 || j.Expired {
		t.Errorf("%+v", j)
	}
	if err = w.m.Delete(1, id); err != nil {
		t.Fatal(err)
	}
	w.noTemp(id)
}

func TestDeviceTimeIsASetting(t *testing.T) {
	w := newWorld(t)
	id := w.add("ok", toDevice)
	w.wait(id, state(Completed))
	if err := w.m.Settings.Update(map[string]any{"device_file_minutes": 5}); err != nil {
		t.Fatal(err)
	}
	w.m.reap(store.Now() + 4*60_000)
	if j, _ := w.m.Get(1, id); len(j.Files) != 1 {
		t.Error("deleted too early")
	}
	w.m.reap(store.Now() + 6*60_000)
	if j, _ := w.m.Get(1, id); !j.Expired {
		t.Error("the new time was ignored")
	}
}

func TestDeviceMismatchIsStillAsked(t *testing.T) {
	w := newWorld(t)
	id := w.add("lower", func(r *Request) { r.ToDevice, r.Profile = true, media.Builtin[2] })
	j := w.wait(id, state(NeedsDecision))
	if len(j.Files) != 0 || !slices.Contains(j.Mismatch, "resolution") {
		t.Fatalf("%+v", j)
	}
	if err := w.m.Accept(1, id); err != nil {
		t.Fatal(err)
	}
	if j = w.wait(id, state(Completed)); len(j.Files) != 1 {
		t.Errorf("%+v", j)
	}
}
