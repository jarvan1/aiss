package agyhistory_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/jarvan1/aiss/internal/agyhistory"
	"github.com/jarvan1/aiss/internal/agytest"
	"github.com/jarvan1/aiss/internal/session"
)

// writeDB creates a rollback-journal SQLite file (no sidecars) from query.
func writeDB(t *testing.T, path, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func TestSummariesReadsIndexWithoutWalSidecar(t *testing.T) {
	store := agytest.New(t)
	modified := time.Date(2026, 12, 26, 14, 1, 2, 368596000, time.UTC)
	store.Index(agytest.Summary{ID: "plain", Title: "Fix login", Preview: " why does login fail ",
		Workspaces: `["file:///work/app"]`, Modified: modified})
	store.Index(agytest.Summary{ID: "headless", Preview: "say OK",
		Workspaces: `["https://example.com/repo", "file:///work/other%20dir"]`, Modified: modified.Add(-time.Hour), Headless: true})
	store.Index(agytest.Summary{ID: "no-workspace", Preview: "orphan", Workspaces: `[]`})

	var got []string
	for id, summary := range agyhistory.Summaries(store.Home) {
		got = append(got, id+"="+summary.Title+"|"+summary.Preview+"|"+summary.Cwd+"|"+
			summary.Modified.Format(time.RFC3339Nano))
	}
	want := []string{
		"headless=|say OK|/work/other dir|2026-12-26T13:01:02.368596Z",
		"no-workspace=|orphan||0001-01-01T00:00:00Z",
		"plain=Fix login|why does login fail|/work/app|2026-12-26T14:01:02.368596Z",
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summaries = %q, want %q", got, want)
	}
	// agy leaves no sidecar; reading must not create one.
	if entries, _ := os.ReadDir(store.Home); len(entries) != 3 {
		t.Fatalf("reading the index changed the store: %v", entries)
	}
}

func TestSummariesTolerateUnusableIndex(t *testing.T) {
	empty := t.TempDir()
	if got := agyhistory.Summaries(empty); len(got) != 0 {
		t.Fatalf("missing index = %v, want none", got)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Fatalf("missing index created files: %v", entries)
	}

	// An older schema keeps the columns agy's own resume list needs.
	older := t.TempDir()
	writeDB(t, filepath.Join(older, "conversation_summaries.db"), `CREATE TABLE conversation_summaries (
		conversation_id text, preview text, workspace_uris text, last_modified_time text);
		INSERT INTO conversation_summaries VALUES ('old', 'older prompt', '["file:///work/old"]', '2026-12-26 14:01:02+00:00')`)
	got := agyhistory.Summaries(older)
	if s := got["old"]; len(got) != 1 || s.ID != "old" || s.Preview != "older prompt" || s.Cwd != "/work/old" ||
		!s.Modified.Equal(time.Date(2026, 12, 26, 14, 1, 2, 0, time.UTC)) {
		t.Fatalf("older schema = %#v", got)
	}

	// Without the ID column, or when the file isn't a database, nothing is known.
	rekeyed := t.TempDir()
	writeDB(t, filepath.Join(rekeyed, "conversation_summaries.db"),
		`CREATE TABLE conversation_summaries (id text, preview text)`)
	if got := agyhistory.Summaries(rekeyed); len(got) != 0 {
		t.Fatalf("index without conversation_id = %v, want none", got)
	}
	junk := t.TempDir()
	if err := os.WriteFile(filepath.Join(junk, "conversation_summaries.db"), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := agyhistory.Summaries(junk); len(got) != 0 {
		t.Fatalf("unreadable index = %v, want none", got)
	}
	if got := agyhistory.Summaries(""); len(got) != 0 {
		t.Fatalf("no home = %v, want none", got)
	}
}

func TestWorkspaceReadsConversationWithoutSidecar(t *testing.T) {
	store := agytest.New(t)
	workspace := filepath.Join(store.Home, "work", "app")
	if got := agyhistory.Workspace(store.Conversation("c1", workspace)); got != workspace {
		t.Fatalf("workspace = %q, want %q", got, workspace)
	}
	// Nothing agy can resume from yields no workspace rather than a guess.
	bare := filepath.Join(store.Home, "conversations", "bare.db")
	writeDB(t, bare, `CREATE TABLE unrelated (x text)`)
	junk := filepath.Join(store.Home, "conversations", "junk.db")
	if err := os.WriteFile(junk, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{bare, junk, filepath.Join(store.Home, "conversations", "missing.db"), ""} {
		if got := agyhistory.Workspace(path); got != "" {
			t.Errorf("Workspace(%q) = %q, want none", path, got)
		}
	}
}

func TestTranscriptPrefersTheModelLog(t *testing.T) {
	store := agytest.New(t)
	if got := agyhistory.Transcript(store.Home, "c"); got != "" {
		t.Fatalf("no transcript yet = %q", got)
	}
	full := store.Transcript("c", "transcript_full.jsonl", "{}")
	if got := agyhistory.Transcript(store.Home, "c"); got != full {
		t.Fatalf("fallback = %q, want %q", got, full)
	}
	log := store.Transcript("c", "transcript.jsonl", "{}")
	if got := agyhistory.Transcript(store.Home, "c"); got != log {
		t.Fatalf("transcript = %q, want %q", got, log)
	}
	for home, id := range map[string]string{store.Home: "unknown", "": "c"} {
		if got := agyhistory.Transcript(home, id); got != "" {
			t.Errorf("Transcript(%q, %q) = %q, want none", home, id, got)
		}
	}
}

func TestUserRequestUnwrapsWhatThePersonTyped(t *testing.T) {
	cases := map[string]string{
		"<USER_REQUEST>\nfix the bug\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nlocal time\n</ADDITIONAL_METADATA>": "fix the bug",
		"<USER_REQUEST>\nline one\nline two\n</USER_REQUEST>":                                                     "line one\nline two",
		"<USER_REQUEST>fix it</USER_REQUEST>":                                                                     "fix it",
		"<USER_REQUEST>\nstill typing":                                                                            "still typing",
		"  plain prompt  ":                                                                                        "plain prompt",
		"<USER_REQUEST>\n</USER_REQUEST>":                                                                         "",
		"":                                                                                                        "",
	}
	for content, want := range cases {
		if got := agyhistory.UserRequest(content); got != want {
			t.Errorf("UserRequest(%q) = %q, want %q", content, got, want)
		}
	}
}

func TestFirstPromptIsTheFirstThingAPersonTyped(t *testing.T) {
	store := agytest.New(t)
	path := store.Transcript("c", "transcript.jsonl",
		agytest.Step("SYSTEM", "SYSTEM_MESSAGE", "2026-12-26T14:00:29Z", "", "not from the user"),
		agytest.UserInput("2026-12-26T14:00:57Z", "real question"),
		agytest.UserInput("2026-12-26T14:01:30Z", "follow-up"),
	)
	if got := agyhistory.FirstPrompt(path); got != "real question" {
		t.Fatalf("FirstPrompt = %q, want %q", got, "real question")
	}
	empty := store.Transcript("none", "transcript.jsonl", agytest.Step("MODEL", "GENERIC", "2026-12-26T14:00:59Z", "", "output"))
	for _, transcript := range []string{empty, ""} {
		if got := agyhistory.FirstPrompt(transcript); got != "" {
			t.Errorf("FirstPrompt(%q) = %q, want none", transcript, got)
		}
	}
}

func TestLastModelIsTheLastStepModel(t *testing.T) {
	store := agytest.New(t)
	path := store.Transcript("c", "transcript.jsonl",
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T13:58:43Z", "gemini-neon-high", "earlier answer"),
		// A tool call carries its arguments as raw JSON: a "model" in there
		// belongs to the tool, not to the step.
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T14:00:57Z", "", "", "run_command"),
		agytest.Step("MODEL", "GENERIC", "2026-12-26T14:00:59Z", "", "output"),
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T14:00:59Z", "claude-sonnet-5-5-low", "final answer"),
	)
	if got := agyhistory.LastModel(path); got != "claude-sonnet-5-5-low" {
		t.Fatalf("LastModel = %q, want the last answering model", got)
	}
	// agy appends line by line, so the last line can be half-written.
	torn := filepath.Join(t.TempDir(), "transcript.jsonl")
	line := agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T13:58:43Z", "claude-sonnet-5-5-low", "answer")
	if err := os.WriteFile(torn, []byte(line+"\n"+`{"step_index":1,"source":"MODEL","type":"PLANNER_R`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := agyhistory.LastModel(torn); got != "claude-sonnet-5-5-low" {
		t.Fatalf("a torn last line changed the model: %q", got)
	}
	if got := agyhistory.LastModel(""); got != "" {
		t.Fatalf("no transcript = %q", got)
	}
}

func TestURIPath(t *testing.T) {
	cases := map[string]string{
		"file:///work/app":          "/work/app",
		"file://localhost/work/app": "/work/app",
		"file:/work/app":            "/work/app",
		"file:///work/other%20dir":  "/work/other dir",
		"https://example.com/x":     "",
		"file://server/share/x":     "",
		"file://":                   "",
		"work/app":                  "",
		"/plain/path":               "",
	}
	for uri, want := range cases {
		if got := agyhistory.URIPath(uri); got != want {
			t.Errorf("URIPath(%q) = %q, want %q", uri, got, want)
		}
	}
	drive := "/C:/Users/x"
	if runtime.GOOS == "windows" {
		drive = `C:\Users\x`
	}
	if got := agyhistory.URIPath("file:///C:/Users/x"); got != filepath.FromSlash(drive) {
		t.Errorf("drive URI = %q, want %q", got, drive)
	}
}

func TestLocateDerivesHomeAndID(t *testing.T) {
	cases := []struct {
		s        session.Session
		home, id string
	}{
		{session.Session{AgyHome: "/h", ID: "c", File: "/elsewhere/c.db"}, "/h", "c"},
		{session.Session{File: "/h/conversations/c.db"}, "/h", "c"},
		{session.Session{File: "/x/c.db"}, "", "c"},
		{session.Session{}, "", ""},
	}
	for _, c := range cases {
		home, id := agyhistory.Locate(c.s)
		if home != c.home || id != c.id {
			t.Errorf("Locate(%#v) = %q, %q; want %q, %q", c.s, home, id, c.home, c.id)
		}
	}
}

func TestDirFlagSelectsOnlySiblingsOfTheDefault(t *testing.T) {
	gemini := filepath.Join(session.Home(), ".gemini")
	cases := map[string]string{
		filepath.Join(gemini, "antigravity-cli"):     "",
		filepath.Join(gemini, "antigravity-cli-alt"): "--app_data_dir=antigravity-cli-alt",
		filepath.Join(gemini, "nested", "alt"):       "",
		filepath.Join("/tmp", "antigravity-cli-alt"): "",
		gemini: "",
		"":     "",
	}
	for home, want := range cases {
		if got := agyhistory.DirFlag(home); got != want {
			t.Errorf("DirFlag(%q) = %q, want %q", home, got, want)
		}
	}
}

func TestIsConversationID(t *testing.T) {
	for id, ok := range map[string]bool{
		"e2dbe105-ba69-4f1f-bb1a-32df8c57032b": true,
		"02A553D0-80CF-4239-88BD-57E2DC57967B": true,
		"--older-than=0":                       false,
		"":                                     false,
		"e2dbe105-ba69-4f1f-bb1a-32df8c5703":   false,
		"e2dbe105ba694f1fbb1a32df8c57032b":     false,
	} {
		if got := agyhistory.IsConversationID(id); got != ok {
			t.Errorf("IsConversationID(%q) = %v", id, got)
		}
	}
}
