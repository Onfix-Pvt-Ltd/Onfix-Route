# Phase 5 results and coverage

**Decision** — keep learned selection and verified escalation off. The new tests exercise the client, adapter, policy and recovery mechanisms. A scripted endpoint gives no estimate of model disagreement, independent task accuracy or sustainable savings. There is no evidence here to justify extra inference, verification or a change to the routing pilot.

## Verified on Windows x86-64

The checks ran with Go 1.24.5 and Claude Code 2.1.349. Temporary projects used loopback HTTP fixtures with deterministic model responses. No paid model trial was run. The [existing Phase 4 results](phase4-validation.md) describe the separate invoice evaluation.

| Path | What passed | Coverage boundary |
|---|---|---|
| Claude Code CLI | Connected independently of the app pin. The installed client ran its own Read tool on a disposable file with random contents. The fixture checked the matching tool ID and actual file contents. A fresh launch resumed the session without rereading the file. Disconnect and the original configuration directory were checked. | Noninteractive mode, one client tool, one session. No permission bypass. The final response came from the fixture. |
| Browser | Chrome added a Messages deployment, canceled a check without dispatch, verified it, connected, rechecked, reloaded and disconnected. The endpoint observed exactly two counts and four streamed generations. The demo pin remained unchanged. | Automated browser checks on a desktop and 375 px layout. No participant timings. [Desktop](screenshots/claude.png) · [Mobile](screenshots/claude-mobile.png) |
| Native Messages | Verified JSON, event order, split and truncated streams, tool argument validation, token counting, version and beta propagation, credential isolation, usage including cache tokens, session replay checks, deadline enforcement and rate-limit reset handling. | Text and client tools. Media, server-side tools, managed cloud-specific authentication and parallel calls in one session lack coverage. |
| Local runtime setup | LM Studio and llama.cpp discovery tests used a controlled transport, checked fixed loopback addresses, filtered duplicate and cloud IDs, and refused arbitrary destinations. Model forms also include Ollama and manual vLLM. | No real weights, GPU benchmarks or local server version certifications. Each installation still requires verification. |
| Custom adapter | The capped CLI test blocked an underfunded run before traffic, then verified a local Messages adapter. Native Chat and Responses probes have separate fixture tests. | Transport compatibility applies only to features actually checked. [Conformance kit](conformance.md) |
| Existing clients | Root test suite, Python and TypeScript OpenAI SDK fixtures, Codex CLI controls, browser checks, and the Bifrost module passed. Both Go modules passed vet. | Prior [Bifrost findings](../bench/results/README.md) concern their original benchmark. This phase made no new competitive measurements. |
| Release tooling | Windows, Linux x86-64 and macOS arm64 builds, archive construction, signature checks, deterministic archive tests and tamper rejection. | Linux and macOS executables were cross-compiled only. Two symlink-specific test cases skipped because the Windows sandbox could not create symbolic links. Development signatures provide local integrity checks. [Release guide](releases.md) |

## Reproduce

Run the following in a source checkout. Dependencies must be available. The tests run under temporary gateway state. For the optional installed-client checks, put the matching clients on PATH. The [gateway guide](gateway.md) lists the SDK and browser prerequisites. Environment variables below enable the respective integration checks.

```powershell
$env:LLMR_CLAUDE_SMOKE = '1'
$env:LLMR_CODEX_SMOKE = '1'
$env:LLMR_BROWSER_TESTS = '1'
$env:LLMR_SDK_TESTS = '1'
go test -count=1 ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

For the Claude path alone, use `go test -v -count=1 ./tests/e2e -run 'TestMessagesConformance|TestInstalledClaudeCode|TestClaudeDashboard'`. Always check for skipped tests. The synthetic provider deliberately returns the exact tool requested by the test. The gateway never executes a tool on the client's behalf.

## Evidence needed for expansion

Collect approved matched trials on real deployments with locked versions, budgets and task-level graders. Measure the best achievable improvement over the fixed reference on the same tasks. Include verification and routing overhead, late or failed tasks, extra provider calls and local compute. Require fresh holdout evidence for each critical workload and independent onboarding measurements before claiming better accuracy, efficiency or usability. Keep Codex and Claude Code sessions bound to their chosen deployments meanwhile.
