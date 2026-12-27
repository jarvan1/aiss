# aiss — AI session search

A small, **cross-platform, dependency-free** binary that fuzzy-searches the
session histories of multiple AI CLIs — **Claude Code / Codex / Copilot CLI /
Gemini CLI / Antigravity CLI (`agy`)** — and resumes the one you pick, right in
its original working directory.

It's a single Go binary: no `fzf`, no `jq`, no Oh My Zsh required. (Those are
what the [zsh-plugin version](../ai-session-search) depends on; this reimplements
the scanner and the picker natively.)

```
╭─ claude · claude-opus-4-8 ───────────────────────╮
│ 📁 ~/plugins                                     │
│ 🕐 2026-06-22 09:39 → 06-25 01:16  (2d15h)       │
│ 💬 248 user · 507 assistant   Claude Code 2.1.170│
╰──────────────────────────────────────────────────╯

▶ USER
I want to build a zsh plugin that searches AI CLI session history…
```

## Install

**One-line install** (Linux / macOS) — downloads the right binary for your
OS/arch, verifies its checksum, drops it in `~/.local/bin`, and adds that to
your shell profile (`.zshrc` / `.bashrc` / `config.fish` / `.profile`, picked
from `$SHELL`) if it isn't already on `PATH`:

```sh
curl -fsSL https://raw.githubusercontent.com/jarvan1/aiss/main/install.sh | sh
```

**Windows** (PowerShell) — installs to `%LOCALAPPDATA%\Programs\aiss` and adds it
to your user `PATH`:

```powershell
irm https://raw.githubusercontent.com/jarvan1/aiss/main/install.ps1 | iex
```

Both honor `AISS_VERSION` (e.g. `v0.2.0`) and `AISS_INSTALL_DIR` to pin the
version or install location, and `AISS_NO_MODIFY_PATH=1` to skip the PATH edit
(they'll just print the line to add yourself).

**Homebrew** (macOS / Linux):

```sh
brew install jarvan1/tap/aiss
```

**Pre-built binary** (no toolchain needed) — grab the archive for your OS/arch
from the [latest release](https://github.com/jarvan1/aiss/releases/latest),
unpack it, and put `aiss` on your `PATH`. Each release is built automatically by
GitHub Actions for macOS / Linux / Windows (amd64 + arm64).

**With Go:**

```sh
go install github.com/jarvan1/aiss/cmd/aiss@latest   # needs Go 1.21+
```

**Enable the hotkey** (optional) — add one line to your shell rc:

```sh
eval "$(aiss init zsh)"     # or: aiss init bash | aiss init fish
```

On Windows (PowerShell), add this to your `$PROFILE` instead:

```powershell
Invoke-Expression (& aiss init powershell | Out-String)
```

This binds **Ctrl-X Ctrl-W**. Without it, just run `aiss`.

## Usage

```sh
aiss                 # open the picker; Enter resumes the selected session
aiss codex           # open with an initial filter term
aiss --print         # print the resume command instead of running it
aiss scan            # list sessions: provider, id, cwd, preview, file (for scripts)
aiss preview <p> <f> # render one session's preview (debugging)
```

In the picker, type to fuzzy-filter (the provider name is part of each row, so
typing `claude` narrows to Claude), use the arrow keys to move, watch the live
preview pane on the right, and press Enter to resume.

Scroll over the right pane to browse the conversation while its metadata header
stays visible. Scroll over the left pane to change the selected session (or
profile). Long preview lines wrap to the pane width. PgUp/PgDn also scroll the
preview; switching sessions returns the preview to the top.

The Codex, Claude, and agy preview headers also show the recorded session name,
including default titles and names changed with `/rename`. Codex names are read
from the local state database and `session_index.jsonl`, including profile-local
indexes. Claude names are read from `ai-title` / `custom-title` transcript records
and session-local `custom-title.json` files, with manual names taking precedence.
agy names are the titles it gives interactive conversations. Sessions without
naming metadata omit the name row.

**Delete a session** — press **Ctrl-D** on the highlighted row, then `y` to
confirm (any other key cancels). Deletion is provider-aware: for Codex it calls
`codex delete` (which also prunes Codex's own index) and removes the rollout
file; for Claude it removes the transcript plus its `session-env/` and
`file-history/` sidecars; for agy it calls `agy conversations clean` (which also
drops agy's index row) and removes the conversation database and its `brain/`
artifacts; for Copilot and Gemini it removes the session directory. It only
ever touches paths under `~` that are several levels deep, so it can't wander
into `~/.claude` itself.

### Key binding

A binary can't, by itself, put a command on your shell's command line (this is
exactly why `fzf` also ships shell snippets). `aiss` carries the integration for
each shell embedded inside it — source it from your rc with one line:

```sh
eval "$(aiss init zsh)"     # zsh   → ~/.zshrc
eval "$(aiss init bash)"    # bash  → ~/.bashrc
eval "$(aiss init fish)"    # fish  → ~/.config/fish/config.fish
```

```powershell
Invoke-Expression (& aiss init powershell | Out-String)   # PowerShell → $PROFILE
```

All four bind **Ctrl-X Ctrl-W**. zsh, fish, and PowerShell run the selected
session immediately; bash places the resume command on the line for you to press
Enter (readline's `bind -x` can't reliably auto-accept — the same reason fzf's
Ctrl-R behaves this way). Override the key with `AISS_KEYBIND` (zsh),
`AISS_KEYBIND_BASH`, `AISS_KEYBIND_FISH`, or `AISS_KEYBIND_PWSH`.

(Working from a source checkout instead? The same snippets live in
`internal/shellinit/` and can be `source`d directly.)

Without any of these, just run `aiss` — it resumes the session directly.

## How it works

For each provider, `aiss` reads the session files straight off disk (no external
tools) and dispatches resume to the matching CLI:

| Provider | Scanned path | Resume |
|----------|--------------|--------|
| Claude   | `~/.claude/projects/<dir>/<uuid>.jsonl` | `claude --resume <uuid>` |
| Codex    | `<sqlite-home>/sessions/**/rollout-*.jsonl[.zst]` and profile homes | `CODEX_HOME=… CODEX_SQLITE_HOME=… codex --no-daemon resume <uuid> [-m model]` |
| Copilot  | `~/.copilot/session-state/<uuid>/events.jsonl` | `copilot --resume=<uuid>` |
| Gemini   | `~/.gemini/tmp/<hash>/logs.json` (experimental) | opens in the dir (no resume-by-id) |
| agy      | `~/.gemini/antigravity-cli/conversations/<uuid>.db` | `agy --conversation <uuid> [--model <model>]` |

Resume always runs in the session's **original** directory (recreated if it was
deleted, so resume-by-cwd lookups still match). The matching CLI only needs to be
on `PATH` to *resume*; browsing and previewing work without any of them.

Sessions whose original directory no longer exists are hidden — set
`AISS_SHOW_MISSING=1` to keep them.

A Claude session is listed by the first prompt you typed. IDE clients such as
the VS Code extension put context of their own (`<ide_opened_file>`,
`<ide_selection>`) in front of it in the same message; that is skipped, so these
sessions stay searchable by what you asked.

The Antigravity CLI keeps each conversation in a SQLite database of its own, with
the transcript under `brain/<uuid>/`. `aiss` reads its summary index for the
workspace, title, and first prompt, and the conversation's own files when the
index has no row for it. Conversations started with `agy -p` are listed as well.
agy resumes with its default model rather than the one the conversation last
used, so the resume command names that model; a model agy no longer knows is
ignored by it.

Codex's Zstandard-compressed rollouts (`.jsonl.zst`) are scanned and previewed
directly, including rollouts retained after migration to paginated history.
Decompression is streamed inside `aiss`; no `zstd` command or unpacked copy is
needed. Paginated sessions are also discovered from `state_*.sqlite`, and their
current conversation is read from `thread_history_*.sqlite` even if the rollout
is gone. Databases are opened read-only with no external `sqlite3` dependency:
`aiss` never writes to them, and never creates, checkpoints, or removes the
`-wal`/`-shm` files SQLite usually needs for that. Resume uses the original
session ID through Codex as usual.

Codex's internal `Guardian review` approval threads are hidden by default, so
they do not appear as duplicate chats beside their parent conversation. For
diagnostics, set `AISS_SHOW_INTERNAL=1` to include them. Records are preserved;
ordinary subagent and forked conversations remain visible.

### Multiple Codex homes

`aiss` automatically discovers `~/.codex-*` config/auth homes such as
`~/.codex-work` and `~/.codex-personal`, plus the default `~/.codex`. When
multiple homes share one SQLite/session directory, it matches each rollout's
`creator_account_id` to the corresponding home and labels it in the picker as
`codex:work` or `codex:personal`. Resume and delete commands receive both the
originating `CODEX_HOME` and the shared `CODEX_SQLITE_HOME`.

After selecting a Codex session, a second in-place picker lets you choose which
profile should resume it. The detected originating profile is preselected;
press Enter to accept it, choose another profile with the arrow keys, or press
Esc to return to the session list. Resume and native delete commands use
`--no-daemon`, matching isolated `codex-w` / `codex-p` shell functions so a
shared daemon started under one account cannot capture the other profile.

Older rollouts may not contain an account ID. They still use the same profile
picker; after the first choice, `aiss` remembers the session-to-profile mapping
in its own config and preselects it on later runs. Codex session files and its
SQLite database are not changed.

For non-standard locations, set `AISS_CODEX_HOMES` to an OS path list (`:` on
macOS/Linux, `;` on Windows) and optionally set `AISS_CODEX_SQLITE_HOME`. Your
existing `codex-w` / `codex-p` functions do not need to change.

### Antigravity CLI store

agy locates its conversations in `~/.gemini/antigravity-cli`. `AISS_AGY_DIR` can
point `aiss` at a copy, which is then browsable and previewable. agy itself only
opens a store it names relative to `~/.gemini` (`--app_data_dir=<name>`), so
resume and delete pass that along for a directory directly under `~/.gemini`
(such as `~/.gemini/antigravity-cli-work`); a store kept anywhere else can't be
resumed from.

## Configuration

| Variable | Default |
|----------|---------|
| `AISS_CLAUDE_DIR`  | `~/.claude/projects` |
| `AISS_CODEX_DIR`   | `~/.codex/sessions` |
| `AISS_CODEX_HOMES` | auto-detect `CODEX_HOME`, `~/.codex-*`, and `~/.codex` |
| `AISS_CODEX_SQLITE_HOME` | `CODEX_SQLITE_HOME`, otherwise `~/.codex` |
| `AISS_CONFIG_DIR`  | OS user config directory + `aiss` |
| `AISS_COPILOT_DIR` | `~/.copilot/session-state` |
| `AISS_GEMINI_DIR`  | `~/.gemini/tmp` |
| `AISS_AGY_DIR`     | `~/.gemini/antigravity-cli` |
| `AISS_SHOW_MISSING`| unset (set to `1` to keep deleted-dir sessions) |
| `AISS_SHOW_INTERNAL` | unset (set to `1` to include Codex Guardian approval reviews) |
| `AISS_KEYBIND`     | `^X^W` (only used by the optional zsh integration) |

## Cross-platform builds

```sh
GOOS=linux   GOARCH=amd64 go build -o dist/aiss-linux-amd64 ./cmd/aiss
GOOS=darwin  GOARCH=arm64 go build -o dist/aiss-darwin-arm64 ./cmd/aiss
GOOS=windows GOARCH=amd64 go build -o dist/aiss-windows-amd64.exe ./cmd/aiss
```

The picker (via `tcell`) works on Windows terminals too.

## Development

```sh
go test ./...   # unit tests (resume command building, quoting)
go vet ./...
```
