package preview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jarvan1/aiss/internal/agytest"
	"github.com/jarvan1/aiss/internal/session"
)

func TestAgyPreviewRendersTranscriptSteps(t *testing.T) {
	store := agytest.New(t)
	cwd := t.TempDir()
	file := store.Conversation("c", cwd)
	store.Transcript("c", "transcript.jsonl",
		agytest.Step("SYSTEM", "SYSTEM_MESSAGE", "2026-12-26T14:00:29Z", "", "The following is a <SYSTEM_MESSAGE> not actually sent by the user."),
		agytest.UserInput("2026-12-26T14:00:57Z", "Read notes.txt"),
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T14:00:57Z", "claude-sonnet-5-5-low", "", "read_file"),
		agytest.Step("MODEL", "GENERIC", "2026-12-26T14:00:59Z", "", "TOOL-OUTPUT first line of notes"),
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T14:00:59Z", "claude-sonnet-5-5-low", "The first line is \"first line of notes\"."),
	)
	s := session.Session{Provider: "agy", ID: "c", File: file, Cwd: cwd, AgyHome: store.Home, Name: "Notes lookup"}

	plain := ansi.Strip(Preview(s, 400)) // wide enough for the temp path
	for _, want := range []string{
		"agy · claude-sonnet-5-5-low",
		"Name: Notes lookup",
		"📁 " + session.Tilde(cwd),
		"🕐 2026-12-26 14:00 →", // timestamps are UTC, like the other providers
		"1 user · 2 assistant",
		"▶ USER\nRead notes.txt",
		"◀ ASSISTANT\n🔧 read_file\n↩  [tool result]",
		"◀ ASSISTANT\nThe first line is",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("preview missing %q: %q", want, plain)
		}
	}
	if strings.Index(plain, "Read notes.txt") > strings.Index(plain, "🔧 read_file") ||
		strings.Index(plain, "🔧 read_file") > strings.Index(plain, "The first line is") {
		t.Fatal("preview steps are out of order")
	}
	// System notices aren't conversation, and tool output is summarized rather
	// than dumped.
	for _, unwanted := range []string{"SYSTEM_MESSAGE", "ADDITIONAL_METADATA", "TOOL-OUTPUT"} {
		if strings.Contains(plain, unwanted) {
			t.Errorf("preview includes %q", unwanted)
		}
	}

	// `aiss preview agy <file>` passes the database path alone.
	s.Cwd, s.AgyHome, s.Name = "", "", ""
	plain = ansi.Strip(Preview(s, 400))
	if !strings.Contains(plain, "📁 "+session.Tilde(cwd)) || !strings.Contains(plain, "▶ USER\nRead notes.txt") {
		t.Fatalf("file-only preview lost the workspace or transcript: %q", plain)
	}
}

func TestAgyPreviewWithoutTranscriptShowsTheIndexedPrompt(t *testing.T) {
	store := agytest.New(t)
	cwd := t.TempDir()
	s := session.Session{Provider: "agy", ID: "c", File: store.Conversation("c", cwd), AgyHome: store.Home,
		Cwd: cwd, Preview: "indexed prompt"}
	view := func() string { return ansi.Strip(Preview(s, 80)) }
	if got := view(); !strings.Contains(got, "▶ USER\nindexed prompt") || strings.Contains(got, "🔧") {
		t.Fatalf("indexed prompt not shown as the only turn: %q", got)
	}
	for _, want := range []string{"agy · ?", "🕐 ? → ?  (?)", "0 user · 0 assistant"} {
		if got := view(); !strings.Contains(got, want) {
			t.Errorf("header missing %q: %q", want, got)
		}
	}
	store.Transcript("c", "transcript.jsonl",
		agytest.UserInput("2026-12-26T14:00:57Z", "typed prompt"),
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T14:01:00Z", "gemini-neon-high", "typed answer"))
	if got := view(); !strings.Contains(got, "▶ USER\ntyped prompt") || !strings.Contains(got, "typed answer") ||
		strings.Contains(got, "indexed prompt") || !strings.Contains(got, "agy · gemini-neon-high") {
		t.Errorf("transcript once present: %q", got)
	}
}
