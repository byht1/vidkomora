// Package store opens the SQLite database and keeps its schema current.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNewer means the data was written by a newer application.
var ErrNewer = errors.New("the database was created by a newer version of VidKomora")

// DB is the application database.
type DB struct{ *sql.DB }

// FileName is the database file inside the config folder.
const FileName = "vidkomora.db"

// Open opens dir/vidkomora.db and applies missing migrations. A copy is saved
// to dir/backups first when there is data to protect.
func Open(dir string) (*DB, error) { return open(dir, migrations) }

func open(dir string, src fs.FS) (*DB, error) {
	path := filepath.Join(dir, FileName)
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err != nil {
		return nil, err
	} else {
		f.Close()
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	// One connection keeps writes in order; the load of this app is small.
	db.SetMaxOpenConns(1)
	if err = migrate(db, dir, src); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db}, nil
}

func migrate(db *sql.DB, dir string, src fs.FS) error {
	var have int
	if err := db.QueryRow("PRAGMA user_version").Scan(&have); err != nil {
		return err
	}
	files, err := fs.Glob(src, "migrations/*.sql")
	if err != nil {
		return err
	}
	if have > len(files) {
		return ErrNewer
	}
	if have > 0 && have < len(files) {
		out := filepath.Join(dir, "backups", fmt.Sprintf("before-v%d-%s.db", len(files), time.Now().UTC().Format("20060102-150405")))
		if err = os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			return err
		}
		if _, err = db.Exec("VACUUM INTO ?", out); err != nil {
			return fmt.Errorf("backup before migration: %w", err)
		}
		_ = os.Chmod(out, 0o600)
	}
	for i, f := range files {
		n, err := strconv.Atoi(strings.SplitN(filepath.Base(f), "_", 2)[0])
		if err != nil || n != i+1 {
			return fmt.Errorf("migration %s is out of order", f)
		}
		if n <= have {
			continue
		}
		b, err := fs.ReadFile(src, f)
		if err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(string(b)); err == nil {
			_, err = tx.Exec("PRAGMA user_version = " + strconv.Itoa(n))
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s: %w", f, err)
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Copy writes a consistent copy without login sessions.
func (db *DB) Copy(ctx context.Context, path string) error {
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	c, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.ExecContext(ctx, "DELETE FROM sessions")
	return err
}

// Now is the time format of all tables: milliseconds.
func Now() int64 { return time.Now().UnixMilli() }
