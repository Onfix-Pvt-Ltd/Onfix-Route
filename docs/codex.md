# Run Codex through LLMR

**Using your usual Codex account?** Go to [Projects](projects.md) and choose **Codex** to start in a folder. The steps below cover the optional gateway route.

Use the installed Codex CLI from your project folder. A dedicated `llmr` profile directs it to LLMR. Starting `codex` normally keeps your usual configuration. This integration covers the CLI. It does not configure the desktop app or editor extension.

## Connect once

1. Start [LLMR](../README.md#start-here). The gateway needs to find `codex` on PATH. If you use a custom `CODEX_HOME`, use the same absolute path in both terminals.
2. Open **Codex → Add Responses model**. Enter a model ID and API base such as `http://127.0.0.1:8000/v1`. Check your runtime's native Responses and function support. A Chat-only server or the built-in demo cannot handle this flow. For a hosted destination, review **Local only** and configure the provider key on the gateway.
3. Select **Verify**, then **Use model**. Verification forces one harmless `llmr_check` function with empty arguments. LLMR returns `ready` under that call ID and verifies the model's final reply. No shell or project files are involved.
4. Select **Connect Codex**. Review the destination and profile path. Connection repeats the two-turn check before writing the overlay. **Each verification or connection can consume two requests of up to 128 output tokens apiece, plus input.** Provider charges may apply. Saving, previewing and inspecting status send no inference requests.
5. Copy the launch command into a terminal in your project. Keep LLMR running. Use Codex's normal permissions and review its proposed changes.

![Connected CLI, route and launch command](screenshots/codex-connected.png)

[Mobile setup](screenshots/codex-mobile.png) · [Interrupted session](screenshots/codex-recovery.png) · [Gateway administration](gateway.md)

## Terminal workflow

The following PowerShell example assumes the gateway is already running. Replace the illustrative ID and endpoint with a compatible local deployment. Optional hardware limits are shared by connections on this gateway with the same group.

```powershell
$llmr = (Resolve-Path .\bin\llmr.exe).Path
$model = & $llmr add -kind custom -url http://127.0.0.1:8000/v1 -model my-model -protocol responses -gpu-group workstation -gpu-slots 1 | ConvertFrom-Json
& $llmr verify -id $model.id
& $llmr pin -id $model.id
& $llmr codex connect
& $llmr codex connect -apply
& $llmr codex status
```

From the same terminal, change to your repository and choose a launch mode. Put Codex arguments after `--`. LLMR supplies `-p llmr` before the Codex subcommand. To resume a specific job, use its Codex thread ID in place of `--last`.

```powershell
& $llmr codex run
& $llmr codex run -- exec "Explain how this project runs tests"
& $llmr codex run -- exec resume --last "Check whether the fix worked"
& $llmr sessions
& $llmr receipts
```

**Disconnect** in the Codex view or run `& $llmr codex disconnect`. This removes only the unchanged managed overlay. After a clean gateway shutdown the same command can use the private ownership record directly. Already running Codex processes can retain their current settings. Close those processes separately.

The generated `llmr.config.toml` lives alongside `config.toml`. LLMR checks hashes of its path and content against a private ownership record. A pre-existing file, a link or a user edit causes a conflict. Review the file manually and keep any changes you want. If the gateway port changes, disconnect and reconnect. A stable port avoids that step. Different gateway projects should use separate state directories and separate Codex homes when both need a named profile.

The overlay uses HTTP Responses, disables WebSockets, provider retries and Codex web search, and references `LLMR_CODEX_KEY`. The launcher supplies a temporary credential to the Codex process. It can list models and send session-bound Responses. LLMR revokes it on normal exit. An abandoned credential expires after 12 idle hours or a gateway restart. Keep project config, MCP servers and child tools trusted. They may have their own network access and environment. See [Codex profiles](https://developers.openai.com/codex/config-advanced/) and [provider settings](https://developers.openai.com/codex/config-reference/).

## Session and tool safety

- Each state directory owns a separate app key and session journal. Codex supplies `Session-Id`. Other callers can send `X-LLMR-Session`. The gateway uses the first nonempty value in `Session-Id`, `Thread-Id`, `X-LLMR-Session`, `X-LLMR-Task` order. Keep one stable identity for the job. Without one, limits apply to the request and client-side Responses tools are blocked. The client must keep tool IDs unique within the session.
- The first admitted request binds the deployment and its configuration revision. Pin changes affect new sessions. Edits, removal, lost credentials and a stricter destination policy can block a bound session. A gateway restart with the same state directory preserves the binding. There is one in-flight turn at a time per session.
- Send `model: "auto"`, `store: false` and the full input history to `POST /v1/responses`. For every tool, replay the call before its matching output, including the original `call_id`. Keep opaque reasoning items when required. LLMR forwards native JSON or SSE. A stream needs `response.completed`. Provider-side continuation, background work, stored references and WebSockets are rejected.
- LLMR journals a client call ID before exposing it. An acknowledged call may reappear in history. A new emission of that ID is blocked. The gateway makes one upstream attempt and rejects repeated input within a session. Use `Idempotency-Key` or `X-LLMR-Request-ID` to identify caller retries explicitly. Disable client retries. The Chat relay does not provide the Responses tool journal.
- An interrupted session pauses. **Action status unknown** means you should check the listed IDs in Codex, inspect the working tree or external service and determine which effects occurred. Close the old session in the dashboard or use `llmr end -id HANDLE` with the opaque handle from `llmr sessions`. Closing is permanent. Start a fresh thread with the reconciled state. Do not blindly repeat the action. A gateway cannot prevent an external tool from acting on its own, or recognize the same operation issued under a new ID.
- The admin view lists up to 100 recent open sessions. Clearing the 200-entry receipt history preserves replay protection, unresolved charges and closed-session records. Session storage includes deployment metadata, keyed request fingerprints, tool IDs and cost state. Prompts, arguments, results and provider credentials are excluded. Codex and your provider have separate retention settings.

## Cost and capacity

Set prices in USD per million tokens. To enable a budget use both rates, a positive generation ceiling and a dollar amount. For example, `-input-rate 1 -output-rate 3 -output-limit 2048 -budget-usd 0.50 -deadline-seconds 900` uses illustrative prices. Review the model's actual terms. The deadline spans turns, including time waiting for tools. Without a custom deadline, each inference call has a two-minute timeout. Checks share a 60-second timeout.

Before dispatch, LLMR reserves the serialized request byte count plus model name bytes and 1,024 framing units at the configured input rate, plus the requested maximum output at the output rate, multiplied by the Chat choice count for output. A missing output bound is filled from the configured ceiling. Larger explicit limits are refused. Complete usage settles the reservation. Missing usage and interruptions keep the unresolved amount reserved. A budget limits one identified job, or one request without an identity. Synthetic verification has its own scope. These limits assume the provider honors the token bounds, the input estimate covers its template and the configured rates cover all charges. They cannot enforce a provider account balance or fees outside that pricing model.

Each local GPU group has one shared slot count from 1 to 32. A full group returns HTTP 429 before dispatch. Cancellation releases the gateway slot and asks the provider to stop. The runtime may continue computing. Slots, balances and bindings apply to one gateway process and its private store. Separate replicas do not coordinate.

## Verify the integration offline

```powershell
$env:LLMR_CODEX_SMOKE = '1'
go test -count=1 -v ./tests/agent -run TestCodexThroughLLMR
Remove-Item Env:LLMR_CODEX_SMOKE
```

The test uses the installed Codex CLI, a disposable Codex home, a scripted loopback Responses provider and a restricted local MCP edit tool. It checks setup, a single real fixture write, the returned tool result, hidden grading, successful resume, a repeated call on a torn stream, refusal of the next resume and byte-for-byte preservation of the original configuration. The provider is scripted, so this measures integration and recovery. It provides no evidence of live model accuracy, spending or comparative performance.
