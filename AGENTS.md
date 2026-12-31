# Flow: rules for agents

Read `docs/SPEC.md` first. It says what Flow is, what is out of scope, and who owns which paths.

## Commands

- **Every heavy command goes through `scripts/capped`**: `go build`, `go test`, `go vet`, `go get`, `go run`, `task ...`. It runs one at a time inside a 3 GB memory cap and loads the toolchain for this machine. Example: `scripts/capped go test ./internal/audio/...`. Never start a second heavy command yourself while one runs, and never raise the cap.
- Build, vet and test **only your own packages** (`./internal/<yours>/...`), not `./...`: other agents' packages may be half written.
- Add a module with `scripts/capped go get <module>@<version>`. **Never run `go mod tidy`** and never edit `go.mod` or `go.sum` by hand: the orchestrator tidies at the end.
- Cross-check the other systems before you finish: `GOOS=windows CGO_ENABLED=0 scripts/capped go vet ./internal/<yours>/...` and `GOOS=darwin CGO_ENABLED=0 scripts/capped go vet ./internal/<yours>/...` (cgo files are skipped there; say so in your report if part of your code could not be checked).
- Look at interface work without a window: `FLOW_PICTURES=<dir> scripts/capped go test ./internal/ui` saves screenshots (see `internal/ui/stage_test.go`).
- **No git writes** (no add, commit, stash, checkout, reset). The orchestrator commits.
- Do not install system packages and do not use `sudo`.
- Temporary files go in the scratch folder named in your brief, never in the repository and never anywhere else under `/tmp`. Delete large ones when done. Keep downloads small.
- Do not play sound on the real speakers and do not open windows on the user's desktop. Use a PipeWire null sink or a capture backend for audio tests; use headless tools for screenshots.

## Code

- Go 1.27, `gofmt`, `go vet` clean. Small packages with a short doc comment. Exported names documented.
- Shared types are in `internal/core`. If the contract is missing something, do not change it: note it in your report under "Contract requests".
- Packages under `internal/` (other than `app`) import `internal/core` and third-party modules only. `internal/ui` may import `internal/app`; only `main`, `internal/desktop` and `internal/ui` know Gio.
- Errors: return and wrap with `%w`; no panics; `context.Context` first on anything that blocks or does I/O; every goroutine has a way to stop. Log with `log/slog`.
- Platform code: `_linux.go`, `_windows.go`, `_darwin.go` (or build tags) with an `_other.go` fallback that returns a clear "not supported on this system" error. Windows code must build without cgo.
- Dependencies: MIT, BSD, Apache-2.0, ISC, MPL-2.0 or Unlicense only; prefer pure Go; check that the module is still maintained before adding it.
- Tests next to the code, table-driven where it helps, no network, no sleeping for timing (use channels or fake clocks).
- Comments explain why, not what. English only. Diagrams in Mermaid, never ASCII art.
- Instruction files are `AGENTS.md` only: never create a `CLAUDE.md`.

## Spotify

Follow section 3 of the spec to the letter. If a feature would break one of those rules, leave it out and say so in your report.
