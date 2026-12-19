# Phase 13.2 · Provider reliability

[Chat guide](workspace.md) · [Desktop picker](screenshots/reliability.png) · [Mobile picker](screenshots/reliability-mobile.png)

## What was tested

These are offline regression tests. They use synthetic accounts and responses. They give no guarantee of a particular live model’s availability, quota, pricing or answer quality. No provider login or live generation was used for this release.

| Connection | Protocol exercised by the Chat workspace | Offline cases passed |
|---|---|---:|
| ChatGPT plan | Responses | 20 |
| OpenAI API | Responses and legacy Chat Completions | 40 |
| Claude API | Messages | 20 |
| Gemini API | Chat Completions | 20 |
| Ollama | Chat Completions | 19 |
| LM Studio | Chat Completions | 19 |
| llama.cpp | Chat Completions | 19 |
| Total | Eight provider and protocol combinations | 157 |

Each case checks the selected endpoint, credentials, protocol, one attempt, response, Activity metadata and unchanged gateway pin. Hosted cases add a credential echo test. The matrix covers expected, omitted, generic and unexpected content types, empty replies, malformed data, truncation, error envelopes, HTTP errors, redirects, connection failures, explicit later sends and rate limits.

## What protects a request

- **Discovery** checks model metadata on the device. It sends no inference request. LLMR applies visibility, supported method, model type and protocol filters and uses advertised output caps from the [Gemini](https://ai.google.dev/api/models) and [Claude](https://platform.claude.com/docs/en/api/models/list) catalogs. These are partial signals. An endpoint can still decline a request.
- **Response parsing** reads up to 4 KiB to recognize framing if the content type is ambiguous. The original bytes go to the requested protocol parser, which requires a complete response. Explicit conflicting types, wrong protocols, interrupted streams and denied tools cannot become successful replies. The parser does not switch protocols or retry.
- **Reply checks** use one approval for the selected model and account in the signed-in dashboard. A second tab cannot reuse a consumed approval. The fixed test has no chat history or tools. Only the outcome and timing are returned. Check receipts are separate from app verification and ordinary chats.
- **Health** stores safe status, timestamps and response timing for each catalog model. A matching refresh preserves evidence, including failures. A changed protocol or output limit resets it. A replaced connection has its own history. A successful catalog refresh alone cannot mark a model as having replied. Restoring an older profile uses the timestamp of a matching successful workspace receipt when available.
- **Waiting** uses observed request and token limits, HTTP 429 and HTTP 503 with Retry-After. The local waiting window defaults to one minute if a 429 has no usable reset time, with a maximum of 24 hours. When the timer expires the picker requests local status. It never resends a draft.

## Reproduce

Run the following commands from the source checkout.

```powershell
go test -count=1 ./internal/providermedia ./internal/relay ./internal/responses ./internal/messages
go test -count=1 ./internal/gateway -run 'TestWorkspace|TestReply|TestCatalog'
go test -count=1 ./...
go vet ./...
```

For the browser checks, make Playwright Core available to Node, set `LLMR_CHROME` to the Chrome executable, set `LLMR_BROWSER_TESTS=1` and run the following.

```powershell
go test -count=1 ./internal/gateway ./tests/e2e -run 'TestReplyCheckBrowser|TestReliabilityBrowser|TestWorkspaceBrowser'
```

The first browser test connects the actual picker and approval endpoint to a simulated local model with a missing content type. The interface tests use controlled provider states at desktop, tablet and mobile widths. They cover cost review, cancellation, double clicks, draft preservation, quota waits, recovery and sign-out.
