package diag

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"vidkomora/internal/store"
)

func TestBackupAndRestore(t *testing.T) {
	src := t.TempDir()
	db, err := store.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec("INSERT INTO settings VALUES('k','old')")
	db.Exec("INSERT INTO users VALUES(1,'a','x','admin','en',0)")
	db.Exec("INSERT INTO sessions VALUES('t',1,0,99999999999999)")
	w := httptest.NewRecorder()
	if err = (&Service{Config: src, DB: db}).Backup(context.Background(), func() http.ResponseWriter { return w }); err != nil {
		t.Fatal(err)
	}
	db.Exec("UPDATE settings SET value='new'")
	db.Close()
	file := filepath.Join(t.TempDir(), "b.zip")
	os.WriteFile(file, w.Body.Bytes(), 0o600)
	if err = Restore(src, file); err != nil {
		t.Fatal(err)
	}
	if db, err = store.Open(src); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	var n int
	db.QueryRow("SELECT value FROM settings").Scan(&v)
	db.QueryRow("SELECT count(*) FROM sessions").Scan(&n)
	if v != "old" || n != 0 {
		t.Errorf("value %q, sessions %d", v, n)
	}
	if old, _ := filepath.Glob(filepath.Join(src, "*.before-restore-*")); len(old) == 0 {
		t.Error("the replaced database was not kept")
	}
}
