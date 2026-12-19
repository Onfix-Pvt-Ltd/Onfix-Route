# Evidence scorecard

Open **Routing Lab → Scorecard** with the [gateway running](../README.md). The first report replays the built-in example. It takes no provider credentials. The scorecard never activates a model, changes your routing policy or grants rollout approval.

[Desktop](screenshots/scorecard.png) · [Mobile](screenshots/scorecard-mobile.png) · [Validation and measurements](phase12-validation.md)

## Read the first report

The supplied example simulates 300 tasks. Workload rules finish 299 correctly and on time, compared with 295 for the reference. This looks promising, but the grouped evidence leaves the accuracy check inconclusive. Open **Accuracy vs reference** for the reason. Under **Supporting comparisons**, expand a baseline and a workload to see the counts behind the result.

1. Choose **Workload rules** or **Learned selection**. Compare the same strategy with the original reference and the cheapest qualifying fixed strategy selected on each training split.
2. For your own models, select a completed development run. The menu refreshes when you return to Scorecard. Qualification holdouts remain sealed. The dashboard uses the chosen source's original scenario. Use the terminal to override assumptions.
3. Enter an optional budget in USD to give each side the same spending limit. An empty field leaves spending uncapped. An explicit zero allows only free work. **Update scorecard** replays locally. Editing inputs invalidates the old result.
4. Open a check to see what was measured and what to try next. Use **Export scorecard JSON** for a copy with the matrix fingerprint, normalized assumptions, aggregate metrics, missing evidence and any measurements. The export excludes input files, individual task rows, moderator IDs, model nicknames and prompts. Review comparator labels and model IDs before sharing.

| Status | Meaning |
|---|---|
| Observed | The available measurement met the displayed threshold on this run. |
| Missed | The measurement fell short or the trial failed a validity check. |
| Inconclusive | A measurement exists, but its uncertainty, coverage or preset leaves the target unresolved. |
| Missing | The required evidence or a usable cost denominator is absent. |
| Blocked | A reported incident, failed recovery control or incorrect LLMR restore requires investigation. |

**Keep the current route** is the default. **Stop and investigate** takes priority over favorable cost or timing results. These recommendations apply to the supplied evidence only. Incident flags are local to this assessment. Use [Rollout](rollout.md) to manage live traffic.

## Add optional evidence

Expand **Add optional evidence**. Use UTF-8 JSON. Files are processed by the authenticated local gateway and are not written to its comparison history. Selecting a new file clears the old result. Remove an invalid attachment before retrying.

| Evidence | What to attach | Interpretation |
|---|---|---|
| Router | Completed [Head to head worksheet](match.md#bring-another-router), up to 1 MiB | One named competitor with measured overhead for the same matrix. Unsupported tasks are excluded on both sides, with the gap displayed. A failed routing decision stays in the denominator. |
| Whole tasks | [Complete report](tasks.md) up to 512 KiB, e.g. the [simulated example](../bench/results/windows-whole-tasks.json) | Reconstructs the two totals and any recovery checks from the individual results. A simulated recovery check only tests the supplied fixture. |
| Moderated study | [Assignment worksheet](practice.md#run-a-moderated-study) with observations, up to 1 MiB | Checks Windows and headless first visits separately. The [blank example](../examples/usability.json) contributes zero observations. A practice receipt is ineligible. |
| Safety | Flag any unauthorized transfer, cross-project leak, duplicated tool effect, lost request requirement or hard spending cap breach | Even one issue blocks the recommendation. Leaving the list empty never establishes safe operation. |

Use experiments with comparable versions, operations, equipment, time limits and policies. The scorecard keeps replay, whole-task, timing and human observations separate. It cannot establish that submitted reports came from identical systems, that a router made blind choices or that a named comparator is the best available.

## Measure gateway latency

Select a preset and choose **Measure latency**. On a phone, **Jump to results** moves to the verdict. **See latency results** opens the timing section. The regular **Update scorecard** action omits the speed test. Export a timed result before changing settings.

| Preset | Request size | Requests per path | Target requests/s | Purpose |
|---|---:|---:|---:|---|
| Quick | 4 KiB | 100 | 100 | Check the measurement path |
| Standard | 4 KiB | 500 | 100 | Score the 5 ms target and inspect the 1.5 ms stretch target |
| Large | 128 KiB | 150 | 100 | Check larger prompts |
| Long | 1 MiB | 100 | 100 | Expose large-body overhead |
| Burst | 4 KiB | 500 | 1,000 | Check response to a short surge |

Every test creates a fresh private gateway, a temporary database, 20 logical deployments and one authenticated streaming fixture on loopback. The last deployment is pinned. One client calls the fixture directly. Another sends `auto` through the real gateway. The upstream receives the same bytes on both paths. No configured route is called. The test uses CPU, disk and memory on your machine, so use a quiet machine for repeatable timings.

The headline subtracts direct p95 time to first nonempty output from gateway p95. Expand **All timing and resource measurements** for the distribution, throughput, errors, deadline counts and process-wide resource estimates. Cold calls and warmups are separate. Any failed stream or attempt mismatch invalidates the comparison. Only **Standard** scores the overhead check. See the [measurement protocol](phase12-validation.md#measurement-protocol) for caveats.

## Use the terminal

With the gateway running, in a second PowerShell window try

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr lab scorecard
& $llmr lab scorecard -candidate learned -budget-usd 1 -json
& $llmr lab scorecard -tasks bench/results/windows-whole-tasks.json -latency standard -out speed.local.json
& $llmr lab sources
& $llmr lab -h
```

To reproduce the router comparison workflow, use the [worksheet instructions](match.md#bring-another-router). The following example assumes you have already prepared both files on the same terms.

```powershell
& $llmr lab scorecard -router choices.local.json -study study.local.json -budget-usd 1 -out evidence.local.json
& $llmr lab scorecard -incidents duplicate,cap
```

Use `-id RUN` to select a saved development source. Other Lab options include `-family`, `-omit`, `-first-ms`, `-total-ms`, `-volume`, `-router-ms`, `-router-usd` and `-extra-usd`. Include measured routing and per-attempt overhead. A volume of zero excludes amortized evaluation cost. A positive volume spreads the recorded evaluation bill over that many future tasks. The worksheet must match the selected scenario and retained pool. The available incident codes are `egress`, `leak`, `duplicate`, `contract` and `cap`.

Use `-json` to write the report to standard output. `-out` reserves a new file before measuring and never overwrites an existing file. On Linux and macOS use the corresponding binary in `bin`.

## What the numbers support

- **Accuracy** counts correct answers over all matched tasks. **Success** also requires meeting both deadlines. Under a shared cap, each side stops at the first unaffordable task in the same shuffled order. Unfinished tasks remain assigned. Unknown charges disable that comparison.
- **Savings** compare total recorded cost per success, including failed attempts and configured overhead. A zero-success run fails. Unknown costs or a zero baseline cost leave savings unavailable. The headline thresholds are 20% against the reference, positive savings against cheapest fixed and 10% against an imported router.
- **Evidence strength** uses a conservative adjusted lower bound for paired correctness differences. Each workload and the overall sample must clear −1 percentage point against the reference. An equal-budget gain of 2 points against an imported router is a development observation. It still needs an independent test.
- **First use** targets a median below 120 seconds and at least 90% connecting and explaining unaided within 300 seconds on each surface. Overall setup through undo targets 25% less median time with full verified, unassisted completion on both sides. Any incorrect LLMR restore, including on a repeat visit, blocks the recommendation.

A production claim needs predeclared absolute floors, fresh independent cases, matched competitors, uncertainty analysis, safety evidence and verified costs. The development scorecard supplies no credentials or shortcut to [qualification](comparison.md).
