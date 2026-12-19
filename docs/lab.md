# Routing Lab

Would a smarter router help on your tasks? Use the same graded answers to compare six strategies, including the option to keep your current reference. Changing a scenario never contacts a model or changes your routing. Results are exploratory.

Choose [Whole tasks](tasks.md) to compare complete jobs, inspect tool calls, check final grades and test recovery on simulated loopback endpoints. This runs fresh jobs independently of saved evidence.

Use [Head to head](match.md) to compare two strategies on the same tasks, test a shared budget or bring another router’s choices. Select **Policy overview** to return to all six strategies.

[Desktop](screenshots/lab.png) · [Mobile](screenshots/lab-mobile.png) · [Validation](phase6-validation.md) · [Compare guide](comparison.md)

Use [Scorecard](scorecard.md) to see where a strategy meets the plan's targets, inspect missing evidence, or run the local gateway latency benchmark. It has a separate source selector and uses that source's original scenario by default.

## Try it without a model

1. [Start LLMR](../README.md). Open **Routing Lab** and choose **Built-in sample**. All 300 tasks and all three models in this example are simulated.
2. Select a chart point or a policy name. Look at both the success count and cost per success. A point near the upper left has higher success and lower cost. Points at the same position can represent multiple policies.
3. Choose **Verified escalation**, filter to **Failed**, and inspect individual decisions. A valid answer can arrive too late. A checker can also accept a wrong answer.
4. Open **Scenario assumptions**. Change first output to 800 ms, add a check delay or remove a challenger. Choose **Apply scenario** to see what changes. **Reset baseline** restores the original settings. **Export JSON** saves the applied report locally.

The separate **Compare** demo runs the existing graders against 28 scripted examples. Try **Explore in Routing Lab** from its scorecard. When there is no usable saved comparison the Lab starts with the 300-task sample. The dashboard can also replay completed screen, development pilot and private development runs. Incomplete runs and qualification holdouts are unavailable.

## Use a saved run from the CLI

Keep the gateway running and use a second terminal. All examples in this section are offline. Replace `RUN` and `CHALLENGER` with IDs from `sources`.

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr lab sources
& $llmr lab replay
& $llmr lab replay -id RUN -family invoice -first-ms 1200 -total-ms 15000
& $llmr lab replay -id RUN -router-ms 2.5 -router-usd 0.0001 -check-ms 4 -check-usd 0.0003 -extra-usd 0.0005 -volume 50000
& $llmr lab replay -id RUN -omit CHALLENGER -json | Out-File -Encoding utf8 replay.local.json
```

Keep the reference and at least one challenger. `-omit` accepts comma-separated challenger IDs. Zero or omitted deadline flags reuse the original deadlines. Deadlines must be ordered and at most 120,000 ms. A workload filter fits the experiment again on just that workload. It can change the predictions.

## Collect your own evidence

**Compare can incur charges.** First try a [screen or development pilot](comparison.md). Use the same limits, permissions and price assumptions for every model. Verify all destinations and review the approved calls before sending anything. Choose deployments that are permitted to handle every document. Replaying an observation cannot authorize a new destination.

For development invoices, choose **Compare → Set up a comparison → Private development**. Choose one reference and one to three distinct, verified Chat Completions challengers with input and output prices. Supply a private JSON array using the [invoice file format](../examples/holdout.json). Each case needs a `group`, plain `document` up to 2,048 UTF-8 bytes and checked `answer` with four exact fields. Use a stable group label for documents that share a vendor or template. Related documents may repeat a group within one study. Duplicate documents are rejected.

Use 1–1,200 cases within the 6 MiB request limit. One group supports a scorecard only. Replay needs at least two groups. Use many independent groups for a meaningful test. This CLI example previews the cost with zero approved spend.

```powershell
& $llmr compare preview -suite study -cases .\study.local.json -ids REF,OTHER -cap-usd 0
```

A preview sends the file to the local gateway. The JSON preview includes private prompts. Only an approved comparison sends prompts to the configured models. Follow the [approval procedure](comparison.md) after reviewing recipients, prompts and limits. A run consumes all its normalized document and group fingerprints at admission, including on cancellation or failure. The same gateway rejects reuse in later studies or holdouts in either direction. Keep an untouched qualification set separate. Changing labels, moving to another gateway or subtly rewriting a document can defeat matching. LLMR cannot establish independence.

SQLite retains recent comparison reports with per-model grades, times and charges. New development observations can include a checker verdict. For private studies the gateway also keeps a run-local group number and six capped counts for input length, digits, line breaks, non-ASCII characters, punctuation and history. These are coarse features and can still reveal structural information. Protect the gateway state directory. Reuse checks store separate keyed fingerprints. Raw documents, group labels, answer keys and model replies stay out of the journal. Lab exports omit the features and fingerprints but include model labels, IDs, grades, fold indices, estimates and timings. Review these before sharing.

## Read the experiment

A **success** passes the independent grader and both deadlines. A late correct answer contributes to correctness only. An incorrect, timely answer contributes to timeliness only. An incomplete response stays incomplete even if a longer deadline is supplied. The Lab replays recorded durations. It cannot predict what a canceled generation would have produced, reprice an early cancellation, or model new queueing conditions.

| Policy | How a model is chosen |
|---|---|
| Reference | Use the first deployment for every task. |
| Cheapest fixed | Pick one model per training fold for the whole test fold. The chosen deployment can differ across folds. |
| Workload rules | Repeat that comparison within a task family using measured prices, success rates and routing overhead. |
| Learned selection | Estimate each deployment's probability of a correct, on-time answer. Prefer the lowest estimated cost per success among cheaper alternatives predicted at least 95% likely to succeed. Fall back to the reference when uncertain. |
| Matched shuffle | Shuffle the learned choices within each test fold and workload. This preserves model shares and removes task-level matching. |
| Verified escalation | For a supported invoice, try a cheaper model, buffer its whole answer and check the values against the document. On rejection, try the reference once if the first-output window is still open. Otherwise the task fails. |

**Group separation.** Up to five deterministic folds hold out entire groups. Each task is scored once. Each model's training, cost estimates and calibration exclude that task's group. The public pilot uses 28 original cases, 12 invoice layouts and 13 question templates as 53 groups. These are proxies for dependence. The original cases may still share characteristics. Private cases use the group labels you supply. This procedure cannot replace an untouched confirmation set.

**Fixed and rules.** At least four training groups are required. Challengers need known prices, at least 95% observed correctness, at least 95% observed joint timeliness and at most 1% of training cases on which only the reference was correct in the pair. LLMR compares mean cost per success and keeps the reference on ties or insufficient evidence. These are training estimates.

**Learning.** A regularized logistic predictor for each deployment uses the six input features and workload intercepts. Each group contributes equal total training weight. Four inner group splits produce unseen scores for logistic calibration. Probabilities shrink toward 50% when few groups are available. Fewer than four training groups in a family cause abstention. A probability is an estimate. Calibration includes all supported held-out deployment predictions, including predictions for unselected models. The Brier score averages squared probability errors. Lower is better. A confident error is a failure predicted at 95% or higher. Compare reliability bins, workload details and abstention counts before trusting a score.

**Checking.** The checker parses a limited set of explicit English invoice layouts with unambiguous numbers, dates, currencies and totals. Only the document determines support. The checker never reads an answer key. Unsupported inputs and older runs without checker observations take the reference directly. A false accept passes the checker and fails the independent grade. A second attempt includes the first attempt's entire latency and check time. The model in a task row is the first choice. An escalation adds one reference attempt. Even an accepted first attempt must finish checking before output. This is a simulation with no tool execution, retries on live traffic or automatic rollout.

## Decide whether to investigate

- **Cost per success** divides all estimated charges, including failed attempts, by successful tasks. Missing usage propagates as unknown. With zero successes the ratio is unavailable. Savings equal one minus the policy ratio divided by the reference ratio. A zero-cost reference has no percentage savings.
- **Scenario costs** add compute to each attempt, routing cost and delay to rules, learned, shuffle and escalation, and checking cost and delay to each checked attempt. Positive volume spreads the original full evaluation bill across that many future tasks for every alternative. Filtering and omitting models do not erase past charges. The reference represents keeping the existing route without running an evaluation. Defaults exclude these optional costs. Supply real overhead estimates before using the economics.
- **Headroom** counts tasks any retained model solved in time. Optimistic avoidable cost adds up the gap to the cheapest successful direct answer only on tasks where the reference succeeded. Both use hindsight and exclude routing and check overhead. The p95 first-output time uses observed first outputs. Total time uses all recorded durations. Missing output still fails timeliness.
- **Uncertainty** uses 400 deterministic paired bootstrap draws of entire groups with the out-of-fold decisions fixed. The central 95% savings range is suppressed below ten groups or 380 valid draws. It describes this sample and omits refitting variance, drift, multiplicity and selection bias from scenario exploration.
- **Advice** screens the reference and alternatives per workload for observed 95% correctness and timeliness and at most 1% reference-only correctness losses. Alternatives must save at least 20% against the reference with a positive lower savings estimate and no false accepts. A more complex strategy must improve on a retained simpler one by at least 10% with a positive lower savings estimate and pass the paired loss screen. Learning must also beat the matched shuffle on cost per success when defined. The Lab never grants qualification. Only the existing [independent holdout procedure](comparison.md) can qualify a fixed invoice alternative.

The authenticated dashboard and CLI use `GET /admin/lab` and `POST /admin/lab/replay`. The replay body contains a saved source `id` and optional `family`, `first_ms`, `total_ms`, `volume`, `router_usd`, `router_ms`, `check_usd`, `check_ms`, `extra_usd` and `omit`. A single analysis runs at a time. A busy response is safe to retry. Inference keys do not grant access.
