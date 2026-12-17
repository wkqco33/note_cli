# note_cli Development Guide

This guide keeps every agent (AI and human) working in this repository on the same conventions. Read it before starting work. For user instructions see [README](./README.md); for contribution workflow see the [contribution guide](./docs/CONTRIBUTING.md).

## Project overview

`note_cli` is a terminal-based note editor backed by local SQLite or a remote API.

- Language: Go (see the `go` directive in `go.mod`)
- CLI framework: [wcli](https://github.com/wkqco33/wcli)
- TUI/forms: [huh](https://github.com/charmbracelet/huh), [bubbletea](https://github.com/charmbracelet/bubbletea), [glamour](https://github.com/charmbracelet/glamour), [lipgloss](https://github.com/charmbracelet/lipgloss)
- Tooling: `task` (Taskfile.yml), `go vet`, `gofmt`, `golangci-lint`

## Code layout

```text
.
├── main.go      # entry point (calls cmd.Execute())
├── api/         # backend API client
├── attachments/ # attachment text extraction
├── cmd/         # command definitions + command-only logic/helpers
├── config/      # config load/save, secret encryption, build info
├── embedding/   # embedding vectors and similarity calculation
├── llm/         # LLM client and prompts
├── local/       # local SQLite note store
├── tui/         # terminal UI such as external editor integration
└── utils/       # shared utilities: logger, spinner, etc.
```

Per-file descriptions live in the [contribution guide's project structure](./docs/CONTRIBUTING.md#프로젝트-구조).

## Development philosophy

- Data structures are `struct`s with explicit schemas and visible types.
- Separate I/O and external dependencies (wcli execution, huh forms, network) from pure logic (parsing, filtering, string handling) so it stays testable. Extract pure logic into `func`s and leave only orchestration inside `Run`.
  - Example: table generation for `printBoardTable` is split into the pure function `buildBoardTable`.
  - Example: search/delete logic for the `clean` command is split into `findCleanCacheFiles` and `cleanCacheFiles`.
- Add test-only interfaces and hooks sparingly (e.g. `utils.SetLoggerHandler`, `stdinIsTerminal`).

## Coding rules

- Follow Go standard style (`gofmt`) and keep `go vet` warning-free.
- Write comments in English, only where needed and concisely.
- Wrap errors with context using `fmt.Errorf("... : %w", err)`.
- User-facing output strings are Korean.
- Extract hardcoded values into constants (e.g. `maxAttachedFileSize`).
- Create test files per package (`*_test.go`).

## Interactive input (TUI) rules

`huh`/`tui`-based input is allowed **only when stdin is a terminal**. Because a prompt that silently cancels in pipes, CI, or agent environments makes automation look successful, follow these rules.

- When adding new input, selection, or confirmation, use the helpers in `cmd/interactive.go` (`requirePrompt`, `askConfirm`, `runNoteForm`) instead of calling `huh` directly.
- When a prompt cannot be shown, return `ErrInteractionRequired` (→ `interactionRequired(hint)`) to fail with **exit code 2**. The message must name the flags that replace the prompt (`--yes`, `--title`, etc.).
- Only when a human cancels (`huh.ErrUserAborted`) do you print guidance via `handlePromptError(err, cancelMsg)` and exit successfully (0).
- Commands that need input must always provide a flag or argument alternative (e.g. `--title`, `--yes`, `--password-stdin`). Never make a prompt mandatory.
- TTY detection goes through the `stdinIsTerminal` and `promptConfirm` hooks so tests can replace them (unit testing without a real TTY).

## Output stream rules

Follow the [CLI guidelines](./docs/CLI_GUIDELINES.md) to separate stdout and stderr.

- **stdout**: the command's actual result (note table, `--format json/yaml`, note body, final one-line result).
- **stderr**: progress and status messages, warnings, errors. Use `statusf`/`statusln` (`cmd/output.go`).
- Never write progress messages to stdout with `fmt.Printf`; it pollutes pipe consumers.
- With `-q/--quiet`, `statusf`/`statusln` and the progress bar (`newProgressBar`) suppress their output.
- The progress bar checks quiet and non-TTY state via `progressBarVisible` so animations never land in CI logs.
- Colors are auto-disabled on non-TTY, with `NO_COLOR`, or with `--no-color` (`resolveMarkdownStyle`, `os.Setenv("NO_COLOR")`).
- Use the standard flag names: `--json`, `--quiet/-q`, `--no-color`, `--no-input`, `--version`, `--no-pager`, `--debug`.

### Pager and progress feedback

- Long human-readable text (`list`/`search` text) goes to the pager through `writePaged`. Paging happens **only when stdout is a TTY**; it is skipped for `PAGER` (default `less -FIRX`), `quiet`, `--no-pager`, and JSON/YAML output.
- Wrap slow operations such as network calls in `utils.WithSpinner` to give feedback within 100ms. `WithSpinner` appears only after `spinnerDelay` (150ms) to avoid flicker on fast work, and prints nothing under `Quiet` or non-TTY.
- The spinner core is split into `withSpinner(message, out, delay, fn)` so it can be unit tested without a TTY.

## TDD workflow

Major features and changes follow **test-driven development (TDD)**.

1. **Write the test first** — add the behavior under test to `*_test.go`.
2. **Confirm failure** — verify it fails to build or fails without the feature.
3. **Implement** — write the minimal implementation that passes the test.
4. **Confirm pass** — verify all tests pass.

Testing principles:

- **Independent**: tests must not depend on other tests or external services.
- **Fast**: write unit tests that finish in milliseconds.
- Isolate external dependencies (HTTP, home directory, environment variables).
  - HTTP uses `net/http/httptest` (e.g. `newTestClient` in `api/client_test.go`).
  - Isolate the home directory with `t.TempDir()` + `t.Setenv("HOME", ...)`; since config paths prefer XDG, also clear `XDG_CONFIG_HOME`/`XDG_DATA_HOME`.
  - Use `t.Setenv` for environment variables.
- Prefer table-driven tests (inputs and expectations as struct slices).
- Cover low-coverage areas (especially `cmd`) by extracting the command's pure logic into functions that tests can reach.

## Verification commands

All of the following must pass after a change.

```bash
go vet ./...
gofmt -l ./...          # output must be empty
go test -race ./...
golangci-lint run ./...
```

With `task`:

```bash
task test    # go test -v -race -cover ./...
task build   # build the ncli binary
task fmt     # go fmt ./...
```

## Notes

- Avoid needless `go.mod`/`go.sum` churn from `go mod tidy`; revert changes the work does not need (`git checkout -- go.mod go.sum`).
- CI (`.github/workflows/ci.yml`) runs `gofmt`, `go vet`, `golangci-lint`, and `go test -race`.
- Release (`.github/workflows/release.yml`) runs `go vet` + `go test -race` on `v*` tag pushes, then produces cross-platform binaries and a GitHub Release.
- Commit messages: an English Conventional Commits prefix plus a concise Korean summary of the change.

## Related docs

- [Docs index](./docs/README.md)
- [Contribution guide](./docs/CONTRIBUTING.md)
- [CLI guidelines compliance](./docs/CLI_GUIDELINES.md)
- [API usage guide](./docs/CLIENT_API_GUIDE.md)
- [Security policy](./docs/SECURITY.md)
- [Code of conduct](./docs/CODE_OF_CONDUCT.md)
