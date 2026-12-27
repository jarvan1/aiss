// Package preview renders a session's transcript (header box + conversation
// turns) for the picker's live preview pane.
package preview

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/jarvan1/aiss/internal/agyhistory"
	"github.com/jarvan1/aiss/internal/codexhistory"
	"github.com/jarvan1/aiss/internal/session"
	"github.com/mattn/go-runewidth"
	"github.com/muesli/reflow/truncate"
)

// ANSI helpers.
const (
	cReset = "\x1b[0m"
	cBold  = "\x1b[1m"
	cDim   = "\x1b[2m"
	cCyan  = "\x1b[36m"
	cUser  = "\x1b[1;36m"
	cAsst  = "\x1b[1;32m"
)

// meta is the header info shown above the transcript.
type meta struct {
	name     string
	provider string
	model    string
	verLine  string
	branch   string
	cwd      string
	t0, t1   time.Time
	nUser    int
	nAsst    int
}

// turn is one rendered conversation message.
type turn struct {
	role string // "user" | "assistant"
	text string
}

// Preview returns the full preview text (header + transcript) for a session.
// width is the column budget for the header box rules; <=0 uses a default.
func Preview(s session.Session, width int) string {
	m, turns := readTranscript(s)
	m.name = s.Name
	if s.Profile != "" {
		m.provider = s.ProviderLabel()
	}
	var b strings.Builder
	b.WriteString(renderHeader(m, width))
	for _, t := range turns {
		label := cUser + "▶ USER" + cReset
		if t.role == "assistant" {
			label = cAsst + "◀ ASSISTANT" + cReset
		}
		b.WriteString(label + "\n" + sanitizeTranscriptText(t.text) + "\n\n")
	}
	return b.String()
}

// sanitizeTranscriptText prevents session content from controlling the picker
// terminal or invalidating its width calculations. In particular, Desktop
// tool results often contain tabs: terminals expand them to tab stops while
// width libraries count them as zero, causing wrapping that scrolls the header
// off-screen. Generated preview styling is added after this sanitization.
func sanitizeTranscriptText(text string) string {
	text = ansi.Strip(text)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r == '\n' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, text)
}

func sanitizeInline(text string) string {
	return strings.ReplaceAll(sanitizeTranscriptText(text), "\n", " ")
}

func renderHeader(m meta, width int) string {
	provider := sanitizeInline(m.provider)
	model := sanitizeInline(m.model)
	verLine := sanitizeInline(m.verLine)
	branch := sanitizeInline(m.branch)
	cwd := sanitizeInline(session.Tilde(m.cwd))
	d0, d1, dur := timeRange(m.t0, m.t1)

	// Total box width, capped so a tiny pane doesn't produce negative padding.
	w := width
	if w < 10 {
		w = 44
	}
	inner := w - 2 // columns between the left "│" and right "│"

	// boxRow draws "│ <styled> <pad>│", padding by the *display* width of the
	// plain text so ANSI codes and wide runes (emoji, ·) don't skew alignment.
	// Content wider than the row is truncated so the right border always shows.
	boxRow := func(styled, plain string) string {
		avail := inner - 1 // 1 leading space
		if runewidth.StringWidth(plain) > avail {
			styled = truncate.String(styled, uint(avail))
			plain = truncate.String(plain, uint(avail))
		}
		pad := avail - runewidth.StringWidth(plain)
		if pad < 0 {
			pad = 0
		}
		return fmt.Sprintf("%s│%s %s%s%s│%s\n", cCyan, cReset, styled, strings.Repeat(" ", pad), cCyan, cReset)
	}

	// Title lives on the top border: ╭─ provider · model ──…──╮
	titlePlain := fmt.Sprintf("─ %s · %s ", provider, model)
	titleStyled := fmt.Sprintf("─ %s%s%s%s · %s ", cBold, provider, cReset, cCyan, model)
	if runewidth.StringWidth(titlePlain) > inner {
		titleStyled = truncate.String(titleStyled, uint(inner))
		titlePlain = truncate.String(titlePlain, uint(inner))
	}
	topFill := inner - runewidth.StringWidth(titlePlain)
	if topFill < 0 {
		topFill = 0
	}

	// 📁 cwd (+ branch)
	cwdPlain := "📁 " + cwd
	cwdStyled := "📁 " + cwd
	if branch != "" && branch != "HEAD" {
		cwdPlain += "  ⎇ " + branch
		cwdStyled += fmt.Sprintf("  %s⎇ %s%s", cDim, branch, cReset)
	}

	// 🕐 time range
	timePlain := fmt.Sprintf("🕐 %s → %s  (%s)", d0, d1, dur)
	timeStyled := fmt.Sprintf("🕐 %s → %s  %s(%s)%s", d0, d1, cDim, dur, cReset)

	// 💬 counts (+ version)
	msgPlain := fmt.Sprintf("💬 %d user · %d assistant", m.nUser, m.nAsst)
	msgStyled := msgPlain
	if verLine != "" {
		msgPlain += "   " + verLine
		msgStyled += fmt.Sprintf("   %s%s%s", cDim, verLine, cReset)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s╭%s%s%s╮%s\n", cCyan, titleStyled, cCyan, strings.Repeat("─", topFill), cReset)
	if name := sanitizeInline(m.name); strings.TrimSpace(name) != "" {
		b.WriteString(boxRow("Name: "+name, "Name: "+name))
	}
	b.WriteString(boxRow(cwdStyled, cwdPlain))
	b.WriteString(boxRow(timeStyled, timePlain))
	b.WriteString(boxRow(msgStyled, msgPlain))
	fmt.Fprintf(&b, "%s╰%s╯%s\n\n", cCyan, strings.Repeat("─", inner), cReset)
	return b.String()
}

func timeRange(t0, t1 time.Time) (string, string, string) {
	if t0.IsZero() {
		return "?", "?", "?"
	}
	d0 := t0.Format("2006-01-02 15:04")
	if t1.IsZero() {
		return d0, "?", "?"
	}
	var d1 string
	if t0.Format("2006-01-02") == t1.Format("2006-01-02") {
		d1 = t1.Format("15:04")
	} else {
		d1 = t1.Format("01-02 15:04")
	}
	dur := "?"
	if s := int(t1.Sub(t0).Seconds()); s >= 0 {
		switch {
		case s >= 86400:
			dur = fmt.Sprintf("%dd%dh", s/86400, (s%86400)/3600)
		case s >= 3600:
			dur = fmt.Sprintf("%dh%dm", s/3600, (s%3600)/60)
		case s >= 60:
			dur = fmt.Sprintf("%dm", s/60)
		default:
			dur = fmt.Sprintf("%ds", s)
		}
	}
	return d0, d1, dur
}

// readTranscript parses a session file into header meta + ordered turns.
func readTranscript(s session.Session) (meta, []turn) {
	switch s.Provider {
	case "claude":
		return readClaude(s.File)
	case "codex":
		if s.CodexHistoryDB != "" {
			if m, turns, err := readPaginatedCodex(s); err == nil {
				return m, turns
			}
		}
		return readCodex(s.File)
	case "copilot":
		return readCopilot(s.File)
	case "gemini":
		return readGemini(s.File)
	case "agy":
		return readAgy(s)
	}
	return meta{provider: s.Provider, cwd: s.Cwd}, nil
}

func readAgy(s session.Session) (meta, []turn) {
	m := meta{provider: "agy", cwd: s.Cwd}
	home, id := agyhistory.Locate(s)
	if m.cwd == "" {
		m.cwd = agyhistory.Workspace(s.File) // `aiss preview` passes only the file
	}
	var turns []turn
	agyhistory.Steps(agyhistory.Transcript(home, id), func(step agyhistory.Step) bool {
		if ts := session.ParseTime(step.CreatedAt); !ts.IsZero() {
			if m.t0.IsZero() {
				m.t0 = ts
			}
			m.t1 = ts
		}
		if step.Model != "" {
			m.model = step.Model
		}
		switch {
		case step.Source == "USER_EXPLICIT" && step.Type == "USER_INPUT":
			m.nUser++
			if text := agyhistory.UserRequest(step.Content); text != "" {
				turns = append(turns, turn{"user", text})
			}
		case step.Source == "MODEL" && step.Type == "PLANNER_RESPONSE":
			m.nAsst++
			var parts []string
			if step.Content != "" {
				parts = append(parts, step.Content)
			}
			for _, call := range step.ToolCalls {
				name := call.Name
				if name == "" {
					name = "tool"
				}
				parts = append(parts, "🔧 "+name)
			}
			if len(parts) > 0 {
				turns = append(turns, turn{"assistant", strings.Join(parts, "\n")})
			}
		case step.Source == "MODEL" && step.Type == "GENERIC":
			// The result of the tool call just before it.
			const result = "↩  [tool result]"
			if n := len(turns) - 1; n >= 0 && turns[n].role == "assistant" {
				turns[n].text += "\n" + result
			} else {
				turns = append(turns, turn{"assistant", result})
			}
		}
		return true
	})
	if m.model == "" {
		m.model = "?"
	}
	if len(turns) == 0 && s.Preview != "" {
		// Without a transcript the index row is all that is left to show.
		turns = append(turns, turn{"user", s.Preview})
	}
	return m, turns
}

func readPaginatedCodex(s session.Session) (meta, []turn, error) {
	thread, err := codexhistory.Lookup(s.CodexSQLiteHome, s.ID)
	if err != nil {
		return meta{}, nil, err
	}
	messages, err := codexhistory.Messages(s.CodexHistoryDB, s.ID)
	if err != nil {
		return meta{}, nil, err
	}
	m := meta{provider: "codex", model: thread.Model, cwd: thread.Cwd,
		t0: thread.CreatedAt, t1: thread.UpdatedAt}
	if m.model == "" {
		m.model = "?"
	}
	if thread.Version != "" {
		m.verLine = "codex " + thread.Version
		if thread.ModelProvider != "" {
			m.verLine += " · " + thread.ModelProvider
		}
	}
	var turns []turn
	for _, message := range messages {
		if message.Role == "user" {
			m.nUser++
			if message.Text != "" && !session.ReCodexInjected.MatchString(message.Text) {
				turns = append(turns, turn{"user", message.Text})
			}
		} else {
			m.nAsst++
			if message.Text != "" {
				turns = append(turns, turn{"assistant", message.Text})
			}
		}
	}
	return m, turns, nil
}

func readClaude(file string) (meta, []turn) {
	m := meta{provider: "claude"}
	var turns []turn
	type line struct {
		Type      string `json:"type"`
		Cwd       string `json:"cwd"`
		Version   string `json:"version"`
		GitBranch string `json:"gitBranch"`
		Timestamp string `json:"timestamp"`
		Message   struct {
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	session.EachLine(file, func(raw []byte) bool {
		var l line
		if json.Unmarshal(raw, &l) != nil {
			return true
		}
		if ts := session.ParseTime(l.Timestamp); !ts.IsZero() {
			if m.t0.IsZero() {
				m.t0 = ts
			}
			m.t1 = ts
		}
		if m.cwd == "" {
			m.cwd = l.Cwd
		}
		if m.verLine == "" && l.Version != "" {
			m.verLine = "Claude Code " + l.Version
		}
		if m.branch == "" && l.GitBranch != "" {
			m.branch = l.GitBranch
		}
		if m.model == "" && l.Type == "assistant" && l.Message.Model != "" && !session.ReAngle.MatchString(l.Message.Model) {
			m.model = l.Message.Model
		}
		switch l.Type {
		case "user":
			m.nUser++
			if t := claudeBlocks(l.Message.Content); t != "" {
				turns = append(turns, turn{"user", t})
			}
		case "assistant":
			m.nAsst++
			if t := claudeBlocks(l.Message.Content); t != "" {
				turns = append(turns, turn{"assistant", t})
			}
		}
		return true
	})
	if m.model == "" {
		m.model = "?"
	}
	return m, turns
}

// claudeBlocks renders content (string or block array) into preview text,
// summarizing tool_use / tool_result blocks.
func claudeBlocks(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		switch {
		case b.Text != "":
			parts = append(parts, b.Text)
		case b.Type == "tool_use":
			name := b.Name
			if name == "" {
				name = "tool"
			}
			parts = append(parts, "🔧 "+name)
		case b.Type == "tool_result":
			parts = append(parts, "↩  [tool result]")
		}
	}
	return strings.Join(parts, "\n")
}

func readCodex(file string) (meta, []turn) {
	m := meta{provider: "codex"}
	var turns []turn
	type line struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type          string `json:"type"`
			Role          string `json:"role"`
			Model         string `json:"model"`
			ModelProvider string `json:"model_provider"`
			CliVersion    string `json:"cli_version"`
			Cwd           string `json:"cwd"`
			Content       []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"payload"`
	}
	session.EachLine(file, func(raw []byte) bool {
		var l line
		if json.Unmarshal(raw, &l) != nil {
			return true
		}
		if ts := session.ParseTime(l.Timestamp); !ts.IsZero() {
			if m.t0.IsZero() {
				m.t0 = ts
			}
			m.t1 = ts
		}
		if l.Type == "session_meta" {
			if m.cwd == "" {
				m.cwd = l.Payload.Cwd
			}
			if l.Payload.CliVersion != "" {
				m.verLine = "codex " + l.Payload.CliVersion
				if l.Payload.ModelProvider != "" {
					m.verLine += " · " + l.Payload.ModelProvider
				}
			}
		}
		if m.model == "" && l.Payload.Model != "" {
			m.model = l.Payload.Model
		}
		if l.Payload.Type == "message" {
			var sb []string
			for _, c := range l.Payload.Content {
				if c.Text != "" {
					sb = append(sb, c.Text)
				}
			}
			text := strings.Join(sb, "\n")
			switch l.Payload.Role {
			case "user":
				m.nUser++
				if text != "" && !session.ReCodexInjected.MatchString(text) {
					turns = append(turns, turn{"user", text})
				}
			case "assistant":
				m.nAsst++
				if text != "" {
					turns = append(turns, turn{"assistant", text})
				}
			}
		}
		return true
	})
	if m.model == "" {
		m.model = "?"
	}
	return m, turns
}

func readCopilot(file string) (meta, []turn) {
	m := meta{provider: "copilot"}
	var turns []turn
	type line struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Data      struct {
			Content        string `json:"content"`
			Model          string `json:"model"`
			NewModel       string `json:"newModel"`
			CopilotVersion string `json:"copilotVersion"`
			Context        struct {
				Cwd string `json:"cwd"`
			} `json:"context"`
			ToolRequests []struct {
				Name string `json:"name"`
			} `json:"toolRequests"`
		} `json:"data"`
	}
	session.EachLine(file, func(raw []byte) bool {
		var l line
		if json.Unmarshal(raw, &l) != nil {
			return true
		}
		if ts := session.ParseTime(l.Timestamp); !ts.IsZero() {
			if m.t0.IsZero() {
				m.t0 = ts
			}
			m.t1 = ts
		}
		switch l.Type {
		case "session.start":
			if m.cwd == "" {
				m.cwd = l.Data.Context.Cwd
			}
			if l.Data.CopilotVersion != "" {
				m.verLine = "Copilot CLI " + l.Data.CopilotVersion
			}
		case "session.model_change":
			if l.Data.NewModel != "" {
				m.model = l.Data.NewModel
			}
		case "user.message":
			m.nUser++
			if l.Data.Content != "" {
				turns = append(turns, turn{"user", l.Data.Content})
			}
		case "assistant.message":
			m.nAsst++
			if l.Data.Model != "" {
				m.model = l.Data.Model
			}
			text := l.Data.Content
			for _, tr := range l.Data.ToolRequests {
				name := tr.Name
				if name == "" {
					name = "tool"
				}
				text += "\n🔧 " + name
			}
			if strings.TrimSpace(text) != "" {
				turns = append(turns, turn{"assistant", text})
			}
		}
		return true
	})
	if m.model == "" {
		m.model = "?"
	}
	return m, turns
}

func readGemini(file string) (meta, []turn) {
	m := meta{provider: "gemini", model: "?"}
	data, err := os.ReadFile(file)
	if err != nil {
		return m, nil
	}
	var entries []struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &entries)
	var turns []turn
	for _, e := range entries {
		role := "assistant"
		if e.Type == "user" {
			role = "user"
			m.nUser++
		} else {
			m.nAsst++
		}
		if e.Message != "" {
			turns = append(turns, turn{role, e.Message})
		}
	}
	return m, turns
}
