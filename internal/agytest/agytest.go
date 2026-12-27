// Package agytest writes an Antigravity CLI (agy) store in the shape agy
// leaves behind: a WAL-mode summary index and one WAL-mode database per
// conversation, each closed without its -wal sidecar.
package agytest

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	Home string
	t    testing.TB
}

type Summary struct {
	ID, Title, Preview, Workspaces string
	Modified                       time.Time
	Headless                       bool
}

// New creates an empty store in a temp directory.
func New(t testing.TB) *Store {
	t.Helper()
	s := &Store{Home: filepath.Join(t.TempDir(), "antigravity-cli"), t: t}
	for _, dir := range []string{"conversations", "brain"} {
		if err := os.MkdirAll(filepath.Join(s.Home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s.IndexDB(`CREATE TABLE conversation_summaries (
		conversation_id text PRIMARY KEY, title text NOT NULL DEFAULT '',
		preview text NOT NULL DEFAULT '', step_count integer NOT NULL DEFAULT 0,
		last_modified_time datetime NOT NULL, workspace_uris text NOT NULL,
		status text NOT NULL DEFAULT '', non_top_level numeric NOT NULL DEFAULT false,
		raw_summary blob)`)
	return s
}

// IndexDB runs a statement against the summary index and closes it, leaving
// no sidecar behind, exactly as when agy has exited.
func (s *Store) IndexDB(query string, args ...any) {
	s.t.Helper()
	db := s.open(filepath.Join(s.Home, "conversation_summaries.db"))
	defer db.Close()
	if _, err := db.Exec(query, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *Store) open(path string) *sql.DB {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		s.t.Fatal(err)
	}
	s.exec(db, `PRAGMA journal_mode=WAL`)
	return db
}

func (s *Store) exec(db *sql.DB, query string, args ...any) {
	s.t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		s.t.Fatal(err)
	}
}

// Index adds a row to the summary index, with the timestamp in agy's format.
func (s *Store) Index(row Summary) {
	headless := 0
	if row.Headless {
		headless = 1
	}
	s.IndexDB(`INSERT INTO conversation_summaries
		(conversation_id, title, preview, last_modified_time, workspace_uris, status, non_top_level)
		VALUES (?, ?, ?, ?, ?, 'CASCADE_RUN_STATUS_IDLE', ?)`,
		row.ID, row.Title, row.Preview,
		row.Modified.UTC().Format("2006-01-02 15:04:05.000000-07:00"), row.Workspaces, headless)
}

// File returns the database path of a conversation.
func (s *Store) File(id string) string {
	return filepath.Join(s.Home, "conversations", id+".db")
}

// Conversation writes conversations/<id>.db with the workspace recorded in
// its protobuf metadata, as agy does, and returns the path.
func (s *Store) Conversation(id, workspace string) string {
	db := s.open(s.File(id))
	defer db.Close()
	s.exec(db, `CREATE TABLE trajectory_meta (trajectory_id text, cascade_id text,
		trajectory_type integer, source integer, PRIMARY KEY (trajectory_id))`)
	s.exec(db, `CREATE TABLE steps (idx integer, step_type integer NOT NULL DEFAULT 0,
		status integer NOT NULL DEFAULT 0, step_payload blob, PRIMARY KEY (idx))`)
	s.exec(db, `CREATE TABLE trajectory_metadata_blob (id text DEFAULT "main", data blob, PRIMARY KEY (id))`)
	s.exec(db, `INSERT INTO trajectory_metadata_blob VALUES ('main', ?)`, Metadata(workspace, id))
	return s.File(id)
}

// Metadata encodes trajectory metadata in the shape agy writes: the workspace
// URI nested one message deep and again at the top level, among values of
// every other wire type.
func Metadata(workspace, id string) []byte {
	uri := "file://" + filepath.ToSlash(workspace)
	var b []byte
	b = append(b, message(1, append(text(1, uri), number(11, 1)...))...)
	b = append(b, message(2, []byte{0x08, 0x93, 0x90, 0xbf, 0xd9, 0x06, 0x10, 0xe0, 0x95, 0x9f, 0xcb, 0x02})...)
	b = append(b, text(3, "38a10dc1-55e9-4ddf-b710-5706f9b203a6")...)
	b = append(b, text(6, id)...)
	b = append(b, text(7, uri)...)
	b = append(b, message(12, number(11, 1))...)
	b = append(b, fixed(13, 8)...)
	b = append(b, message(15, []byte{0xc4, 0xd0, 0x68, 0x88, 0x9c, 0xb6, 0x30, 0xa5})...)
	b = append(b, text(18, "default-cli-project")...)
	b = append(b, number(25, 2)...)
	b = append(b, fixed(26, 4)...)
	return b
}

func text(field int, value string) []byte {
	return append(header(field, 2, uint64(len(value))), value...)
}

func message(field int, payload []byte) []byte {
	return append(header(field, 2, uint64(len(payload))), payload...)
}

func number(field int, value uint64) []byte {
	return append(header(field, 0, 0), encode(value)...)
}

func fixed(field, size int) []byte {
	wire := 1 // 64-bit
	if size == 4 {
		wire = 5
	}
	return append(header(field, wire, 0), make([]byte, size)...)
}

// header writes a field's tag followed by its length when length-delimited.
func header(field, wire int, length uint64) []byte {
	b := encode(uint64(field<<3 | wire))
	if wire == 2 {
		b = append(b, encode(length)...)
	}
	return b
}

func encode(value uint64) []byte {
	var b []byte
	for value >= 0x80 {
		b = append(b, byte(value)|0x80)
		value >>= 7
	}
	return append(b, byte(value))
}

// Step renders one transcript line: content is null when empty, and each tool
// is the name of a call the model made in that step.
func Step(source, typ, createdAt, model, content string, tools ...string) string {
	step := map[string]any{"step_index": 0, "source": source, "type": typ, "status": "DONE", "created_at": createdAt}
	if model != "" {
		step["model"] = model
	}
	if len(tools) > 0 {
		var calls []any
		for _, name := range tools {
			// Arguments are raw JSON: a "model" in here is not the step's.
			calls = append(calls, map[string]any{"name": name, "args": map[string]any{"model": "decoy"}})
		}
		step["tool_calls"] = calls
	} else if content != "" {
		step["content"] = content
	} else {
		step["content"] = nil
	}
	line, err := json.Marshal(step)
	if err != nil {
		panic(err)
	}
	return string(line)
}

// UserInput renders the step agy writes for a prompt a person typed.
func UserInput(createdAt, prompt string) string {
	content := "<USER_REQUEST>\n" + prompt + "\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: then.\n</ADDITIONAL_METADATA>"
	return Step("USER_EXPLICIT", "USER_INPUT", createdAt, "", content)
}

// Transcript writes brain/<id>/.system_generated/logs/<name> and returns its
// path.
func (s *Store) Transcript(id, name string, lines ...string) string {
	path := filepath.Join(s.Home, "brain", id, ".system_generated", "logs", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		s.t.Fatal(err)
	}
	var data []byte
	for _, line := range lines {
		data = append(append(data, line...), '\n')
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		s.t.Fatal(err)
	}
	return path
}
