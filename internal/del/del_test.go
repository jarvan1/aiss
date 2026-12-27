package del

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarvan1/aiss/internal/session"
)

func TestBuildPlanClaudeIncludesSidecars(t *testing.T) {
	home := session.Home()
	dirs := session.Dirs{Claude: filepath.Join(home, ".claude", "projects")}
	s := session.Session{
		Provider: "claude",
		ID:       "abc-123",
		File:     filepath.Join(home, ".claude", "projects", "-p-x", "abc-123.jsonl"),
	}
	p, err := BuildPlan(s, dirs)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(home, ".claude", "projects", "-p-x", "abc-123.jsonl"),
		filepath.Join(home, ".claude", "session-env", "abc-123"),
		filepath.Join(home, ".claude", "file-history", "abc-123"),
	}
	if strings.Join(p.Paths(), "|") != strings.Join(want, "|") {
		t.Errorf("paths:\n got %v\nwant %v", p.Paths(), want)
	}
	if len(p.NativeCmd()) != 0 {
		t.Errorf("claude should have no native cmd, got %v", p.NativeCmd())
	}
}

func TestBuildPlanCodexPrefersNativeCmd(t *testing.T) {
	home := session.Home()
	s := session.Session{
		Provider:        "codex",
		ID:              "uuid-9",
		File:            filepath.Join(home, ".codex", "sessions", "2026", "07", "01", "rollout-x.jsonl"),
		CodexHome:       filepath.Join(home, ".codex-work"),
		CodexSQLiteHome: filepath.Join(home, ".codex"),
	}
	p, err := BuildPlan(s, session.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.NativeCmd(); len(got) != 5 || got[0] != "codex" || got[1] != "--no-daemon" || got[2] != "delete" || got[3] != "--force" || got[4] != "uuid-9" {
		t.Errorf("native cmd = %v, want [codex --no-daemon delete --force uuid-9]", got)
	}
	if got := p.Paths(); len(got) != 2 || got[0] != s.File || got[1] != s.File+".zst" {
		t.Errorf("codex should remove plain and compressed rollouts, got %v", got)
	}
	wantEnv := []string{"CODEX_HOME=" + filepath.Join(home, ".codex-work"), "CODEX_SQLITE_HOME=" + filepath.Join(home, ".codex")}
	if strings.Join(p.NativeEnv(), "|") != strings.Join(wantEnv, "|") {
		t.Errorf("native env = %v, want %v", p.NativeEnv(), wantEnv)
	}
}

func TestBuildPlanCodexCompressedRollout(t *testing.T) {
	path := filepath.Join(session.Home(), ".codex", "sessions", "2026", "10", "10", "rollout-test.jsonl.zst")
	p, err := BuildPlan(session.Session{Provider: "codex", ID: "test", File: path}, session.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Paths(); len(got) != 2 || got[0] != path || got[1] != strings.TrimSuffix(path, ".zst") {
		t.Fatalf("compressed deletion plan = %v", got)
	}
}

func TestBuildPlanCopilotAndGeminiRemoveDir(t *testing.T) {
	home := session.Home()
	cop := session.Session{Provider: "copilot", ID: "u", File: filepath.Join(home, ".copilot", "session-state", "u", "events.jsonl")}
	p, _ := BuildPlan(cop, session.Dirs{})
	if len(p.Paths()) != 1 || filepath.Base(p.Paths()[0]) != "u" {
		t.Errorf("copilot should remove the session dir, got %v", p.Paths())
	}

	gem := session.Session{Provider: "gemini", ID: "h", File: filepath.Join(home, ".gemini", "tmp", "h", "logs.json")}
	p, _ = BuildPlan(gem, session.Dirs{})
	if len(p.Paths()) != 1 || filepath.Base(p.Paths()[0]) != "h" {
		t.Errorf("gemini should remove the tmp dir, got %v", p.Paths())
	}
}

func TestBuildPlanAgyPrefersNativeClean(t *testing.T) {
	id := "e2dbe105-ba69-4f1f-bb1a-32df8c57032b"
	home := filepath.Join(session.Home(), ".gemini", "antigravity-cli")
	s := session.Session{Provider: "agy", ID: id, File: filepath.Join(home, "conversations", id+".db"), AgyHome: home}
	p, err := BuildPlan(s, session.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	wantNative := []string{"agy", "conversations", "clean", "--yes", id}
	wantPaths := []string{s.File, filepath.Join(home, "brain", id)}
	if strings.Join(p.NativeCmd(), " ") != strings.Join(wantNative, " ") {
		t.Errorf("native cmd = %v, want %v", p.NativeCmd(), wantNative)
	}
	if strings.Join(p.Paths(), "|") != strings.Join(wantPaths, "|") {
		t.Errorf("paths = %v, want %v", p.Paths(), wantPaths)
	}

	// A store beside agy's default is named for it; home and id are derived
	// from the file when the session doesn't record them.
	alt := filepath.Join(session.Home(), ".gemini", "antigravity-cli-alt")
	file := filepath.Join(alt, "conversations", id+".db")
	p, err = BuildPlan(session.Session{Provider: "agy", File: file}, session.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	wantNative = []string{"agy", "--app_data_dir=antigravity-cli-alt", "conversations", "clean", "--yes", id}
	wantPaths = []string{file, filepath.Join(alt, "brain", id)}
	if strings.Join(p.NativeCmd(), " ") != strings.Join(wantNative, " ") {
		t.Errorf("native cmd = %v, want %v", p.NativeCmd(), wantNative)
	}
	if strings.Join(p.Paths(), "|") != strings.Join(wantPaths, "|") {
		t.Errorf("paths = %v, want %v", p.Paths(), wantPaths)
	}
}

func TestBuildPlanAgyOnlyPassesAConversationID(t *testing.T) {
	home := filepath.Join(session.Home(), ".gemini", "antigravity-cli")
	// agy reads an argument after the ids as another id, so a name that is one
	// of its selection options must never reach the command.
	s := session.Session{Provider: "agy", ID: "--older-than=0",
		File: filepath.Join(home, "conversations", "--older-than=0.db"), AgyHome: home}
	p, err := BuildPlan(s, session.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.NativeCmd()) != 0 {
		t.Errorf("native cmd = %v, want none", p.NativeCmd())
	}
	if want := strings.Join([]string{s.File, filepath.Join(home, "brain", s.ID)}, "|"); strings.Join(p.Paths(), "|") != want {
		t.Errorf("paths = %v, want %v", p.Paths(), want)
	}

	// Outside the home directory only agy itself may delete.
	away := filepath.Join(t.TempDir(), "conversations", "e2dbe105-ba69-4f1f-bb1a-32df8c57032b.db")
	p, err = BuildPlan(session.Session{Provider: "agy", ID: "e2dbe105-ba69-4f1f-bb1a-32df8c57032b", File: away}, session.Dirs{})
	if err != nil || len(p.Paths()) != 0 || p.NativeCmd()[len(p.NativeCmd())-1] != "e2dbe105-ba69-4f1f-bb1a-32df8c57032b" {
		t.Errorf("store outside home = %#v, %v", p, err)
	}
}

func TestBuildPlanUnknownProvider(t *testing.T) {
	if _, err := BuildPlan(session.Session{Provider: "nope"}, session.Dirs{}); err == nil {
		t.Error("expected error for unknown provider")
	}
}

func TestGuardRejectsShallowAndOutsideHome(t *testing.T) {
	home := session.Home()
	bad := []string{
		"",                             // empty
		"relative/path",                // not absolute
		home,                           // home itself
		filepath.Join(home, ".claude"), // one segment deep
		filepath.Join(home, ".claude", "projects"), // two segments deep
		"/etc/passwd",             // outside home
		filepath.Join(home, ".."), // escapes home
	}
	for _, b := range bad {
		if guardOK(b) {
			t.Errorf("guardOK(%q) = true, want false", b)
		}
	}
	good := filepath.Join(home, ".claude", "projects", "-p", "u.jsonl")
	if !guardOK(good) {
		t.Errorf("guardOK(%q) = false, want true", good)
	}
}
