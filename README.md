# agentbisect

**git bisect for AI coding-agent sessions.** Your agent made 80 edits and the tests are red. agentbisect replays every file edit of a Claude Code or Codex CLI session, binary-searches for the first step after which your test command fails, and shows the agent's reasoning and your prompt at that moment. It can then produce a patch that undoes only that step.

It runs locally, makes no network calls, needs no API key, and never touches your working tree during the search.

## Install

```sh
go install github.com/atg06/agentbisect/cmd/agentbisect@latest
```

Or build from source (Go 1.22 or newer, `git` on the `PATH`):

```sh
git clone https://github.com/atg06/agentbisect.git
cd agentbisect
go build -o agentbisect ./cmd/agentbisect
```

## Usage

```sh
cd your-repo
agentbisect sessions                          # list agent sessions for this repo
agentbisect timeline                          # every step of the newest session
agentbisect bisect --test "go test ./..."     # find the step that broke the tests
agentbisect show 5                            # diff, prompt and reasoning for step 5
agentbisect revert-step 5 > undo.patch        # inspect the undo patch
git apply undo.patch                          # or: agentbisect revert-step 5 --apply
```

## Documentation

Full documentation is in [docs/](docs/README.md):

- [docs/README.md](docs/README.md): features, how it works, command reference, limitations, FAQ
- [docs/FORMAT.md](docs/FORMAT.md): JSONL format for other agents
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): packages and data flow
- [docs/CONTRIBUTING.md](docs/CONTRIBUTING.md): how to contribute
- [docs/CHANGELOG.md](docs/CHANGELOG.md): release history

## License

[Apache-2.0](LICENSE)