// Package sqlitedb opens the AI CLIs' local SQLite databases. Everything is
// read-only and needs no external sqlite3 dependency; each CLI remains
// responsible for its own schema migrations.
package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// OpenReadOnly returns a connection that never writes to path and creates
// nothing beside it.
//
// A WAL-mode database keeps its latest writes in a -wal sidecar, which has to
// be read alongside it while it has content. Codex leaves that file behind,
// but agy deletes both sidecars when it exits. SQLite opens such a database
// read-only only by creating new sidecars, and fails outright where it may not
// write. So the write-ahead log is read only where its shared-memory file is
// already there beside it; otherwise, with nothing left to replay, the
// connection is opened in immutable mode, which reads the main file alone.
func OpenReadOnly(path string) (*sql.DB, error) {
	if path == "" {
		return nil, os.ErrNotExist
	}
	// Immutable mode reports a missing file as an empty database rather than
	// an error, so the file must be known to exist before that is tried.
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	sidecar := pendingWrites(path)
	db, err := open(path, !sidecar)
	if err != nil {
		return nil, err
	}
	if err := readable(db); err != nil {
		db.Close()
		if !sidecar || !cantOpen(err) {
			return nil, err
		}
		// A sidecar SQLite can't use read-only, e.g. a directory it may not
		// write to. The main file is still readable.
		if db, err = open(path, true); err != nil {
			return nil, err
		}
		if err := readable(db); err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}

// pendingWrites reports whether a rollback journal, or a write-ahead log with
// content and its shared-memory file, sits beside the database: another
// process may be writing to it, or left committed writes to replay. A -wal
// without its -shm doesn't count: reading through it means creating the
// missing file, so the main file is read alone instead.
func pendingWrites(path string) bool {
	if _, err := os.Stat(path + "-journal"); err == nil {
		return true
	}
	info, err := os.Stat(path + "-wal")
	return err == nil && info.Size() > 0 && exists(path+"-shm")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func open(path string, immutable bool) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	if filepath.VolumeName(abs) != "" && !strings.HasPrefix(u.Path, "/") {
		u.Path = "/" + u.Path // file:///C:/... on Windows
	}
	q := u.Query()
	q.Set("mode", "ro")
	if immutable {
		q.Set("immutable", "1")
	}
	q.Set("_pragma", "busy_timeout(1000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// readable makes SQLite touch the file. sql.Open is lazy, so an absent or
// unreadable database first surfaces on a query, not at open.
func readable(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var n int
	return db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n)
}

func cantOpen(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_CANTOPEN
}
