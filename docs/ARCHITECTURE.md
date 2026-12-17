# Architecture

agentbisect turns an agent transcript into an ordered list of steps, rebuilds the repository state after any prefix of those steps in a temporary directory, and binary-searches for the first prefix where the user's test fails. The design is in [SPEC.md](SPEC.md). This document describes how the code is laid out.

## Packages

| Package | Role | Feature |
|---|---|---|
| `cmd/agentbisect` | CLI entry point, subcommands, exit codes, terminal colour and environment handling | all |
| `internal/model` | Shared contract: `Session`, `Step`, `FileChange`, `Replace`, `Op` | OZ-001 |
| `internal/adapters/claudecode` | Parses `~/.claude/projects/<slug>/*.jsonl` into `model.Session` | OZ-001 |
| `internal/adapters/codex` | Parses `~/.codex/sessions/**/rollout-*.jsonl` into `model.Session` | OZ-002 |
| `internal/adapters/generic` | Reads and writes the agentbisect JSONL interchange format | OZ-003 |
| `internal/applypatch` | Parser and applier for Codex `*** Begin Patch` blocks | OZ-002 |
| `internal/session` | Format detection (`Detect`), loading (`Load`), rebasing paths to the repo root (`Rebase`), path containment (`Within`), and the view layer that builds reports and undo patches (`BuildReport`, `BisectView`, `RevertPatch`) | OZ-001, OZ-006, OZ-008 |
| `internal/discover` | Finds sessions whose working directory is inside a repository (`Find`) | OZ-006 |
| `internal/replay` | Base snapshot, state after step *i*, drift detection, step file deltas | OZ-004 |
| `internal/bisect` | Binary search over prefixes, retries, timeouts, setup, endpoint checks (`Run`) | OZ-005 |
| `internal/report` | Terminal cards and timelines, JSON, self-contained HTML | OZ-007 |
| `internal/textdiff` | Myers line diff and unified diff output | OZ-010 |

The `doc.go` comments in a few packages still say "placeholder". Those comments predate the implementation and should be updated.

## Data flow

```
          ┌──────────────┐   path to file   ┌─────────────────────────┐
 --session│ session.Load │◀─────────────────│ discover.Find (repo cwd)│
 latest/  │  Detect →    │                  └─────────────────────────┘
 id/path  │  adapter     │
          └──────┬───────┘
                 │ model.Session (steps, file changes, prompts, reasoning)
                 ▼
          ┌──────────────┐  Rebase: paths → repo root, foreign cwd → warning
          │ session.     │
          │  Rebase      │
          └──────┬───────┘
                 ▼
          ┌──────────────┐  base = --base | session commit | HEAD
          │ replay.New   │  git archive base → temp dir (never the worktree)
          │  StateAt(i)  │  apply steps 1..i; drift → re-sync from transcript
          └──────┬───────┘
                 │ probe(i) → materialized dir
                 ▼
          ┌──────────────┐  exec --test in each dir; majority vote with --retries
          │ bisect.Run   │  binary search → first failing state = culprit
          └──────┬───────┘
                 ▼
          ┌──────────────┐  terminal card, --json, --html
          │ report       │  revert-step: session.RevertPatch → git apply
          └──────────────┘
```

## Key invariants

- **The user's worktree is read-only.** Replay materializes every state in a temp directory. The only write back is `revert-step --apply`, and it checks the patch first.
- **Prefix-only search.** `bisect.Run` probes states that are prefixes of the step list. It never skips or reorders steps.
- **Opaque steps change nothing in replay.** A `Bash` step is listed, but its effect is only visible as drift in the next step that touches the same file.
- **Drift re-syncs.** When a step's recorded `Before` does not match replay, the transcript's content is trusted from that point on.
- **Temp directories are agentbisect's own.** Cleanup removes only directories created by agentbisect. An interrupt (exit 130) cleans them up as well.
- **Output streams.** Progress goes to stderr. The result goes to stdout. `--json` changes only the stdout format.

## Testing

Each package has tests named after its feature ID. End-to-end tests in `cmd/agentbisect/e2e_test.go` build the binary, create a temp git repository with a fake Claude Code transcript and a fake Codex rollout, and run the CLI against them. See [CONTRIBUTING.md](CONTRIBUTING.md) for the rules.

## Platform notes

- Process handling is split into `internal/bisect/proc_unix.go` and `proc_windows.go`.
- Path comparison is case-insensitive on Windows and macOS, and resolves symlinks.
- Release binaries are built with `CGO_ENABLED=0`, so they have no libc dependency on Linux.
