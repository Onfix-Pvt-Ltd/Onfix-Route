# Phase 12 validation · Evidence and gateway overhead

The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) leaves Phase 12 unnumbered. After the decision, whole-task and first-use experiments, this phase implements the development scorecard and the local latency protocol in section 7.2. No policy qualified or changed.

[Try the scorecard](scorecard.md) · [Desktop](screenshots/scorecard.png) · [Mobile](screenshots/scorecard-mobile.png) · [Raw timing series](../bench/results/windows-gateway-latency.json)

## Main findings

All three final 4 KiB standard runs met the 5 ms target and the 1.5 ms stretch target. The median difference between p95s was **1.036 ms**. Large inputs remain a limitation. The final 1 MiB run added **41.243 ms** at p95. These measurements are from one Windows machine using a scripted local endpoint. They do not measure a live provider or compare LLMR with a competitor.

| Final run | Requests per path | Direct p95 (ms) | Gateway p95 (ms) | Difference (ms) | Gateway completions/s | Gateway errors |
|---|---:|---:|---:|---:|---:|---:|
| Standard 1 | 500 | 0.975 | 2.011 | +1.036 | 100.2 | 0 |
| Standard 2 | 500 | 0.993 | 2.166 | +1.173 | 100.2 | 0 |
| Standard 3 | 500 | 1.184 | 2.117 | +0.933 | 100.2 | 0 |
| 128 KiB | 150 | 1.704 | 5.318 | +3.614 | 100.4 | 0 |
| 1 MiB | 100 | 2.777 | 44.020 | +41.243 | 95.2 | 0 |
| 4 KiB burst | 500 | 0.955 | 2.099 | +1.144 | 975.3 | 0 |

Each of the 2,250 final measured requests per path had one verified upstream attempt and completed within the fixture deadlines. A half-second burst at a target of 1,000 requests per second does not establish sustained capacity. The throughput estimate includes draining handlers, so short trials can vary around the scheduled arrival rate.

## Why the gateway changed

The initial burst yielded **174 errors in 500 gateway requests**. Only 326 calls reached the stub. The p95 comparison for that run is invalid. In the initial 1 MiB test the difference was 60.508 ms. Both results remain in the raw series.

Two sources of avoidable work were addressed together.

- The Chat Completions handler now sizes its buffer for known large requests within the existing limit. The relay reuses validated request fields and replaces only the top-level model. Admission still uses the canonical request, with the same budget, session and quota checks.
- Concurrent standalone receipt writes can share a SQLite transaction of up to 32 rows. The first writer starts without a timer. All wait for the commit result. A failed batch rolls back together. The existing retention limit remains 200. Reservation, session and rollout transactions remain separate.

Two intermediate bursts then completed 500/500 each. The final burst also completed 500/500. Dispatch lag at p95 fell from 463.46 ms to 0.28 ms in those initial and final bursts. Combined gateway-path allocation per assigned 1 MiB request fell from about 17,435 KiB to 11,460 KiB. The median standard-run overhead **increased** from 0.891 ms to 1.036 ms. The changes were tested together on a shared machine. These samples cannot isolate each change's effect or establish a general speed improvement.

## Measurement protocol

- Windows AMD64, Go 1.24.5, 16 reported logical processors. Request timing and dispatch lag use QueryPerformanceCounter. The scheduler caps active clients at 16.
- A disposable LLMR instance uses its normal HTTP ingress, authorization, routing, admission, forwarding and receipt storage. Both paths stream from the same single loopback stub. The catalog contains 20 simulated local deployments with the last one pinned. This measures a fixed route in a 20-entry catalog. It does not simulate 20 physical servers or learned selection.
- Each path records the first call's completion time, then 20 warmups. Two half-sized measured rounds run in reverse order, direct then gateway, followed by gateway then direct. Warmups and first calls do not enter percentiles.
- The stub verifies authorization, request bytes and stream headers. An empty opening event precedes the first text. The harness checks both text deltas in aggregate, finish, usage, terminal marker, absence of tool calls and attempt counts. A failed cold call, warmup, stream or count check suppresses the p95 difference.
- Each path reports p50, p95 and p99 of successful first-output and completion times measured from dispatch. The headline subtracts the two p95 first-output times. Dispatch lag is reported separately. Both deadlines include lag from scheduled arrival, allowing one second for first text and three seconds for completion. These are fixture deadlines, independent of the replay scenario.
- Allocated bytes and estimated Go user CPU are process-wide differences during measured blocks. They include clients, fixture, gateway, database and concurrent Go work. They are neither resident memory nor isolated router CPU. The [raw data](../bench/results/windows-gateway-latency.json) preserves the initial, diagnostic and final runs.

## What the scorecard checks

The built-in matrix yielded 299/300 successful rule decisions and 295/300 for the reference. At a shared simulated dollar the counts were 199 and 93. The estimated savings against the reference were 51.9%. These results come from the synthetic matrix and do not establish real savings. The overall correctness difference of +1.33 percentage points remains inconclusive.

For each baseline, the scorecard checks all matched examples and every workload. The paired contribution for a task is candidate correctness minus baseline correctness. Give each independent group its task share `w`. With `K` planned baseline-by-workload comparisons including the overall rows, the diagnostic one-sided lower screen is

```text
max(-1, observed difference - sqrt(2 × sum(w²) × ln(K / 0.05)))
```

This applies the weighted Hoeffding bound to group differences in [−1, 1] and divides the error allowance across all planned comparisons. Unsupported rows do not lower the planned comparison count. The headline preservation check uses the worst adjusted result against the reference. The separate paired resampling ranges in the supporting metrics are descriptive. The screen assumes independent groups with frozen decisions. Reused development data and overlapping training folds can violate that assumption. A release decision still requires predeclared quality floors, fresh independent holdouts, cost uncertainty and competitor qualification.

## Verification

**236 top-level tests passed** in the main module on Windows with installed Codex, Claude Code, browser and SDK suites enabled. Two release subtests and one connection test skipped because Windows disallowed creating symlinks. Both Go vet runs and the separate Bifrost module tests passed.

| Coverage | Verified behavior |
|---|---|
| Real gateway and CLI | Admin-only access, no dispatch to installed fixtures, stable activity, exclusive export, bounded evidence input and isolation of qualification holdouts |
| Replay | Correct and on-time outcomes counted separately, shared cap including zero, unequal group sizes handled by task weighting, unsupported rows separated from failed routing choices |
| Evidence | Recomputed whole-task results, unknown prices withheld, blank study still missing, exact two-minute boundary, incorrect restore and failed tool recovery block, all five incident codes block |
| Durability | No acknowledgment ahead of commit, forced second-row failure rolled back the full batch and woke all waiting writers, 300 concurrent writes retained the newest 200 with identical order after reopening |
| Forwarding | One large nested request preserved every field except the top-level model. Invalid fields caused no dispatch. Cancellation and stream contract tests passed. |
| Dashboard | Keyboard navigation, source refresh without remeasurement, attachments, invalid-file recovery, reset, incident priority, JSON export, explicit timing, result and chart shortcuts. Widths tested were 375, 390, 768, 1024 and 1440 pixels. |

The built Windows binary also imported a synthetic router worksheet, the sample whole-task report and the blank moderated worksheet together. JSON export matched standard output. The quick benchmark left the original activity unchanged. Linux AMD64 and macOS ARM64 were cross-compiled only. Development archives use the local test signing key.

## Reproduce

```powershell
go test -count=1 ./internal/gateway ./internal/command ./internal/relay ./pkg/lab ./tests/e2e -run 'Scorecard|Latency|ReceiptBatch|ForwardFields|Match|Study'
go test -count=1 -v ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

Use the [browser and client test environment](phase11-validation.md#repeat-offline) for extended coverage. For a timing run, start LLMR and follow the [scorecard commands](scorecard.md#use-the-terminal). Repeat `standard` three times on an idle machine with different output names, followed by `large`, `long` and `burst`. No paid inference or human usability trials ran in this phase.
