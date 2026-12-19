# Phase 15 · In-app coding

[Editor guide](editor.md) · [Workspace](screenshots/editor.png) · [Review](screenshots/editor-review.png) · [Terminal](screenshots/editor-terminal.png) · [Mobile](screenshots/editor-assistant-mobile.png)

## What was checked

- **Windows browser workflow.** Chrome opened a temporary SmartServe example through the local gateway. A loopback model supplied a deterministic fix for an exact-capacity reservation. The test checked the shared file and absence of unrelated context, rejected a proposed edit, applied it on a second review and verified the saved bytes. A separately approved Node test command ran two assertions against the changed code. It checked the output and exit code. Additional coverage includes switching models, Find, opening by path, command cancellation, review of a revert, new files, external-change recovery, preserving a dirty tab across navigation, sign-out and mobile layouts.
- **Offline assistant checks.** Ask and Plan remain advisory. Tests cover malformed proposals, ambiguous replacements, unshared targets, secret and size checks, history bounds, split UTF-8 frames and interrupted streams. The simulated response tests the integration. It gives no evidence of coding accuracy on a live model.
- **Review and file boundaries.** Tests exercised dashboard-only access, session and project matching, expiry, rejection, token replay, changed files and directories, hidden and reserved paths, UTF-8 and line endings, command output limits and cancellation. Windows hard-link and junction fixtures passed separately outside the restricted test environment. Symbolic-link creation remained unavailable under the current Windows privileges.
- **Regression checks.** The main Go suite ran with browser tests and local Claude Code and Codex fixtures enabled. Vet and the separate Bifrost tests were also run. The optional external SDK environment was disabled. Screenshots use synthetic source and a sample folder label. No live generation, real SmartServe files or paid provider credentials were used for the editor tests.
- **Build scope.** Windows amd64 was exercised locally. Linux amd64 and macOS arm64 were cross-compiled only. The development signing key is for local verification. The editor's command runner is not a security sandbox.

## Reproduce

Use Node with Playwright Core on its module path, Chrome and Go. The browser test creates its own temporary profiles, local model server and source files. To test an extracted release, set `LLMR_STUDIO_BINARY` to the absolute path of its trusted executable before the focused browser test.

```powershell
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
node tests/e2e/studio-actions.cjs
go test -count=1 ./tests/e2e -run '^TestStudioBrowser$' -v
go test -count=1 ./internal/projects ./internal/terminal ./internal/gateway
$env:LLMR_CLAUDE_SMOKE = '1'
$env:LLMR_CODEX_SMOKE = '1'
go test -count=1 ./...
go vet ./...
Push-Location bench/bifrost
go test -count=1 ./...
go vet ./...
Pop-Location
```
