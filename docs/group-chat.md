# Group chat with your subscriptions

[Desktop](screenshots/groups-desktop.png) · [Mobile](screenshots/groups-mobile.png) · [Setup](screenshots/groups-setup.png) · [Offline validation](phase18-validation.md)

Open **Start LLMR Group Chat.cmd** on Windows or run `llmr start -groups`. You can also choose **Group chat** in the sidebar. Each group has its own name, roles, history and draft. Claude Code and Codex run in the background. You never have to copy a reply between them.

## Try a discussion

1. Check that **Codex · ChatGPT** and **Claude Code** both show **Signed in**. If needed, open **Projects → Coding tools**, complete the official sign-in for each, return and choose **Refresh**. Signing into Chat alone does not sign into the Codex CLI.
2. If **Local only** is on, the gateway blocks these hosted conversations. **Review Local only** opens the gateway-wide policy dialog. Allow hosted routes only if you want to share text with these services. No group is allowed to change that setting automatically.
3. Choose **New group**. Try the name *SmartServe*, **Discuss** mode, Codex first. For roles, try *Software architect* and *Critical reviewer*. These roles guide each reply. They do not grant access to a project.
4. Check the turn order. Enter a question such as “How can SmartServe prevent double bookings without slowing down checkout?” Press **Send**. Use **Shift+Enter** for new lines.
5. Watch the proposal, critique and final recommendation appear as each turn finishes. To ask only Claude a follow-up, type `@claude How would you test that?`. Send another question without a mention to get both participants again.

| Mode | Replies | Who sees what |
|---|---:|---|
| Quick | 2 | One proposes, the other responds to the proposal. |
| Discuss | 3 | The lead proposes, the other critiques, the lead revises. |
| Independent | 3 | Both answer the same question separately. Neither sees the other’s initial answer until the lead receives both to synthesize. |
| Debate | 5 | Opening, critique, rebuttal, check and conclusion. |
| Direct mention | 1 | Begin with `@claude`, `@codex` or `@chatgpt`. The last two address Codex. |

**A direct reply stays in shared history.** The other participant can see it on a later group turn. Use `@both` or no leading mention to follow the group’s current mode. Only your leading mention changes the speaking order. Instructions embedded in a model reply cannot trigger more turns.

## Control usage and sharing

- **Billing.** Group chat uses the installed CLI sign-ins. It checks both accounts before each reply, strips API keys and provider overrides from the child environment, and blocks unsupported account settings. It never routes a failed turn through LLMR’s API connections or purchases credits. The provider selects the model available under its CLI login.
- **Provider limits.** Subscription usage may consume paid balances according to your account. LLMR cannot read your remaining allowance or guarantee that a provider will never bill for extra usage. Check [ChatGPT plan usage](https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan) and [Claude usage credits](https://support.claude.com/en/articles/12429409-manage-usage-credits-for-paid-claude-plans). Disable paid extra usage and automatic purchases where available if you only want the included allowance. Avoid sharing confidential content.
- **Stop.** One discussion runs at a time per signed-in session, with a ten-minute limit per send. **Stop** cancels the current process and prevents further turns. Completed replies stay visible. Navigating to another group preserves the active exchange. Closing the sending tab, signing out or enabling Local only stops the run. Already delivered prompts can count toward usage.
- **Privacy.** LLMR stores conversations in memory for the current dashboard session, up to eight hours. Reloading in the same session restores completed messages. Drafts stay in the current tab and disappear on reload. Delete a group to clear its messages, or sign out to clear them all. A restart clears all groups. Provider retention rules still apply.
- **Context.** Keep up to ten groups and 60 messages per group. Each request can contain 4,000 characters and each model response up to 8,000. The current exchange travels with recent whole exchanges that fit within a 16,000-character serialized history budget. Omitted messages stay visible in the transcript. Paste essential details again when needed.
- **Project work.** Group chat uses an empty folder with tool access restricted. Select **Use as task** on a message to draft a [Native agents](native-agents.md) task. Only that message is copied. Choose a project, edit the draft and review access before starting. For an automatic edit and review loop, see [Editor → Subscriptions](subscriptions.md). For other providers use [API or local model groups](teams.md) or [App handoff](source-control.md#use-an-app-you-already-connected).

## If a participant stops

If **API key blocked** appears, return to the official CLI account flow in Projects and switch to the subscription login. See [Claude’s account guide](https://support.claude.com/en/articles/11145838-use-claude-code-with-your-pro-max-or-ultra-plan). An unsupported CLI option needs a current installation. If a plan reaches a limit, wait for it to reset. On a disconnect, refresh and read the last completed reply before sending a fresh question. LLMR never automatically repeats an interrupted request.
