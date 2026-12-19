# Phase 18 offline validation

The Group chat tests used simulated subscriptions in disposable Windows profiles. No model inference, paid requests, sign-in changes or private project files were used for validation. The SmartServe conversation in the [desktop](screenshots/groups-desktop.png) and [mobile](screenshots/groups-mobile.png) screenshots is scripted.

## Coverage

- [Planning](../internal/discussion/discussion_test.go) checks speaking order, mentions, history length, JSON boundaries, credentials, ordinary Unicode and independent replies.
- [CLI adapter](../internal/codingtools/group_test.go) checks both sign-ins before each turn, restricted arguments, isolated folders, stripped environment variables, CLI cancellation, denied actions, malformed output and error redaction.
- [Gateway](../internal/gateway/groups_test.go) exercises a real loopback server. It checks the proposal reaching the critic and the critique reaching the final author, earlier context on follow-ups, room and session isolation, duplicate sends, status changes, session cleanup, stopping and disconnects. The fixture fails if an unexpected turn runs.
- [Browser](../tests/e2e/groups.cjs) drives Chromium on desktop and phone layouts. The [Windows harness](../tests/e2e/groups_windows_test.go) builds two local [test executables](../tests/e2e/testdata/groups/main.go) on an isolated search path. They check normal CLI arguments and the actual prompts passed on stdin. They reject a missing handoff, leaked test credentials or unexpected workspace files. One scenario changes Claude’s sign-in to API-key billing after Codex responds. LLMR must stop before the next model reply. Another simulates a plan limit.
- Existing Chat, Projects, Studio, Changes, Source Control, native collaboration and coding-team browser workflows were run alongside the new suite. The Go suite and targeted static checks passed.

## Reproduce

Use Go, Node, Chromium or Chrome, and Playwright Core. Run the following from the repository root. Set `NODE_PATH` only if Playwright Core is installed outside the normal Node module search path.

```powershell
go test -p 3 -count=1 ./...
go vet ./internal/discussion ./internal/codingtools ./internal/gateway ./internal/command ./tests/e2e
$env:LLMR_BROWSER_TESTS = "1"
$env:LLMR_CHROME = "C:\Program Files\Google\Chrome\Application\chrome.exe"
go test -count=1 ./tests/e2e -run '^TestGroupChatBrowser$' -v
```

Optionally set `LLMR_STUDIO_BINARY` to an absolute path to a built Windows executable to exercise its embedded UI. Use an existing empty directory for `LLMR_SCREENSHOTS` to collect previews.

## What still needs a live account

The tests do not establish provider availability, actual allowance consumption, overage settings, answer quality or acceptance of every CLI event emitted by future versions. LLMR rejects unsupported events and has no API fallback for group chat. Check your plan settings before a live send. See [Group chat](group-chat.md) for setup and limits.
