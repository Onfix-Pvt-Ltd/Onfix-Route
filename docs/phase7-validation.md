# Phase 7 validation · Controlled invoice rollout

The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) describes staged rollout in section 8 without naming a seventh milestone. Phase 7 applies that sequence to the existing qualified invoice route. The [Phase 6 results](phase6-validation.md) leave learned selection and verified escalation in Routing Lab. Existing Codex and Claude Code sessions, tool calls and untagged traffic keep their routing behavior.

[Rollout guide](rollout.md) · [Desktop example](screenshots/rollout.png) · [Mobile example](screenshots/rollout-mobile.png)

## What the offline run established

`TestInvoiceProfileFromHoldoutThroughRollback` ran the gateway against two scripted loopback providers. A generated 460-case holdout produced 920 graded responses. A shadow preview added no inference. Reference-only shadow observation and explicit approval opened the 1% pilot.

| Stage | Challenger completions in the test | Correct reviews submitted before increase | Result |
|---|---:|---:|---|
| 1% | 60 | 60 | Approved 5% |
| 5% | 60 | 60 | Approved 25% |
| 25% | 60 | 60 | Approved 100% |
| 100% | 1 | 0 | A correction from 1% paused routing |

The harness selected synthetic task IDs inside each cohort to exercise the challenger efficiently. A separate test checked stable, nested allocations. All 180 positive reviews came from the harness. Each early approval failed. The harness then aged the test stage timestamps to exercise the delayed approval path without waiting three days. Duplicate approvals, duplicate positive verdicts and a stale expected allocation were rejected. Correcting the first stage's review reduced its count to 59, paused the 100% rollout and blocked reuse of the report. The next eligible request used the pin. The final request counters matched 464 reference calls and 641 challenger calls, including the holdout.

The first 60 completions and a 24-hour delay after the 60th completion at each stage are implementation defaults. They supplement the [independent qualification checks](comparison.md). They provide no accuracy guarantee. This run did not estimate real-world savings, validate provider quality or measure how long collecting feedback takes under production traffic. No live model trial ran and no user routing profile was activated.

## Safety and usability coverage

- Gateway tests covered invalid output, missed deadlines, missing usage, a wrong synthetic answer, cumulative and recent spend drift, active requests, stale selections, expired evidence, interrupted admission recovery and legacy pilot migration. Pending reviews and late corrections survived Activity cleanup and restart.
- Browser tests used an isolated gateway with seeded evidence. They canceled and confirmed an increase, refreshed the page, submitted correct and incorrect reviews, checked the automatic pause and returned to the pin. They also exercised the five read-only examples. The screenshots show synthetic data.
- The rebuilt Windows executable started on a temporary port with isolated storage. All five CLI scenarios returned the expected readiness, and status before and after matched apart from the clock. Only the ready example permitted a simulated next step.
- The existing comparison, Routing Lab, dashboard, Python and Node clients, installed Codex CLI and installed Claude Code tests passed against local fixtures. No hosted inference or user tool setup was needed.

## Verification record

On Windows, `go test -count=1 -v ./...` passed 162 top-level tests with the browser, SDK and installed client suites enabled. Three symlink checks were skipped because the Windows test account lacked the privilege to create symlinks. These included one top-level test and two release subtests. `go vet ./...` and the separate `bench/bifrost` test and vet runs passed. The Bifrost run checks compatibility code. It does not measure comparative performance.

Windows AMD64, Linux AMD64 and macOS ARM64 binaries were built with `CGO_ENABLED=0` and `-trimpath`. Only Windows was executed. The [development release process](releases.md) uses a local signing key. The archives are for evaluation and carry no production publisher identity.

To rerun the central integration path offline from the source root, use

```powershell
go test -count=1 ./pkg/route ./internal/gateway ./internal/command -run 'Rollout|Cohort|InvoiceProfile|PilotPauses|StageGate'
go test -count=1 ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

The optional browser and client tests require their local dependencies. Set `LLMR_BROWSER_TESTS=1` with `LLMR_CHROME` and the Playwright module available, `LLMR_SDK_TESTS=1` with the Python and Node clients installed, and `LLMR_CODEX_SMOKE=1` and `LLMR_CLAUDE_SMOKE=1` with the corresponding CLIs installed for the extended run.
