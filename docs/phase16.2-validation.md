# Phase 16.2 verification

[Using subscriptions](subscriptions.md) · [Team approval](screenshots/native-confirm.png) · [Desktop session](screenshots/native-live.png) · [Phone layout](screenshots/native-live-mobile.png)

## Live coding follow-up

On 18 December 2026 UTC the Windows editor completed three tasks in an isolated reservation project. **Auto** selected Codex for the UI bug, then Claude Code for a separate performance task. Claude kept the boundary fix. **Team → Review code** used Claude Code to implement a table picker and OpenAI’s plugin to request a read-only Codex review.

The plugin job matched a Codex session for the same folder. Codex received the marker `L162R` and returned an original test tagged `KITE7Q`. Claude received the result and added the matching case. All three project tests passed, as did independent checks against 10,000 generated schedules. This exercised a single review round with explicit task and tool approvals.

All three launches verified Claude Pro and ChatGPT. Claude usage credits were off and both Codex sessions reported remaining plan capacity. The isolated LLMR database contained zero inference receipts after shutdown. There was no evidence of separate API billing. Provider invoices were outside the verification.

## Original Windows startup and fixture checks

The full regression run passed **329 top-level tests** including **16 browser scenarios**. Seven top-level tests were skipped in the sandbox. The optional installed session and plugin checks, hard-link test and junction test passed separately. Windows privileges prevented three symbolic-link fixtures and two nested release symlink checks. The final terminal environment correction was checked again with the installed programs, the real browser flow and targeted regression tests. The Bifrost module tests and vet passed.

- The installed Claude Code and Codex programs each reached a recognizable interactive display in a fresh folder. A check of the compiled Windows app using the normal desktop search path opened Auto into Codex and Team into Claude Code. No task text was inserted, no account or project prompt was approved and no live inference was requested. OpenAI’s plugin setup diagnostic confirmed ChatGPT authentication separately.
- The browser workflow used isolated executable fixtures behind the real Windows pseudoconsole. It checked specialty routing, local preview, cancelled approval, changed billing, keyboard and touch input, explicit insertion without submission, resize, normal exit, cancellation, reopening and both project and editor entry points. The sample conversation in screenshots is scripted. It is not evidence of a completed live collaboration.
- The server checks exact origin, dashboard session, project identity and a single-use approval. Tests reject substituted routes and commands, malformed dimensions and input from a different login. Disconnect, stop, logout and forgetting a project terminate the session. The tests check that no gateway model request, pin change or inference receipt is created.
- Windows uses a kill-on-close job and ConPTY. The process starts suspended and joins the job before it runs. Reader and writer activity are independent. The UI uses a locally bundled terminal with no remote assets, clipboard escape handling or clickable terminal hyperlinks. A fresh style nonce authorizes renderer styles.
- Only Windows supports the embedded session. Linux amd64 and macOS arm64 builds are cross-compiled. Release archives use the local development signing key.

The original checks covered launch, interactive transport, account detection and routing behavior. The live follow-up above tested collaboration separately. Neither run used SmartServe code or tested an overage scenario.

## Reproduce

With Go 1.24.5 or later, Node, Playwright Core on the module path and Chrome installed on Windows, run the fixture checks.

```powershell
go test -count=1 ./internal/codingtools ./internal/gateway -run '^Test(Embedded|Native)'
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
go test -count=1 ./tests/e2e -run '^Test(Native|Subscription|Studio|CodingTeam)Browser$' -v
```

The following optional startup diagnostic launches the actual installed programs in temporary directories and cancels without typing a task. Use it only with your own verified tools and accounts.

```powershell
$env:LLMR_NATIVE_SMOKE = '1'
go test -count=1 ./internal/codingtools -run '^TestInstalledEmbeddedSessions$' -v
Remove-Item Env:LLMR_NATIVE_SMOKE
```
