# Phase 4 validation

The Windows checks used temporary gateway directories and local HTTP fixtures with known outputs. The fixtures exercise selection, accounting, grading and recovery. They supply no evidence about real models' quality, speed or relative cost. No production profile was enabled.

## Matched controls

The CLI development test serves the correct control answer for each prompt on the reference. The challenger returns the negative control on the four challenge cases. The fixtures report 15 input and 12 output tokens per call. Both directions cost a simulated $4 per million tokens on the reference and $1 on the challenger. Request order rotates with each case.

| Workload | Pairs | Reference correct and on time | Challenger correct and on time |
|---|---:|---:|---:|
| Invoice extraction | 180 | 180 | 180 |
| Code | 12 | 12 | 12 |
| Exact-answer questions | 104 | 104 | 104 |
| Challenges | 4 | 4 | 0 |

The test verified all 600 task outcomes, including each timing flag. The two arms total $0.040500 in simulated token charges and $0 in provider bills. The challenger has no cost per success on the challenge workload because it solved none. Neither arm is eligible from development data.

| Exercise | Observed outcome |
|---|---|
| Browser comparison | Chrome exercised the sample, blocked a paid screen with a zero cap, inspected all 28 prompt entries, ran 56 calls, restored the report, filtered four misses and checked both calculators. |
| Browser pilot | 460 synthetic pairs passed the test-only gate. Canceling the sample sent nothing. Approval sent exactly one request, then the restricted pilot was enabled and rolled back. |
| Gateway selection | A separate 460-pair test covered stale credentials, duplicate holdouts, approval order, process restart, cohort assignment, unsupported options, replay rejection, negative feedback and rollback. |
| Guardrails | Tests covered token capacity changing after preview, HTTP 429, cancellation, incomplete journal recovery, invalid output, incorrect sample fields, latency, missing usage and spending drift. |
| Packaged Windows build | The standalone executable completed a simulated comparison, a 920-call loopback control, a real HTTP request from the Python example in shadow mode, pilot activation and rollback. |
| Client compatibility | Go tests and vet passed for the root and Bifrost modules. The optional SDK, browser and installed Codex CLI tests ran on Windows. Linux amd64 and macOS arm64 builds were cross-compiled. |

The 460-case controls intentionally use repetitive generated data inside disposable test directories. Their nominal group IDs exercise software behavior. They would violate the independence requirement for deployment evidence.

### Repeat the checks

```powershell
go test -count=1 ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
go test -count=1 -v ./tests/e2e -run TestCompareCLI
go test -count=1 -v ./internal/gateway -run 'Comparison|Pilot|InvoiceProfile|QuotaChanged'
```

For Chrome, install the test dependencies and set the environment variables in [the gateway guide](gateway.md). Run `go test -count=1 -v ./tests/e2e -run TestCompareBrowser`. The [Codex controls](../README.md) also require an installed CLI and `LLMR_CODEX_SMOKE=1`. The primary module tests exercise local endpoints. Go may need to fetch dependencies on a new machine.

## Usability study

The automated review covered desktop, tablet and phone layouts and all six navigation destinations. See the [desktop](screenshots/compare.png) and [mobile](screenshots/compare-mobile.png) reports. **No participant timings have been collected.** Browser runtime cannot measure how long an unfamiliar person needs.

Run the following protocol with consenting first-time users. Give each participant a disposable project, an app pointed at a known working endpoint, two pre-provisioned loopback models and their prices. Keep the task sheet neutral. Rotate the order of products across participants and reset the environment between trials. Provide the same fixtures, costs and fault injection for every qualifying competitor.

1. Start timing when the participant receives the project. Ask them to connect the app, obtain a streamed reply and explain which model and host received it. Record first reply and unaided explanation times.
2. Ask them to compare the connections on a small workload. Before approval, have them name the number of calls, destination, estimated maximum cost and whether the test will change traffic. Ask which model they would trust for each workload and why.
3. Inject quota exhaustion, ask what happened, then ask them to recover without sending data outside the allowed boundary. Ask them to return to the original route and restore the app. Compare the restored file with the original bytes.
4. Record elapsed times, assistance, abandonment, unexpected dispatch, incorrect restores and the first point of confusion. Retain anonymous observations only. Report failures in the denominator and timing distributions for completed trials separately.

Use the following CSV header for a local observation sheet.

```csv
participant_code,product,order,viewport,first_reply_seconds,explained_seconds,unaided_at_300s,preflight_correct,recovery_seconds,total_seconds,assisted,abandoned,unapproved_calls,exact_restore,friction
```

The revised targets are a median first connection under two minutes and at least 90% connecting and correctly explaining the destination unaided within five minutes. A comparative UX claim also requires at least 25% lower median time on the full connection, recovery and undo exercise than the fastest qualifying competitor, with no loss of completion and no incorrect restores. Report participant counts, uncertainty, product versions and any exclusions before drawing conclusions.

[Comparison guide](comparison.md) · [Revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md)
