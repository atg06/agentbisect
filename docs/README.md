# git bisect for AI coding-agent sessions

**Your agent made 80 edits and the tests are red. Find the one that broke them, and why it was made.**

`agentbisect` replays every file edit a Claude Code or Codex CLI session made, binary-searches for the first step after which your test command fails, and shows the agent's own reasoning and your prompt at that exact moment. It then gives you a patch that undoes only that step.

## The problem

Coding agents make 20 to 200 edits in one session, usually without commits. When the tests fail at the end, `git bisect` is useless because there is only one commit. `/rewind` means guessing. Nobody knows which edit broke the build, or why the agent made it.

## Demo

Trimmed from a real run on the end-to-end test fixture (a 9-step Claude Code session whose step 5 breaks a shell test):

```text
$ agentbisect bisect --test "sh test.sh"
✗ Step #5 broke `sh test.sh`
────────────────────────────────────────────────────────────
  tool     Edit (edit)
  time     2026-02-03 12:00:10 +03
  files
    app.sh  +1 -1

  agent's reasoning
    │ Simplify sub by reusing the add expression.

  your prompt
    › Clean up the calculator helpers

  --- a/app.sh
  +++ b/app.sh
  @@ -1,4 +1,4 @@
   # app (calculator helpers)
   add() { echo $(( $1 + $2 )); }
  -sub() { echo $(( $1 - $2 )); }
  +sub() { echo $(( $1 + $2 )); }
   mul() { echo $(( $2 * $1 )); }

8 test runs in 27ms, base HEAD

undo just this step:  agentbisect revert-step 5 --apply
```

Your working tree is never touched during the search. Every probe runs in a throwaway directory.

## Features

- **Step-level culprit.** Finds the first agent step after which your test command fails.
- **Reasoning and prompt at that moment.** Shows the text the agent wrote just before the edit and the prompt you had given.
- **Undo one step.** `revert-step` prints a `git apply`-compatible inverse patch, or applies it with `--apply`.
- **Timeline and inspection.** `sessions`, `timeline` and `show` list and explain every step, with +/- counts.
- **Flaky-test guard.** `--retries N` runs each state several times and takes a majority vote.
- **Shareable HTML report.** `--html` writes one self-contained file with the full timeline and the bisect result. A sample is at [sample-report.html](sample-report.html).
- **Agent-agnostic.** Built-in adapters for Claude Code and Codex CLI, plus a plain JSONL format for any other agent.
- **Local and offline.** No network calls, no API key, no telemetry. Single static binary.

## How it works

```
 agent transcript            replay                         bisect
 ─────────────────   ─────────────────────────   ──────────────────────────────
 Edit, Write,        step 1 ─ step 2 ─ … ─ N     binary search over prefixes:
 apply_patch, Bash ─▶ state after step i      ─▶ test(state i) passes or fails
 (Bash = opaque)     in a temp dir, base =       first failing i = culprit
                     session commit or HEAD
                     drift: transcript says the
                     file was X, replay says Y
                     → flagged, then re-synced
```

1. **Replay.** Each tool call in the transcript that changes files becomes a step, and each shell call is recorded as an opaque step. agentbisect materializes the repo state after step *i* in a temp directory, starting from the session's base commit.
2. **Prefix bisect.** It runs your `--test` command on the states it probes and narrows down the first state where the test fails. Steps are never skipped or reordered, because later edits often depend on earlier ones.
3. **Drift.** If the transcript's recorded "before" content differs from what replay reconstructs, something changed outside the agent, usually a shell command. agentbisect reports the drift and re-syncs from the transcript so later states stay exact.

## Install

```sh
go install github.com/atg06/agentbisect/cmd/agentbisect@latest
```

Or download a binary for Linux, macOS or Windows (amd64 and arm64) from the [Releases page](https://github.com/atg06/agentbisect/releases) and put it on your `PATH`. Each release includes `checksums.txt`.

Requirements: `git` on the `PATH`. Go 1.22 or newer only if you build from source.

## Quick start

```sh
cd your-repo
agentbisect sessions                          # which agent sessions exist for this repo
agentbisect timeline                         # every step of the newest session
agentbisect bisect --test "go test ./..."    # find the step that broke the tests
agentbisect show 5                           # diff, prompt and reasoning for step 5
agentbisect revert-step 5 > undo.patch       # inspect the undo patch
git apply undo.patch                         # or: agentbisect revert-step 5 --apply
```

Other useful forms:

```sh
agentbisect bisect --test "npm test" --setup "npm ci" --timeout 5m
agentbisect bisect --test "pytest -x" --retries 3 --html bisect.html
agentbisect report --html timeline.html
agentbisect export --out session.jsonl
agentbisect bisect --test "sh test.sh" --session session.jsonl
```

## Command reference

Global flags come before the command: `--json` (machine-readable output), `--no-color`, `-C dir` (run as if started in `dir`). `--no-color` also honours the `NO_COLOR` environment variable, and colours are off when stdout is not a terminal.

`--session` accepts a session ID prefix, a path to a session file, or `latest` (the default: newest session for this repository, any agent).

| Command | Purpose | Flags |
|---|---|---|
| `sessions` | List Claude Code and Codex CLI sessions for this repo, newest first | `--agent claude\|codex\|all` (default `all`), `--limit N` (default 20, `0` = all), `--json` |
| `timeline` | List every step with time, tool, +/- counts and files | `--session`, `--base REF`, `--json` |
| `show <step>` | Full diff, your prompt, the agent's reasoning, drift | `--session`, `--base REF`, `--json` |
| `bisect` | Find the step that broke your tests | `--test CMD` (required), `--setup CMD`, `--timeout D` (default `10m`, `0` = none), `--retries N` (default 1), `--html FILE`, `--keep`, `--verbose`, `--session`, `--base REF`, `--json` |
| `revert-step <step>` | Print a patch that undoes one step; `--apply` applies it | `--apply`, `--session`, `--base REF`, `--json` |
| `export --out FILE` | Write a session in the agentbisect JSONL format (`-` = stdout) | `--out` (required), `--session` |
| `report --html FILE` | Write a self-contained HTML timeline, no bisect needed | `--html` (required), `--session`, `--base REF` |
| `version` | Print the version | none |

`--base REF` sets the git ref the session started from. By default it is the commit the session recorded if that commit exists in this repository, otherwise `HEAD`. The chosen base is printed on stderr.

Exit codes: `0` culprit found (or success), `1` error, `2` usage error, `3` nothing to bisect (the test already fails at the base, or still passes at the end), `130` interrupted.

## Supported agents

| Agent | Transcript source | Support |
|---|---|---|
| Claude Code | `~/.claude/projects/<slug>/*.jsonl` (plus `$CLAUDE_CONFIG_DIR` if set) | ✓ Built in: `Edit`, `MultiEdit`, `Write`; `Bash` is shown as opaque |
| Codex CLI | `~/.codex/sessions/**/rollout-*.jsonl` (plus `$CODEX_HOME` if set) | ✓ Built in: `apply_patch`, including file moves |
| Cursor, Aider, custom tools | Any transcript converted to JSONL | Via the plain JSONL format described in [FORMAT.md](FORMAT.md) |

## Limitations

- **Shell commands are not re-run.** Steps that ran `Bash` are marked opaque. agentbisect cannot know what a command changed, so any effect it had is detected only as drift, and it is attributed to the nearest preceding opaque step.
- **Prefix-only.** agentbisect finds the first bad prefix. It does not try skipping or reordering steps, so it cannot tell you that a later edit alone would have been fine.
- **Drift is detected, not repaired.** Human edits made during the session appear as drift. Replay trusts the transcript from that point on.
- **Your test must be deterministic.** A flaky test can mislead the search. Use `--retries` to reduce this, and check the culprit before reverting.
- **Test runs cost time.** Each probe runs your command. Use `--setup` for one-time work such as `npm ci`, and `--timeout` to stop hangs.
- **Transcripts must still exist.** agentbisect reads the agent's local session files. Once the agent deletes them, a session cannot be bisected. Run `export` while the file is still there if you want to keep a copy.
- **Format scope.** Only Claude Code and Codex CLI have built-in adapters in v1.

## Privacy

agentbisect runs entirely on your machine. It makes no network calls and needs no API key. It reads local transcript files and your git repository, and writes only to its own temporary directories and to the output files you name. Your working tree is never modified, except when you run `revert-step --apply`.

Transcripts can contain prompts, code and command output. Review any `--html` report or exported JSONL before you share it.

## FAQ

**Does it need an API key or an LLM?**
No. The search uses your test command as the only oracle. The explanation is the reasoning the agent already wrote into its transcript.

**Does it modify my repository?**
No. Bisecting happens in temporary directories. Only `revert-step --apply` changes your working tree, and it checks the patch with `git apply --check` first.

**Why is my session not listed?**
`sessions` lists only sessions whose working directory is inside the current git repository. Pass `--session path/to/file.jsonl` to use a transcript directly.

**Can I use it with Windows?**
Yes. Release binaries are provided for Windows amd64 and arm64. Path handling is case-insensitive there.

**Can I add my own agent?**
Yes. Convert its transcript to the JSONL format in [FORMAT.md](FORMAT.md) and run `bisect --session file.jsonl`. Adapters for new agents are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md).

**What is the difference from `/rewind`?**
`/rewind` restores an earlier point you choose. agentbisect finds the step that caused the failure, using your test as the judge, and shows the agent's reasoning for it.

## Documentation

- [SPEC.md](SPEC.md): product spec, feature IDs and replay semantics
- [FORMAT.md](FORMAT.md): JSONL interchange format
- [ARCHITECTURE.md](ARCHITECTURE.md): packages and data flow
- [CONTRIBUTING.md](CONTRIBUTING.md): how to contribute and the test rules
- [CHANGELOG.md](CHANGELOG.md): release history

## License

[Apache-2.0](../LICENSE) © 2026 atg06
