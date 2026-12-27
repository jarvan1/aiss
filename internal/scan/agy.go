package scan

import (
	"path/filepath"
	"strings"

	"github.com/jarvan1/aiss/internal/agyhistory"
	"github.com/jarvan1/aiss/internal/session"
)

// --- agy (Antigravity CLI): ~/.gemini/antigravity-cli ----------------------

// scanAgy lists every conversation agy saved, headless (`agy -p`) ones
// included. agy keeps one SQLite file per conversation under conversations/;
// its summary index supplies the workspace, title, and first prompt, and a
// conversation's own files stand in when the index has no row for it.
func scanAgy(home string, keepMissing bool) []session.Session {
	if home == "" {
		return nil
	}
	files := glob(filepath.Join(home, "conversations", "*.db"))
	if len(files) == 0 {
		return nil
	}
	summaries := agyhistory.Summaries(home)
	var out []session.Session
	for _, f := range files {
		base, ok := mtime(f)
		if !ok {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(f), ".db")
		sum, found := summaries[id]
		cwd, prompt, name := sum.Cwd, sum.Preview, sum.Title
		if sum.Modified.After(base.ModTime) {
			base.ModTime = sum.Modified
		}
		if cwd == "" {
			cwd = agyhistory.Workspace(f)
		}
		if !found && cwd == "" {
			continue // not a conversation agy wrote, or unreadable
		}
		if prompt == "" {
			prompt = agyhistory.FirstPrompt(agyhistory.Transcript(home, id))
		}
		if !keepMissing && cwd != "" && !session.DirExists(cwd) {
			continue
		}
		base.Provider = "agy"
		base.ID = id
		base.Cwd = cwd
		base.File = f
		base.AgyHome = home
		base.Preview = session.CollapseWS(prompt)
		base.Name = name
		out = append(out, base)
	}
	return out
}
