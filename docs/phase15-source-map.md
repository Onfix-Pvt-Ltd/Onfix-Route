# Phase 15 source map

[User guide](editor.md) · [Validation](phase15-validation.md) · [Start on Windows](../Start%20LLMR%20Projects.cmd)

## Dashboard

[Markup](../ui/index.html) · [App lifecycle](../ui/app.js) · [Projects](../ui/projects.js) · [Workspace layout](../ui/studio.css) · [Workspace state and reviews](../ui/studio.js) · [Assistant](../ui/studio-chat.js) · [Chat and terminal protocols](../ui/studio-actions.js) · [Syntax highlighting and Find](../ui/studio-source.js) · [Code styles](../ui/studio-source.css)

The editor holds a tab-local workspace per project. The assistant keeps separate threads by model and connection revision. A suggestion returns to the same review path used for human edits or terminal input. The assistant has no direct execution API.

## Local gateway

[Shortcut compatibility](../internal/command/start.go) · [Server and sessions](../internal/gateway/server.go) · [Project lifecycle](../internal/gateway/projects.go) · [Review and execution handlers](../internal/gateway/studio.go) · [Diff rendering](../internal/gateway/studio_diff.go)

Preview stores a five-minute, single-use action on the gateway. The apply and run endpoints take only the project ID and review token. A save checks the parent directory identity and file revision again. Commands and saves are mutually exclusive within the registered project.

## File and process handling

- [Files](../internal/projects/editor.go) · [Windows](../internal/projects/editor_windows.go) · [Unix](../internal/projects/editor_unix.go) · [Linux ACLs](../internal/projects/editor_acl_linux.go) · [Other Unix platforms](../internal/projects/editor_acl_other.go)
- [Command lifecycle](../internal/terminal/run.go) · [Output decoding](../internal/terminal/output.go) · [Windows shell and job](../internal/terminal/shell_windows.go) · [Unix shell and process group](../internal/terminal/shell_unix.go)

The path restrictions apply to editor operations. A shell runs with the user's privileges. Atomic replacement has a small race window with unrelated writers after the last revision check. Extended metadata such as alternate streams and custom macOS ACLs may be lost on replacement. Use ordinary source files and version control.

## Tests and delivery

- [Project API](../internal/gateway/projects_test.go) · [Studio API](../internal/gateway/studio_test.go) · [Files](../internal/projects/editor_test.go) · [Windows junctions](../internal/projects/editor_windows_test.go) · [Terminal](../internal/terminal/run_test.go)
- [Browser fixture](../tests/e2e/studio_test.go) · [Browser flow](../tests/e2e/studio.cjs) · [Offline protocol checks](../tests/e2e/studio-actions.cjs)
- [Packaging](../cmd/llmr-release/release.go) · [Release guide](releases.md) · [Screenshots](screenshots/) · [Development archives](../bin/phase15-dev/)
