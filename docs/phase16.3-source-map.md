# Phase 16.3 source map

[Start Projects](../Start%20LLMR%20Projects.cmd) · [Workflow guide](subscriptions.md) · [Verification](phase16.3-validation.md) · [Live evidence](../runs/phase16.3-live-ltp1c51r/README.md) · [Corrected development builds](../bin/phase16.3-dev.1/)

## From approval to completion

- [Editor markup](../ui/index.html), [subscription dialog](../ui/studio-native.js), [account display](../ui/pairing.js), [timeline and stream reader](../ui/studio-loop.js) and [responsive styles](../ui/studio-native.css) keep the task, results and optional local check in one tab.
- [Studio](../internal/gateway/studio.go) owns approval expiry and the per-project lock. [Loop endpoints](../internal/gateway/loop.go) validate the task, select the editor, consume a single-use approval, and stream progress to the initiating dashboard. [Session control](../internal/gateway/native.go) accepts only Stop for automatic tasks. [Capabilities](../internal/gateway/projects.go) and [launch checks](../internal/command/start.go) distinguish older gateways.
- [Controller](../internal/codingtools/loop.go) alternates roles and applies the completion criteria. [Turn adapters](../internal/codingtools/turn.go) use stdin and validate the CLI results. [Login probes](../internal/codingtools/pair.go) and [billing checks](../internal/codingtools/billing.go) guard each turn. [Process lifetime](../internal/terminal/program.go) uses the same [Windows job](../internal/terminal/shell_windows.go) as [local checks](../internal/terminal/run.go).
- [Controller and CLI tests](../internal/codingtools/loop_test.go) · [Project check](../internal/codingtools/loop_project_windows_test.go) · [Installed diagnostic](../internal/codingtools/loop_smoke_windows_test.go) · [Gateway tests](../internal/gateway/loop_test.go) · [Browser tests](../tests/e2e/native.cjs) · [Isolated fixtures](../tests/e2e/testdata/native/main.go)
- [Windows executable](../bin/llmr.exe) · [Release asset list](../cmd/llmr-release/release.go) · [Earlier interactive sessions](phase16.2-source-map.md)
