# Phase 16.2 source map

[Start Projects](../Start%20LLMR%20Projects.cmd) · [Guide](subscriptions.md) · [Validation](phase16.2-validation.md) · [Development archives](../bin/phase16.2-dev/)

## Session flow

- The [dashboard](../ui/index.html), [project controller](../ui/projects.js), [pairing controls](../ui/pairing.js) and [pairing styles](../ui/pairing.css) offer direct access to Team and preserve the external launcher.
- The [Studio editor](../ui/studio.js), [assistant](../ui/studio-chat.js) and [group controls](../ui/studio-team.js) expose the [subscription panel](../ui/studio-native.js) and [responsive layout](../ui/studio-native.css). Project drafts are in-memory. [Browser transport](../ui/native-bridge.js) handles display, ordered input, resize and cancellation.
- The [Studio handler](../internal/gateway/studio.go) authenticates the request before the [native endpoints](../internal/gateway/native.go) choose one target, issue a single-use review and bind a stream to one dashboard session and project. Auto uses the [existing selector](../internal/collab/route.go). [Project capabilities](../internal/gateway/projects.go) and the [shortcut](../internal/command/start.go) detect older gateways.
- [Native launch](../internal/codingtools/native.go) uses [account checks and plugin instructions](../internal/codingtools/pair.go), [credential filtering](../internal/codingtools/billing.go), [Windows ConPTY](../internal/codingtools/native_windows.go) and an [unsupported platform response](../internal/codingtools/native_other.go). No API adapter is added.

## Bundled renderer

[xterm.js](../ui/xterm.js) and [stylesheet](../ui/xterm.css) come from @xterm/xterm 6.0.0. The [fit addon](../ui/xterm-fit.js) comes from @xterm/addon-fit 0.11.0. Each includes its MIT license. The ES modules were copied from the npm lib directories with source map comments removed. The three dynamic style creations in xterm.js copy the per-page nonce from [the HTTP server](../internal/gateway/server.go). Regenerate those adjustments when updating the library. No runtime CDN or npm installation is needed.

| npm package | Archive integrity |
|---|---|
| @xterm/xterm 6.0.0 | `sha512-TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg==` |
| @xterm/addon-fit 0.11.0 | `sha512-jYcgT6xtVYhnhgxh3QgYDnnNMYTcf8ElbxxFzX0IZo+vabQqSPAjC3c1wJrKB5E19VwQei89QCiZZP86DCPF7g==` |

## Tests and outputs

- [Server boundaries and lifecycle](../internal/gateway/native_test.go) · [ConPTY tests](../internal/codingtools/native_windows_test.go) · [Optional installed CLI diagnostic](../internal/codingtools/installed_windows_test.go)
- [Browser harness](../tests/e2e/native_windows_test.go) · [Isolated executable fixture](../tests/e2e/testdata/native/main.go) · [Browser interactions](../tests/e2e/native.cjs)
- [Auto](screenshots/native-auto.png) · [Route](screenshots/native-route.png) · [Team](screenshots/native-team.png) · [Confirmation](screenshots/native-confirm.png) · [Embedded session](screenshots/native-live.png) · [Mobile](screenshots/native-mobile.png) · [Mobile session](screenshots/native-live-mobile.png)
- [Package assets](../cmd/llmr-release/release.go) · [Windows](../bin/llmr.exe) · [Linux](../bin/llmr-linux-amd64) · [macOS](../bin/llmr-macos-arm64)
- [Quick start](../README.md) · [Projects](projects.md) · [Account setup](pairing.md) · [Groups](teams.md)
