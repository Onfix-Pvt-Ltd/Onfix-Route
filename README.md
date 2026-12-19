# LLMR · local model gateway

[Download LLMR Desktop v0.1.0 for Windows x64](https://github.com/Onfix-Pvt-Ltd/Onfix-Route/releases/download/v0.1.0/LLMR-Desktop-0.1.0-win-x64.zip) · [Illustrated guide](docs/LLMR-Desktop-Guide.pdf) · [Release notes](https://github.com/Onfix-Pvt-Ltd/Onfix-Route/releases/tag/v0.1.0)

Extract the entire ZIP and open `LLMR Desktop.exe` inside the extracted folder. The app requires the .NET 9 Desktop Runtime for Windows x64 and Microsoft Edge WebView2 Runtime. For a first conversation, select **Team chat**, add your models and review what each participant receives before starting.

Use one authenticated local gateway for Chat Completions, native Responses, Anthropic Messages, Codex CLI and Claude Code. Start with a simulated stream on your own machine, then choose a verified Ollama, hosted OpenAI or compatible model. The `auto` alias uses your pin by default. **Compare** measures cost per correct, on-time result. The **Rollout** page lets you review and gradually expand a qualified alternative for explicitly tagged invoice tasks. Claude Code can use a separate verified Messages connection alongside your Codex or app pin.

[Evidence scorecard](docs/scorecard.md) · [Phase 12 results](docs/phase12-validation.md) · [Practice setup](docs/practice.md) · [Phase 11 results](docs/phase11-validation.md) · [Whole tasks](docs/tasks.md) · [Phase 10 results](docs/phase10-validation.md) · [Head to head](docs/match.md) · [Phase 9 results](docs/phase9-validation.md) · [Outcomes](docs/outcomes.md) · [Phase 8 results](docs/phase8-validation.md) · [Invoice rollout](docs/rollout.md) · [Phase 7 results](docs/phase7-validation.md) · [Routing Lab](docs/lab.md) · [Phase 6 results](docs/phase6-validation.md) · [Claude Code setup](docs/claude.md) · [Adapter kit](docs/conformance.md) · [Phase 5 results](docs/phase5-validation.md) · [Signed packages](docs/releases.md) · [Compare models](docs/comparison.md) · [Codex setup and recovery](docs/codex.md) · [Gateway guide](docs/gateway.md) · [Desktop preview](docs/screenshots/overview.png) · [Mobile preview](docs/screenshots/mobile.png) · [Phase-one findings](bench/results/README.md) · [Revised plan](6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md)

## Start here

**Windows desktop app.** Launch **LLMR Desktop** from the Start menu or `bin\desktop\LLMR Desktop.exe`. In **Team chat** choose **+ Codex + Claude Code**, then add up to four local models. Paste screenshots with **Ctrl+V**, drop files or folders, or type **@** to attach project text. Review who sees images and who gets a description. Investigate a project or build and review a change. Subscription teams block API routes. Check provider credits and connected tools separately. Local or API teams without the pair are still available. Press **F1** for the [desktop guide](docs/desktop.md), open the [illustrated PDF](docs/LLMR-Desktop-Guide.pdf) or see [build and test instructions](desktop/README.md).

**Give Codex and Claude Code a project task.** On Windows, open **Start LLMR Native Agents.cmd** or run `llmr start -agents`. Choose a folder and a lead. Use **Decide** to investigate a question or **Build** for a plan, implementation and review. Start with project access only. You can pause before each handoff or opt into the tools already connected to the native CLIs. LLMR uses both subscription logins and has no API-key fallback for this workflow.

[Native agents guide](docs/native-agents.md) · [Desktop](docs/screenshots/agents-desktop.png) · [Mobile](docs/screenshots/agents-mobile.png) · [Phase 19 validation](docs/phase19-validation.md)

**Ask Claude and Codex together.** Open **Start LLMR Group Chat.cmd** on Windows or run `llmr start -groups`. Select **New group**, choose who starts and send one question. In **Discuss**, the second participant critiques the proposal and the first revises it. Use **@claude** or **@codex** for a single reply in the same thread. Both subscription sign-ins are required. Group chat blocks API-key fallback. Check your plan’s extra usage and credit settings before sending.

[Group chat guide](docs/group-chat.md) · [Desktop](docs/screenshots/groups-desktop.png) · [Mobile](docs/screenshots/groups-mobile.png) · [Offline validation](docs/phase18-validation.md)

**From ticket to pull request** in [Projects → Open editor](docs/source-control.md). Import a Jira issue or Confluence page as an editable draft, choose a model or a coding team, then use **Source Control** to inspect files, create a branch, stage, commit, push and open a GitHub pull request. You can start with an ordinary folder and work locally.

**Already connected an app in ChatGPT or Claude?** Choose [Manual → App handoff](docs/source-control.md#use-an-app-you-already-connected) to take a task to that account and paste a reply back into the draft. Choose **Other** to include a different model. Each handoff is manual.

[Desktop](docs/screenshots/git-desktop.png) · [Mobile](docs/screenshots/git-mobile.png) · [Jira](docs/screenshots/atlassian-jira.png) · [App handoff](docs/screenshots/app-handoff.png)

**Review an agent's work** in [Open editor → Changes](docs/editor.md#see-what-changed). Select **View changes** after a subscription task, inspect additions and removals inline or side by side, and jump from the line markers in a saved file to the corresponding change. This also works in folders without Git.

**Have Claude and ChatGPT subscriptions?** On Windows open **Start LLMR Projects.cmd**, choose a trusted folder and select **Open editor → Routing → Auto or Team → Subscriptions**. Turn on **Work until reviewed** to let Claude Code and Codex work on a single task. Auto selects the editor by specialty. Team lets you pick who edits first. The other tool reviews each round and returns issues for another pass. Add a project check to require passing tests as well as review. Leave the switch off for interactive sessions. Subscription workflows have no LLMR API fallback. Check both providers’ paid usage settings before running.

[In-editor guide](docs/subscriptions.md) · [Account setup](docs/pairing.md) · [Automatic setup](docs/screenshots/loop-setup.png) · [Handoffs](docs/screenshots/loop-live.png) · [Mobile](docs/screenshots/loop-mobile.png) · [Phase 16.3 validation](docs/phase16.3-validation.md)

**Want models to work together?** Go to **Projects → Open editor → Routing**. Choose **Auto** for one specialist per task or **Team** for a draft, independent reviews and a final revision. Create a named group of local or API models, give each a specialty, and review the selected destinations and spending limit before starting. Use **Manual** to choose a single model yourself, including your connected ChatGPT plan.

[Group setup and examples](docs/teams.md) · [Team workspace](docs/screenshots/team.png) · [Mobile](docs/screenshots/team-mobile.png) · [Phase 16 validation](docs/phase16-validation.md)

**Working on a project?** Open **Start LLMR Projects.cmd** on Windows or run `llmr start -projects`. Open a folder, create one or clone a GitHub repository. Select **Open editor** to browse code, make changes and run tests in the dashboard. To ask a model for a fix, select a connected model, choose **Agent**, attach the open file and describe the task. Review the diff and command separately. Commands run with your user permissions.

[Editor guide](docs/editor.md) · [Workspace](docs/screenshots/editor.png) · [Review a change](docs/screenshots/editor-review.png) · [Terminal](docs/screenshots/editor-terminal.png) · [Mobile](docs/screenshots/editor-mobile.png) · [Phase 15 validation](docs/phase15-validation.md)

For a conversation without the editor, use **LLMR Chat**. For an independent coding session, choose **Claude Code** or **Codex**. The installed tool handles its account and permissions. On Windows, **Sign in** opens the official login flow. You can leave the gateway integrations unconfigured for this workflow.

[Project guide](docs/projects.md) · [Desktop](docs/screenshots/projects.png) · [Mobile](docs/screenshots/projects-mobile.png) · [Phase 14 validation](docs/phase14-validation.md)

**Want to chat or find your models?** Open **Start LLMR Chat.cmd** on Windows or run `llmr start -chat`. Choose **Providers** to connect an account or discover a local runtime. The picker shows the models that connection reports. Select a model for one chat without changing any connected app. Try the demo to stay entirely offline.

**Can this model reply?** In Chat, open the model picker. **Catalog checked** means the listing passed local checks. **Replied** shows a successful text reply with its time and latency. **Check reply** opens a confirmation for one real request without sending your chat. Hosted checks can use credits.

[Chat and provider guide](docs/workspace.md) · [Desktop chat](docs/screenshots/chat.png) · [Model health](docs/screenshots/reliability.png) · [Mobile picker](docs/screenshots/reliability-mobile.png) · [Phase 13.2 test results](docs/phase13.2-validation.md)

On Windows, double-click **Start LLMR.cmd** in the project directory. The included launcher expects `bin/llmr.exe`. Keep its terminal open while you use the dashboard. Press Ctrl+C there to stop. From PowerShell you can also run

```powershell
.\bin\llmr.exe start -open
```

For a source checkout, install Go 1.24.5 or newer, then run `go run ./cmd/llmr start`. Follow the private sign-in link printed in the terminal. No browser is required for CLI commands. The web assets and SQLite driver are embedded in the binary.

The workspace also contains cross-compiled `bin/llmr-linux-amd64` and `bin/llmr-macos-arm64` builds. On the matching system give the binary execute permission if needed and run it with `start -open`. The runtime tests were performed on Windows.

New to LLMR? Open **Overview → Practice setup** to try the full workflow without credentials. For your own setup, **Overview** suggests the next step as you add a model, test it and connect a client.

1. Select **Preview route** to see the destination without calling a model. Select **Send test** for a simulated first stream.
2. In **Chat → Providers**, connect a provider and use the plus button next to a model to add it to **Models**. For a custom endpoint or advanced settings, use **Models → Add model**. Review the endpoint, verify the connection, then select **Use model** to route apps. Hosted destinations require a deliberate policy change. ChatGPT plan access stays in Chat.
3. Open **Connect** for Python, JavaScript, curl and PowerShell examples. Copy the gateway key into your application's environment. The admin sign-in link should stay private.
4. Inspect **Activity** for timing, attempts, usage and cost estimates. Use **Undo** for a route change or `llmr disconnect -file .env` to restore managed app settings.

![LLMR showing the route from an app to the built-in demo](docs/screenshots/overview.png)

## Practice a connection and recovery

Choose **Overview → Practice setup → Start practice**. Inspect a redacted configuration change, connect a sample app, identify which model answered, add a private backup, recover from a simulated outage and verify undo. The two models are simulated. The connection, stream and restore checks run locally in a disposable workspace.

With the gateway running, you can also start in a terminal. Run the suggested command at each step or open **Practice setup** to continue the same run.

```powershell
.\bin\llmr.exe practice start
```

To measure first-use performance with people, generate a separate [moderated study worksheet](docs/practice.md#run-a-moderated-study). Practice receipts never enter those results.

[Guide](docs/practice.md) · [Desktop](docs/screenshots/practice.png) · [Mobile](docs/screenshots/practice-mobile.png) · [Validation](docs/phase11-validation.md)

## Review the evidence before changing a route

Open **Routing Lab → Scorecard**. Compare workload rules or learned selection with the reference and cheapest qualifying fixed strategy. Open any check for the calculation, threshold and next action. Add a router worksheet, a Whole tasks report or a moderated study worksheet to fill in the gaps.

Choose **Standard** and **Measure latency** to run a fresh, local speed test. The test sends scripted traffic through a temporary LLMR gateway and directly to the same loopback stream. No model account, keys or network service are needed. With the gateway running you can also run

```powershell
.\bin\llmr.exe lab scorecard -latency standard -out scorecard.local.json
```

[Scorecard guide](docs/scorecard.md) · [Desktop](docs/screenshots/scorecard.png) · [Mobile](docs/screenshots/scorecard-mobile.png) · [Measurements and limitations](docs/phase12-validation.md)

## Test a complete job

Open **Routing Lab → Whole tasks → Run local test**. Inspect a code edit from file read to hidden tests, or check a structured invoice. LLMR runs the 24 tasks through a temporary gateway and directly against the same simulated provider. Three separate checks catch a repeated edit, an interrupted confirmation and an invalid expression. Your own models and settings stay untouched.

Select **Problems** to see the two deliberate mistakes. Use **Open report** with the [included example](bench/results/windows-whole-tasks.json) to inspect a previous run. With the gateway open, you can also run

```powershell
.\bin\llmr.exe lab tasks -out tasks.local.json
```

[Compare your own endpoints](docs/tasks.md) · [Desktop](docs/screenshots/tasks.png) · [Mobile](docs/screenshots/tasks-mobile.png) · [Validation](docs/phase10-validation.md)

## Compare routing strategies

Open **Routing Lab → Head to head**. The built-in sample shows 300 simulated tasks. Select **Candidate only** to inspect the four tasks workload rules solved that the reference missed. Set **Shared budget** to `1` and select **Compare** to see how many correct, on-time answers each strategy delivers for one dollar. You can also import another router’s choices. Replay calls no models and leaves live routes alone.

With the gateway running, try the same example in PowerShell.

```powershell
.\bin\llmr.exe lab match -budget-usd 1
```

[Compare your router](docs/match.md) · [Desktop](docs/screenshots/match.png) · [Mobile](docs/screenshots/match-mobile.png) · [Validation](docs/phase9-validation.md)

## Connect feedback to a decision

Open **Outcomes → Explore example** to see a simulated 5% invoice rollout with grader checks, manual reviews and app ratings. No account or provider is required. Run `.\bin\llmr.exe outcomes demo` with the gateway open for the terminal view.

You can also try a local invoice check without starting a gateway. The bundled model answer is deliberately wrong. It reports 119 cents instead of 1,190. The command reads both files locally and reports `incorrect` without submitting a verdict.

```powershell
.\bin\llmr.exe outcomes check -expected examples/invoice-expected.json -actual examples/invoice-actual.json
```

Use `POST /llmr/v1/outcomes` to submit user ratings on completed tasks that have an explicit task ID. A separately authorized grader can submit correctness results for an active invoice challenger. Only verified sample reviews count toward the next stage. Traffic increases still require operator approval.

[Connect an app or grader](docs/outcomes.md) · [Desktop](docs/screenshots/outcomes.png) · [Mobile](docs/screenshots/outcomes-mobile.png) · [Validation](docs/phase8-validation.md)

## Review an invoice rollout

Open **Rollout → Explore an example** to see five read-only scenarios, including a waiting period, an approval decision and a safety pause. No model or account is required. Or try the CLI while LLMR runs.

```powershell
.\bin\llmr.exe rollout demo
.\bin\llmr.exe rollout demo -scenario collecting
.\bin\llmr.exe rollout status
```

A real rollout starts in **Compare** with a qualified independent holdout, shadow observation and explicit 1% approval. For each increase to 5%, 25% and 100%, review the first 60 challenger completions at the current stage. LLMR checks the 24-hour observation window, spending, outstanding requests and evidence expiry. Only a separate approval changes the allocation. **Return to pin** stops new assignments to the challenger.

[Rollout guide](docs/rollout.md) · [Desktop](docs/screenshots/rollout.png) · [Mobile](docs/screenshots/rollout-mobile.png) · [Validation](docs/phase7-validation.md)

## Would smarter routing help?

Open **Routing Lab**. Try the 300-task simulated example or choose **Explore in Routing Lab** on a completed development scorecard. Compare a fixed model, workload rules, calibrated learning, randomized choices and buffered invoice checks. Select a point to inspect why a decision changed. Tighten the deadline, add overhead or remove a challenger and replay again. This sends no requests to models and leaves live traffic unchanged.

```powershell
.\bin\llmr.exe lab sources
.\bin\llmr.exe lab replay
.\bin\llmr.exe lab replay -family invoice -first-ms 1000 -check-ms 5
```

Use **Compare → Private development** for your own related invoice examples. Starting a comparison consumes its groups for future qualification. Keep independent holdout documents separate.

[How to read the results](docs/lab.md) · [Desktop](docs/screenshots/lab.png) · [Mobile](docs/screenshots/lab-mobile.png) · [Offline tests and limitations](docs/phase6-validation.md)

## Connect Claude Code

Open **Claude Code → Add Messages model**. Choose a native Messages deployment and verify it. Verification sends one token-count request and two short streamed requests. Hosted checks can incur charges. Choose **Connect launcher** and copy the command into your project terminal. Your existing Claude login, application pin and Codex profile stay separate.

```powershell
.\bin\llmr.exe claude status
.\bin\llmr.exe claude run
.\bin\llmr.exe claude run -- -p "Explain this project"
.\bin\llmr.exe claude disconnect
```

[Setup, model requirements and recovery](docs/claude.md) · [Mobile view](docs/screenshots/claude-mobile.png) · [Validation and coverage](docs/phase5-validation.md)

![Claude Code connected to a loopback Messages fixture](docs/screenshots/claude.png)

For other endpoints, **Models** includes opt-in discovery for Ollama, LM Studio and llama.cpp, plus manual vLLM and custom connections. [Test a custom adapter](docs/conformance.md) before sending project data.

## Test my models

Open **Compare → Run simulated comparison** for a 56-result scorecard with no provider traffic. Or use a second PowerShell window while the gateway runs.

```powershell
.\bin\llmr.exe compare demo
.\bin\llmr.exe compare status
```

To compare your own models, verify two Chat connections with token prices, then choose **Set up a comparison**. Check the exact prompts, destinations, time limits and spending estimate before approving a run. Start with the 28-case screen. The 300-case development suite adds longer documents, languages and exact-answer questions. Neither suite can change your routing.

[Read the scorecard and run a private holdout](docs/comparison.md) · [Sample scorecard](docs/screenshots/compare.png) · [Mobile scorecard](docs/screenshots/compare-mobile.png) · [Python invoice example](examples/invoice.py)

## Connect Codex

With Codex CLI installed, open **Codex → Add Responses model**. Choose a server that supports streamed Responses and function calls. Verify it, select **Use model**, then **Connect Codex**. Verification and connection each send two short synthetic requests. Hosted checks can incur charges.

Copy the launch command into a terminal in your project. On Windows the dashboard includes the executable path, so no PATH change is required. The reversible `llmr` profile leaves your usual Codex launch alone.

```powershell
.\bin\llmr.exe codex status
.\bin\llmr.exe codex run
.\bin\llmr.exe codex run -- exec "Explain this project"
.\bin\llmr.exe codex disconnect
```

The gateway binds each thread to a deployment, reserves configured costs before sending it work and records pending tool IDs. If a tool stream breaks, inspect the effect before starting a fresh thread. [Setup, limits and recovery](docs/codex.md) · [Mobile setup](docs/screenshots/codex-mobile.png)

![Connected Codex profile with a local Responses fixture](docs/screenshots/codex-connected.png)

## Run the offline benchmark

From the project root in PowerShell, run either binary. Pick a new report name for each run. Omit `-out` to print JSON to standard output.

```powershell
.\bin\llmr.exe bench -out controls.json
.\bin\llmr-compare.exe bench -config examples/models.json -samples 500 -out comparison.json
```

In benchmark mode both run all 30 controls and a direct HTTP load test. The comparison binary also runs the SDK against the same loopback server. With only `-config`, the last step is a **price preview**. It reads no keys and sends nothing to those model endpoints.

### Build from source

The root module uses Go 1.24.5 and the pure-Go modernc SQLite driver for the gateway. The benchmark itself needs no database. The optional SDK module pins Bifrost core v1.20.0 and Go 1.27.4. It mirrors the SDK's exact MCP dependency replacement because Go ignores replacements in imported modules. Go can download the newer toolchain and dependencies on the first comparison build. Running either built binary offline requires no Go installation.

```powershell
go build -o bin/llmr.exe ./cmd/llmr
go -C bench/bifrost build -o ../../bin/llmr-compare.exe .
go test ./...
go vet ./...
go -C bench/bifrost test ./...
go -C bench/bifrost vet ./...
```

Run `go run ./cmd/llmr bench` for a quick native check. On macOS or Linux use the same build commands with the executable suffix removed. Results in this workspace were measured on Windows.

## What the report means

| Section | Interpretation |
|---|---|
| `loopback_controls` | Twelve invoices, twelve Go edits, two paraphrases, two continuations and two recovery cases. Each graded case must accept the reference and reject a plausible mistake sent via a real SSE connection. The recovery cases must reject a missing tool before dispatch and surface a single 503 without retry. |
| `loopback_transport` | The actual adapter code runs against a loopback server. It checks first content, a strict schema, required function calls with split arguments, caller cancellation, three kinds of truncation, and a provider outage. Inspect every failed case even if load errors are zero. |
| `live_preflight` | Conditional cost ceiling, model IDs, origins, rates, limits and planned request counts. Example prices are invented to demonstrate the calculation. |
| `model_trials` | Present only after explicit live execution. Each primary task has a correctness grade, timing, usage, cost when known and a failure category where applicable. Repeats estimate instability separately. |

`complete` means the requested experiment finished. A negative SDK result is a valid finding. Inspect `conformant`, the case rows and the recommendation. A broken native baseline, failed control or aborted live experiment returns a nonzero exit code. A partial report may still be saved.

The invoice grader checks exact names, dates, ISO currencies and integer minor units. The code grader applies one replacement expression to a virtual Go source file, checks its types and interprets a restricted syntax tree against hidden cases. It never executes model code. These are short, controlled edits. They do not measure unattended multi-file development.

### Optional Codex client test

With Codex CLI on PATH, run the following from PowerShell.

```powershell
$env:LLMR_CODEX_SMOKE = '1'
go test -count=1 -v ./tests/agent
Remove-Item Env:LLMR_CODEX_SMOKE
```

Phase 3 adds `TestCodexThroughLLMR`. The installed client uses the actual gateway, isolated profile and a write tool limited to one fixture correction. The test checks the edit against hidden cases, resumes, injects a repeated tool ID and confirms that a subsequent resume cannot dispatch. Rollback must preserve the original profile byte for byte.

The original twelve client controls each start a separate temporary project and Codex home. The installed CLI talks to a scripted local Responses endpoint and a read-only MCP tool. The test requires a matching call ID and file result, then the harness checks the returned expression, applies it to the temporary file and verifies the result. The response is scripted. The exercise measures client and tool integration. It contributes no model scores. To run just one, use `go test -count=1 -v ./tests/agent -run TestCodexEdit/code-01` with the variable set.

## Standalone live benchmark

For dashboard comparisons and qualification use [Test my models](docs/comparison.md). The standalone benchmark below has its own configuration and repeat controls.

Keep the supplied examples as a template. Copy them to a private file and replace or remove every placeholder. List only approved destinations. A private or local model needs a running OpenAI-compatible Chat Completions endpoint. Use HTTPS for remote endpoints or plain HTTP on literal loopback. Confirm that local runtimes themselves keep inference local. The live runner uses direct HTTP with no redirects or automatic fallback.

```powershell
Copy-Item examples/models.json models.local.json
# Edit models.local.json with real model IDs, URLs, rates and limits.
.\bin\llmr.exe bench -config models.local.json -out preview.json
# Only after reviewing destinations and prices, supply the named environment keys.
.\bin\llmr.exe bench -config models.local.json -live -out trials.json
```

- Use a different `name` for each deployment. Pin the model revision where possible. `base_url` includes the API version path. The runner appends `/chat/completions`. Provide a `key_env` variable name only when needed. Use trusted configuration files. Keep credentials out of URLs, model IDs and reports.
- A live run sends 28 primary prompts and repeats `invoice-04`, `invoice-07`, `code-04` and `edge-03` per deployment. Model order rotates per task. The two recovery checks stay on loopback. The live path measures direct, single-turn answers to the fixed messages. The optional Codex test is a separate client exercise.
- Require text streaming, one choice, `max_tokens`, `stream_options.include_usage`, a finish reason and an explicit `[DONE]`. The first deadline scores first nonempty text. The completion deadline cancels the request. A late correct result misses the joint target.
- Prices are USD per million tokens. `fixed_micro_usd` allows an explicit per-call local compute or flat cost. One USD equals 1,000,000 micro-USD. Each request reserves the declared cost of 4,096 input tokens, the full output limit and any fixed charge, rounded up to whole micro-USD. The fixture byte check allows extra space for framing. The run refuses admission if the sum exceeds `cap_micro_usd`, and stops on out-of-bound usage, HTTP 401, 403 or 429.
- This preflight assumes the configured rates, input bound and provider-enforced generation limit hold. It cannot enforce the provider's actual bill. Include any additional pricing and use a provider-side spending limit when required. Reports estimate costs from usage. Missing usage on variable-price calls leaves costs unknown, including any affected cost-per-success or savings comparison.
- Each profile's cost per success includes the cost of failed primary calls. The hindsight comparison separately asks how much cheaper the **same successes** might have been with perfect foreknowledge and how many additional cases another profile solved on time. It excludes repeat calls from the quality score. Its estimate omits routing overhead and selection error. It is an optimistic ceiling. Keep the fixed reference if the measured room is small. This screen cannot certify a one-point quality margin.

## Packages

See [Build, sign and verify](docs/releases.md) for the development ZIPs. Packages contain the gateway, guides and examples for the selected platform. The separate Bifrost benchmark binary and source-based test commands require a source checkout.

## Layout

| Path | Responsibility |
|---|---|
| `internal/gateway`, `pkg/route` | Local API, policy, staged rollout, configuration and receipts |
| `pkg/lab`, `eval/extract/check.go` | Offline grouped replay, learned routing, cost sensitivity and invoice checks |
| `eval/pilot`, `pkg/route/evidence.go` | Matched task suites, cost per successful task and holdout thresholds |
| `internal/messages`, `internal/gateway/claude.go`, `internal/command/claude.go` | Native Messages, token counting, Claude launch and session controls |
| `cmd/llmr-release` | Deterministic platform archives, signed manifest and verifier |
| `internal/relay` | Direct Chat Completions forwarding, cancellation and stream validation |
| `internal/command`, `internal/connect` | Headless gateway controls and reversible dotenv changes |
| `ui`, `tests/e2e` | Embedded dashboard, real browser and SDK client tests |
| `internal/chat` | One-attempt SSE client, event contract and timers |
| `bench/transport` | Instrumented loopback fixtures, load schedule and comparison |
| `bench/bifrost` | Isolated Go module with the pinned SDK and its conformance tests |
| `eval/whole` | Paired tool loops, whole-task deadlines, script, pricing and report validation |
| `eval` | Public prompts, private graders, paired trials and economic analysis |
| `internal/experiment`, `cmd/llmr` | CLI, report writer and explicit live gate |
| `tests/agent` | Installed Codex CLI and local MCP integration |
