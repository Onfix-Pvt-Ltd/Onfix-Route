# Coding with multiple models

For a text discussion with Claude and Codex using your existing subscriptions, open [Group chat](group-chat.md). For a task that needs to inspect or change project files, use the editor workflows below.

[Set up a group](screenshots/team-setup.png) · [Auto](screenshots/team-auto.png) · [Review a task](screenshots/team-review.png) · [Read a critique](screenshots/team-detail.png) · [Mobile](screenshots/team-mobile.png) · [Validation](phase16-validation.md)

## Start with a project

For Claude and ChatGPT logins on Windows, choose **Subscriptions** in the Auto or Team setup dialog. Follow the [in-editor guide](subscriptions.md). You can also select **Projects → Claude + Codex → Open Team in editor**. The rest of this page covers API and local model groups.

Open **Start LLMR Projects.cmd** on Windows or run `llmr start -projects`. Choose a trusted folder or clone a repository, then select **Open editor**. On a small screen, open **Assistant**.

| Routing | Use it for | Calls per task |
|---|---|---|
| Manual | A conversation with one model you choose | 1 |
| Auto | A series of tasks where the most suitable specialist changes | 1 |
| Team | A change that benefits from independent review of a draft | 3–5 |

**Routing** chooses the participants. **Ask**, **Plan** and **Agent** choose the kind of answer. Only Agent can offer edits or commands. Every change and command still needs your approval.

## Set up a SmartServe group

1. Choose **Auto** or **Team** under Routing. Name the group, for example *Reservations*. Check up to four distinct API or local models. Auto can use one member. Add at least two for switching or collaboration.
2. Assign specialties. Use **UI** for forms and layout, **Performance** for slow queries, **Tests** for coverage, **Architecture** for structure, **Review** for audits or **General** for a broad fallback.
3. Set a time limit for the entire task. Optionally enter a per-task API budget. Choose **Create group**. Creating a group and previewing a task make no model calls.
4. Select a file in Explorer. Check **Attach** to share its current contents, including unsaved changes. Use **Include group history** to decide whether to share earlier exchanges.
5. Enter a request and choose **Review task**. Read the routing reason, number of calls, estimate and destinations. Expand **Show shared content** to inspect the outgoing request, selected history and file. Cancel to change the request, or choose **Start task**.
6. Inspect the activity list and expand drafts or reviews. In Agent mode, choose **Review edit** to inspect the final diff. Use **Review command** separately and check what the command can do before running it.

Try these tasks in order with a UI specialist, a performance specialist and a test specialist.

| Routing | Request | Expected behavior if the specialists are available |
|---|---|---|
| Auto · Ask | “Improve the UI for table capacity.” | The UI member answers. |
| Auto · Plan | “Optimize the ranking of available tables.” | The performance member gets the next turn and can use the previous exchange. |
| Team · Agent | “Optimize capacity checks and allow exact-fit bookings. Suggest a test.” | The performance member drafts. The UI and test members review. The performance member returns one revised answer. |

![Example team running on three local test connections](screenshots/team.png)

## How routing works

LLMR classifies each request locally using English phrases. A relative filename helps when the request contains no strong cue. The chosen specialty is a preference supplied by you. Model names and prices do not prove coding ability. For mixed tasks, split the request into distinct steps or switch to Manual to choose the exact model.

A group stays tied to the selected model IDs and connection revisions. LLMR checks availability, provider policy, observed quotas and configured spending limits. Auto can skip unavailable members. Team requires everyone, with two calls available for the lead. The router compares specialty fit, readiness, estimated cost for the assignment, observed response time, favorite status and group order, in that order. It can use verified endpoints and eligible catalog entries. An untested connection may fail. Check replies in **Chat → Providers** if you are unsure.

In Team, independent reviewers see the same draft and can run concurrently. Connections assigned to the same GPU group review in sequence. The lead receives the reviews in group order and produces one final response. If a required call fails, LLMR stops the task. It never silently switches to a different paid model or retries an ambiguous call. The global gateway pin, external tools and other groups stay independent.

## Privacy, cost and limits

- **Accounts.** Connect eligible models through [Chat → Providers](workspace.md) or verify saved endpoints in Models. OpenAI, Gemini and Anthropic API connections are separate from subscription sign-ins. The ChatGPT plan and the simulated demo remain in Manual. Claude Code and Codex logins stay in their [own tools](projects.md). LLMR does not copy their tokens into groups.
- **Local processing.** For a local workflow, enable **Local only** and select local runtimes you trust. A loopback server can itself use a network service. Verify its configuration. Local only governs inference through LLMR. A command you approve has your operating system permissions and can contact the network.
- **Shared context.** Each request includes the mode, specialty, shell type, instructions and your message. Attach adds one relative path and its text. By default up to three successful question and final-answer pairs from this group accompany the request. For prior proposals, a short status can indicate applied, rejected or completed. The status is historical and does not prove that files still match. Uncheck history for a single task. It resets on after success. Earlier text can quote code. The app never automatically adds an entire project, past attachment payloads, manual chats or terminal logs. Inspect for sensitive data. Common credential patterns are screened, but detection is incomplete.
- **Lifetime.** Use the plus button beside Group to create another conversation. Switching groups or returning to Projects preserves each draft in the current tab. New membership needs a new group. Clear a group's conversation with the header control. Reloading, forgetting the project or signing out clears the affected group state. Approved files and ordinary gateway usage records remain. Save your work before closing.
- **Limits.** The task time limit is 15–300 seconds, initially 120. Each model call also observes its own timeout. User prompts can be up to 8 KiB and attachments up to 32 KiB. The composed request must fit 64 KiB. Team reserves space for reviews and may shorten long intermediate replies with a visible omission marker. Split larger tasks. Only one model proposal for one file and one optional command can reach review per task.
- **Money.** The API budget is per task in USD. Blank leaves the extra cap off. Entering any amount, including zero, excludes unknown-cost assignments. Unpriced local connections count as zero API spend. Configured rates and per-request limits still apply. The estimate reserves input by bytes and maximum output at configured rates. Later calls reserve room for unknown peer replies, so their estimates can be substantially higher than actual use. Provider charges, proxies, local hardware costs and incorrect configured prices can differ from an estimate. Check your provider's own usage limits.
- **Stopping.** Review approvals expire after five minutes. **Stop** or leaving the editor cancels the remaining run. A provider may already have charged for a started call. Stopping does not undo a previously approved edit or terminal command. The [editor guide](editor.md) covers stale-file recovery and reverting a save.
