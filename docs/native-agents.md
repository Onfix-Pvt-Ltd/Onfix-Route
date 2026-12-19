# Native agents

[Desktop](screenshots/agents-desktop.png) · [Phone layout](screenshots/agents-mobile.png) · [Review](screenshots/agents-review.png) · [Paused handoff](screenshots/agents-paused.png) · [Test coverage](phase19-validation.md)

Give Codex and Claude Code one task in a local project. The lead starts and finishes. Its partner takes the middle turn. You can watch the handoffs, open any summary and inspect saved changes in the editor.

## Start with a decision

1. Open **Start LLMR Native Agents.cmd** on Windows or choose **Native agents** in the sidebar. The command line shortcut is `llmr start -agents`.
2. Check the two account badges. If needed, open **Projects → Coding tools**, sign in to Codex with ChatGPT and Claude Code with your Claude subscription, then refresh. No additional model URL, API key or pairing plugin is required.
3. Select an existing project or **Open a folder**. For GitHub, clone the repository under **Projects** first. Save drafts and check the folder, branch and any existing edits. Use a trusted project you can share with both providers.
4. Choose **Decide** and a lead. Leave **Use connected tools** off. For the first task, turn on **Pause before each handoff** so you can inspect the outgoing summaries.
5. Enter one specific task, up to 2,000 characters. For example, “Read the reservation handler and its tests. Can simultaneous requests book the last table twice? Identify the affected code, give a counterexample and recommend the smallest fix. Leave the files unchanged.”
6. Select **Review task**. Check the project, task, order and access. **Start task** launches the first turn. If **Local only** is on, hosted access must be enabled before either subscription can receive the task.
7. At a pause, choose **Continue** to share the task and summaries with the next participant, or **Stop** to end the run. Open **Summary** under each step for its report. Copy anything you want to keep before editing, starting another task, signing out or reloading.

You can start from **Projects** too. In [Group chat](group-chat.md), choose **Use as task** on a single message. LLMR opens an editable draft with that message alone. You still review and start the task yourself.

## Pick the workflow and access

| Workflow | Lead | Partner | Lead returns |
| --- | --- | --- | --- |
| Decide | Investigate the saved project and propose a solution | Challenge the proposal and identify a risk | Explain the decision and which feedback mattered |
| Build | Plan the change and acceptance criteria | Implement the plan and report checks | Inspect saved changes and report any gaps |

Choose the lead based on who should make the final judgment. For instance, choose **Claude Code** as lead in Build if you want **Codex** to implement a UI change and Claude to review it. Use **View changes** to inspect the diff. No automatic commit or pull request follows. For repeated rounds of edits until a reviewer approves, use [Editor → Subscriptions → Work until reviewed](subscriptions.md).

**Project only** is the default. In Decide, all three turns request read-only access. Build grants write access to the implementation turn only. Codex uses its local command sandbox. Claude Code gets a limited set of file tools. External integrations are disabled. Saved files can be read and sent to the model. Remove private material first. A local folder does not make inference local.

**Use connected tools** runs each installed CLI interactively inside LLMR. Use it when an agent needs an integration available to that CLI. Your CLI configuration, trust decisions and permission prompts govern commands, writing and access to connected services in every turn, including Decide. Inspect each request. LLMR never presses approval keys on your behalf. Native sessions can keep their own history. Desktop-only plugins, conversations and open browser tabs are not imported. Both tools must be available as native executables on the Windows search path.

## What goes to the next agent

Each turn gets the task, its role and the earlier summaries, each limited to 2,000 characters. Both agents can inspect the same saved project. LLMR does not automatically forward terminal output, internal reasoning, chat history or an integration's raw response. An agent can still include sensitive details in its summary. The text checks catch common credential patterns, not every sensitive detail. Enable pauses for sensitive work. A handoff pause controls the next turn. It cannot undo work or sharing in the current turn.

In connected mode the native tool calls `get_task` and then `submit_result` on a temporary local MCP server called `llmr_turn`. Allow these calls if the CLI asks and the assignment is correct. The agent can report a blocker. **Three reports received** confirms delivery. Read the verdict and verify tests before relying on it.

## Usage and recovery

- This workflow uses the installed subscription logins. LLMR does not route it to its configured API models, buy credits or retry through another provider. Signed-in badges indicate account type, without measuring remaining usage. Check [ChatGPT plan usage](https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan) and [Claude usage credits](https://support.claude.com/en/articles/12429409-manage-usage-credits-for-paid-claude-plans) before starting. Disable paid usage if required. Third-party integrations have their own billing. LLMR cannot enforce a provider-side spending limit.
- Keep the page open. A review expires after five minutes. Runs have a 30-minute limit including pauses. Stay on the reviewed branch. Changing the project, signing out, revoking hosted access or disconnecting can end the run.
- **Stop** closes the current session and prevents further handoffs. Saved edits remain. Review **Changes** and the last completed summary before trying again. A fresh run can consume allowance again.
- If a prompt is waiting, use **Focus** in the embedded terminal. Press **Ctrl + Shift + Space** to move focus back out. If a CLI cannot start the handoff server, check that it can launch the installed LLMR executable directly and that no saved Codex MCP server uses the reserved name.
- If a repository defines Codex MCP servers, LLMR can block project-only execution. Inspect those settings before enabling connected access. For a quota limit, wait for the provider to reset and then refresh account status.

## If Codex stops before a handoff

Open **Diagnostic details** below the error and choose **Copy details**. This gives you the failed turn, role, sandbox, reason, event position and sanitized tool and namespace names. LLMR omits command lines, file contents and tool arguments. The details clear when you leave the result for another task or reload. A rejected event records what the CLI reported. It does not establish that an operation ran.

For models that use Code Mode, Codex starts its local host automatically. Its `exec` and `wait` events can surround local commands. The project sandbox and integration restrictions still apply. Keep **Use connected tools** off for a local investigation. If the host is missing, check your Codex installation. For an unrecognized tool, keep the diagnostic details for a compatibility check.

[Desktop example](screenshots/agents-diagnostic.png) · [Mobile example](screenshots/agents-diagnostic-mobile.png)
