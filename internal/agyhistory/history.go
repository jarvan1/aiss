// Package agyhistory reads the Antigravity CLI's (agy) local conversation
// store: one SQLite file per conversation under conversations/, a transcript
// log under brain/, and a SQLite index of conversation summaries. All
// connections are read-only; agy remains responsible for its own schema
// migrations.
package agyhistory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/jarvan1/aiss/internal/session"
	"github.com/jarvan1/aiss/internal/sqlitedb"
)

// Summary is what agy's index knows about a conversation.
type Summary struct {
	ID, Title, Preview, Cwd string
	Modified                time.Time
}

// Summaries reads agy's conversation index, keyed by conversation ID. An
// unreadable or older database yields an empty map, and callers fall back to
// each conversation's own files.
func Summaries(home string) map[string]Summary {
	out := make(map[string]Summary)
	db, err := sqlitedb.OpenReadOnly(filepath.Join(home, "conversation_summaries.db"))
	if err != nil {
		return out
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Inspect only column names, so a missing newer column or an older schema
	// never disables the index.
	rows, err := db.QueryContext(ctx, `SELECT * FROM conversation_summaries LIMIT 0`)
	if err != nil {
		return out
	}
	columns, err := rows.Columns()
	rows.Close()
	if err != nil {
		return out
	}
	has := make(map[string]bool, len(columns))
	for _, column := range columns {
		has[column] = true
	}
	if !has["conversation_id"] {
		return out
	}
	var selected []string
	for _, column := range []string{"conversation_id", "title", "preview", "workspace_uris", "last_modified_time"} {
		if has[column] {
			selected = append(selected, column)
		}
	}
	rows, err = db.QueryContext(ctx, `SELECT `+strings.Join(selected, `, `)+` FROM conversation_summaries`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, title, preview, workspaces, modified sql.NullString
		values := make([]any, len(selected))
		for i, column := range selected {
			switch column {
			case "conversation_id":
				values[i] = &id
			case "title":
				values[i] = &title
			case "preview":
				values[i] = &preview
			case "workspace_uris":
				values[i] = &workspaces
			case "last_modified_time":
				values[i] = &modified
			}
		}
		if err := rows.Scan(values...); err != nil || id.String == "" {
			continue
		}
		out[id.String] = Summary{ID: id.String, Title: strings.TrimSpace(title.String),
			Preview: strings.TrimSpace(preview.String), Cwd: firstWorkspace(workspaces.String),
			Modified: parseTime(modified.String)}
	}
	return out
}

func firstWorkspace(raw string) string {
	var uris []string
	if json.Unmarshal([]byte(raw), &uris) != nil {
		uris = []string{raw}
	}
	for _, uri := range uris {
		if path := URIPath(uri); path != "" {
			return path
		}
	}
	return ""
}

// URIPath converts a file:// URI to a local path. Other schemes, and files on
// another host, have no path on this machine.
func URIPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") {
		return ""
	}
	path := u.Path
	if path == "" {
		path = u.Opaque // file:/path names no authority
	}
	if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:] // file:///C:/dir → C:/dir
	}
	return filepath.FromSlash(path)
}

func parseTime(s string) time.Time {
	// agy writes Python-style datetimes: "2026-12-26 14:01:02.368596+00:00".
	for _, layout := range []string{"2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return session.ParseTime(s)
}

// Workspace reads the workspace a conversation recorded for itself, for
// conversations the index doesn't list. The metadata is a protobuf message;
// rather than depend on its field numbers, every nested length-delimited
// string is visited and the first file URI wins.
func Workspace(path string) string {
	db, err := sqlitedb.OpenReadOnly(path)
	if err != nil {
		return ""
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var data []byte
	if db.QueryRowContext(ctx, `SELECT data FROM trajectory_metadata_blob WHERE id='main'`).Scan(&data) != nil {
		return ""
	}
	return firstFileURI(data, 8)
}

var fileScheme = []byte("file://")

// firstFileURI walks a protobuf message up to depth levels deep.
func firstFileURI(b []byte, depth int) string {
	for len(b) > 0 {
		tag, n, ok := varint(b)
		if !ok || tag>>3 == 0 {
			return ""
		}
		b = b[n:]
		var payload []byte
		switch tag & 7 {
		case 0: // varint
			_, n, ok = varint(b)
		case 1: // 64-bit
			n, ok = 8, len(b) >= 8
		case 2: // length-delimited
			var size uint64
			size, n, ok = varint(b)
			if !ok || size > uint64(len(b)-n) {
				return ""
			}
			payload = b[n : n+int(size)]
			n += int(size)
		case 5: // 32-bit
			n, ok = 4, len(b) >= 4
		default:
			return ""
		}
		if !ok {
			return ""
		}
		b = b[n:]
		if len(payload) == 0 {
			continue
		}
		if bytes.HasPrefix(payload, fileScheme) {
			return URIPath(string(payload))
		}
		// Not a URI: a nested message, or an unrelated string that fails to
		// parse as one.
		if depth > 0 {
			if uri := firstFileURI(payload, depth-1); uri != "" {
				return uri
			}
		}
	}
	return ""
}

// varint decodes the protobuf varint at the start of b. ok is false when it is
// truncated or longer than 64 bits.
func varint(b []byte) (v uint64, n int, ok bool) {
	for shift := uint(0); shift < 64; shift += 7 {
		if n >= len(b) {
			return 0, n, false
		}
		c := b[n]
		n++
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v, n, true
		}
	}
	return 0, n, false
}

// Locate returns the app data dir and conversation ID a session refers to.
// Scanning records both; `aiss preview agy <file>` supplies only the database.
func Locate(s session.Session) (home, id string) {
	home, id = s.AgyHome, s.ID
	if home == "" && filepath.Base(filepath.Dir(s.File)) == "conversations" {
		home = filepath.Dir(filepath.Dir(s.File))
	}
	if id == "" && s.File != "" {
		id = strings.TrimSuffix(filepath.Base(s.File), ".db")
	}
	return home, id
}

var reConversationID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// IsConversationID reports whether id has the UUID shape agy assigns. It gates
// the id being passed to agy as a command-line argument.
func IsConversationID(id string) bool { return reConversationID.MatchString(id) }

// DirFlag returns the option agy needs to open a conversation stored outside
// its default app data dir, or "" for the default. agy names such a directory
// relative to ~/.gemini (--app_data_dir=<name>), so one kept anywhere else
// cannot be selected.
func DirFlag(home string) string {
	root := filepath.Join(session.Home(), ".gemini")
	home = filepath.Clean(home)
	if home == "." || filepath.Dir(home) != root || filepath.Base(home) == "antigravity-cli" {
		return ""
	}
	return "--app_data_dir=" + filepath.Base(home)
}

// Transcript returns the log agy keeps for a conversation, or "" when it has
// none. transcript.jsonl records what was sent to the model; transcript_full
// adds response ids and stands in when the first is missing.
func Transcript(home, id string) string {
	if home == "" || id == "" {
		return ""
	}
	logs := filepath.Join(home, "brain", id, ".system_generated", "logs")
	for _, name := range []string{"transcript.jsonl", "transcript_full.jsonl"} {
		if path := filepath.Join(logs, name); fileExists(path) {
			return path
		}
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Step is one line of a transcript.
type Step struct {
	Source    string // USER_EXPLICIT | MODEL | SYSTEM
	Type      string // USER_INPUT | PLANNER_RESPONSE | GENERIC | SYSTEM_MESSAGE
	CreatedAt string `json:"created_at"`
	Model     string
	Content   string
	ToolCalls []struct {
		Name string `json:"name"`
	} `json:"tool_calls"`
}

// Steps streams a transcript in order. fn returns false to stop early.
func Steps(path string, fn func(Step) bool) {
	if path == "" {
		return
	}
	_ = session.EachLine(path, func(raw []byte) bool {
		var step Step
		if json.Unmarshal(raw, &step) != nil {
			return true // a torn final line is still being written
		}
		return fn(step)
	})
}

// UserRequest extracts what a person typed from a USER_INPUT step, which agy
// wraps together with metadata it adds itself.
func UserRequest(content string) string {
	const open, close = "<USER_REQUEST>", "</USER_REQUEST>"
	_, after, found := strings.Cut(content, open)
	if !found {
		return strings.TrimSpace(content)
	}
	if request, _, done := strings.Cut(after, close); done {
		return strings.TrimSpace(request)
	}
	return strings.TrimSpace(after)
}

// FirstPrompt returns the first thing a person typed in a transcript.
func FirstPrompt(transcript string) string {
	var prompt string
	Steps(transcript, func(step Step) bool {
		if step.Source == "USER_EXPLICIT" && step.Type == "USER_INPUT" {
			prompt = UserRequest(step.Content)
		}
		return prompt == ""
	})
	return prompt
}

// LastModel returns the model a conversation last answered with, or "" when
// unknown. Each line is decoded only up to its "model" member, which keeps
// this quick on long transcripts.
func LastModel(transcript string) string {
	var model string
	_ = session.EachLine(transcript, func(raw []byte) bool {
		if m := lineModel(raw); m != "" {
			model = m
		}
		return true
	})
	return model
}

func lineModel(line []byte) string {
	dec := json.NewDecoder(bytes.NewReader(line))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return ""
	}
	for dec.More() {
		token, err := dec.Token() // an object key
		if err != nil {
			return ""
		}
		if key, ok := token.(string); ok && key == "model" {
			var model string
			if dec.Decode(&model) != nil {
				return ""
			}
			return model
		}
		var skipped json.RawMessage
		if dec.Decode(&skipped) != nil {
			return ""
		}
	}
	return ""
}
