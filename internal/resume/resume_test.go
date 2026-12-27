package resume

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarvan1/aiss/internal/agytest"
	"github.com/jarvan1/aiss/internal/session"
	"github.com/klauspost/compress/zstd"
)

func TestResumeCompressedCodexPreservesIDModelAndProfile(t *testing.T) {
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	path := filepath.Join(t.TempDir(), "rollout-model.jsonl.zst")
	data := []byte("{\"type\":\"turn_context\",\"payload\":{\"model\":\"fixture-model\"}}\n")
	if err := os.WriteFile(path, encoder.EncodeAll(data, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := PlanResume(session.Session{
		Provider: "codex", ID: "01a1244c-57e6-7660-9f1f-b18f18798936", File: path,
		Cwd: "/tmp/project", CodexHome: "/profiles/work", CodexSQLiteHome: "/shared",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "( cd '/tmp/project' && CODEX_HOME='/profiles/work' CODEX_SQLITE_HOME='/shared' codex '--no-daemon' 'resume' '01a1244c-57e6-7660-9f1f-b18f18798936' '-m' 'fixture-model' )"
	if got := p.Shell(); got != want {
		t.Fatalf("compressed resume = %q, want %q", got, want)
	}
}

func TestResumeAgyKeepsTheConversationModel(t *testing.T) {
	store := agytest.New(t)
	id := "e2dbe105-ba69-4f1f-bb1a-32df8c57032b"
	store.Transcript(id, "transcript.jsonl",
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T13:58:43Z", "gemini-neon-high", "earlier answer"),
		agytest.Step("MODEL", "PLANNER_RESPONSE", "2026-12-26T14:00:59Z", "claude-sonnet-5-5-low", "final answer"))
	s := session.Session{Provider: "agy", ID: id, Cwd: "/tmp/project", AgyHome: store.Home, File: store.File(id)}
	p, err := PlanResume(s)
	if err != nil {
		t.Fatal(err)
	}
	want := "( cd '/tmp/project' && agy '--conversation' '" + id + "' '--model' 'claude-sonnet-5-5-low' )"
	if got := p.Shell(); got != want {
		t.Fatalf("shell:\n got %q\nwant %q", got, want)
	}
	want = "Push-Location '/tmp/project'; try { & 'agy' '--conversation' '" + id + "' '--model' 'claude-sonnet-5-5-low' } finally { Pop-Location }"
	if got := p.PowerShell(); got != want {
		t.Fatalf("PowerShell:\n got %q\nwant %q", got, want)
	}

	// Without a transcript the model is unknown, and agy's own choice stands.
	s.ID, s.File = "no-log", ""
	p, err = PlanResume(s)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := p.Shell(), "( cd '/tmp/project' && agy '--conversation' 'no-log' )"; got != want {
		t.Fatalf("without a transcript:\n got %q\nwant %q", got, want)
	}
}

func TestResumeAgySelectsAStoreBesideTheDefault(t *testing.T) {
	s := session.Session{Provider: "agy", ID: "c-1", Cwd: "/tmp/project",
		AgyHome: filepath.Join(session.Home(), ".gemini", "antigravity-cli-alt")}
	p, err := PlanResume(s)
	if err != nil {
		t.Fatal(err)
	}
	want := "( cd '/tmp/project' && agy '--app_data_dir=antigravity-cli-alt' '--conversation' 'c-1' )"
	if got := p.Shell(); got != want {
		t.Fatalf("shell:\n got %q\nwant %q", got, want)
	}
}

func TestPlanResumeShell(t *testing.T) {
	cases := []struct {
		s    session.Session
		want string
	}{
		{session.Session{Provider: "claude", ID: "abc", Cwd: "/tmp/p"}, "( cd '/tmp/p' && claude '--resume' 'abc' )"},
		{session.Session{Provider: "copilot", ID: "u-1", Cwd: "/tmp/x"}, "( cd '/tmp/x' && copilot '--resume=u-1' )"},
		{session.Session{Provider: "gemini", ID: "h", Cwd: "/tmp/g"}, "( cd '/tmp/g' && gemini )"},
		{session.Session{Provider: "agy", ID: "c-1", Cwd: "/tmp/y"}, "( cd '/tmp/y' && agy '--conversation' 'c-1' )"},
	}
	for _, c := range cases {
		p, err := PlanResume(c.s)
		if err != nil {
			t.Fatalf("%s: %v", c.s.Provider, err)
		}
		if got := p.Shell(); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.s.Provider, got, c.want)
		}
	}
}

func TestCodexProfileEnvironmentIsRenderedAndRestored(t *testing.T) {
	s := session.Session{
		Provider:        "codex",
		ID:              "uuid-work",
		Cwd:             "/tmp/project",
		CodexHome:       "/Users/test/.codex-work",
		CodexSQLiteHome: "/Users/test/.codex",
	}
	p, err := PlanResume(s)
	if err != nil {
		t.Fatal(err)
	}
	wantShell := "( cd '/tmp/project' && CODEX_HOME='/Users/test/.codex-work' CODEX_SQLITE_HOME='/Users/test/.codex' codex '--no-daemon' 'resume' 'uuid-work' )"
	if got := p.Shell(); got != wantShell {
		t.Fatalf("shell:\n got %q\nwant %q", got, wantShell)
	}

	pwsh := p.PowerShell()
	for _, want := range []string{
		"$env:CODEX_HOME = '/Users/test/.codex-work'",
		"$env:CODEX_SQLITE_HOME = '/Users/test/.codex'",
		"& 'codex' '--no-daemon' 'resume' 'uuid-work'",
		"$env:CODEX_HOME = $__aiss_old_CODEX_HOME",
		"Remove-Item Env:CODEX_SQLITE_HOME -ErrorAction SilentlyContinue",
	} {
		if !strings.Contains(pwsh, want) {
			t.Errorf("PowerShell command missing %q: %s", want, pwsh)
		}
	}
}

func TestMergeEnvReplacesProfileValues(t *testing.T) {
	got := mergeEnv([]string{"PATH=/bin", "CODEX_HOME=/old", "CODEX_SQLITE_HOME=/old-db"}, []envVar{
		{"CODEX_HOME", "/work"},
		{"CODEX_SQLITE_HOME", "/shared"},
	})
	want := []string{"PATH=/bin", "CODEX_HOME=/work", "CODEX_SQLITE_HOME=/shared"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("env = %v, want %v", got, want)
	}
}

func TestPlanResumePowerShell(t *testing.T) {
	cases := []struct {
		s    session.Session
		want string
	}{
		{session.Session{Provider: "claude", ID: "abc", Cwd: `C:\tmp\p`}, `Push-Location 'C:\tmp\p'; try { & 'claude' '--resume' 'abc' } finally { Pop-Location }`},
		{session.Session{Provider: "copilot", ID: "u-1", Cwd: `C:\x`}, `Push-Location 'C:\x'; try { & 'copilot' '--resume=u-1' } finally { Pop-Location }`},
		{session.Session{Provider: "gemini", ID: "h", Cwd: `C:\g`}, `Push-Location 'C:\g'; try { & 'gemini' } finally { Pop-Location }`},
		{session.Session{Provider: "agy", ID: "c-1", Cwd: `C:\y`}, `Push-Location 'C:\y'; try { & 'agy' '--conversation' 'c-1' } finally { Pop-Location }`},
	}
	for _, c := range cases {
		p, err := PlanResume(c.s)
		if err != nil {
			t.Fatalf("%s: %v", c.s.Provider, err)
		}
		if got := p.PowerShell(); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.s.Provider, got, c.want)
		}
	}
}

func TestShellQuoteEscapesQuotes(t *testing.T) {
	if got := shellQuote("a'b"); got != `'a'\''b'` {
		t.Errorf("got %q", got)
	}
}

func TestPwshQuoteEscapesQuotes(t *testing.T) {
	if got := pwshQuote("a'b"); got != `'a''b'` {
		t.Errorf("got %q", got)
	}
}

func TestPlanResumeUnknown(t *testing.T) {
	if _, err := PlanResume(session.Session{Provider: "nope"}); err == nil {
		t.Error("expected error for unknown provider")
	}
}
