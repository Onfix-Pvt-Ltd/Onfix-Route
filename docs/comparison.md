# Test my models

Use **Compare** to answer two questions. Which model gets this kind of task right and finishes on time? How much do you spend for each such result, including money spent on failures?

**Start with Run simulated comparison.** It exercises the graders on scripted responses. It costs nothing, contacts no model, and leaves your route unchanged. [Desktop scorecard](screenshots/compare.png) · [Mobile scorecard](screenshots/compare-mobile.png)

## Compare your connections

1. Start [LLMR](../README.md). Under **Models**, add and verify two to four distinct Chat Completions deployments. Enter input and output prices in USD per million tokens. Enter zero explicitly for free use. Choose a fixed reference you trust. For the optional routing pilot, pin that reference.
2. Select **Compare → Set up a comparison**. Choose a suite, the reference and your challengers. Use the same first-output deadline, completion deadline and output limit across models. Defaults are 2 seconds, 15 seconds and 256 tokens.
3. Select **Review preflight**. Check the exact messages, provider origins, maximum estimated spend and number of calls. A zero cap is a safe way to see the estimate. A cap below the estimate blocks approval. For a paid comparison, try **Could future savings cover this test?** with your own assumptions before committing.
4. **Approve and run** sends the prompts to each selected deployment, one call at a time with rotating order. Compare stays available while the gateway works. You can leave the page, reopen the report, or cancel. Canceled and unfinished runs cannot qualify. Cancel requests termination of the active call and releases unsent work. The provider may still bill work it already started.
5. Choose a workload and inspect statistical evidence or filter the individual outcomes to failures. You can keep your reference even if another model qualifies.

| Suite | Cases per model | What it tells you |
|---|---:|---|
| Simulated | 28 | A walkthrough with invented prices and timings. The two sample models make 56 illustrative observations. |
| Screen | 28 | 12 invoice extractions, 12 code tasks with hidden checks and 4 challenge cases. The two separate transport faults in the 30-control benchmark stay on loopback. |
| Development pilot | 300 | 180 invoices including 28 long examples, 104 exact-answer questions, 12 code tasks and 4 challenges. Related templates make the results exploratory. |
| Private development | 1–1,200 | [Study private invoices](lab.md) with repeated vendor or template groups, reserving a separate holdout. Replay needs at least two groups. |
| Private invoice holdout | 1–1,200 | One preselected alternative against one reference on previously unused independent cases. Only this suite can qualify an invoice route. |

The coding checks grade single-turn answers. For actual agent tool use and recovery, see [Codex integration](codex.md). Responses connections, Codex threads, tools and untagged traffic are outside this pilot.

Select **Explore in Routing Lab** on a completed development scorecard to [compare strategies offline](lab.md). Replays use the existing grades and do not contact the models. Each study and each holdout needs fresh documents and groups. Starting either consumes them even on cancellation.

## Read the scorecard

**Success** means passing the independent grader and meeting both deadlines. A late correct answer contributes to correctness. A prompt but incorrect answer contributes to the on-time rate. Neither counts as a success. LLMR uses exact fields, executable code checks and deterministic answer keys. There is no model judge.

**Cost per success** divides the estimated token cost of all assigned calls in the workload by the number of successes. Missing usage or zero successes makes the result unavailable. Unknown costs block qualification. Tail timings summarize observed durations. Timing rates count failed calls. Incomplete runs show progress and individual outcomes, with no qualification.

**Break-even** divides the whole evaluation cost by the observed saving per success and rounds up. If testing costs $12 and the saving is $0.003, it takes 4,000 successful jobs on the alternative to recover the cost. For a 1% pilot, count only jobs actually switched. Under **Interpreting these estimates**, choose a challenger, enter projected successful jobs and add any additional per-success costs to estimate the amortized cost. Both calculators stay in the browser.

Token estimates use the two configured rates and reported usage. Hardware, electricity, subscription costs, cache discounts, extra provider fees, grading and routing overhead need separate accounting. The spending ceiling assumes the provider respects the generation limit, declared rates and a conservative input bound based on serialized bytes plus model length and 1,024 units. It limits what LLMR approves. Use a provider-side cap for billing protection. The gateway stops on observed out-of-bound usage, authentication rejection or rate limiting. Missing usage leaves the reservation unresolved. No automatic retries or duplicate shadow calls.

## Use the CLI

Keep the gateway running. In another PowerShell window, list the connection IDs, then replace `REF,OTHER` with those IDs in order. The example starts with zero approved spend.

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr compare demo
& $llmr models
$ids = 'REF,OTHER'
$q = & $llmr compare preview -ids $ids -suite screen -cap-usd 0 -json | ConvertFrom-Json
$q | Select-Object calls,ceiling_usd,within_cap,expires_at
$q.models
$q.tasks | ConvertTo-Json -Depth 8
```

To authorize a different maximum, repeat preview with the cap you accept and review the new quote. Only run the next command after approval. Use `-no-wait` to start in the background.

```powershell
& $llmr compare run -token $q.token
& $llmr compare status
& $llmr compare report -id RUN -rows
& $llmr compare report -id RUN -json
```

Replace `RUN` with the ID in status. Use `compare cancel -id RUN` to stop an active comparison. Closing the terminal waiting for a result leaves the gateway running. Use `-suite pilot` for the 300-task development run.

### Prepare a private holdout

Use [the two example records](../examples/holdout.json) as a format guide. Keep the real file outside source control. Use an array of objects with a unique `group` for each independent vendor or template, a plain UTF-8 `document` up to 2,048 bytes and an independently checked `answer` with exactly four fields. Use an ISO date, uppercase currency code and integer total due in that currency's minor units. The upload must fit the 6 MiB request limit.

Freeze the model pair, prices, output limit, deadlines and scoring criteria before collecting results. Sample representative independent groups untouched by development. Avoid template variants, repeat measurements and repeatedly testing new challengers until one passes. Check each critical group separately before broader deployment. LLMR rejects duplicate normalized groups and documents, overlap with bundled invoice examples and reuse from an earlier study or holdout in the same gateway profile. It cannot verify independence, representativeness or the accuracy of your answer keys. The operator must attest to independence.

```powershell
$q = & $llmr compare preview -ids $ids -suite holdout -cases .\invoices.local.json -independent -cap-usd 0 -json | ConvertFrom-Json
$q | Select-Object calls,ceiling_usd,within_cap,expires_at
```

**Keep JSON previews private.** They contain the exact prompts, including your documents. The plain CLI summary omits their content. Only the prompts go to the selected providers on approval. Group labels and grading keys stay local. Hosted providers can retain inputs according to their own terms. A loopback runtime can itself access a remote service.

### Qualification

A complete holdout must have a known cost and exactly one observation per model per assigned task. The two deployments must each clear a 95% lower bound on correctness and on the probability of meeting both deadlines. The upper bound on cases where only the reference is correct must be at most 1%. The alternative also needs a lower estimated cost per successful task. A local reference cannot be replaced by a hosted challenger.

These five statistical checks use exact one-sided binomial bounds with a Bonferroni adjustment for a 95% family confidence level on this one precommitted comparison. The per-check error allowance is 0.01. Even a perfect pair needs **459 independent cases** to clear the loss bound. Failures can require more. The loss test is conservative because gains on other questions cannot cancel lost reference answers. A lower observed cost alone establishes neither the project's 20% savings goal nor a general advantage over another router.

## Try the restricted pilot

1. Pin the tested reference and choose **Enable shadow forecast** on a qualified report. Matching tasks produce a forecast. Only the reference receives the prompt.
2. Choose **Try a shadow request** to review the synthetic invoice, destination and estimate. Confirming sends one potentially billable request to the reference and checks all four returned fields. A completed matching application request can also establish a shadow observation.
3. Review **Activity**. Separately approve **Start 1% pilot** to allow a stable hash cohort of new matching task IDs to use the challenger. This is approximately 1% across many independent IDs. Small batches can differ. There is no automatic increase.
4. To consider a larger allocation, open **Rollout**. Review the initial 60 challenger completions at each stage and wait at least 24 hours from the 60th completion. The [rollout guide](rollout.md) explains spending checks and separate approvals for 5%, 25% and 100% of eligible new invoices.
5. Choose **Return to pin** to stop new assignments. Existing work is never resubmitted. A paused profile shows its reason and requires operator action. Negative feedback and guardrail failures quarantine the affected run.

CLI equivalents are below. Review `compare status` before sending the optional sample. Replace `PROFILE` with the version and `DECISION` with the receipt ID. Submit actual correctness reviews only.

```powershell
& $llmr compare profile -id RUN -mode shadow
& $llmr compare status
& $llmr compare sample -version PROFILE
& $llmr compare profile -id RUN -mode pilot
& $llmr compare feedback -id DECISION -correct=true
& $llmr compare profile -id RUN -mode off
```

A report expires for routing seven days after completion. The profile checks the pin, deployment versions, credentials, local policy, capacity and quota. Changing a deployment requires re-evaluation. If a provider silently changes a model behind an alias, LLMR may have no signal. Prefer immutable model IDs. Matching monitored requests pause the pilot on errors, malformed output, missed deadlines or missing or excessive usage. After ten challenger completions, reaching the reference cost per success on either the latest ten in the stage or the overall average also pauses it. Live field accuracy still needs feedback. Use `-correct=false` on an incorrect monitored decision to pause immediately.

### Connect an app

[examples/invoice.py](../examples/invoice.py) uses Python's standard library and previews by default. The first command below retrieves the gateway inference key for this shell. Use the same task ID for the preview and its one real submission.

```powershell
$env:LLMR_KEY = & $llmr key
$task = [guid]::NewGuid().ToString()
python examples/invoice.py --task $task
# Only after reviewing the route and accepting any cost
python examples/invoice.py --task $task --send
```

Use `--file path.txt` on both commands for a private invoice or `--max-tokens` to match the qualified limit. Each new document needs a fresh task ID. The example refuses to send without a matching profile. It uses the selected model ID from preview to guard against a destination change during submission.

For an existing client, send `X-LLMR-Workload: invoice` and `X-LLMR-Task: <unique opaque ID>`. Use the example's exact prompt prefix followed by the document. Send only `model="auto"`, `stream=true`, `stream_options={"include_usage":true}`, the tested `max_tokens` and a single `user` text message in `messages`. Do not attach a session ID or extra options. Preview the same request through `POST /llmr/v1/plan`. Look for `experiment` and the chosen deployment. Other valid Chat requests follow the pin or existing session binding. A completed pilot task cannot be replayed.

## Local state and quota

The dashboard and CLI use the same authenticated admin endpoints under `/admin/tests`. The app key cannot manage tests. Up to four executable previews stay in memory, each for ten minutes or until used. Only one comparison runs at a time. Starting a private run consumes its groups even on cancellation. SQLite retains the latest 12 reports plus the active profile report, task grades, quota-independent spend records and keyed fingerprints for reuse and deployment checks. Private documents, answers and model output are omitted from those records. Development records may carry a checker result. Studies also retain group numbers and coarse input counts as described in the [Lab guide](lab.md). **Clear history** removes Activity receipts. A separate bounded [rollout review queue](rollout.md) remains until the rollout ends. A restart marks interrupted comparisons and preserves unresolved reservations without retrying.

LLMR reads `X-RateLimit-Remaining-Requests`, `X-RateLimit-Remaining-Tokens`, their `X-RateLimit-Reset-*` fields and `Retry-After` on 429. Current windows are checked during preflight, on approval and at dispatch. Missing signals remain unknown. Observations are in memory per connection revision on one gateway. Other clients, connections sharing a provider account and restarts can change remaining capacity.

[Offline checks and usability protocol](phase4-validation.md) · [Gateway guide](gateway.md)
