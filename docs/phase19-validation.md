# Phase 19 validation

The [Native agents guide](native-agents.md) covers the user workflow. The Windows release build passed the full Go test suite, static analysis and ten browser suites. Browser results below use simulated subscriptions and temporary projects. The tests make no live model requests.

## Subscription trial and installation

On 19 December 2026, one live **Decide** attempt ran against a disposable restaurant scheduling project. It began after Claude's usage window reset. The temporary profile contained only the demonstration model. Both provider logins were recognized, Claude usage credits were off and Codex reported zero available credits. The observed Codex process used ChatGPT login, read-only access and disabled connectors. The first turn ended without an accepted report. Claude did not receive the task. The test profile recorded zero gateway inference receipts and the project files stayed unchanged. This is evidence against an LLMR API fallback. It cannot verify a provider invoice.

An isolated reproduction with the installed Codex CLI exposed a compatibility issue. The CLI can emit a local `tool_call` marker or a model metadata warning. The first parser rejected those events. The original live event stream was discarded, so its exact failure is unknown. The release accepts those recognized events, requires a final message and a completed turn, and continues to reject unapproved tool types. The corrected build passed the offline checks below. A live three-report exchange remains unverified.

The installed Windows executable matched the release build. The restarted gateway advertised Native agents, rejected an unauthenticated start with HTTP 401 and reported the two subscription sign-ins ready.

### Live retry on the installed build

On 19 December 2026 at 14:50 Sri Lanka time, the corrected executable ran one further **Decide** investigation in a separate temporary profile. **No handoff or joint decision occurred.** LLMR rejected a Codex `tool_call` event during report validation. The [project-only parser](../internal/codingtools/project_turn.go) accepts specific local tool names with an empty namespace. The rejected name and namespace were unavailable afterward. The error alone cannot establish that a tool executed or that an external integration was used.

The process monitor observed one Codex task process with ChatGPT login enforced, read-only access and connectors disabled. Claude Code ran sign-in checks only. The two synthetic project files were unchanged. The test profile contained only the demo model and its database contained zero inference receipts. Both before and after the run, Codex showed zero available credits and Claude showed paid usage credits off. These checks support the absence of API fallback and paid-credit use. They do not provide provider-side invoices.

### Code Mode compatibility update

The installed Codex model catalog listed `code_mode_only` for all available models. An isolated test with matching metadata reproduced the rejection. The CLI surrounded a local file read with `exec` events. The previous build disabled the local host and rejected that event type. The project adapter now lets the installed model select its tool format and supports the local Code Mode host. Text-only group chat retains its own separate restrictions.

Both direct and Code Mode file reads passed with the installed CLI and scripted local provider. A successful test requires the provider to receive the exact file contents and LLMR to extract the final answer. Nested external tools and read-only write attempts still fail. The browser test verifies that a rejected event produces [copyable diagnostic details](screenshots/agents-diagnostic.png), omits command bodies and arguments, and clears when the next task begins.

## Evidence from the offline tests

- [Installed clients](../internal/codingtools/native_clients_windows_test.go) ran Codex → Claude Code → Codex with isolated profiles and scripted providers on loopback. Each installed CLI used the local MCP server to pick up a task and submit its report. Each provider checked for the previous handoff before it returned the next scripted answer. This exercises the actual client protocols. It does not measure model quality or provider billing.
- [Installed Codex](../internal/codingtools/project_cli_test.go) read a synthetic schedule inside its Windows sandbox. The local provider checked the tool result, and LLMR extracted only the final report. The test also exercised the Codex MCP client separately.
- [Project-only execution](../internal/codingtools/project_turn_test.go) checks local file access, read and write roles, project configuration, stripped environment, authentication changes, plan limits, duplicate fields, tool violations and final-answer extraction. It rejects command output and intermediate messages as handoffs.
- [Connected execution](../internal/codingtools/orchestrate_test.go) checks the per-process MCP configuration, interactive permission settings, reserved server name, cancellation and teardown. The [Windows tests](../internal/agentbridge/bootstrap_windows_test.go) check the identity of the process receiving the turn credential. [Protocol tests](../internal/agentbridge/bridge_test.go) cover initialization, task pickup, one result per turn, expiration, request bounds and redirects.
- [Approval and streaming](../internal/gateway/agents_test.go) exercise the HTTP server, frozen assignments, wrong owner and turn, duplicate starts, branch or settings changes, credential-shaped summaries, pauses, stop, disconnect, sign-out and hosted access revocation. [Checkout tests](../internal/projects/checkout_test.go) cover plain directories, nested paths, linked worktrees and detached heads.
- [Windows browser tests](../tests/e2e/agents.cjs) use two [simulated CLIs](../tests/e2e/testdata/agents/main.go) with the built LLMR executable, real ConPTY sessions and actual LLMR MCP child processes. They verify that the proposal reaches the challenger and both summaries reach the final agent. They also exercise the opposite lead, paused Build, a saved file in Changes, Stop, API-billed sign-in rejection and desktop and phone layouts. The [Group chat test](../tests/e2e/groups.cjs) checks that a single message becomes an editable task draft.
- All ten browser suites passed together. They cover Native agents, Changes, Group chat, native editor sessions, Source Control, Projects, Studio, subscriptions, coding teams and the chat workspace.

[Decision](screenshots/agents-decision.png) · [Handoff review](screenshots/agents-paused.png) · [Connected terminal on mobile](screenshots/agents-terminal-mobile.png)

## Repeat on Windows

Run from the repository root with Go, Node, Chrome and Playwright Core installed. Set `NODE_PATH` if needed. Leave `LLMR_STUDIO_BINARY` unset to build a temporary executable for the native agents test.

```powershell
go test -count=1 -p 3 ./...
go vet ./...
$env:LLMR_CHROME = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
$env:LLMR_BROWSER_TESTS = '1'
go test -count=1 -v -timeout=10m -run '^Test(GroupChat|Native|Agents|Workspace|SourceControl|Changes|Studio|Projects|Subscription|CodingTeam)Browser$' ./tests/e2e
```

To exercise the installed Windows clients against local fixtures, run the following from a Windows session where the native Codex sandbox can start. These tests use fresh home directories and a local provider in each test. Only the two local test tools receive fixture permissions. Interactive production sessions keep native approval prompts.

```powershell
$env:LLMR_CODEX_SMOKE = '1'
$env:LLMR_CLAUDE_SMOKE = '1'
go test -v -count=1 -run '^Test(ProjectCodexEvents|InstalledNativeHandoffs)$' ./internal/codingtools
```

These tests cannot establish how an installed third-party plugin, managed account or provider billing system will behave.
