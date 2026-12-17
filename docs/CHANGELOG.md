# Changelog

All notable changes to this project are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [Semantic Versioning](https://semver.org/).

## [0.1.0] - 2026-12-17

First release.

### Added

- **OZ-001** Model and Claude Code adapter: `Edit`, `MultiEdit` and `Write` steps, `Bash` steps as opaque, prompt and reasoning extraction. Sub-agent (sidechain) messages are ignored.
- **OZ-002** Codex CLI adapter and `apply_patch` engine, including `*** Move to:` file moves.
- **OZ-003** Generic JSONL interchange format, readable and writable (see [FORMAT.md](FORMAT.md)).
- **OZ-004** Replay engine with drift detection. Base snapshot from `git archive`, so the user's working tree is never touched.
- **OZ-005** Bisect engine with `--retries` (majority vote), `--timeout`, `--setup` and a verification of both endpoints.
- **OZ-006** Session discovery for the current repository, and `sessions`. Session paths are rebased to the repository root.
- **OZ-007** Reports: terminal, `--json` and self-contained HTML (`--html`).
- **OZ-008** `revert-step`, which prints a `git apply`-compatible undo patch, and `--apply` with a `--3way` fallback.
- **OZ-009** `timeline`, `show` and `export`.
- **OZ-010** Myers line diff and unified diff writer.

### Known limitations

- Shell (`Bash`) commands are never re-run. Their effects appear only as drift.
- Only Claude Code and Codex CLI have built-in adapters. Other agents use the JSONL format.
- Bisect follows the session's steps in order. Steps are never skipped or reordered.

[0.1.0]: https://github.com/atg06/agentbisect/releases/tag/v0.1.0
