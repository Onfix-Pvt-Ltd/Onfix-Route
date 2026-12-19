# Phase 16.1 source map

[Start Projects](../Start%20LLMR%20Projects.cmd) · [Guide](pairing.md) · [Validation](phase16.1-validation.md) · [Development archives](../bin/phase16.1-dev/)

## From project to terminal

1. [Dashboard](../ui/index.html), [Projects](../ui/projects.js), [pairing controls](../ui/pairing.js) and [layout](../ui/pairing.css) present two account states, plugin readiness, Node.js readiness, role selection and confirmation. [Editor](../ui/studio.js) and [chat](../ui/studio-chat.js) protect unsaved work and active operations when moving to Projects.
2. [Shortcut compatibility](../internal/command/start.go) and [Projects routes](../internal/gateway/projects.go) discover the capability. [Pairing endpoints](../internal/gateway/pair.go) use the existing one-time [Studio review service](../internal/gateway/studio.go). The final operation resolves the project again and runs a fresh check.
3. [Local tool detection](../internal/codingtools/tools.go), [Windows package lookup](../internal/codingtools/desktop_windows.go) and [other systems](../internal/codingtools/console_other.go) locate the tools. [Settings and environment checks](../internal/codingtools/billing.go) use a TOML parser recorded in [go.mod](../go.mod) and [go.sum](../go.sum).
4. [Pairing logic](../internal/codingtools/pair.go) classifies the user accounts and official marketplace, prepares the filtered environment and starts a fixed install or interactive workflow. The existing [Windows launcher](../internal/codingtools/console_windows.go) opens a separate console. There is no new model transport.

## Checks and distribution

- [Guard tests](../internal/codingtools/billing_test.go) · [CLI workflow tests](../internal/codingtools/pair_test.go) · [Optional native readiness test](../internal/codingtools/pair_smoke_test.go) · [Dashboard boundary tests](../internal/gateway/pair_test.go)
- [Browser harness](../tests/e2e/subscription_test.go) · [Desktop and mobile tests](../tests/e2e/subscription.cjs) · [Package assets](../cmd/llmr-release/release.go)
- [Desktop](screenshots/pair.png) · [Mobile](screenshots/pair-mobile.png) · [Install](screenshots/pair-setup.png) · [Confirmation](screenshots/pair-confirm.png) · [Challenge](screenshots/pair-challenge-mobile.png) · [Mobile confirmation](screenshots/pair-confirm-mobile.png)
- [Windows build](../bin/llmr.exe) · [Linux build](../bin/llmr-linux-amd64) · [macOS build](../bin/llmr-macos-arm64) · [Project guide](projects.md) · [Team guide](teams.md) · [Quick start](../README.md)
