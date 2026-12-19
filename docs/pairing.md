# Pair Claude Code with Codex

[Desktop](screenshots/pair.png) · [Phone](screenshots/pair-mobile.png) · [Setup](screenshots/pair-setup.png) · [Launch confirmation](screenshots/pair-confirm.png) · [Verification](phase16.1-validation.md)

Use **Projects → Claude + Codex** for one task in a trusted project. Claude Code leads the session. It can ask Codex for a second opinion or a specific piece of work through [OpenAI’s Codex plugin](https://github.com/openai/codex-plugin-cc). Both tools use their own accounts. No API keys, provider URLs or gateway routes are needed.

For automatic handoffs without the plugin, open **Projects → Open editor → Routing → Auto or Team → Subscriptions**. Turn on [Work until reviewed](subscriptions.md#work-until-reviewed) to review the assignment and start a bounded task. This option allows either tool to edit and uses the other as an independent reviewer. The instructions below cover interactive plugin sessions.

## Start an interactive session on Windows

1. Double-click **Start LLMR Projects.cmd**. If an older LLMR instance is running, save your work, close the old gateway with Ctrl+C and start the new one.
2. Choose **Open folder** for a local copy of your project, or **Clone from GitHub**. Save any editor drafts you want the assistants to see. They work on the files on disk.
3. Choose **Claude + Codex**. Confirm that **Session readiness** shows your Claude plan, ChatGPT, the OpenAI plugin and Node.js. If a sign-in is missing, use **Coding tools** to sign in with that account, then select **Refresh** in the pairing panel.
4. If the plugin is missing, choose **Install OpenAI plugin**. Review and confirm the user-wide install from `openai/codex-plugin-cc`. This affects future Claude Code sessions across projects. Installation and starting a session are separate actions.
5. Choose a workflow. Select **Open Team in editor** to [work inside LLMR](subscriptions.md). Leave **Work until reviewed** off for the interactive plugin session. For a separate window choose **Open pair terminal** and confirm the folder and sharing details. On first use, you can run `/codex:setup` inside Claude Code to check the plugin. In the interactive workflow you submit the task yourself.
6. Ask Claude to identify the actual Codex response, any remaining disagreements and the tests performed. Review file changes and run your project’s own checks. An open terminal alone confirms neither participation nor completion.

In the editor, **Auto** and **Team** let you choose **Subscriptions** or [local or API groups](teams.md). A ChatGPT sign-in in LLMR Chat is separate from a Codex CLI login.

## Pick the handoff

| Workflow | Requested collaboration | Example task to enter in the terminal |
|---|---|---|
| Review code | Claude implements, requests an independent read-only review from Codex and checks the findings. | Improve keyboard navigation in the SmartServe reservations dialog. Have Codex look for regressions in focus management and form submission. |
| Challenge plan | Claude sends a proposed approach to Codex for critique before making changes. Claude asks for approval of the revised plan. | Plan how to prevent two reservations for the last table. Ask Codex to challenge the transaction boundaries. Wait for my go-ahead before editing. |
| Delegate | Claude proposes a limited assignment, asks for permission, then checks the result. Codex can make edits when approved. | You own the booking form. Propose a separate Codex task for validation tests only. Agree on the interface with me first and avoid concurrent edits to the same files. |

LLMR supplies workflow instructions to Claude Code. Claude decides when to invoke the plugin’s `codex:codex-rescue` agent. Instructions guide behavior. Review permissions and results in the native tools. Codex’s rescue agent can write by default, so explicitly specify **read-only, no edits** for an investigation. For an enforceable read-only boundary use a restricted environment. For manual Git review, type `/codex:review` or `/codex:adversarial-review` in Claude Code. For a separate assignment use `/codex:rescue` followed by the scope. The plugin provides `/codex:status`, `/codex:result` and `/codex:cancel` for background work.

## Account and cost checks

LLMR requires a recognized Claude subscription login and ChatGPT authentication for Codex. It checks local settings for known provider or credential overrides, removes API credentials and gateway overrides from the launch environment, and checks both accounts again at confirmation. It never forwards a subscription token to a model endpoint. A failed check blocks the session. LLMR does not switch to an API model, collect a prompt, or create an inference receipt for this workflow.

Both services count actual work toward their respective plans. For included usage only, turn off [Claude usage credits](https://support.claude.com/en/articles/12429409-manage-usage-credits-for-paid-claude-plans) and check [ChatGPT and Codex usage](https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan), including any prepaid credits and automatic purchases. Stop at a limit. LLMR cannot see balances, enforce provider spending settings or guarantee an external tool will never incur charges. Managed account billing can differ.

Claude Code and Codex can read project files, run tools and send code to Anthropic and OpenAI. Only open a trusted project. Gateway **Local only**, budget limits, editor approvals and stop controls apply to LLMR requests. The separate terminal has its own permissions and stays open if you sign out of LLMR. Review native project trust and tool permission prompts. The paired launcher requests Claude’s user settings and default permission mode. System policies, installed extensions and later changes to local accounts and configuration remain outside LLMR’s control.

## Troubleshooting

- **Missing tool** — Install Claude Code, Codex and Node.js 18.18 or later. Reopen LLMR after changing PATH. On Windows the launcher can also find the Codex CLI bundled with the registered OpenAI Codex app.
- **API key or unknown account** — Check `claude auth status --text` and `codex login status`. Use `claude auth login` with your Claude subscription and `codex login` with ChatGPT. Check for a custom provider profile, API key helper or conflicting settings. Never paste credentials into LLMR Chat.
- **Settings need review** — Inspect your home and project `.claude/settings*.json`, `.codex/config.toml`, parent Codex configs, and any managed settings with your administrator. Linked, oversized, malformed or ambiguous files may prevent verification. A dedicated API profile can remain installed if it is inactive.
- **Plugin disabled or conflicting** — Use `/plugin` in Claude Code. Verify the source, user scope and enabled state of `codex@openai-codex`. Update Claude Code if it cannot list plugins. To undo setup, disable or uninstall the plugin in that menu. Remove the marketplace there if no longer needed.
- **Manual setup, macOS or Linux** — Check your logins, environment and cost settings yourself. In the project folder run `claude`. Enter the following commands individually as needed, then describe the workflow and your task. Manual launches do not receive LLMR’s environment filters or workflow instructions.

```text
/plugin marketplace add openai/codex-plugin-cc
/plugin install codex@openai-codex
/reload-plugins
/codex:setup
```
