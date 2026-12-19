# Phase 16.3 · Automatic subscription collaboration

[Workflow guide](subscriptions.md) · [Team setup](screenshots/loop-setup.png) · [Auto on mobile](screenshots/loop-setup-mobile.png) · [Approval](screenshots/loop-confirm.png) · [Results](screenshots/loop-live.png) · [Mobile](screenshots/loop-mobile.png)

## Live follow-up on Windows · 19 December 2026 UTC

The earlier build lost the user's choice of Windows sandbox when isolating Codex from API profiles. Two live runs stopped at review. The first also used a Node 24 test flag that the desktop's Node 22 did not accept. Switching to a compatible command fixed the check, but the read-only review remained blocked.

The corrected build preserves the configured Windows sandbox implementation alongside the existing role permissions. One approved Auto task then completed two rounds in 58 seconds. Claude Code fixed the calculation of peak simultaneous guests in a fresh reservation project. Codex inspected the saved files, echoed the editor’s unique handoff reference and returned a marker present only in the test file. It requested a new regression with the tag `R-MXJPF`. Claude added that exact case. The local check passed again, Codex verified the test and LLMR returned `complete`. The task explicitly required an independently designed regression, so a second round was expected.

Windows recorded four separate CLI processes in the expected order. Both Codex invocations used ChatGPT authentication and read-only access. All four project tests passed, along with independent checks against 10,000 generated schedules and 50,000 visits. Automatic Team selection and the opposite direction were covered by the offline browser tests below.

All three attempts used verified subscription logins. The isolated gateway databases had zero receipts, jobs and comparisons. Claude usage credits were off, and Codex reported no additional credits. Provider invoices were not inspected. No separate API charge was observed.

## Offline checks

The Windows browser test opened Projects and the editor in an isolated profile and used local CLI fixtures. It ran both handoff directions. Claude Code edited first in Team. Codex edited first in Auto. The reviewer returned a keyboard-focus issue in round one. The fixture required the editor to receive that feedback in round two and required the reviewer to receive the revised summary. The browser asserted all four steps in order.

The browser also exercised the approval preview, cancellation before starting, an approved PowerShell check, failure details displayed as plain text, round exhaustion and stopping a running process. Screenshots show fixtures. No SmartServe files were used.

Controller tests cover two-way feedback, approval without tests, a failed check vetoing approval, repeated output, malformed or incomplete reports, sign-in changes, cancellation, permissions and time limits. Gateway tests cover origin, owner, project, token replay, changes to approved parameters, concurrent starts, terminal injection, logout, project removal, and disconnect. The gateway retained its local-only pin and zero inference receipts in the isolated tests.

An additional Windows test used deterministic agents, a temporary reservation rule on disk and a real PowerShell check. The first check failed with exit code 7. The reviewer requested a strict boundary. The editor received the feedback, changed the file and passed the next check. The final review approved the change. The test also verified that the local error text was absent from both prompts.

A separate Windows diagnostic confirmed the installed Claude Code and Codex account types and checked their CLI help against the required options. A browser check of the rebuilt executable verified both routing previews with Claude Pro and ChatGPT in an isolated profile. It blocked task launches and recorded zero gateway receipts. These startup diagnostics did not submit a coding task. The [Phase 16.2](phase16.2-validation.md) test covered the earlier interactive plugin workflow. Provider invoices and overage scenarios were outside these tests.

## Reproduce

From the LLMR root on Windows, run the following with Go 1.24.5 or later, Node.js, Chrome and Playwright Core available.

```powershell
go test -count=1 ./internal/codingtools ./internal/gateway ./internal/terminal -run '^Test(Loop|Native|Embedded|Run)'
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
go test -count=1 ./tests/e2e -run '^TestNativeBrowser$' -v
```

Run the installed-tool diagnostic only if you want to check your own local sign-ins. It does not submit a prompt.

```powershell
$env:LLMR_LOOP_SMOKE = '1'
go test -count=1 ./internal/codingtools -run '^TestInstalledLoopSetup$' -v
Remove-Item Env:LLMR_LOOP_SMOKE
```

## Limits

Automatic execution is opt-in and available on Windows. The editor has permission to modify saved files, and local checks run as the current user. The read-only reviewer is a separate CLI invocation. The controller passes bounded summaries, plus the status of any user-approved check, between turns. It never treats model output as a command. A reviewer can miss defects, and a trusted project check can itself run arbitrary code. Only use trusted projects and review changes before merging.
