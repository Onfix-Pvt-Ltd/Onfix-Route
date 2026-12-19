# Phase 13.2 · Chat and provider reliability

## Start a conversation

For separate chats per folder, start in [Projects](projects.md) and select **LLMR Chat**. You can add a small text file to a draft. Choose **Exit project** to return to your other chats.

1. In Windows File Explorer, double-click **Start LLMR Chat.cmd**. On other platforms run your LLMR binary with `start -chat`. If the dashboard is already open, choose **Chat**. The launcher reuses a running Chat-capable gateway in the same profile when available.
2. Try the **Demo** for a simulated local reply or select **Providers**. A new profile starts in **Local only**. For a cloud provider, read **Review data policy** before enabling hosted routes. This changes the policy across the gateway.
3. Choose a provider below. Enter credentials only in the masked connection field or on the provider's own sign-in page. Connecting retrieves model metadata. It sends no chat prompt.
4. Pick a listed model. The composer shows the destination and billing context. Sending your first message is a real request for every model except the demo. Hosted requests may use credits, even if you stop them partway through.
5. Use the model button beside the composer to search by name, provider or protocol. Star favorites. When switching an existing conversation, choose **Start fresh** or **Share history on next send**. Sharing submits the previous text turns to the new destination with your next message. Selecting a model alone sends no conversation.

[Desktop conversation](screenshots/chat.png) · [Mobile providers](screenshots/chat-mobile.png) · [Model picker](screenshots/reliability.png) · [Mobile picker](screenshots/reliability-mobile.png)

## Which connection should I use?

| Choice | How it works |
|---|---|
| ChatGPT | Select **Continue with ChatGPT**, complete the approval in your browser and return to LLMR. Eligible plans require permission for plan usage. The picker follows the selected account's visible [ChatGPT catalog](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference). See [plan usage settings](https://chatgpt.com/settings/usage). |
| OpenAI API | Enter an API key to list candidate text models through the [Models API](https://developers.openai.com/api/reference/resources/models/methods/list). Most use Responses. A separate API connection is required for external applications. |
| Claude API | Enter an Anthropic API key. The [Claude catalog](https://platform.claude.com/docs/en/api/models/list) can be available even if your API account lacks credits. Check [Claude Console billing](https://platform.claude.com/settings/billing) if a message or verification fails. |
| Gemini API | Enter a [Google AI Studio key](https://aistudio.google.com/apikey). LLMR discovers models that advertise text generation through the [Gemini catalog](https://ai.google.dev/api/models). Chat uses Google's [compatible endpoint](https://ai.google.dev/gemini-api/docs/openai). The project's tier and limits apply. |
| Ollama, LM Studio, llama.cpp | Start the local runtime and choose **Discover**. LLMR uses fixed loopback endpoints. Your local runtime controls its own network access. |
| Custom provider or another port | Use **Models → Add model**, then verify the saved endpoint. See [advanced setup](gateway.md). |

The ChatGPT integration uses the [local app sign-in flow](https://developers.openai.com/siwc/token-sharing-open-source/sign-in). Use your own account on your own device. The plan can only power LLMR Chat. External API clients, Codex, Claude Code, comparisons and automatic routing cannot use a plan token. There is no fallback to an API bill. [OpenAI's sign-in terms](https://openai.com/policies/sign-in-with-chatgpt-terms/) apply.

## What the model picker means

| Status | What it tells you |
|---|---|
| Catalog checked | LLMR inspected the listing locally, including protocol and advertised output limits where supplied. Text generation is untested. |
| Replied | A chat or confirmed check returned a complete text reply within the last 24 hours. The time and latency refer to that request. |
| Outdated | The evidence is older than 24 hours, its date is unknown, or the catalog failed to refresh. Refresh the provider or check one reply. |
| Reply failed | Read the cause and next step. If a prior reply worked, its time remains visible. |
| Rate limited | LLMR pauses requests for the affected model. The time shown is when LLMR will allow another attempt. The provider may still have limits. Your draft stays in the tab. |
| Blocked or unavailable | Check the data policy, reconnect a missing credential, or choose a compatible listing. |

### Check one reply

Choose **Check reply** next to a catalog model. Review the model, destination and charges, then choose **Send one test** to submit only `Reply only OK`. Canceling sends nothing. The test checks that the model returns complete, nonempty text. It does not grade exact wording, reasoning quality, tools or agent workflows. It uses up to 128 output tokens where the API supports a cap, or the lower advertised limit. ChatGPT plan requests follow [its supported request options](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) and omit that cap. Hosted tests can consume plan allowance or API credits.

LLMR keeps your draft, history and selected model unchanged. The result is recorded separately in Activity. A second click cannot reuse the same approval. After a lost response, review Activity before you explicitly approve a new check. A saved connection under **Models** still requires its own protocol verification.

[Confirmation preview](screenshots/reliability-confirm.png) · [Recovery preview](screenshots/reliability-recovery.png)

### Catalog changes

- **New** marks models added since the previous successful catalog update. With automatic refresh checked, LLMR checks when Chat is active and the last successful update is at least six hours old. **Providers → your provider → Refresh** checks immediately. A failed refresh keeps the previous list. A removed model appears as unavailable for one refresh cycle.
- **Blocked** can mean Local only, a missing credential or an unverified gateway connection. LLMR never changes to a different provider automatically. Catalog changes never promote a model into a live routing policy.
- A model's plus button creates a gateway connection without changing the current pin. Verify it in **Models** and inspect the destination before selecting **Use model**. Protocol checks can cost money. API models linked this way depend on the original provider connection. Disconnecting or replacing it can leave those models without credentials. Add a new connection and verify it before moving traffic.

## Privacy, accounts and limits

- Chats are text only. They live in the open browser tab and clear on reload or dashboard sign-out. **Chats** lets you revisit or delete a conversation. Requests are limited to 32 exchanges and 64 KiB of submitted text, without silent truncation. A reply is displayed after the provider finishes. The gateway stores normal Activity metadata, including model, status, timing and reported usage. It does not store chat text.
- Access defaults to the running gateway session. On Windows, **Remember with Windows account protection** stores encrypted credentials using user-scoped DPAPI in the profile database. Other systems use temporary access. Closing the browser or signing out of the dashboard does not disconnect a provider. Use **Providers → your provider → Disconnect** to remove access. A stopped gateway drops temporary credentials.
- The local profile retains model names, favorite selections, settings and ChatGPT registration identifiers. Each registration is tied to its verified account and workspace. Disconnect before switching to another account. Sign-in can reuse a prior registration but still requires provider approval. A local disconnect without confirmed remote revocation should be followed by removing the connection in ChatGPT settings.
- Hosted catalog updates and sends respect **Local only**. If an API account has no known prices, missing cost data means unknown. A direct catalog selection uses the provider account and its limits. Select a verified saved connection to use its configured per-request budget. ChatGPT plan requests follow [the provider's plan limits](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations). [Coding groups](teams.md) are available only in the project editor with eligible API or local models. Manual Chat and ChatGPT plan conversations remain separate.

## If models appear but a message fails

Opening the picker reads the local catalog. Sending a message makes a separate request. Version 0.13.2-dev checks the response format across Chat Completions, Responses and Messages, including valid JSON or event streams with missing or generic content types. A provider failure, malformed reply or truncated stream still fails the check. If you see the older “Expected a complete native Responses reply” warning, save any drafts, stop the old Chat window and open **Start LLMR Chat.cmd** from the updated build.

When a request fails, LLMR keeps your draft. Check the message above the composer before sending it again. For a plan limit, open **Manage usage**. For a temporary service error, keep the connection and try later. If the stream broke, the provider might already have counted the request. LLMR never resends it automatically. See [ChatGPT error recovery](https://developers.openai.com/siwc/token-sharing-open-source/errors-and-recovery).

## Validation

Run `go test ./...`. The workspace fixtures replace external HTTP with deterministic responses. They exercise OAuth code exchange and signed identity checks, requested scopes, account isolation, token rotation, revocation, catalog pagination, failed refreshes, provider billing errors, context limits, storage, policy and routing. The Windows test reopens a real user-protected synthetic credential.

With Playwright Core available through Node and `LLMR_CHROME` pointing to Chrome, set `LLMR_BROWSER_TESTS=1` and run `go test -count=1 ./tests/e2e -run TestWorkspaceBrowser`. The test switches from the demo to an isolated loopback provider, checks explicit history handoff and covers small screens and logout. The screenshots use these fixtures.

The 0.13.1-dev Windows build passed a live single-turn GPT-6.2-Sol check in Chrome through a previously authorized ChatGPT connection. This check covers one model and account. See [Phase 13.2 offline validation](phase13.2-validation.md) for the newer build.
