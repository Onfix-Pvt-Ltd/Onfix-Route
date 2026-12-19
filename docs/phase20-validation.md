# Phase 20 · Mixed Team chat

[Setup](screenshots/desktop-mixed-setup.png) · [Route review](screenshots/desktop-mixed-review.png) · [Completed test](screenshots/desktop-mixed.png) · [Reproduction steps](../desktop/README.md)

## What was verified

- The [gateway tests](../internal/gateway/mixed_test.go) cover 21 scenarios including a successful correction, early approval, an unexplained approval, a second rejection, a busy project, a changed branch, expired reviews, local-only enforcement, replaced connections, subscription changes, quota failure, sensitive text, restricted reads and the two-read limit. The hosted HTTP transport fails the test if reached.
- The Windows test drove the packaged WPF app. The text discussion and project-only build used automatic handoffs. The interactive build exercised the embedded terminal, native bridge, three manual handoffs and navigation to the changed file. A synthetic Codex produced a proposal. A simulated LM Studio endpoint checked for that proposal and requested a fixture file during the build. The simulated Claude process required the local finding before writing a new file. The returning Codex process checked the file and both earlier reports before approval.
- The standard, separate-profile and legacy Windows smoke tests also passed. The full Go suite and go vet passed. Seven additional embedded workspace tests passed for Native agents, Changes, Group chat, Projects, Studio, coding teams and Workspace.
- The Windows distribution was verified against the staged files, including the seven-page PDF. The installed gateway advertised mixed teams and reported both subscription logins ready. The live check queried status only.

## Limits of this evidence

All generation, file edits and handoffs used simulated participants in disposable projects. These checks establish routing, process isolation and data flow. They do not measure real model quality, subscription allowance or provider billing.

The orchestrator gives one participant a turn at a time. No concurrent writers or automatic Git worktrees are created. Reports can be shortened when the shared brief fills. A reviewer’s approval is a model judgment. Inspect the diff and run the project’s tests.

The mixed route accepts recognized subscription logins and unkeyed loopback inference. LLMR cannot verify where a loopback proxy forwards requests, enforce provider-side credit limits or control charges from user-approved third-party tools. Review [ChatGPT and Codex credits](https://help.openai.com/en/articles/12642688-chatgpt-rate-card-for-plus-pro-and-business) and [Claude usage credits](https://support.claude.com/en/articles/12429409-manage-usage-credits-for-paid-claude-plans) before a live task.
