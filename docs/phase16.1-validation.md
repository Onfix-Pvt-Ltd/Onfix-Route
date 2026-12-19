# Phase 16.1 verification

[Pairing guide](pairing.md) · [Desktop](screenshots/pair.png) · [Mobile](screenshots/pair-mobile.png) · [Challenge plan](screenshots/pair-challenge-mobile.png) · [Confirmation](screenshots/pair-confirm-mobile.png)

## What was verified on Windows

- **Account checks.** The built Windows executable used the desktop search path and a disposable project. It found the registered Codex app even when its CLI was absent from that path. The dashboard reported Claude Pro, ChatGPT, Node.js and the official user plugin ready. A challenge approval was created and cancelled. The temporary project remained empty.
- **Plugin setup.** Claude Code 2.1.349 installed the official OpenAI plugin 1.0.6 for the current user. A separate opt-in check ran the user-scoped plugin listing and its setup diagnostic in a temporary folder with the launch environment. It returned verified ChatGPT authentication through the Codex app server. The restricted sandbox blocked the initial app-server check. The normal desktop check succeeded.
- **Integration boundaries.** Tests exercise fixed workflow arguments, user-scope installation, missing or conflicting marketplace metadata, disabled plugins, absent and ambiguous logins, API keys, provider overrides, malformed settings, parent configuration, redaction, stale projects, wrong origins, logout and single-use confirmations. LLMR’s gateway pin, Local only policy and inference receipts remain unchanged.
- **Browser.** An isolated SmartServe fixture exercised installation and refresh, an API-key account, manual platform guidance, cancelled approvals, a changed login, all three workflows, both editor links and mobile controls. The browser used real dashboard approvals with simulated account checks and terminal operations. The screenshots use a sample display path.
- **Plugin runtime.** Six tests from OpenAI’s installed plugin passed with its fake Codex executable. They exercised normal and adversarial reviews, a write task, rejected authentication, waiting for a main task and isolation between Claude sessions. Node emitted a Windows child-process shell deprecation warning in this upstream test harness.

No live coding prompt was sent. No production project was used for these checks. Native workflow instructions are guidance. The tests do not establish model compliance, coding quality, actual plan capacity or a billing guarantee.

## Regression coverage

The full Go suite recorded **322 passing top-level tests**, including **15 browser scenarios**, and six top-level skips. The optional native setup check, a hard-link test and a junction test passed in separate runs. Windows lacked permission for the remaining three symbolic-link fixtures and two nested release symlink checks. Go vet passed for the main and Bifrost modules. The Bifrost tests and JavaScript syntax checks passed. Linux amd64 and macOS arm64 builds were cross-compiled. Only Windows supports opening the pair terminal from the dashboard. The archives use the local development signing key.

## Reproduce

Use Go 1.24.5 or newer, Playwright Core on Node’s module path and an installed Chromium browser. The first two commands use fixtures.

```powershell
go test -count=1 ./internal/codingtools ./internal/gateway -run 'TestPair|TestNestedPair|TestProject'
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
go test -count=1 ./tests/e2e -run '^TestSubscriptionBrowser$' -v
```

For an optional native setup check, first verify the installed OpenAI plugin and its version in Claude Code. The following command runs its local diagnostic with your signed-in tools. It never submits a coding task. Use the version installed on your device.

```powershell
$env:LLMR_PAIR_SMOKE_VERSION = '1.0.6'
go test -count=1 ./internal/codingtools -run '^TestInstalledPairSetup$' -v
Remove-Item Env:LLMR_PAIR_SMOKE_VERSION
```
