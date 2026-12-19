# Onfix-Route (LLMR)

Owned by Onfix Pvt Ltd. LLMR is a local model gateway and Windows desktop app (current release: LLMR Desktop 0.1.0).

The main use is running Claude Code and Codex together on their subscription logins, with no API-key fallback:
- Native agents (Decide / Build)
- Group chat
- The "Work until reviewed" loop
- The Projects editor, source control, and the Jira-to-pull-request flow

The gateway also supports API, Ollama and compatible models, routing, Compare, and Rollout.

## Layout
- `cmd/llmr`: CLI and gateway entry point (`llmr start`, `-chat`, `-projects`, `-groups`, `-agents`)
- `cmd/llmr-release`: release tooling
- `internal/`, `pkg/`: Go source (Go 1.24.5, module `llmr.local`, embedded SQLite via modernc)
- `ui/`: web dashboard (plain JS/CSS, embedded through `ui/embed.go`)
- `desktop/`: Windows desktop app (C#, .NET 9 WPF + WebView2). Build with `desktop/build.ps1`, package with `desktop/package.ps1`
- `tests/` (agent, desktop, e2e), `eval/`, `bench/`: tests, evaluations, benchmarks
- `docs/`: user guides, plus phase validation reports (latest is phase 20.1)
- `.github/workflows/desktop-release.yml`: publishes the desktop ZIP when a `vX.Y.Z` tag is pushed. It requires `docs/releases/X.Y.Z.md`

## Commands
- Run: `go run ./cmd/llmr start`
- Test: `go test ./...`
- Desktop (Windows): `.\desktop\build.ps1 -Restore -Shortcuts`

## Working rules
- Work on a branch and open a pull request. Never push to main and never push release tags unless the owner asks.
- Run `go test ./...` after changes and report the results.
- Bring decisions to the owner instead of deciding alone.
- Never commit secrets, keys, `.env` files or local databases (see `.gitignore`).
- Keep replies short and plain.
