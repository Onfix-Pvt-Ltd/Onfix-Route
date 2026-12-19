# Phase 11 validation · First use and recovery

The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) leaves Phase 11 unnumbered. This phase follows section 2 and the third experiment in section 7.1. It adds setup guidance, a safe rehearsal and a separate protocol for measuring first use against another tool. Section 7.2 defines the usability targets.

[Try it](practice.md) · [Overview](screenshots/overview.png) · [Desktop](screenshots/practice.png) · [Mobile](screenshots/practice-mobile.png) · [Blank worksheet](../examples/usability.json)

**Human results are pending.** No participants were enrolled, no competitor was timed and no paid inference was run. The automated checks below establish functionality. They cannot establish the two-minute connection, five-minute explanation or 25% speed targets.

## What was exercised

| Check | Result |
|---|---|
| Overview | Starting with the built-in demo, add a compatible model, review it, verify and select it, focus the test prompt, send a stream and open client settings. The fixture counted one verification and one explicit request. |
| Guided connection | A fresh temporary gateway verified Cedar. The sample app saved and applied the managed fields and got a complete stream through `auto`. The preview redacted the key. |
| Private backup and outage | Willow verified locally. The first failed call to Cedar returned HTTP 503. Recovery waited for the user's selection. The next test reached Willow. |
| Restore | The gateway restored the original local pin and policy, tested Cedar and restored the exact original app bytes. A conflicting edit caused a separate run to fail without a restore claim. |
| Dispatch counts | Four calls reached scripted Cedar and two reached scripted Willow. Four deliberately incorrect choices and repeated hints added zero calls. The real gateway state was identical before and after. |
| Concurrent use | Eight simultaneous submissions of the same step advanced it once. Old revisions could neither repeat a step nor replace a newer receipt. Stopping, expiry and normal shutdown removed the temporary directory. |
| Access | Unauthenticated requests and inference credentials were rejected. No arbitrary destination URL or file path was accepted. Temporary listeners exposed only Chat Completions on loopback. |
| Browser | Chrome exercised the keyboard, wrong choice feedback, a hint, stale-tab recovery, reloading during the outage, receipt download, restart, stop and clear. The browser fixture blocked any request outside the test gateway. Layout checks covered 375, 390, 768, 1024 and 1440 pixels. |
| CLI | An isolated run with previously registered fixtures completed without an extra call to them or a change to the regular activity log. The built Windows binary completed the same exercise, exported the redacted receipt and cleared it. |

An early dashboard regression test showed that a verification probe could advance the setup guide past the client test. The guide now checks a streamed request or session for the selected model ID and revision. It excludes probes, token counts, demo traffic and experiments. Pre-upgrade receipts without revision evidence cannot advance the guide. No guided action changes production routing.

## Study checks

- A fixed seed reproduced eight anonymous assignments and sixteen visits. The two tools started equally often on each surface. A 200-participant worksheet also round-tripped. The file writer refused to overwrite an existing worksheet.
- Empty worksheets explicitly report that no observations exist. Timing coverage distinguishes zero from missing values. The five-minute metric accepted 300 seconds and excluded 300.001 seconds. Help during explanation excluded an unaided success. Help after explanation left that earlier milestone intact.
- In a synthetic arithmetic check with 300 and 400 second completion medians, all four surface and order comparisons returned 25%. One incorrect restore suppressed the affected comparison. This is a test of the calculation. The shipped example has no observations.
- Missing milestones left neighboring step durations unknown. Missing and abandoned visits stayed in the assigned denominator. Validation rejected an altered visit order, unknown and duplicate fields, decreasing timestamps and oversized files. UTF-8 worksheets with a byte order mark were accepted.

For human testing, reserve fresh systems and users, keep the guided rehearsal out of the timed visits, predefine qualifying competitors and run the [moderator protocol](practice.md#run-a-moderated-study). The study tool relies on moderator observations. It does not audit remote systems or use guided clicks as independent evidence.

## Repeat offline

```powershell
go test -count=1 ./internal/gateway ./internal/command ./tests/e2e -run 'TestPractice|TestStudy|TestDashboard'
go test -count=1 -v ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

For browser coverage, set `LLMR_BROWSER_TESTS=1` and `LLMR_CHROME` to the Chrome executable path and make `playwright-core` available to Node. Extended client coverage uses `LLMR_SDK_TESTS=1`, `LLMR_CODEX_SMOKE=1` and `LLMR_CLAUDE_SMOKE=1` with installed clients and scripted providers.

## Build verification

The Windows AMD64 suite passed **221 top-level tests** with browser, SDK, Codex and Claude Code coverage enabled. The separate Bifrost module tests and both Go vet runs passed. Five repeat runs of the concurrency, expiry and conflicting-edit tests also passed. Three symlink checks were skipped because this Windows account lacks symlink privileges. The skips were one top-level connection test and two release subtests. The Linux AMD64 and macOS ARM64 builds were cross-compiled. Only Windows was executed. Development signatures use a local test key.
