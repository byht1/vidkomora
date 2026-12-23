package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestUpgradeKeepsDataAndMakesBackup(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO settings VALUES('k','v')"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	init, _ := migrations.ReadFile("migrations/0001_init.sql")
	next := fstest.MapFS{"migrations/0001_init.sql": {Data: init}, "migrations/0002_x.sql": {Data: []byte("ALTER TABLE settings ADD COLUMN extra TEXT")}}
	if db, err = open(dir, next); err != nil {
		t.Fatal(err)
	}
	var v string
	if err = db.QueryRow("SELECT value FROM settings WHERE extra IS NULL").Scan(&v); err != nil || v != "v" {
		t.Errorf("%q %v", v, err)
	}
	db.Close()
	if b, _ := filepath.Glob(filepath.Join(dir, "backups", "*.db")); len(b) != 1 {
		t.Errorf("backups: %v", b)
	}
	if _, err = Open(dir); !errors.Is(err, ErrNewer) {
		t.Errorf("downgrade: %v", err)
	}
}

func TestFailedMigrationChangesNothing(t *testing.T) {
	dir := t.TempDir()
	db, _ := Open(dir)
	db.Close()
	init, _ := migrations.ReadFile("migrations/0001_init.sql")
	bad := fstest.MapFS{"migrations/0001_init.sql": {Data: init}, "migrations/0002_x.sql": {Data: []byte("CREATE TABLE a(x); BROKEN")}}
	if _, err := open(dir, bad); err == nil {
		t.Fatal("broken migration accepted")
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("SELECT * FROM a"); err == nil {
		t.Error("half of the migration stayed")
	}
	if s, _ := os.Stat(filepath.Join(dir, FileName)); s.Size() == 0 {
		t.Error("empty database")
	}
}
