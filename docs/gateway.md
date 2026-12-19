# Gateway guide

The gateway accepts Chat Completions, native Responses and native Messages on a single loopback address. [Claude Code](claude.md) has an independent launcher selection. See [Codex setup and recovery](codex.md) for the named profile and session controls. One profile is shared by applications using its gateway key. The optional [invoice pilot](comparison.md) applies only to explicitly tagged, single-turn Chat requests after independent evaluation and approval. Pinning a destination affects new sessions and unbound requests using the shared app key. Bound sessions retain their original deployment subject to current policy. For separate destinations, start another instance with its own `-dir` and `-port`.

## First connection

From the repository root on Windows, `Start LLMR.cmd` launches the packaged binary and requests the default browser. Alternatively, run the following in one terminal.

```powershell
.\bin\llmr.exe start -open
```

For a terminal-only setup omit `-open`. By default the address is `http://127.0.0.1:8787/v1`. Use the exact address LLMR prints. The admin link includes a private token in the URL fragment. The UI exchanges it for an eight-hour HTTP-only session cookie and removes it from the visible URL. Run `llmr login` to print the current private link again. Stop the server with Ctrl+C. Restarting generates a new admin token and invalidates browser sessions. The app key survives a restart using the same state directory.

**The first reply is simulated.** The demo sends no prompt to any provider. It checks the client, authentication, stream and receipt flow. To get a real answer, select a model and explicitly verify and pin it. There is no automatic escalation. If the chosen model fails, the request fails and the reason appears in Activity.

### Add a model

Start in [Chat → Providers](workspace.md) for a searchable catalog with optional automatic updates. An API or local connection can be added to the gateway with the plus button in the picker. Verify it separately in **Models** before using it with clients. The table below covers manual setup.

| Option | Setup |
|---|---|
| Ollama | Start Ollama with an installed local model. Click **Discover Ollama** to query `127.0.0.1:11434/api/tags` once. Choose a model to fill the form. If the server uses another port, enter the URL manually. |
| LM Studio | Choose **LM Studio** in Models for opt-in discovery at `http://127.0.0.1:1234/v1/models`. [Model listing](https://lmstudio.ai/docs/developer/openai-compat/models) |
| llama.cpp | Choose **llama.cpp** to list models from `http://127.0.0.1:8080/v1/models`. [Server documentation](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md) |
| vLLM | Choose **vLLM** and supply the served model ID and URL. LLMR suggests `http://127.0.0.1:8000/v1`. [Server documentation](https://docs.vllm.ai/en/stable/serving/online_serving/openai_compatible_server/) |
| Anthropic | Choose **Anthropic** for `https://api.anthropic.com/v1`, set a provider key and explicitly allow hosted access. Use **Custom** for other native Messages deployments. |
| Gemini | Choose **Gemini** and enter a Google AI Studio API key. The preset selects Chat Completions at `https://generativelanguage.googleapis.com/v1beta/openai`. |
| Private model or custom endpoint | Choose **Custom**. Enter the model ID, protocol and API base URL, such as `http://127.0.0.1:8000/v1`. LLMR requires an existing model server. It does not load raw weights. |
| Hosted OpenAI | Choose **OpenAI** and a model ID supporting your chosen protocol. Use an environment reference such as `OPENAI_API_KEY` or a temporary key. Allow hosted destinations before verification. |

A secret pasted into the dashboard lives in the server process until it is removed or the process exits. Environment credentials must be present in the **gateway process** when it starts. Supported variable names end in `_API_KEY` or start with `LLMR_PROVIDER_` and use uppercase ASCII letters, digits and underscores. Use a separate key per provider. Review each destination before associating a credential. Never put secrets in model IDs, labels or URLs.

**Saving** makes no inference request. For Chat Completions, **Verify** sends one synthetic prompt, “Reply with just the word ready.” It allows up to 32 generated tokens and may incur a charge. The check requires text, a stop reason and stream termination. Responses verification instead checks a forced function call and a matching result over two streamed requests of up to 128 generated tokens each. Messages verification checks token counting, one forced client tool call and the matching result over two streamed turns. These tests establish transport readiness only. [Adapter conformance guide](conformance.md) **Use model** pins the verified connection. **Undo** restores the immediately previous pin and destination policy, subject to credential availability. Pin the demo before editing an active model. Editing a connection invalidates its verification.

**Local only** permits the demo and literal loopback addresses. LLMR normalizes `localhost` to IPv4 loopback, rejects known Ollama cloud aliases, blocks non-text media parts on local requests and disables HTTP proxy forwarding and redirects. Remote endpoints require HTTPS and public dial addresses. Switching Local only back on cancels pending hosted work and replaces a hosted pin with the demo. A loopback server can itself call the internet. Check the runtime's model source and network policy before sending private data. For stronger isolation run both client and runtime with external networking blocked.

## Headless commands

Examples assume the binary is in `bin` and another terminal runs the gateway. Use `-dir` on each command or set `LLMR_HOME` in both shells if you chose a custom profile.

```powershell
$llmr = (Resolve-Path .\bin\llmr.exe).Path
& $llmr status
& $llmr preview
& $llmr test
& $llmr discover
# Replace the example model ID with a model you have installed.
$saved = & $llmr add -kind ollama -model llama3.2 -label Laptop | ConvertFrom-Json
& $llmr verify -id $saved.id
& $llmr pin -id $saved.id
& $llmr receipts
& $llmr undo
```

Use `llmr add -kind custom -url http://127.0.0.1:8000/v1 -model my-model` for a compatible server. The hosted form is `llmr add -kind openai -model YOUR_MODEL_ID -key-env OPENAI_API_KEY`. Run `llmr policy -local-only=false` to permit hosted calls or `llmr policy -local-only=true` to restore the local boundary. Token prices are optional and can be entered in the dashboard before pinning.

## Connect and disconnect

The **Connect** page has Python, JavaScript, curl and PowerShell examples. For a single PowerShell session, set `$env:LLMR_KEY = & $llmr key` before running the sample. The inference key can submit requests and spend provider quota. Keep it out of logs and source control.

For an app that reads dotenv variables, run these commands from its own directory after setting `$llmr` as above.

```powershell
& $llmr connect -file .env
& $llmr connect -file .env -apply
# Restart the application to load its updated environment.
& $llmr disconnect -file .env
```

The first command previews three fields with the key redacted. Applying verifies the active connection first. It sends one Chat test or two Responses tool-check requests. On success it writes `OPENAI_BASE_URL`, `OPENAI_API_KEY` and `OPENAI_MODEL=auto`. The app must honor those settings. Some apps set the model in code, in which case select `auto` in the app as well. Only named `.env` and `.env.*` files in existing directories are supported. Ambiguous assignments and symlinked paths are refused.

The CLI saves a private journal with the original lines, **including the prior API key if one was present**. Protect the state directory and app file with user-only permissions. On Windows, file access follows the parent directory's ACL. Disconnect works even when the gateway has stopped. Fields changed by the user stay untouched. For a conflict, inspect the affected names, reconcile those values manually, and run disconnect again. Do not delete the journal until the connection is resolved.

## API and limits

| Contract | Behavior |
|---|---|
| `GET /v1/models` | Lists the `auto` alias with the pinned protocol and simulation flag when eligible. |
| `POST /llmr/v1/plan` | Accepts the same `model` and `messages` or `input` as an inference request. Returns the chosen connection ID, origin and reasons, with exclusions. No inference, reservation or receipt. |
| `POST /llmr/v1/outcomes` | [Record a task rating or a correctness review](outcomes.md) with the decision ID, original task ID, evaluator version and result. No inference. Ratings use the app key. Correctness reviews require the active invoice grader key. |
| `POST /v1/chat/completions` | Uses direct HTTP, replaces the alias with the provider model ID and forwards one request. JSON and SSE work. Tool calls and JSON schema fields are forwarded to the selected provider. The client executes tools. |
| `POST /v1/messages` | [Native Messages](claude.md) with a version header, JSON or SSE and a positive `max_tokens`. Client tools require a stable session ID. |
| `POST /v1/messages/count_tokens` | Send the message history to the selected provider for a native count. This has the same data boundary as generation. |
| `POST /v1/responses` | Accepts stateless input, JSON or SSE, and replayed function calls and outputs with matching IDs. Requires a Responses pin. See [session headers and unsupported features](codex.md). |
| `X-LLMR-Decision-ID` | Identifies an inference receipt. `X-LLMR-Simulated: true` marks the demo. Optional request header `X-LLMR-Expected-Model` carries the expected connection ID from preview. A stale pin is rejected. |

Use `Authorization: Bearer <gateway key>` and `Content-Type: application/json`. The app token cannot operate the admin endpoints. Browser control actions use same-origin admin sessions. Keep client retry counts at zero when a single attempt is required.

- Requests are limited to 4 MiB, buffered replies to 8 MiB, each SSE frame to 1 MiB and the whole stream to 32 MiB. The gateway accepts 32 concurrent calls. The default request deadline is two minutes. A configured session deadline sets the remaining time for each turn. Responses streams must reach `response.completed`. Chat streams need a finish reason for each choice and a final `[DONE]`. Interrupted responses produce an error rather than a stitched stream. Cancellation cannot guarantee that the provider stops billing.
- For usage on a Chat stream, request `stream_options.include_usage=true`. When rates and counts are available, the estimate equals input tokens times the input rate plus output tokens times the output rate, divided by one million. Missing data stays unknown. See [budget reservations](codex.md#cost-and-capacity) for conditional spending limits.
- Local state defaults to the OS user configuration directory under `LLMR`. SQLite stores the pin, models, app key, session journal and most recent 200 receipts. Receipt metadata excludes prompts, generated content, tool arguments and provider keys. It includes tool IDs and may show built-in Claude tool names. The dedicated Claude client home may contain local transcripts. Use **Clear history** or `llmr clear` to delete receipts. Clearing receipts also removes associated app ratings and reviews outside the sample. Session protections, unresolved holds, comparison history, active grader access and rollout sample verdicts survive. The comparison journal retains the latest 12 reports and protects an active profile's report. It stores keyed fingerprints for previously used holdout groups and documents. The control file contains the active admin token. Restore journals live under `connections`.
- The demo provides a fixed text answer. Use a real Responses model for Codex. Use a verified native Messages deployment for Claude Code. Learned routing remains out of scope. Automatic model selection is limited to the approved invoice pilot.

## Verification

The Windows build was checked using synthetic loopback providers and a fake hosted transport. No model credentials or external inference are required. The optional SDK exercises use OpenAI Python 3.73.0 and OpenAI Node 7.77.0 with Node 24. The browser exercise uses Playwright Core 1.66.1 and an installed Chromium browser. Run from the project root.

```powershell
go test ./...
go vet ./...
go -C bench/bifrost test ./...

# Optional dependencies for the real-client and browser exercises
npm.cmd install --prefix .cache/qa --ignore-scripts playwright-core@1.66.1 openai@7.77.0
python -m pip install --target .cache/qa/py openai==3.73.0
$env:NODE_PATH = (Resolve-Path .cache/qa/node_modules).Path
$env:PYTHONPATH = (Resolve-Path .cache/qa/py).Path
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_SDK_TESTS = '1'
go test -count=1 -v ./tests/e2e
```

The [Claude Code test](phase5-validation.md) uses a disposable project, launcher and scripted Messages provider. The comparison tests run 300 paired development cases and exercise desktop and mobile preflight, a synthetic holdout, single-call shadow approval, pilot activation and rollback. [Comparison guide](comparison.md) · [Sample results](screenshots/compare.png)

The harness starts a disposable profile and provider, checks the route and credentials, checks Chat and Responses streams through both SDKs, verifies app restoration and drives the embedded dashboard. When the Codex CLI is installed, the browser test also covers named profile setup, an interrupted tool, closing the session, replay refusal and profile removal. Browser requests to destinations outside the test gateway are blocked. [Desktop](screenshots/overview.png) and [mobile](screenshots/mobile.png) show the default simulated route.
