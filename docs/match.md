# Head to head

Which strategy gives you more correct answers before the deadline? Does that change when you give each the same budget? **Routing Lab → Head to head** replays one model choice per task using the same stored grades, response times and prices for both strategies. It sends no model requests, changes no live setting and grants no rollout approval.

[Desktop](screenshots/match.png) · [Mobile](screenshots/match-mobile.png) · [Validation](phase9-validation.md) · [All six Lab strategies](lab.md)

## Try the example

1. [Start LLMR](../README.md) and open **Routing Lab**. Choose **Built-in sample** and **Head to head**. Leave the candidate on **Workload rules** and the baseline on **Reference**.
2. Read **Paired results**. The candidate succeeds on 299 tasks and the baseline on 295. Select **Candidate only** to see the four differences that helped. Expand a routing reason for the explanation. One task defeated both strategies.
3. Set **Shared budget** to `1` and choose **Compare**. With a simulated dollar each, rules deliver 199 successes and the reference delivers 93. The full 300-task comparison remains available so you can separate budget effects from answer quality.
4. Change the deadline or remove a challenger in **Scenario assumptions**, then select **Apply scenario**. Compare again. **Export match JSON** saves the current settings, summary, workload breakdown and paired task results. Reset the scenario before following the examples below.

These are simulated values. To use saved evidence, choose a completed development comparison with at least two independent groups. [Collecting new evidence](lab.md#collect-your-own-evidence) can incur charges. Incomplete runs and qualification holdouts stay unavailable.

## Work from the terminal

With the gateway running, open a second PowerShell window in the project directory.

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr lab sources
& $llmr lab match
& $llmr lab match -budget-usd 1
& $llmr lab match -candidate learned -baseline fixed -family invoice -router-ms 3 -router-usd 0.0002
& $llmr lab match -candidate rules -baseline model:sample_small -json | Out-File -Encoding utf8 -NoClobber report.json
```

Both sides accept `reference`, `fixed`, `rules`, `learned`, `shuffle` and `model:ID`. The reference is the original deployment. The cheapest qualifying fixed model is chosen separately on each training split. Use `model:ID` for a specific retained deployment across every task. The learned policy and its shuffled control use the same held-out choices as [Policy overview](lab.md#read-the-experiment). Verified escalation can make two attempts and has its own experiment there.

Use `-id RUN` for a saved source. `-family` refits on the subset. `-omit` takes comma-separated challenger IDs. Keep the reference and at least one challenger. Set `-first-ms` and `-total-ms` to override deadlines. Run `& $llmr lab -h` for all scenario options.

## Bring another router

Open **Compare against another router** and download the blank worksheet. Alternatively, run the commands below with Python 3. Use new filenames for each experiment.

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr lab template | Out-File -Encoding utf8 -NoClobber worksheet.json
python examples/router_choices.py worksheet.json choices.json
& $llmr lab match -file choices.json -budget-usd 1
```

The [example adapter](../examples/router_choices.py) picks the first challenger for invoices and the reference for other tasks. It times the local function and makes no model calls. Load `choices.json` in the dashboard or use `-file` to make it the CLI baseline. For a custom scenario, pass the same source, workload, pool and scenario flags to both `template` and `match`. You can vary the candidate and budget without rebuilding the worksheet.

To test your own router, replace `choose` and record its actual overhead. Keep router version, model revisions, pool, tuning effort, task mix and time limits fixed. Keep default and tuned runs separate. If routing requires prompts, use your own authorized inputs keyed by task ID outside LLMR. Keep grades and future results hidden while making choices. Predeclare any unsupported tasks. A worksheet can record choices from another tool, but LLMR cannot verify how it made them.

**Worksheet rules.** Use UTF-8 JSON up to 1 MiB. Preserve `schema`, `matrix_id`, the ordered `models` array and exactly one decision per original `task` and `family`. Set `router` and `version` to 1–64 ASCII letters, digits, spaces, dots, underscores or hyphens. Begin with a letter or digit and omit trailing spaces. Use `default` or `tuned` for `mode`. Keep all original fields and remove no rows.

| Status | Model | Time, charge and extra calls | Treatment |
|---|---|---|---|
| `routed` | Retained model ID | Actual routing overhead | Score the selected model with that overhead. |
| `failed` | Empty string | Actual routing overhead | Count a failure, charge the router and count zero answer model calls. |
| `unsupported` | Empty string | All three set to zero | List the gap and exclude the task from both sides. |

Use `decision_ms` for elapsed decision time up to 120,000 ms, `decision_usd` for all routing charges up to $1,000,000 and `extra_calls` for an integer count from 0 to 1,000. Include classifier costs in the routing charge, excluding the selected model’s answer. Supply explicit zeros only when there was no overhead. Duplicate keys, missing decisions, changed workloads, unknown models, incompatible settings and entirely unsupported runs are rejected.

**Privacy.** The worksheet contains deployment and task IDs, workload names and a digest binding the comparison to the recorded evidence and applied scenario. It omits prompts, grades, group labels, features, replies and credentials. Completed reports reveal task outcomes, costs, model labels and decisions. Inspect both files before sharing them. A digest detects mismatched inputs. It cannot certify a blind evaluation.

## Interpret the comparison

- **Success** requires a correct answer, first output by its deadline and completion by its deadline. The four outcome counts partition the paired tasks. A changed choice can still give the same outcome. Accuracy difference measures correctness alone in percentage points. Inspect each workload for regressions.
- **Cost per success** divides all charges on paired tasks, including failures, by successful answers. Savings equal one minus candidate cost per success divided by baseline cost per success. Negative savings mean the candidate costs more. Unknown prices, zero successes or a free baseline can make relative savings unavailable.
- **Overhead** includes `-extra-usd` per answer attempt. Rules, learned selection and matched shuffle include `-router-ms` and `-router-usd`. Imported choices use their own measured overhead in place of those estimates. Fixed deployments have no decision overhead. Positive `-volume` spreads the original evaluation bill over future tasks for each alternative. Keeping the reference incurs no evaluation share. Check costs apply only to verified escalation in Policy overview.
- **Shared budget** replays a single reproducible shuffled order of the paired task IDs. Each strategy stops before the next unaffordable task. Unattempted tasks count as failures. An empty cap leaves the comparison unrestricted. Zero allows only free work. If either side has unknown charges, budget results are unavailable. This is a retrospective simulation using recorded costs. A live budget needs admission controls.
- **Shuffled baseline** rearranges model selections within the same workload and test split. It preserves the baseline’s model mix, failures and per-task overhead. A similar result suggests investigating whether a simpler mix would suffice.
- **Grouped ranges** use 1,000 paired draws of whole groups with replacement, holding decisions fixed. The middle 95% is shown only with at least ten groups and 950 valid draws. Ranges describe this evidence and omit refitting, repeated comparisons, drift and selection effects. A development win alone cannot establish superiority.

Use [Whole tasks](tasks.md) for a bounded three-turn editing exercise. Evaluate other tools, retries and agent workflows with their own end-to-end trials. Use independent evidence for [qualification](comparison.md).

## Local admin API

`POST /admin/lab/template` accepts the applied [Lab scenario](lab.md). `POST /admin/lab/match` accepts a body such as

```json
{"scenario":{"id":"sample"},"candidate":"rules","baseline":"reference","budget_usd":1}
```

For an import, set `baseline` to `import` and supply the original worksheet text in `file_json` as a string. Preserving the text lets LLMR reject duplicate fields. Both endpoints require local admin access. One Lab analysis runs at a time. If a request returns HTTP 429, wait for the current analysis to finish.
