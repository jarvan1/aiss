package sqlitedb_test

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarvan1/aiss/internal/sqlitedb"
	_ "modernc.org/sqlite"
)

func open(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}
	return db
}

func count(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM items`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOpenReadOnlyReadsWALDatabaseWithoutPendingWrites(t *testing.T) {
	// agy deletes both sidecars when it exits; other applications leave an
	// empty -wal behind. Neither holds writes that need replaying.
	for name, leave := range map[string]func(t *testing.T, path string){
		"no sidecar": func(*testing.T, string) {},
		"empty -wal": func(t *testing.T, path string) {
			if err := os.WriteFile(path+"-wal", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"-wal without -shm": func(t *testing.T, path string) {
			// A write-ahead log that lost its shared-memory file, as after an
			// incomplete copy. Reading through it would create that file, so
			// the row it holds stays invisible rather than leave one behind.
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writer := open(t, path)
			if _, err := writer.Exec(`INSERT INTO items VALUES (3)`); err != nil {
				t.Fatal(err)
			}
			log, err := os.ReadFile(path + "-wal")
			writer.Close() // checkpoints the row into the database
			if err != nil {
				t.Fatal(err)
			}
			for path, data := range map[string][]byte{path: before, path + "-wal": log} {
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.sqlite")
			writer := open(t, path)
			if _, err := writer.Exec(`CREATE TABLE items (id integer PRIMARY KEY); INSERT INTO items VALUES (1), (2)`); err != nil {
				t.Fatal(err)
			}
			writer.Close() // checkpoints and removes the sidecars
			leave(t, path)
			before := names(dir)

			db, err := sqlitedb.OpenReadOnly(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if n := count(t, db); n != 2 {
				t.Fatalf("rows = %d, want the 2 checkpointed into the database", n)
			}
			if after := names(dir); !equal(after, before) {
				t.Fatalf("reading left files behind: before %v, after %v", before, after)
			}
		})
	}
}

func TestOpenReadOnlyLeavesAbandonedWriteAheadLogInPlace(t *testing.T) {
	// A process that crashed leaves its -wal and -shm behind with nobody left
	// to clean them up, and the log still holds the latest writes.
	dir := t.TempDir()
	path := filepath.Join(dir, "state.sqlite")
	writer := open(t, path)
	defer writer.Close()
	if _, err := writer.Exec(`CREATE TABLE items (id integer PRIMARY KEY); INSERT INTO items VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	abandoned := filepath.Join(dir, "abandoned.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatalf("a writer should keep %s beside its database: %v", suffix, err)
		}
		if err := os.WriteFile(abandoned+suffix, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sqlitedb.OpenReadOnly(abandoned)
	if err != nil {
		t.Fatal(err)
	}
	if count(t, db) != 1 {
		t.Fatal("rows in the abandoned write-ahead log were lost")
	}
	db.Close()

	for _, suffix := range []string{"", "-wal", "-shm"} {
		after, err := os.ReadFile(abandoned + suffix)
		if err != nil {
			t.Fatalf("reading took %s away: %v", suffix, err)
		}
		if suffix != "-shm" { // shared memory is bookkeeping, free to change
			before, _ := os.ReadFile(path + suffix)
			if string(after) != string(before) {
				t.Errorf("reading rewrote %s", suffix)
			}
		}
	}
}

func names(dir string) []string {
	entries, _ := os.ReadDir(dir)
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name()
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestOpenReadOnlySeesUncheckpointedWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.sqlite")
	writer := open(t, path)
	defer writer.Close()
	if _, err := writer.Exec(`CREATE TABLE items (id integer PRIMARY KEY); INSERT INTO items VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("a writer should leave writes in its -wal file: %v", err)
	}
	db, err := sqlitedb.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if count(t, db) != 1 {
		t.Fatal("rows in the write-ahead log were lost")
	}
	// Codex keeps writing while its sidecars exist; reads track the log.
	if _, err := writer.Exec(`INSERT INTO items VALUES (2)`); err != nil {
		t.Fatal(err)
	}
	if count(t, db) != 2 {
		t.Fatal("a later write-ahead entry was lost")
	}
}

func TestOpenReadOnlyMissingDatabase(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{filepath.Join(dir, "missing.sqlite"), ""} {
		db, err := sqlitedb.OpenReadOnly(path)
		if err == nil {
			db.Close()
			t.Errorf("OpenReadOnly(%q) succeeded for a missing file", path)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("OpenReadOnly(%q) = %v, want a not-exist error", path, err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a missing database was created: %v", entries)
	}
}
