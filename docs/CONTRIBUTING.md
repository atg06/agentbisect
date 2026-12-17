# Contributing to agentbisect

Thanks for helping. agentbisect is a small Go CLI with no runtime dependencies beyond `git`. Keep changes small, tested and traceable to a feature ID.

## Setup

```sh
git clone https://github.com/atg06/agentbisect
cd agentbisect
make build test      # build bin/agentbisect and run all tests
make lint            # gofmt check + go vet
make race            # tests with -race (Linux/macOS)
```

Requirements: Go 1.22 or newer, `git`, and `sh` for the end-to-end tests. The end-to-end tests are skipped on Windows.

## Feature IDs (OZ-###)

Every feature in [SPEC.md](SPEC.md) has an ID (`OZ-001` to `OZ-010`). Use it everywhere:

- **Code:** put the ID in the package doc comment or in the function comment, for example `// OZ-005`.
- **Tests:** put the ID in the test name, following the existing pattern. Examples: `TestOZ004_StateAtAndDrift`, `TestOZ005_E2E_BisectClaude`.
- **Commits and PRs:** name the ID in the title or first line, for example `OZ-008: revert-step applies with git apply fallback`.
- **New feature:** add a row to the feature table in SPEC.md before opening the PR. Pick the next free number.

A feature without a test is not done. Each ID needs at least one test that fails when the feature breaks.

## Test rules

- **Fake data only.** Fixtures are generated in temp directories. Do not commit real transcripts, real prompts, real code or secrets. Use the existing helpers in `cmd/agentbisect/e2e_test.go` as the model.
- **No network.** Tests must not call external services. agentbisect itself makes no network calls, and a PR that adds one will be rejected.
- **Temp dirs only.** Tests write only under `t.TempDir()`. They must not touch the developer's real `~/.claude`, `~/.codex` or working tree. The E2E tests set `HOME`, `USERPROFILE` and `TMPDIR` for this reason.
- **Clean up.** A test that starts work directories must leave none behind. The interrupt test in `e2e_test.go` checks this.
- **Deterministic.** Use fixed timestamps and IDs in fixtures. A test that depends on timing will be flagged as flaky.
- **Golden files.** Update `internal/report/testdata/report.golden.json` only when the change is intended, and explain the change in the PR.

Before you open a PR, run:

```sh
make lint && make test
```

CI runs the same checks on Ubuntu, macOS and Windows with Go 1.22 and the latest stable Go.

## Style

- Standard library only. Adding a module needs a clear reason in the PR.
- Run `gofmt` (or `make fmt`).
- Errors go to stderr. Machine output goes to stdout and must stay valid with `--json`.
- Keep terminal output free of colour codes when stdout is not a terminal, or when `--no-color` or `NO_COLOR` is set.
- Do not change exit codes without updating the README command reference and CHANGELOG.

## Adding an agent adapter

1. Read [FORMAT.md](FORMAT.md). If the agent's transcript maps onto the generic format, a converter script may be enough, and no adapter is needed.
2. For a built-in adapter, create `internal/adapters/<agent>/` with a `doc.go` that names its feature ID. Convert the transcript to `model.Session`, following `internal/adapters/claudecode`.
3. Add anonymised fixtures under `testdata/`. Strip real paths, prompts and tool output.
4. Add the agent to `internal/discover` and document its transcript location in the README.
5. Add a row to the "Supported agents" table.

## Reporting bugs and requesting features

Use the issue templates. For bugs, include the agentbisect version, the exact command and the output. Remove anything private from transcripts before you paste them.

## Security

If you find a problem that could expose a user's transcripts or code, do not open a public issue. Contact the maintainer privately through GitHub first.

## Licence

By contributing, you agree that your contributions are released under the [Apache-2.0 licence](../LICENSE).
