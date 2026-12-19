# Phase 6 validation · Routing Lab

The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) ends its milestone table with a decision about learned selection and verified escalation. Phase 6 implements an offline experiment for that decision, following sections 5.2 and 7. The [Lab guide](lab.md) covers controls and interpretation.

**Decision — keep existing serving behavior.** The controls demonstrate that a simpler policy can win and that a check can add delay or accept a wrong answer. No live model trial, customer workload evaluation or production rollout was performed. Codex and Claude Code sessions keep their existing deployment bindings. All savings in this record use scripted providers or invented data.

## Matched provider controls

`TestCompareCLI` verified two local fixture deployments and ran 300 tasks on both using the real comparison path. The reference returned the known correct fixture response. The cheaper deployment missed the four challenge tasks by design. The same 600 grades were then replayed across 53 groups in five folds. The fixture request count stayed at 602 including two initial probes. The simulated token bill for the comparison was $0.040500. The replay added zero calls.

| Policy | Correct and on time | Changed first choices | Cost per success |
|---|---:|---:|---:|
| Reference | 300/300 | 0 | $0.0001080 |
| Cheapest fixed per training fold | 298/300 | 78 | $0.0000875 |
| Workload rules | 300/300 | 296 | $0.0000281 |
| Learned selection | 300/300 | 2 | $0.0001075 |
| Matched shuffle | 300/300 | 2 | $0.0001075 |
| Verified escalation | 300/300 | 35 | $0.0000986 |

Workload rules avoided the challenge failures. Learned selection usually abstained and tied its shuffled control. The independent document checker covered 35 of the 180 invoice cases. None needed a second attempt in this control. Rates use recorded token estimates and default zero extra overhead. These numbers cannot establish real deployment quality or potential savings.

## Simulated walkthrough

The built-in sample is a separate 300-task, three-model scenario with 150 paired groups. It is designed to exercise differences between rules, task-level predictions, and buffered checking. With default assumptions the reference succeeded 295 times, rules and learning 299 times each, and the shuffled choices 293 times. The checker scenario made 150 simulated checks, 26 simulated second attempts and one false acceptance. It produced 296 correct answers but only 273 successful tasks after deadlines. This is why correctness, timing and cost are reported together.

## Local timings

Windows amd64, AMD Ryzen 7 5800H, Go 1.24.5. Median of three Go benchmark means, 250 ms target per run. These are local measurements on synthetic matrices. They are unsuitable for extrapolating end-to-end gateway or model latency.

| Measurement | Median |
|---|---:|
| Three-model workload choice, trained table in memory | 150 ns |
| Three-model learned choice, calibrated predictors in memory | 410 ns |
| Complete 300-task, three-model offline replay | 24.4 ms |
| Complete 1,200-task, four-model offline replay | 143.4 ms |

Selection timings exclude input feature extraction and training. Replay timings include nested fitting, held-out decisions and grouped resampling. They exclude storage, HTTP serialization and browser rendering. The largest synthetic replay allocated about 58 MB cumulatively. The gateway admits one concurrent replay and uses a separate lock from serving.

## Regression checks

- Changing the test fold's hidden grades, timings and prices left first choices and probabilities for that fold unchanged. Reordering the matrix produced the same report. Adding an expensive dominated model left assignments unchanged. Removing it in a scenario preserved the original evaluation bill.
- Small samples, missing prices, malformed matrices, incomplete replies, zero successes and out-of-range scenarios were exercised. An independent checker was tested against plausible wrong answers, contradictory documents and malformed JSON. Tests charge both attempts, include verification delay and suppress retries after the output deadline.
- Private study tests covered repeated groups, consent, normalized document and group reuse in both directions, stale previews, redaction, restart, blocked activation and sealed holdout exclusion. Test inference keys could not access either Lab admin endpoint.
- Browser checks covered desktop, tablet and mobile layout, keyboard selection, changing costs and deadlines, model removal, pagination, retry after an error, JSON export, private comparison approval and opening the resulting study. Local fixtures counted requests. No external inference was needed.
- The full root suite passed 148 top-level tests. Three symlink-specific checks were skipped because the Windows environment disallowed symlink creation. The Bifrost module tests and both modules' vet checks passed. Existing installed Codex and Claude Code tests and Python and Node SDK tests used local fixtures. This did not repeat the original Bifrost performance comparison.
- The Windows executable was exercised locally. Linux amd64 and macOS arm64 targets were cross-compiled. Development signing is described in the [release guide](releases.md). It provides no platform notarization or public publisher identity.

## Reproduce

From a checkout with dependencies installed, run the following. Use the [gateway guide](gateway.md) and [Phase 5 prerequisites](phase5-validation.md) for optional clients and browser setup.

```powershell
go test -count=1 ./pkg/lab ./eval/extract ./internal/gateway ./internal/command
go test -v -count=1 ./tests/e2e -run '^TestCompareCLI$'
go test ./pkg/lab -run '^$' -bench . -benchmem -benchtime=250ms -count=3
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_SDK_TESTS = '1'
$env:LLMR_CODEX_SMOKE = '1'
$env:LLMR_CLAUDE_SMOKE = '1'
go test -v -count=1 ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

## Evidence still needed

Predeclare representative workloads and critical slices, an approved model pool, hardware, prices, budgets and deadlines. Collect paired development trials, then freeze the proposed policy before a fresh, independently graded confirmation. Measure real routing overhead and checker coverage, calibration drift, unknown charges, paired quality losses, tail latency and cost against the cheapest qualifying alternative. Live escalation would also require a reservation for both attempts and a side-effect-free buffering contract. No learned or escalation policy can be activated through this release.
