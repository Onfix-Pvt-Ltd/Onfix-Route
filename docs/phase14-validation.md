# Phase 14 · Project workspaces

[How to use Projects](projects.md) · [First project](screenshots/projects-empty.png) · [Desktop](screenshots/projects.png) · [Mobile](screenshots/projects-mobile.png)

## Verification on Windows amd64

The full suite passed with Chrome browser tests and the installed Claude Code and Codex fixture tests enabled. It passed 272 top-level tests. One symlink test and two release symlink subtests skipped because of Windows privileges. The optional SDK environment was disabled. Both root and Bifrost vet checks and the separate Bifrost test suite passed.

- **Real local checks** verified the CLI account types in an isolated dashboard, the installed Git Credential Manager, a temporary project folder and the launch confirmation. No new login, paid message or subscription generation was needed.
- **Live public GitHub** cloned the small [Hello-World example](https://github.com/octocat/Hello-World) with credential helpers disabled. The new workspace returned its branch and file listing.
- **Offline Git tests** checked configuration and credential isolation, explicit opt-in, invalid URLs, clone failure handling, refusal to overwrite and preservation of nonempty partial checkouts. The private GitHub browser flow was not run against a live account.
- **Browser tests** used temporary real folders and synthetic coding-tool states, picker results, clone responses and terminal launches. They exercised sign-in, consent and cancellation, project switching, tab-local drafts, exit to general Chat, file rejection, explicit attachment, forgetting a folder, persistence, sign-out and responsive layouts. The screenshots use an example project named SmartServe. They contain no real project data.
- **Launcher checks** covered fixed commands, safe paths, account environment separation and redacted CLI output. Existing gateway CLI tests used installed tools with local fixtures. The interactive terminal, Windows folder chooser and provider sign-in were not manually completed.
- **Access controls** checked the dashboard session and same-origin requirements, rejected unexpected fields and launch arguments, blocked stale project identities, and verified that project work did not change the model pin or add inference receipts.

The native launchers and Browse button target Windows. Linux amd64 and macOS arm64 builds were cross-compiled only. The archives use the local development signing key.

## Reproduce

Set the Go cache to a writable folder if needed. Make Playwright Core available to Node, install the two CLIs for their optional fixture tests and select an installed Chrome executable.

```powershell
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
$env:LLMR_CLAUDE_SMOKE = '1'
$env:LLMR_CODEX_SMOKE = '1'
go test -count=1 ./...
go vet ./...
go test -count=1 ./tests/e2e -run TestProjectsBrowser -v
Push-Location bench/bifrost
go test -count=1 ./...
go vet ./...
Pop-Location
```

Set `LLMR_SCREENSHOTS` to a writable folder to capture the example project. The live public clone and local account checks are separate from the automated fixtures.
