package scan

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jarvan1/aiss/internal/agytest"
	"github.com/jarvan1/aiss/internal/session"
)

func TestScanAgyListsIndexedAndUnindexedConversations(t *testing.T) {
	store := agytest.New(t)
	cwd := t.TempDir()
	gone := filepath.Join(t.TempDir(), "deleted")
	uri := func(path string) string { return `["file://` + filepath.ToSlash(path) + `"]` }
	base := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)

	indexed := "11111111-1111-4111-8111-111111111111"
	headless := "22222222-2222-4222-8222-222222222222"
	unindexed := "33333333-3333-4333-8333-333333333333"
	bare := "44444444-4444-4444-8444-444444444444"
	lost := "55555555-5555-4555-8555-555555555555"

	// The index knows more than the file's timestamp: its row is newer.
	file := store.Conversation(indexed, cwd)
	store.Index(agytest.Summary{ID: indexed, Title: "Tidy README", Preview: "tidy the readme",
		Workspaces: uri(cwd), Modified: base.Add(2 * time.Minute)})
	touch(t, file, base.Add(-time.Hour))

	// agy hides headless (`agy -p`) conversations from its own picker; they
	// resume just the same, so they stay listed.
	file = store.Conversation(headless, cwd)
	store.Index(agytest.Summary{ID: headless, Preview: "say OK", Workspaces: uri(cwd), Headless: true})
	touch(t, file, base.Add(90*time.Second))

	// Not in the index: the conversation's own files say where and what.
	file = store.Conversation(unindexed, cwd)
	store.Transcript(unindexed, "transcript.jsonl", agytest.UserInput("2026-12-26T13:58:43Z", "first line\nsecond line"))
	touch(t, file, base.Add(30*time.Second))

	// Indexed without a preview: the prompt comes from the transcript.
	file = store.Conversation(bare, cwd)
	store.Index(agytest.Summary{ID: bare, Workspaces: uri(cwd), Modified: base.Add(3 * time.Minute)})
	store.Transcript(bare, "transcript.jsonl", agytest.UserInput("2026-12-26T13:58:43Z", "question from the log"))
	touch(t, file, base.Add(-time.Hour))

	file = store.Conversation(lost, gone)
	store.Index(agytest.Summary{ID: lost, Preview: "lost cause", Workspaces: uri(gone)})
	touch(t, file, base)

	// Neither a conversation agy wrote nor listed.
	junk := filepath.Join(store.Home, "conversations", "notes.db")
	if err := os.WriteFile(junk, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Home, "conversations", "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	kept := scanAgy(store.Home, true)
	byID := map[string]session.Session{}
	for _, s := range kept {
		byID[s.ID] = s
	}
	if len(kept) != 5 || byID[lost].Cwd != gone {
		t.Fatalf("keepMissing lost the session whose directory is gone: %#v", kept)
	}
	byID[lost] = session.Session{}
	for id, want := range map[string]struct {
		preview, name string
		modified      time.Time
	}{
		indexed:   {"tidy the readme", "Tidy README", base.Add(2 * time.Minute)},
		headless:  {"say OK", "", base.Add(90 * time.Second)},
		bare:      {"question from the log", "", base.Add(3 * time.Minute)},
		unindexed: {"first line second line", "", base.Add(30 * time.Second)},
	} {
		s := byID[id]
		if s.Provider != "agy" || s.Cwd != cwd || s.File != store.File(id) || s.AgyHome != store.Home ||
			s.Preview != want.preview || s.Name != want.name || !s.ModTime.Equal(want.modified) {
			t.Errorf("%s = %#v, want preview %q, name %q, modified %s", id, s, want.preview, want.name, want.modified)
		}
	}

	// The picker merges every provider into one list, newest first.
	dirs := session.Dirs{Agy: store.Home}
	got := Scan(dirs, false)
	var ids []string
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	// File name order differs: 1111, 2222, 3333, 4444.
	if want := []string{bare, indexed, headless, unindexed}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("Scan order = %v, want %v", ids, want)
	}
	if all := Scan(session.Dirs{}, false); len(all) != 0 {
		t.Fatalf("Scan without an agy store = %#v", all)
	}
}

func TestScanAgyLeavesNoStoreBehind(t *testing.T) {
	for _, home := range []string{"", filepath.Join(t.TempDir(), "missing"), t.TempDir()} {
		if got := scanAgy(home, false); got != nil {
			t.Errorf("scanAgy(%q) = %#v, want none", home, got)
		}
	}
}

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}
