# agentbisect — SPEC v1

> `git bisect` for AI coding-agent sessions. Replays every file edit an agent made, finds the exact step that broke your tests, shows the agent's own reasoning at that moment, and hands you a clean patch to undo just that step.

## Problem
Agents (Claude Code, Codex CLI, ...) make 20–200 edits in one session without commits. When tests fail at the end, `git bisect` is useless (one commit) and `/rewind` is manual guessing. Nobody knows *which* edit broke it, or *why* the agent did it.

## Core idea
Agent transcripts record every edit. agentbisect turns a transcript into an ordered list of **steps**, materializes the repo state after any step in a throwaway directory, and runs a binary search with the user's test command as the oracle. Deterministic, offline, no API key, agent-agnostic.

## Architecture (Go 1.22+, stdlib only, git CLI)
```
cmd/agentbisect/main.go           CLI
internal/model                Session, Step, FileChange (shared contract)
internal/adapters/claudecode  ~/.claude/projects/<slug>/*.jsonl -> Session
internal/adapters/codex       ~/.codex/sessions/**/rollout-*.jsonl -> Session
internal/adapters/generic     agentbisect's own JSONL interchange format (read/write)
internal/applypatch           Codex "*** Begin Patch" format parser/applier
internal/textdiff             Myers line diff + unified diff writer
internal/replay               base snapshot + state after step i, drift detection
internal/bisect               binary search, retries/majority, verify endpoints
internal/discover             find sessions for a repo
internal/report               terminal / JSON / self-contained HTML
```

## Model contract (internal/model)
```go
type Op string // "write" | "edit" | "delete" | "opaque"
type FileChange struct {
  Path   string  // repo-relative, forward slashes
  Before *string // full content before (nil = unknown / file absent if Created)
  After  *string // full content after (nil = unknown; see Deleted)
  Created bool
  Deleted bool // file removed by this change
  // for "edit" ops when Before unknown: ordered replacements
  Edits []Replace
}
type Replace struct{ Old, New string; All bool }
type Step struct {
  Index     int       // 1-based
  Time      time.Time
  Tool      string    // "Edit","Write","MultiEdit","apply_patch","Bash",...
  Op        Op
  Changes   []FileChange
  Command   string    // for opaque (shell) steps
  Prompt    string    // last user prompt before this step
  Reasoning string    // assistant text immediately before the tool call (trimmed)
  ToolUseID string
}
type Session struct {
  ID, Agent, CWD, GitBranch string
  Started time.Time
  Steps []Step
  Warnings []string
}
```

## Replay semantics (OZ-004)
- Base = `--base <ref>` (default `HEAD`) exported with `git archive` into a temp dir (never the user's worktree).
- Pre-session overlay: for each path, the first step that touches it and has `Before != nil` defines its session-start content; overlay onto base. If first touch is `Created`, ensure absent at start.
- State after step i: apply steps 1..i. For each FileChange: if `After != nil` write it; if deleted remove; if only `Edits`, apply replacements to current content; failure => **drift**.
- Drift: if a step's `Before` differs from reconstructed content, record `Drift{Step, Path}` (an untracked change happened — usually a preceding opaque Bash step or a human). Replay then trusts the transcript's `Before` (re-sync) so later states stay exact.
- Opaque steps change nothing in replay but are listed; drift is attributed to the nearest preceding opaque step.

## Bisect (OZ-005)
`agentbisect bisect --test "<cmd>" [--session ID|path] [--base ref] [--timeout 5m] [--retries N] [--setup "<cmd>"]`
- Verify state 0 passes and state N fails (else clear error explaining which).
- Binary search over i ∈ [0,N] for first failing state (prefix replay only — steps are never skipped or reordered). Test = exit code 0 pass.
- `--retries N`: run up to N times, majority vote (flaky guard); report flaky if mixed.
- `--setup` runs once per materialized dir before test (e.g. `npm ci`). Work dirs cached per step under temp root, cleaned at end (only agentbisect's own temp dir).
- Steps with no file changes (opaque) are skipped as bisect points (state identical) but agentbisect reports when the agentbisect step is immediately preceded by drift from an opaque step ("may involve Bash step #k").
- Output: culprit step, files, unified diff, prompt, reasoning, number of test runs, total time.

## Other commands
- `agentbisect sessions [--repo .] [--agent claude|codex|all]` (OZ-006)
- `agentbisect timeline [--session]` step list with +/- counts (OZ-009)
- `agentbisect show <step>` full diff + reasoning (OZ-009)
- `agentbisect revert-step <step> [--apply]` reverse patch of that step vs. current working tree; `--apply` runs `git apply -R --3way` (OZ-008)
- `agentbisect export --out session.jsonl` generic format (OZ-003)
- `agentbisect report --html out.html` after bisect or standalone timeline (OZ-007)
- Global: `--json` machine output, `--no-color`.

## Feature IDs
| ID | Feature |
|---|---|
| OZ-001 | Model + Claude Code adapter (Edit, MultiEdit, Write, Bash->opaque, prompt/reasoning extraction, sidechains ignored, schema-tolerant) |
| OZ-002 | Codex CLI adapter + apply_patch engine |
| OZ-003 | Generic JSONL interchange (read/write) |
| OZ-004 | Replay engine + drift detection |
| OZ-005 | Bisect engine (retries, timeout, setup, verify) |
| OZ-006 | Session discovery |
| OZ-007 | Reports: terminal, JSON, HTML timeline |
| OZ-008 | revert-step patch |
| OZ-009 | timeline / show |
| OZ-010 | textdiff (Myers + unified) |

## Out of scope v1
Re-executing Bash commands, LLM explanations, TUI, Cursor/Aider adapters (generic format covers them), Windows-specific path quirks beyond normalization.

## Safety
Never writes to user's repo except `revert-step --apply`. All test runs inside agentbisect temp dirs. Tests use fake fixtures only.
