# Custom adapter conformance kit

An adapter is a separate service with a Chat Completions, native Responses or native Messages endpoint. Register it as a custom connection. LLMR sends requests over HTTP to the selected protocol's API and records the route, request attempts, timing, usage and cost estimates in Activity. The service owns the translation to its underlying runtime. The gateway keeps its existing policy, limits, cancellation and routing checks.

## Register and test an adapter

Start the adapter independently on a loopback address. Its base URL should end before the API operation, typically at `/v1`. Use its exact wire protocol and served model ID. Provide both input and output rates in USD per million tokens. Use zero explicitly when the adapter's generation requests are free. An adapter may require credentials configured using the existing `-key-env` option on the gateway process.

For a local Chat Completions adapter, start LLMR and run the following from a terminal. Substitute the adapter's actual address and model ID. In the following examples, `llmr` is the installed LLMR binary.

```powershell
llmr add -kind custom -protocol chat -url http://127.0.0.1:8000/v1 -model adapter-model -input-rate 0 -output-rate 0
llmr models
llmr conformance preview -id MODEL_CONNECTION_ID -cap-usd 0
llmr conformance run -id MODEL_CONNECTION_ID -cap-usd 0 -json
```

For Responses use `-protocol responses`, and for Messages use `-protocol messages`. Use the corresponding API's native request, response and stream formats. Chat Completions and Responses adapters receive the configured provider key as a bearer credential when applicable. Messages adapters receive it in the `x-api-key` header and should honor the supported Anthropic version and beta headers. Keep the gateway's client and admin credentials separate from upstream provider credentials.

The local-only policy restricts connections to loopback. Verify the service itself does what you intend because an out-of-process adapter can independently access the network. Hosted adapters require an allowed public HTTPS endpoint and an explicit gateway policy change. Preview only reads gateway state. Run re-reads that state and submits the selected connection revision and explicit cap for gateway validation before dispatch. Both new and previously verified connections can be tested.

## Minimum protocol contract

All generation phases use a bounded synthetic request, require native server-sent events and use the configured model. A success allows the gateway to mark the saved connection verified. Inspect the preview for the number of phases, output limits and destination. The limits shown are the smaller of the protocol's synthetic probe limit and any configured per-reply limit.

| Protocol | Request phases | Minimum accepted behavior |
|---|---|---|
| Chat Completions | One `POST /v1/chat/completions` | Nonempty streamed text, a `stop` finish reason and explicit terminal `[DONE]`. Probe requests stream usage. |
| Responses | Two `POST /v1/responses` generations | First generate exactly the synthetic `llmr_check` function call with empty arguments and a call ID. Then accept the matching replayed result and complete a response containing `ready`. |
| Messages | One `POST /v1/messages/count_tokens` plus two `POST /v1/messages` generations | Report a positive input token count. Then generate exactly one `llmr_check` with empty input and a tool-use ID, with the `tool_use` stop reason. Accept the matching tool result and finish with `ready` and an `end_turn` stop reason. Both generation replies must supply valid usage and complete the native event stream. The probe uses the `beta=true` query flag. |

The synthetic tool returns a fixed value. It invokes no shell, filesystem or external tool. For real client tools, implement the protocol's native tool definitions, argument encoding, IDs and tool-result replay. The client executes its authorized tools. The gateway tracks pending IDs and refuses mismatched or unsafe replay. Exercise the application's tool lifecycle as an additional qualification step.

Before enabling an adapter for real client work, use disposable test sessions to exercise negative conditions alongside the basic positive probe.

- Terminate a stream before its required completion marker. Verify the gateway reports failure instead of inventing a valid finish.
- Use malformed events or tool arguments and incorrect matching IDs. Verify rejection and recovery without replaying a tool effect.
- Exercise upstream HTTP 429 and 503, disconnect and cancellation. Check Activity for the failed attempt and the configured route.
- Supply missing or malformed usage. Check that billing estimates stay unknown where the protocol allows missing usage and that Messages verification requires valid counts.
- Test the client's additional features, including application-specific tool schemas and supported session behavior, before relying on them.

For examples of these fixture patterns see the protocol and gateway tests in the project source. The built-in conformance command runs the positive synthetic protocol phases. Test the negative conditions separately against controlled fixtures before publishing broader compatibility claims.

## Price boundary and receipts

The estimated ceiling uses 16,384 input units for each generation, one generation for Chat or two for Responses and Messages, and up to 32 Chat or 128 Responses or Messages output tokens per generation. It uses the configured input and output token prices and assumes the Messages token-count call is unbilled. Choose the cap based on the displayed ceiling. If the cap falls below it, the command refuses to dispatch the verification probe.

The ceiling is a bound for modeled token charges given the adapter's price and token contract. Providers can bill differently, and usage or totals missing from receipts stay unknown. Timing, actual usage, estimated cost and terminal status are available through `llmr receipts` and Activity. Existing budget or quota limits can also deny a probe.

The `-json` report has schema version 1, a connection ID and revision, protocol, model, destination origin, phase criteria and limits, configured cap, estimated ceiling and aggregate status. A preview reports `preview`. A successful run reports `passed`. Preflight denial reports `blocked`, while an unsuccessful check reports `failed`. Both failure statuses exit nonzero. The report omits raw provider output, keys and private deployment paths.

Passing conformance establishes basic compatibility for the tested connection and protocol. Additional API options, model quality, tool safety, client-specific behavior, actual token billing and runtime coverage require their own evidence. See [Phase 5 validation](phase5-validation.md) for the project's measured coverage.
