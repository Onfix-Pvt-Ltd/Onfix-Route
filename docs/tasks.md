# Whole tasks

Use **Routing Lab → Whole tasks** when a later answer depends on a tool call. LLMR runs each job from the beginning on both paths. For a single decision on saved results, use [Head to head](match.md).

[Desktop](screenshots/tasks.png) · [Mobile](screenshots/tasks-mobile.png) · [Example report](../bench/results/windows-whole-tasks.json) · [Validation](phase10-validation.md)

## See a failed edit in under a minute

1. [Start LLMR](../README.md). Choose **Routing Lab → Whole tasks → Run local test**. You can also choose **Open report** and select `bench/results/windows-whole-tasks.json`.
2. The sample uses one temporary LLMR gateway and a direct connection to the same scripted loopback server. Each path gets 12 code tasks and 12 invoice tasks. The two intentional mistakes demonstrate how the grader catches a wrong result after a clean stream.
3. Choose **Problems**. Inspect `code-04`, the quota check. Both paths read the file, applied one permitted edit and received confirmation. Hidden tests rejected the change. Select `invoice-07` to see a wrong invoice number on a zero balance. Correctness and deadlines appear separately.
4. Filter to **Repository edits** or **Invoices** for results on that workload. Review **Recovery checks** before interpreting either score. An expected refusal can pass a recovery check without ever counting as a successful job.
5. Select **Export JSON** to save a report. The Lab keeps the selected result in the current page while you change modes. Save your results before refreshing or signing out.

The local exercise needs temporary storage and loopback sockets. The test creates its own gateway state, pin and app credential. It leaves your configured providers, live profiles, receipts, agent bindings and qualification evidence alone. The scripted server handles 96 scored requests and eight control requests. There are no billable calls.

## Run from PowerShell

From the project directory, with the gateway running, use

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr lab tasks
& $llmr lab tasks -out example.local.json
& $llmr lab tasks -json
```

Each command starts a fresh local test. Use `-out` for a new file. LLMR refuses to overwrite an existing report. Choose **Open report** to inspect a CLI result in the dashboard. Files must use `llmr.tasks.v1` and fit within 512 KiB. Keep configuration files separate.

## Compare two real connections

**The following preview sends no requests.** Copy the [two-endpoint template](../examples/tasks.json) to a new private file. The sample prices and limits are illustrative. Replace them before any real trial.

```powershell
$llmr = '.\bin\llmr.exe'
Copy-Item examples/tasks.json tasks.local.json
& $llmr lab tasks -config tasks.local.json
```

The first entry is the candidate and the second is the baseline. Choose two distinct names. Each needs a Chat Completions base URL including the API version, a model ID, input and output prices per million tokens and optionally a credential environment variable name. `fixed_micro_usd` adds a per-call charge for local compute or other costs. One million micro-USD equals one dollar. A supplied variable must exist before either path can start. Keep credentials out of the configuration and labels.

To compare the gateway with the same model directly, set the first URL to the active gateway's `/v1` address, model to `auto` and `LLMR_KEY` to the app key from Connect. Set the second URL and model to the underlying deployment. Check your gateway pin, destination rules, prices and session limits first. A loopback gateway can forward to a hosted model. The CLI connects independently to both configured destinations. Its direct connections do not inherit the running gateway’s policy. Use only approved destinations. External connections require HTTPS. HTTP is limited to literal loopback. No redirects are followed.

Both endpoints need streamed Chat Completions, a single choice, named function calls, tool messages, `max_tokens`, usage reporting and an explicit `[DONE]`. The live path reruns all 24 assigned jobs per side. The three fault injections stay confined to the local exercise.

**A live run can incur charges.** Review both destination names, origins, model IDs, declared rates and the combined ceiling from the preview. The following command approves the current configuration. It reads the file again, so keep it unchanged between preview and approval.

```powershell
& $llmr lab tasks -config tasks.local.json -live -out results.local.json
```

- The preflight reserves the worst case in the estimate for both paths, up to 48 calls each. It uses an input bound of 8,192 tokens per request, configured output limit, per-token rates and fixed cost. It rounds each call up to a whole micro-USD. A size check includes 512 bytes of framing allowance. The ceiling depends on the declared prices, token bound and upstream enforcement. Use a provider-side budget if you require a hard bill limit.
- Configured routes must enforce their own spending limits. Include any gateway overhead in the declared rates. Hidden classifier calls, variable routing prices, cache pricing and external retries may require separate accounting. The report measures calls visible to the client.
- Authentication refusal, rate limiting, conflicting or out-of-range usage, a request outside the reserved size and cancellation stop the run. The CLI returns an error and saves any partial report if `-out` was supplied. Review incurred costs and side effects before starting a new run. There is no automatic retry.
- Missing usage makes variable charges unknown. An explicit zero is a measured value. A fixed-price connection with both token rates set to zero still records its fixed cost. A zero-success path has no cost per success.

## What the runner measures

Each path starts a new session per task. Starting order alternates by task. The same random session ID travels in `X-LLMR-Session` for all turns of one job. Every turn sends the conversation to date. The endpoints can produce different tool arguments and different follow-up histories.

**Code tasks** use clean, in-memory Go files. The client asks for `read_file`, returns the fixture source, asks for `replace_return` and acknowledges one allowed expression before requesting a final text confirmation. The runner parses, applies and type-checks the expression in a fresh virtual file. A bounded interpreter checks hidden inputs after the final acknowledgement. It never executes model-supplied programs, writes model edits to your workspace or exposes a shell. An incomplete call cannot change a file. Unsupported tool patterns fail the task.

**Invoices** use the bundled fictional documents. The grader checks invoice number, issue date, currency and exact amount in minor units. Each invoice uses one call.

**Scoring** requires a correct result, first useful output by its deadline and the whole job completed by its deadline. First useful output is the first text or completed tool arguments on the first turn. Completion includes all turns, local tool work and grading. P95 first output uses observed first outputs. P95 completion uses attempted tasks. All 24 assigned tasks stay in each success denominator, including skipped tasks after a stop. Cost per success includes charges for failed work. Recovery costs stay separate.

**Privacy and limits**. Reports include supplied path names, task IDs, timings, usage counts, estimated charges and outcomes. They omit prompts, replies, raw arguments, credentials, connection URLs and session IDs. Opening a report submits it to the local admin API, which checks the suite and turn structure and recalculates scores. LLMR cannot authenticate the underlying measurements or reproduce the hidden grades from a sanitized file. Treat imported data as self-reported. Reports cannot change live routing.

The dashboard uses authenticated `POST /admin/lab/tasks` with an empty object and `POST /admin/lab/tasks/report` with an exported report. The web interface accepts no live configuration. The shared Lab lock allows one active experiment. A busy response is safe to retry.

These small synthetic jobs exercise a bounded tool contract. They do not measure general coding-agent performance, real-world accuracy, native Responses or Messages, or a router's overall competitiveness.
