# Phase 16 · Automatic routing and collaborative coding

[Group guide](teams.md) · [Setup](screenshots/team-setup.png) · [Auto](screenshots/team-auto.png) · [Team](screenshots/team.png) · [Mobile task review](screenshots/team-review-mobile.png)

## Windows verification

The full Go suite completed with 311 passing top-level tests and four skips. All 14 browser scenarios passed, including the Phase 15 manual editor and the new group workflow. Separate reruns of the hard-link and junction tests passed outside the restricted environment. Windows privileges prevented symbolic-link fixtures, including two release subtests. Both Go vet checks, JavaScript syntax checks and the separate Bifrost tests passed. The optional external SDK environment was disabled.

A separate mixed-provider test exercised the OpenAI Responses, Anthropic Messages and Gemini Chat Completions adapters in one team with intercepted HTTP transports. The lead received two independent critiques and produced a final reply. The gateway recorded four attempts and the pin stayed unchanged. The focused coding gateway tests, including this additional case, passed three consecutive runs.

| Check | Evidence |
|---|---|
| Lead selection | Labeled prompts and filename hints, mixed cues, stable ties, role fit, readiness, known prices, measured speed, favorites and group order |
| Auto | The same example group picked Willow UI first and Swift Core second. The second turn received the first answer. The opt-out preview omitted it. |
| Team | A three-member group made four calls. Both reviewers received the original draft. The lead received both critiques in group order. The editor offered only the final edit and command. |
| Review gates | Tested cancel before dispatch, wrong session, expired or reused approval, substituted request fields, changed connection, unknown hosted price with a budget, per-call and task caps, quotas and Local only |
| Failure and cancellation | Invalid or sensitive intermediate replies, provider rejection, client disconnect, stopped task, truncated event stream and out-of-order events never authorized a final action |
| Isolation | Separate manual and group drafts, independent named groups, no unrelated files, exact attachment, optional group history, applied and rejected action status, no terminal replay and no change to the global model pin |
| Scheduling | Independent reviewer lanes ran concurrently, reviewers on the same configured GPU ran in sequence and order was stable at synthesis |

The examples and screenshots use a temporary SmartServe folder, synthetic model identities and a sample display path. No real customer project, paid generation, account login or live provider benchmark was used. These tests establish routing and workflow behavior. They do not establish coding quality, a savings percentage or the relative capabilities of real models. The selector uses explicit rules and assigned roles. Linux amd64 and macOS arm64 were cross-compiled only. Packages use the local development signing key.

## Reproduce

Make Playwright Core available on Node's module path and select the installed Chrome executable. For the CLI smoke tests install the corresponding tools. They use local fixtures.

```powershell
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
node tests/e2e/team-protocol.cjs
go test -count=1 ./internal/collab
go test -count=3 ./internal/gateway -run '^TestCoding'
go test -count=1 ./tests/e2e -run '^Test(CodingTeam|Studio)Browser$' -v
$env:LLMR_CLAUDE_SMOKE = '1'
$env:LLMR_CODEX_SMOKE = '1'
go test -count=1 ./...
go vet ./...
Push-Location bench/bifrost
go test -count=1 ./...
go vet ./...
Pop-Location
```

Set `LLMR_STUDIO_BINARY` to an absolute path to a trusted, extracted LLMR binary to run the two focused browser tests against its embedded UI. The tests create an isolated profile and shut down the process they started.
