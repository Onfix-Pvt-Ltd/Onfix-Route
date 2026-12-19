# Claude Code through LLMR

**Using an existing Claude Code login?** Go to [Projects](projects.md), open your folder and choose **Claude Code**. Sign in through the official CLI if prompted. The instructions below cover the optional gateway route.

Use Claude Code with a saved Messages deployment while keeping your ordinary `claude` command, app pin and Codex configuration separate. The Claude Code page shows the client, the gateway and the destination for the next launch. [Desktop](screenshots/claude.png) · [Mobile](screenshots/claude-mobile.png)

## Connect once

1. Check `claude --version` in the terminal where you start LLMR. If the dashboard cannot find the executable, restart LLMR from that terminal. Open **Claude Code → Add Messages model**.
2. For a local endpoint choose **Custom** or your runtime, set **Messages**, and enter the served model ID and API base, such as `http://127.0.0.1:8000/v1`. For Anthropic, explicitly allow hosted destinations and use the provider key configured in the gateway process. The LLMR launcher uses a gateway credential. The hosted provider needs its own API access.
3. Select **Verify model**. Review the destination before confirming. The gateway makes **one token-count request and two streamed generations**. The first generation must call `llmr_check` with empty input. LLMR supplies a synthetic result. The second must end with `ready`. Neither turn runs a real client tool. Each generation allows up to 128 output tokens or your lower configured limit. Hosted verification may incur charges.
4. Select the verified deployment and **Connect launcher**. Connecting saves the choice in LLMR and sends no provider request. Use **Copy launch command**, open a terminal in your project, paste and run. Leave LLMR running.
5. Inspect the active route in **Claude Code** and the actual decisions in **Activity**. **Run check** repeats all three verification requests. **Disconnect** clears the saved choice and revokes its temporary launch credentials for future requests. It leaves the shared pin, usual Claude home and local launcher transcripts intact.

Only use endpoints supporting native Messages, streaming, token counting and client tools. A Chat Completions or Responses server alone cannot run this profile. Some compatible endpoints omit counting or reject specific beta options. Use [conformance preview](conformance.md) to review the required checks and spending ceiling.

## Headless setup

The example assumes a gateway running in another terminal, an existing local model server and zero token charges. Replace the server address, model ID and prices with your actual configuration. The `-id` value is the connection ID from LLMR.

```powershell
$llmr = 'D:\LLMR\bin\llmr.exe'
$m = & $llmr add -kind custom -protocol messages -url http://127.0.0.1:8000/v1 -model my-model -input-rate 0 -output-rate 0 | ConvertFrom-Json
& $llmr conformance preview -id $m.id -cap-usd 0
& $llmr conformance run -id $m.id -cap-usd 0
& $llmr claude connect -id $m.id
& $llmr claude connect -id $m.id -apply
& $llmr claude status
```

From the project you want to work in, use one of these commands. A prompt can send project content to the connected provider. Review the data boundary and normal tool permission prompts.

```powershell
& $llmr claude run
& $llmr claude run -- -p "Explain how the tests are organized."
& $llmr claude run -- --resume SESSION_UUID
& $llmr claude check
& $llmr claude disconnect
```

Use a Claude Code session UUID for `--resume`. The LLMR journal shows a hashed handle for inspection and retirement. On a fresh launcher, Claude Code may ask for its own first-run setup and workspace trust. To return to your ordinary profile, exit the launcher and invoke `claude` directly.

### What the launcher changes

- LLMR selects the saved model independently of the app pin. Each child gets a temporary credential accepted only for Messages and token counting. LLMR revokes it on normal launcher exit, disconnection or reselection. Unused grants expire after 12 hours. Restarting the gateway clears all grants.
- The child uses a dedicated `claude` directory under the LLMR state directory, the loopback gateway root as `ANTHROPIC_BASE_URL` and the selected model ID. LLMR clears inherited Anthropic credentials, configured provider key variables and model overrides from its child environment. It sets `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. Claude Code can still retain local conversation transcripts and use permitted tools. The launcher creates no filesystem or network sandbox.
- The launch command passes an empty `--setting-sources` list and `--strict-mcp-config` to avoid loading ordinary user and project settings or implicitly configured MCP servers. Use only trusted explicit tool configurations. Organization-managed policy may still apply. No permission bypass is added. Override flags for the model, provider settings and remote launches are rejected.
- Client assumptions about unfamiliar model IDs can differ from the deployment's actual context length. Check your runtime's limits. Set an output limit appropriate for Claude Code, including any reasoning budget. LLMR passes the configured limit to the launcher and blocks a request exceeding it.

## Native client contract

A direct application uses a **pinned** verified Messages connection with its app key. Use `POST /v1/messages` with `model: auto` or the selected model ID, `anthropic-version: 2023-06-01`, a positive `max_tokens` and one gateway credential via `x-api-key` or bearer authorization. Use the same body with the app bearer key on `POST /llmr/v1/plan` to preview the pin without traffic. The launch credential is limited to the two native inference paths.

The gateway preserves the version header, beta headers, the `beta=true` or `beta=false` query flag, content block order and the native tool conversation. The upstream receives its configured `x-api-key`. The gateway does not forward the client key, cookies or raw session header. `POST /v1/messages/count_tokens` forwards the content and returns a validated `input_tokens` count. Counting is assumed unbilled by the conformance calculator. The receipt displays token metadata without assigning it a generation cost.

For client tools, use a stable `X-LLMR-Session` or the Claude Code session header. Include each original assistant `tool_use` block followed by one matching user `tool_result` with the original ID. LLMR validates tool stream completion before releasing a call and journals IDs before delivery. It allows one in-flight generation per session and rejects a replayed request or tool ID. Streamed text can arrive immediately. Tool output waits for a complete valid message. Session limits, GPU admission, quota checks and deployment revisions apply across turns.

Pricing uses the configured input and output rates. Usage includes cache reads and cache creation in input totals. Actual provider-specific cache rates and other fees can differ. Keep a provider-side spending limit. LLMR understands aggregate Anthropic remaining-request and remaining-token headers with RFC 3339 resets. Quotas are per connection and process.

## Recovery

| Symptom | What to do |
|---|---|
| Cannot verify token counting | Check the API base ends before `/messages` and implements `/messages/count_tokens`. Confirm the served model ID, credential and policy. |
| Static check passes but a project fails | Review the decision receipt and provider feature support. The probe cannot prove compatibility with every Claude Code beta, tool, context size or reasoning option. |
| Launch reports a changed connection | Verify the edited deployment, select it again and launch a fresh process. Existing sessions cannot silently move to a different deployment revision. |
| Tool outcome is unknown | Inspect files and client tool history before starting a fresh session. Close the old journal entry only after reviewing unresolved effects. LLMR never reruns an interrupted tool. |
| Rate limit, timeout or budget block | Review remaining capacity, deadlines and held charges. Wait for quota reset or intentionally configure a suitable connection. LLMR sends no fallback request. |

This phase covers text, thinking and client tool flows. Media inputs, hosted tool execution, remote MCP servers specified inside model requests, parallel calls on the same session, sign-in passthrough and protocol translation are outside the tested profile. The local policy governs LLMR's provider requests. A local runtime, client or permitted tool may independently use the network.

See the [Claude Code gateway protocol](https://code.claude.com/docs/en/llm-gateway-protocol), [environment settings](https://code.claude.com/docs/en/env-vars) and [provider rate-limit headers](https://platform.claude.com/docs/en/api/rate-limits) for the underlying contracts. [Phase 5 checks and gaps](phase5-validation.md) · [Gateway guide](gateway.md)
