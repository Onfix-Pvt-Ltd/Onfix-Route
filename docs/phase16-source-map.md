# Phase 16 source map

[User guide](teams.md) · [Test report](phase16-validation.md) · [Editor foundations](phase15-source-map.md)

## Request path

1. [Dashboard markup](../ui/index.html), [Studio Chat](../ui/studio-chat.js), [group controls and history](../ui/studio-team.js) and [styles](../ui/studio-team.css) hold separate Manual and group state for each open project. Only the explicitly selected file and visible history enter a proposal.
2. The [browser protocol](../ui/studio-collab.js) asks for a local preview. The [planner](../internal/gateway/coding_plan.go) checks model identities, provider policy and spending constraints. [Lead selection](../internal/collab/route.go) explains its choice. [Context assembly](../internal/collab/context.go) constructs bounded instructions and data.
3. [Studio handlers](../internal/gateway/studio.go) store the reviewed operation for one use. The [task runner](../internal/gateway/coding_run.go) resolves each connection again and uses the [shared Chat execution path](../internal/gateway/workspace_chat.go) for every billed call. Reviewers work independently on the same frozen draft.
4. The browser requires an ordered, complete stream. The [proposal decoder](../ui/studio-actions.js) offers final Agent actions to the existing [editor review workflow](../ui/studio.js). Neither a teammate nor the lead has a direct file write or command execution tool.

The [launcher](../internal/command/start.go) checks [server capabilities](../internal/gateway/projects.go) before reusing a running dashboard. The [packager](../cmd/llmr-release/release.go) includes guides and [screenshots](screenshots/) in the [development archives](../bin/phase16-dev/).

## Checks

- [Task classification and ranking](../internal/collab/route_test.go) · [Prompt and transfer boundaries](../internal/collab/context_test.go)
- [Planning and budgets](../internal/gateway/coding_plan_test.go) · [Mixed provider protocols, reviewers and cancellation](../internal/gateway/coding_run_test.go)
- [Temporary local providers](../tests/e2e/team_test.go) · [Desktop and mobile browser workflow](../tests/e2e/team.cjs) · [Stream validation](../tests/e2e/team-protocol.cjs)
