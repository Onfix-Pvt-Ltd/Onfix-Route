# Phase 9 validation · Head to head

The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) leaves Phase 9 unnumbered. This phase implements the single-choice decision experiment and fixed-budget scorecard from sections 7.1 and 7.2. It uses a shared development matrix, paired outcomes and a common task order. It leaves production routing and independent qualification unchanged.

[Try the comparison](match.md) · [Desktop](screenshots/match.png) · [Mobile](screenshots/match-mobile.png)

## What a fixed budget changes

The integration test used two scripted loopback deployments on the same 300 tasks across 53 groups. The cheaper one deliberately failed four challenge cases. Two verification probes and 600 graded calls produced a simulated evaluation bill of $0.040500 for the graded calls. The test imported a zero-overhead choice of the cheap deployment on every task. Export and replay added **zero calls**.

| Strategy | Correct and on time out of 300 | Cost per success | Attempted at $0.006 | Successful at $0.006 |
|---|---:|---:|---:|---:|
| Workload rules | 300 | $0.000028080 | 216 | 216 |
| Fixed cheap deployment | 296 | $0.000027365 | 222 | 220 |

Rules changed four assignments and recovered all four mistakes at **2.61% higher cost per success**. Giving both strategies $0.006 reversed their order by total successes. The cheaper strategy reached six more tasks and made two mistakes. The remaining unattempted tasks counted as failures on both sides. This result depends on the particular prices, errors and order in this fixture.

## What you will see in the app

The built-in sample is a separate simulation with three models, 300 tasks and 150 groups. The default compares workload rules to the original reference. Both succeeded on 295 tasks, rules alone succeeded on four and both failed on one. Cost per success was $0.005137 for rules and $0.010675 for the reference. At $1 per strategy, rules succeeded on 199 of 200 attempted tasks and the reference on 93 of 94 attempted tasks.

The Windows executable reproduced this result in an isolated gateway. The [Python example](../examples/router_choices.py) read a UTF-8 worksheet with a byte order mark, recorded 300 choices, refused to overwrite those choices and imported successfully. A repeated comparison produced the same report.

## Verification

On Windows, `go test -count=1 -v ./...` passed **191 top-level tests** with the optional browser, native SDK, installed Codex and installed Claude Code checks enabled. Three symlink checks skipped because the account lacked symlink privileges, including one top-level test and two release subtests. `go vet ./...` and both tests and vet in the separate Bifrost benchmark module passed.

| Area | Checks |
|---|---|
| Scoring | Matched every held-out choice to the existing Lab, swapped sides, checked failure costs, deadlines and unknown prices, and replayed reversed input in the same budget order. |
| Import | Rejected duplicate JSON fields, missing overhead, changed tasks, unknown models, stale evidence and incompatible scenarios. An unsupported task reduced both sides to 299. One failed decision remained in the denominator with its overhead. |
| Access and privacy | Checked admin access, analysis concurrency, stable results across restart, redacted exports and sealed holdouts. Worksheet errors omitted the tested private values. |
| Dashboard | Chrome exercised keyboard navigation and expandable reasons, task filters, paging, budget replay, downloads, malformed and valid imports, stale result invalidation and return to the overview. The automated checks covered desktop, tablet and mobile. Independent design review also covered 375 px. |

## Local performance

Five iterations per strategy pair on a Windows AMD64 Ryzen 7 5800H exercised 1,200 synthetic tasks with four deployments, 1,200 group IDs, a cap and grouped ranges. The Go benchmark measured the complete in-memory `Match` call including worksheet validation for the import. Data generation, retrieving a saved run, response serialization and browser rendering are outside this measurement.

| Candidate and baseline | Mean per 1,200-task comparison |
|---|---:|
| Rules and reference | 40.0 ms |
| Rules and imported choices | 47.5 ms |
| Learned and cheapest qualifying fixed | 170.7 ms |

The rules comparisons skip fitting the learned model. These are local offline processing times. They say nothing about latency on the live inference path.

## Repeat from a source checkout

```powershell
go test -count=1 ./pkg/lab ./internal/command ./internal/gateway -run 'Match|Lab'
go test -count=1 ./tests/e2e -run 'TestCompareCLI|TestMatchBrowser'
go test -count=1 ./pkg/lab -bench BenchmarkMatch1200 -benchtime=5x
go test -count=1 -v ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

Browser checks require `LLMR_BROWSER_TESTS=1`, `LLMR_CHROME` and a resolvable `playwright-core` module. The other optional suites use `LLMR_SDK_TESTS=1`, `LLMR_CODEX_SMOKE=1` and `LLMR_CLAUDE_SMOKE=1` with locally installed clients.

[Development packages](releases.md) target Windows AMD64, Linux AMD64 and macOS ARM64. Only the Windows binary was executed. The signing key is for local development.

## Evidence limits

No paid model, named third-party routing classifier, real agent trajectory or first-time user study was evaluated in the head-to-head experiment. The existing Bifrost module checks gateway and SDK behavior. An external router needs its own recorded choices with measured overhead under the same conditions. Worksheets cannot establish that choices were made blind. Grouped ranges are descriptive. Use fresh independent cases and separate whole-task and usability trials before making a competitive claim.
