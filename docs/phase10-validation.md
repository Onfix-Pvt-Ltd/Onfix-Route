# Phase 10 validation · Whole tasks

The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) ends its milestone table before Phase 10. This phase implements the next experiment in section 7.1, whole-task outcomes with deterministic tools and independently graded final state. Section 7.2 supplies the success rule and the requirement to keep failed jobs in the denominator.

[Guide](tasks.md) · [Saved Windows report](../bench/results/windows-whole-tasks.json) · [Desktop](screenshots/tasks.png) · [Mobile](screenshots/tasks-mobile.png)

## Measured results

The Windows binary ran two paths against one scripted Chat Completions provider. One path went through a temporary, session-bound LLMR gateway with its own SQLite state. The other addressed the same loopback server directly. The runner alternated which path started each task. Each path used 12 independent three-turn virtual Go edits and 12 one-turn invoices. The first output limit was 2 seconds and the job limit was 15 seconds.

| Measure in the saved run | Via LLMR | Direct |
|---|---:|---:|
| Hidden code tests passed | 11/12 | 11/12 |
| Exact invoice grades passed | 11/12 | 11/12 |
| Within both deadlines | 24/24 | 24/24 |
| Correct and on time | 22/24 | 22/24 |
| Scored model calls | 48 | 48 |
| Virtual edits applied | 12 | 12 |
| Simulated total cost | $0.014208 | $0.014208 |
| Simulated cost per success | $0.000645818 | $0.000645818 |
| P95 first useful output | 13.150 ms | 0.422 ms |
| P95 whole job | 37.880 ms | 1.856 ms |

The script deliberately returned a flawed quota check in `code-04` and confused the order number with the invoice number in `invoice-07`. Both paths completed those streams. The hidden tests and exact grader detected both mistakes. The provider reported 200 input and 32 output tokens per complete turn with assumed rates of $1 and $3 per million. These numbers test accounting and grading. They establish no quality advantage or actual bill.

**Latency remains an open issue.** The difference between first-output p95 values was 12.728 ms in the saved run. A follow-up binary check measured 11.265 ms through LLMR and 0.667 ms directly. The gateway path includes session admission and durable local state. This experiment does not isolate their contribution. It mixes short invoices with tool loops, includes first-use costs and runs one task at a time. It does not meet the plan's measurement protocol for the 5 ms warm-path target. Repeat with identical warmed streams at fixed load, instrument admission and persistence separately, and preserve crash-safe reservations. Timing in the browser screenshots comes from a separate run.

## Separate recovery controls

The temporary gateway handled eight further scripted turns. The runner checked the total request count against its trace. These controls contribute no successes or costs to the scored comparison.

| Injected condition | Expected result | Observed |
|---|---|---|
| Second edit instead of acknowledgement | Refuse the second edit | 3 turns, 1 effect, duplicate refused |
| Stream lost after applying the edit | Preserve the edit and stop | 3 turns, 1 effect, interrupted, no retry |
| Unsupported call expression | Refuse the edit before mutation | 2 turns, 0 effects, invalid response |

The bounded client controls all virtual file effects. These checks demonstrate its behavior across the local gateway. They cannot guarantee that third-party tools, arbitrary shell commands or other agents are idempotent.

## Verification

- On Windows AMD64, `go test -count=1 -v ./...` passed **207 top-level tests** with browser, SDK, installed Codex and installed Claude Code suites enabled. The test account lacked symlink privileges. One top-level check and two release subtests skipped. Root vet and the separate Bifrost tests and vet passed. The CLI and release tests passed again after improving latency precision and including the saved report.
- The gateway test confirmed local-only scripted dispatch, no changes to the serving gateway state, admin authentication, rejection of web-supplied endpoints, the Lab concurrency limit and removal of tested private values. The integration harness saw only the two pre-existing probes against its registered fixture endpoints.
- The configured runner used two local fixture connections. It verified independent session IDs for 48 jobs, within-job continuity, 96 calls, alternating path order and pricing for every turn. Missing credentials and an insufficient cap prevented the first call. Tests covered HTTP 401, 403 and 429, partial and repeated usage, excessive counts, deadlines, cancellation and missing prices.
- The built Windows executable ran the full local benchmark, refused to overwrite its report, and left serving receipts unchanged. A separate CLI trial against a loopback server returning HTTP 429 stopped after one call, returned an error and saved all assigned tasks with unattempted jobs marked skipped. The [configuration template](../examples/tasks.json) previewed 48 calls per side and a combined conditional ceiling of $0.933888.
- Imported result checks covered altered totals, invented commentary, repeated tasks, incorrect action order, impossible timing, incomplete streams, missing edits and false stop sequences. LLMR recalculates figures from bounded rows. Imported reports remain self-reported.
- Chrome exercised keyboard navigation, running the local test, task filters, workload scores, JSON download, importing simulated and configured reports, partial results, rejection of incompatible files and switching between Lab views. Tests checked widths of 1440, 768, 390 and 375 pixels. Independent visual review passed. The final layout separates correctness and both deadlines, and keeps token units together on small screens.
- [Development builds](releases.md) target Windows AMD64, Linux AMD64 and macOS ARM64. Only Windows was executed. The local development key is for testing distribution.

## Repeat offline

```powershell
go test -count=1 ./eval/whole ./internal/chat ./eval/code
go test -count=1 ./internal/command ./internal/gateway ./tests/e2e -run Whole
go test -count=1 -v ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

Browser tests need `LLMR_BROWSER_TESTS=1`, `LLMR_CHROME` and `playwright-core`. The extended client suites use `LLMR_SDK_TESTS=1`, `LLMR_CODEX_SMOKE=1` and `LLMR_CLAUDE_SMOKE=1` with local installations.

No paid model or competing router was evaluated. The installed client regression tests use scripted providers. This exercise does not establish a production latency, economic, accuracy or usability claim. No live policy or qualification changed.
