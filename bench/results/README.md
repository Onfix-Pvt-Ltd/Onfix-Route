# Week 1 decision · 18 December 2026

**Start the Chat Completions gateway with direct HTTP.** Keep the Bifrost SDK adapter isolated for provider-specific trials. Both paths performed well on ordinary 4 KiB streams. The SDK also converted two incomplete streams into apparent success. That behavior disqualifies this adapter from the strict streaming contract we tested.

## What ran

Windows amd64, Go 1.27.4, GOMAXPROCS 16, Bifrost core v1.20.0. The same process ran the native client, typed SDK adapter and one instrumented loopback server. Each request started as the same serialized JSON. Each path warmed up on 20 logical model IDs before two measured blocks in opposite order. The model IDs share a stub. There are no physical model deployments in this experiment.

The numbers below are **milliseconds to first useful output**, measured from the start of each client call. The last column subtracts the direct p95 from the SDK p95. All 4,500 measured calls completed with the expected text, finish, usage and exactly one upstream attempt. The separate failure probes are excluded from these counts.

| Raw report | Target req/s | Calls per path | Direct p95 | SDK p95 | Difference |
|---|---:|---:|---:|---:|---:|
| [4 KiB run 1](windows-4k.json) | 100 | 500 | 0.499 | 0.933 | +0.434 |
| [4 KiB run 2](windows-4k-r2.json) | 100 | 500 | 0.459 | 0.896 | +0.437 |
| [4 KiB run 3](windows-4k-r3.json) | 100 | 500 | 0.464 | 0.911 | +0.447 |
| [128 KiB](windows-128k.json) | 100 | 150 | 0.851 | 2.579 | +1.728 |
| [1 MiB](windows-1m.json) | 100 | 100 | 3.248 | 9.396 | +6.148 |
| [4 KiB burst](windows-burst.json) | 1,000 | 500 | 0.280 | 0.702 | +0.422 |

The three primary runs put the extra SDK time below the proposed 1.5 ms stretch target. The 1 MiB run crossed 5 ms and warrants another look before using the typed path for long contexts. These are adapter measurements on one machine. A production gateway would also pay for ingress, admission, routing and forwarding. The higher-rate burst is a stress sample, with no claim of saturation.

The reports include p50/p95/p99, a first-call sample, aggregate allocations, estimated Go user CPU and scheduling lag. Allocation and CPU counters include the stub and runner. Scheduling lag measures dispatch relative to the planned start and is reported separately. Concurrency is capped at 32. Windows request timings use QueryPerformanceCounter. Earlier runs with coarse timers were excluded because some short calls fell within a single clock tick.

## Contract checks

| Probe | Direct HTTP | Bifrost |
|---|---|---|
| Empty role followed by delayed text | Pass | Pass |
| Strict JSON schema, values and finish | Pass | Pass |
| Required function, call ID and split arguments | Pass | Pass |
| Cancel after first text and observe upstream close | Pass | Pass |
| EOF after partial text | Pass | Pass |
| EOF after finish, before usage and `[DONE]` | Pass | **Fail** |
| EOF after finish and usage, before `[DONE]` | Pass | **Fail** |
| Local HTTP 503 with no automatic retry | Pass | Pass |

For these fixtures, a clean stream requires a finish reason and a final `[DONE]`. The typed SDK exposed a successful end in both failing cases. Even validating token usage would miss the second case. This finding concerns the tested SDK version, adapter and OpenAI-compatible path. Another provider or transport needs its own conformance tests.

Bifrost translated `max_tokens` into `max_completion_tokens`. The stub accepts both names and verifies the value. In the 4 KiB cases the SDK sent 4,107 bytes on the wire. The comparison uses identical inputs to both adapters. Endpoints that require the original name should stay on direct HTTP.

## Feasibility screen

- All 30 controls passed. All 28 correct answers were accepted, all 28 plausible errors were rejected, and both recovery controls behaved as expected. The invoices include currency precision, credits, conflicting totals and alternate dates. Coding checks cover twelve short Go fixes.
- A separate exercise using Codex CLI 0.179.0-alpha.5.1 passed all twelve coding cases. Each used two scripted Responses requests, one paired read-only MCP file result and a graded expression applied by the harness to a temporary file. This verifies the client loop with a simulated model.
- The [sample preflight](windows-4k.json) prices 32 calls per profile, including four repeats, at a combined ceiling of **$0.445568** using fictional rates under a $1 cap. No local or hosted model was invoked. There is no measured inference bill, accuracy, routing gain or model ranking.

**Next decision.** Run the same fixtures on approved deployments with verified rates. Check whether different models solve different tasks on time and whether the best possible savings on matched successes cover routing and evaluation costs. Keep one fixed model if the evidence shows too little room for improvement. A broader trial needs fresh held-out examples.

## Reproduce

Run from the project root after building the comparison binary. Published JSON files are snapshots. Use a new output name for each run.

```powershell
.\bin\llmr-compare.exe bench -samples 500 -config examples/models.json -out run-1.json
.\bin\llmr-compare.exe bench -samples 500 -out run-2.json
.\bin\llmr-compare.exe bench -samples 500 -out run-3.json
.\bin\llmr-compare.exe bench -samples 150 -bytes 131072 -out large.json
.\bin\llmr-compare.exe bench -samples 100 -bytes 1048576 -out long.json
.\bin\llmr-compare.exe bench -samples 500 -rate 1000 -out burst.json
```

[Build, client smoke tests and live trial guide](../../README.md)
