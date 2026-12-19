# Auto and Team with subscriptions

For a three-step investigation or build with a choice of lead, optional handoff approvals and access to installed CLI integrations, see [Native agents](native-agents.md).

[Auto](screenshots/native-auto.png) · [Team](screenshots/native-team.png) · [Route preview](screenshots/native-route.png) · [Session example](screenshots/native-live.png) · [Mobile](screenshots/native-mobile.png) · [Verification](phase16.2-validation.md)

Use one LLMR editor window on Windows. Both modes use the installed coding tools and their own login flows. Choose between **Work until reviewed** and the interactive sessions below.

## Work until reviewed

[Setup](screenshots/loop-setup.png) · [Task review](screenshots/loop-confirm.png) · [Handoff timeline](screenshots/loop-live.png) · [Mobile](screenshots/loop-mobile.png) · [Verification](phase16.3-validation.md)

1. Open **Start LLMR Projects.cmd**, pick a trusted folder and choose **Open editor → Routing → Auto or Team → Subscriptions**. Save drafts you want the agents to see. Check your working tree so you can distinguish existing edits.
2. Turn on **Work until reviewed**. Auto picks the editor by specialty. Team lets you choose Claude Code or Codex. The other tool gets read-only review permissions. This option calls the two installed CLIs directly and needs no plugin.
3. Describe one outcome and how to recognize it. For example, “Fix the reservation picker so adjacent bookings are allowed and one-minute overlaps are blocked. Keep the existing public API and add regression tests.”
4. Choose one to four rounds. The default is three. For stronger verification, enter a trusted, local **PowerShell check** that exits nonzero on failure. For a project with Node’s test runner, try `node --test`. The check runs from the project root after each edit round, with a two-minute timeout. Use a command that can safely run repeatedly on changed files. Avoid deployments, package installation, paid services and commands containing secrets.
5. Choose **Review task**. Read the folder, assignment, check and limits. **Allow & start** sends the task and authorizes unattended file edits and command execution. There is no further insertion step. Keep the tab open. **Stop task** ends local work and leaves saved edits in place.

Each round starts with the same task and any outstanding review findings. The editor changes the saved project. LLMR runs the optional check and passes the result and exit code to the reviewer alongside the editor’s summary. The reviewer inspects the project. If changes are requested or the check fails, LLMR sends the findings back to the original editor. Roles stay fixed for the run. Only one tool works at a time. No prior chats or unsaved drafts are copied.

**Checks passed and review approved** requires both signals in the same round. **Review approved** means you omitted the check. Expand **View check output** on a failed check for a local diagnostic excerpt. LLMR does not send the log to either tool. The reviewer’s assessment can still be wrong. Inspect your diff before merging.

If either tool is blocked, changes account type, returns an unusable handoff or hits a usage limit, the task stops. The controller also stops after repeated identical feedback, the round limit or 30 minutes. Review saved work, then choose **Edit task** to refine the request and authorize another attempt. Reopening the project starts with the automatic option off.

## Interactive sessions

With the switch off, Auto starts one CLI and Team opens Claude Code with [OpenAI’s Codex plugin](https://github.com/openai/codex-plugin-cc). These sessions keep the native permission prompts and let you decide when to submit the task.

### Start in SmartServe

1. Open **Start LLMR Projects.cmd**. Select a trusted local folder and **Open editor**. Save changes you want the agents to see. If an older gateway is running, save your work and restart LLMR first.
2. Under **Routing**, select **Auto** or **Team**. Choose **Subscriptions** in the setup dialog or the assistant sidebar. You can skip creating an API or local group. For a shortcut, choose **Projects → Claude + Codex → Open Team in editor**.
3. Check that the expected Claude plan, ChatGPT, Node.js and OpenAI plugin are ready. Follow [account setup](pairing.md) if something is missing. Both modes check the same pair. The editor will stop if either account is unverified, an API-key login is detected or known billing overrides conflict.
4. Type the task and choose **Review task**. This sends the text to the local LLMR service for routing. LLMR retains the selected launch choice for up to five minutes. No task is submitted to a provider yet.
5. Review the selected tool, folder and sharing notice. To change the assignment, select **Edit task**. **Start session** checks the logins again, then opens the native interface in LLMR. Read any startup and trust prompts before proceeding.
6. At the tool’s task prompt, select **Insert task**, check the text and press **Enter** to send it. You can also type directly. Line breaks are flattened when the tool cannot safely accept a multiline paste. Never paste a task into an account or permission prompt.
7. Continue the conversation in the embedded session. **Expand** gives the session more room. Use **Ctrl+Shift+Space** to move between the session and the controls. The on-screen arrow, Esc and Enter buttons help with touch input.
8. Save any output you need before choosing **End session**. This stops the local process group and clears the display. Clean tabs reload. Open [Changes → Latest task](editor.md#see-what-changed) to review the saved edits. Unsaved drafts stay in the editor. Starting another task lets Auto choose again.

### Try the interactive modes

| Mode | Example | What to expect |
|---|---|---|
| Auto | Improve mobile spacing in the reservation form. | With Codex assigned UI, the local preview selects Codex. |
| Auto | Optimize the query for available tables. | With Claude Code assigned Performance, the preview selects Claude Code. |
| Team · Review code | Improve accessibility in the reservation form and have Codex check tab order. | Claude Code is asked to implement, request a read-only Codex critique and check the findings. |
| Team · Challenge plan | Propose a way to avoid double bookings. Ask Codex to challenge the transaction boundaries before any edits. | Claude Code is asked to share the plan with Codex and wait for your approval of the revision. |
| Team · Delegate | Claude handles the booking form. Ask me before delegating the validation tests to Codex. | Claude Code is asked to define a bounded assignment and verify the result. Codex can write files. |

Auto uses local text cues and specialties. The general role covers unmatched work, and an equal ranking goes to Claude Code. Switching is per reviewed task. Follow-ups inside an open session stay with that tool. The two programs manage separate histories. No unsaved editor buffer, previous chat or hidden conversation is automatically copied between them.

Team guides Claude Code through a fixed workflow. The plugin and Claude Code control the actual delegation. A connected session by itself does not establish that Codex has participated. Ask to see the returned findings. For manual checks inside Claude Code, use `/codex:setup`, `/codex:review` for Git changes or `/codex:rescue` followed by a scoped assignment. Request read-only analysis explicitly when edits are unwanted. The workflows guide the agents. Use operating-system restrictions for enforceable boundaries.

## Billing and control

The subscription choice has **no LLMR API fallback**. It does not use the editor’s separate [API or local groups](teams.md). LLMR strips inherited API and gateway overrides and checks the default accounts. The automatic workflow rechecks both logins before each model turn. The providers retain their own authentication. LLMR does not turn either subscription into a general-purpose API endpoint.

The automatic option uses the unmodified [Claude Code CLI with your Claude plan](https://support.claude.com/en/articles/15036540-use-the-claude-agent-sdk-with-your-claude-plan) and [Codex with ChatGPT sign-in](https://developers.openai.com/codex/auth/). A round can use two CLI turns, each potentially involving multiple model requests. Provider limits and policies apply. LLMR cannot inspect invoices, guarantee zero overages or control billing for third-party code that a project check runs.

Check [Claude usage credits](https://support.claude.com/en/articles/12429409-manage-usage-credits-for-paid-claude-plans) and [ChatGPT and Codex usage](https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan). To stay within included usage, disable optional paid usage and automatic purchases, check any existing credit balances and stop at your plan limit. The dashboard cannot verify or enforce provider billing, enterprise policy or later account changes.

Native tools can access saved files and run commands with your user permissions. They may send code to Anthropic or OpenAI. Claude can use installed plugins even during a solo session. The native tools handle approvals. Gateway Local only, per-task API limits and LLMR diff approvals govern separate LLMR workflows. Work only in trusted folders. Review the changes in source control before merging.

The terminal display and draft are temporary. The native programs may keep their own histories. Closing the active panel, disconnecting, signing out, forgetting the project or stopping LLMR ends the local session. Stopping cannot retract sent work or reverse completed changes. A separate window started with **Open pair terminal** remains independent. Linux and macOS users can follow the [manual setup guide](pairing.md).
