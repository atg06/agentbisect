# agentbisect JSONL interchange format (v1)

A plain JSONL file (UTF-8, one JSON object per line). Any agent or editor
integration (Cursor, Aider, custom tooling) can emit it and then run
`agentbisect bisect --session file.jsonl`.

## Line 1: header

```json
{"agentbisect":1,"session":{"id":"abc","agent":"aider","cwd":"/repo","git_branch":"main","base_commit":"<sha>","started":"2026-01-02T03:04:05Z","warnings":[]}}
```

All `session` fields are optional. `base_commit` is the git commit the session
started from, if known. A reader must reject a `agentbisect` value higher than it supports.

## Lines 2..N: one step each

```json
{"index":1,"time":"2026-01-02T03:04:05Z","tool":"Write","op":"write",
 "changes":[{"path":"src/a.go","before":null,"after":"package a\n","created":true}],
 "prompt":"last user prompt","reasoning":"assistant text before the tool call","tool_use_id":"t1"}
```

| field | meaning |
|---|---|
| `index` | 1-based position; if 0/omitted it is assigned from line order |
| `time` | RFC 3339 timestamp |
| `tool` | free text: `Edit`, `Write`, `apply_patch`, `Bash`, ... |
| `op` | `write`, `edit`, `delete` or `opaque` (shell step: no file changes tracked); default `edit` |
| `command` | shell command, for `opaque` steps |
| `prompt`, `reasoning`, `tool_use_id` | optional context shown in reports |
| `changes[]` | file changes of the step (see below) |

### `changes[]` entries

| field | meaning |
|---|---|
| `path` | repo-relative path, forward slashes |
| `before` | full content before the step; `null` = unknown (or file absent if `created`) |
| `after` | full content after the step; `null` = unknown (see `deleted`/`edits`/`patch`) |
| `created`, `deleted` | booleans, omitted when false |
| `edits` | ordered `[{"old","new","all"}]` replacements, used when `before` is unknown |
| `patch` | Codex `apply_patch` section text for this file (`*** Update File: ...`), applied by replay |

Provide the most precise information available: full `before`/`after` gives exact
replay and drift detection; `edits` or `patch` work without `before`.
`null` and `""` are different: `"after":""` is an empty file.
For a `patch` with `*** Move to:`, put the destination path in `path` (listed first) and add
a separate `deleted` change for the source path.
