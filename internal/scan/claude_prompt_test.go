package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// VS Code and other IDE clients prepend injected context to a user message as
// separate text blocks. The session must still be searchable by what the user
// actually typed, including when that was the only prompt in the session.
func TestScanClaudePromptSkipsInjectedBlocks(t *testing.T) {
	cases := []struct {
		name, content, want string
	}{
		{"plain string", `"原始问题"`, "原始问题"},
		{"opened file", `[{"type":"text","text":"<ide_opened_file>The user opened the file Untitled-1 in the IDE. This may or may not be related to the current task.</ide_opened_file>"},{"type":"text","text":"帮我把这个函数改成异步的"}]`, "帮我把这个函数改成异步的"},
		{"selection", `[{"type":"text","text":"<ide_selection>The user selected lines 1-3 of /src/app.go:</ide_selection>"},{"type":"text","text":"为什么这段代码会偶发超时"}]`, "为什么这段代码会偶发超时"},
		{"several injected blocks", `[{"type":"text","text":"<ide_opened_file>…</ide_opened_file>"},{"type":"text","text":"<system-reminder>Internal reminder</system-reminder>"},{"type":"text","text":"第三个块才是问题"}]`, "第三个块才是问题"},
		{"tool result before text", `[{"type":"tool_result","tool_use_id":"toolu_1","content":"output"},{"type":"text","text":"继续"}]`, "继续"},
		{"all injected", `[{"type":"text","text":"<ide_opened_file>…</ide_opened_file>"},{"type":"text","text":"<ide_selection>…</ide_selection>"}]`, ""},
		{"injected string", `"<local-command-stdout>cleared</local-command-stdout>"`, ""},
		{"tool result only", `[{"type":"tool_result","tool_use_id":"toolu_1","content":"output"}]`, ""},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "project")
			if err := os.MkdirAll(project, 0o700); err != nil {
				t.Fatal(err)
			}
			cwd, _ := json.Marshal(root)
			// A single user message: nothing later can supply the prompt.
			data := `{"type":"user","cwd":` + string(cwd) + `,"message":{"content":` + tt.content + `}}` + "\n"
			if err := os.WriteFile(filepath.Join(project, "chat.jsonl"), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			got := scanClaude(root, false)
			if len(got) != 1 {
				t.Fatalf("sessions = %#v", got)
			}
			if got[0].Preview != tt.want {
				t.Fatalf("preview = %q, want %q", got[0].Preview, tt.want)
			}
		})
	}
}

func TestScanClaudePromptFallsBackToLaterMessage(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	cwd, _ := json.Marshal(root)
	data := `{"type":"user","cwd":` + string(cwd) + `,"message":{"content":[{"type":"text","text":"<ide_opened_file>…</ide_opened_file>"},{"type":"text","text":"<system-reminder>Only context</system-reminder>"}]}}` + "\n" +
		`{"type":"user","message":{"content":"后面的真实问题"}}` + "\n"
	if err := os.WriteFile(filepath.Join(project, "chat.jsonl"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	got := scanClaude(root, false)
	if len(got) != 1 || got[0].Preview != "后面的真实问题" {
		t.Fatalf("sessions = %#v, want the later typed prompt", got)
	}
}
