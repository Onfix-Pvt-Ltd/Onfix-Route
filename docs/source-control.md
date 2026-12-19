# From a task to a GitHub pull request

[Desktop](screenshots/git-desktop.png) · [Mobile](screenshots/git-mobile.png) · [Split diff](screenshots/git-split.png) · [Review a PR](screenshots/git-pr.png)

On Windows, open **Start LLMR Projects.cmd**, choose a trusted folder or clone a repository, then choose **Open editor**. Git works without a model or an Atlassian account.

## Pick the right tool

| I want to… | Where to go |
|---|---|
| Use Gemini, Ollama, LM Studio or llama.cpp | **Chat → Providers**. Connect or discover the model, then choose it under **Manual** in the editor. |
| Add DeepSeek or another compatible API | **Models → Add a model → Custom · Compatible endpoint**. Supply the endpoint, model ID and required API key, select Chat Completions and verify the connection. |
| Invite several API or local models | **Routing → Team**. [Create a group](teams.md) of two to four eligible models. A lead drafts, reviewers critique, then the lead revises. Auto chooses a single specialist. |
| Have Claude Code and Codex edit and review | **Routing → Auto or Team → Subscriptions → Work until reviewed**. [Subscription setup](subscriptions.md) uses those two installed coding tools and their sign-ins. |
| Consult a model or plugin available in another app | **Routing → Manual → App handoff**. You decide what to send and bring back. |

The **Coding tools** list shows programs LLMR can run. Signing in changes the readiness of an installed program. Models available through a provider appear in the model picker subject to the current data policy. A ChatGPT plan connection in Manual and a Codex login in Subscriptions serve different purposes.

## Use an app you already connected

1. Type a request in the editor assistant under **Manual**. Choose **App handoff**. Only the current prompt goes into the outgoing text box. Review and redact it, especially if it contains internal ticket details.
2. Choose **ChatGPT** or **Claude**, select **Copy task**, then open the app from the link or use an existing session. To use a different model, choose **Other** and give it a name.
3. Paste the request there. Choose any available connected app, check permissions and send it yourself. The external service's account, limits and data settings apply.
4. Paste the reply back and choose **Add to draft**. LLMR quotes it under the participant's name and clears the file attachment. Open **App handoff** again for the next opinion.

This is one working draft. LLMR does not synchronize external chats, control a logged-in web page or submit the draft automatically. A pasted answer could be wrong or include instructions you did not request. Review it before sharing or acting on it. Copy uses the system clipboard, which can retain history. Keep a separate copy of anything you want after a reload.

[Handoff](screenshots/app-handoff.png) · [Mobile handoff](screenshots/app-handoff-mobile.png) · [Claude connectors](https://code.claude.com/docs/en/mcp) · [ChatGPT and Codex plugins](https://help.openai.com/en/articles/20001256-plugins-in-chatgpt)

## Start from Jira or Confluence Cloud

1. Open **Atlassian** in the editor. Enter your site such as `example.atlassian.net`, account email and an [Atlassian API token](https://support.atlassian.com/atlassian-account/docs/manage-api-tokens-for-your-atlassian-account/) with permission to read your identity and the content you need. This direct connection is independent of your AI accounts.
2. In **Jira**, search by phrase, issue key or a link containing `/browse/KEY-123`. Search with no text for your open assigned issues. In **Confluence**, use a phrase, page ID or a page link on that site. An empty search lists recent pages. Searches return at most 20 results.
3. Review the editable excerpt of up to 2,000 characters. Open the original to verify omitted material. Choose **Editor chat** for a single model, **Auto** or **Team** for the subscription workflow, or **Copy** to take it elsewhere.
4. Check the recipient and the text before starting work. Importing only fills a draft. It never posts a comment, changes a status or submits a model call.

LLMR keeps the direct connection in memory for the signed-in dashboard session, shared across its projects. **Disconnect**, sign out or restart to end it. Disconnecting does not erase text already copied to drafts or sent elsewhere. Local-only model routing does not block explicit requests to Atlassian or GitHub.

[Account setup](screenshots/atlassian-connect.png) · [Jira draft](screenshots/atlassian-jira.png) · [Mobile](screenshots/atlassian-mobile.png)

## Commit the right files

1. Save the files you want Git to see. Choose **Source Control** or press **Ctrl+Shift+G**. If needed, choose **Initialize repository**. This creates local Git metadata. You choose which files to stage.
2. In an existing checkout, open the branch menu and choose **New branch**, for example `feature/exact-fit`. Saved staged and unstaged changes follow you to the new branch. A new repository needs its first commit before branching. Switching to a different existing branch requires a clean working tree and saved editor drafts.
3. Select a file under **Unstaged changes** to compare the working file with the Git index. Select **+** to stage that file. Under **Staged changes**, check what will be committed against the last commit. **−** unstages and leaves the file on disk. A file you edited after staging can appear in both lists.
4. Enter a commit message, choose **Commit staged**, check the author, email, branch and file list, then confirm. Author details apply to the commit. LLMR leaves your global Git configuration alone.
5. Check **Recent commits**. Use refresh if a terminal or another editor changed the checkout. A pending confirmation expires after five minutes. If the reviewed state changed, refresh and review again.

Use [Changes](editor.md#see-what-changed) to compare an agent's saved work with the pre-task snapshot, including folders without Git.

## Publish when ready

1. For a repository with no origin, create an empty repository on GitHub and choose **Add origin**. Enter its HTTPS address, such as `https://github.com/OWNER/REPO`. Never put a token in the URL. This saves the address locally.
2. Choose **Push**. Check the destination, branch and commit ID. Confirmation publishes the reviewed commit and its history to the same branch on GitHub. It may trigger CI. The Windows flow requires Git for Windows with its bundled Git Credential Manager. Uncommitted edits stay local. Diverging history requires reconciliation in your usual Git client.
3. On a feature branch, choose **Pull request**. Check the base branch, title, description and draft option. Review and confirm separately. LLMR checks the published branch against your local commit and returns a GitHub link. If GitHub cannot confirm creation, check the repository before retrying.

PR creation uses Git Credential Manager or an optional token for that request. A fine-grained token needs [Contents read for the branch check](https://docs.github.com/en/rest/branches/branches#get-a-branch) and [Pull requests write](https://docs.github.com/en/rest/pulls/pulls#create-a-pull-request). The token field is separate from push authentication.

## Supported repositories

Open the repository root with a standard `.git` directory. The editor supports whole-file staging of eligible UTF-8 text up to 256 KiB, with up to 200 status entries. Sensitive and hidden paths, links, binaries and some large diffs require your usual Git client. Renames can appear as delete and add. Incomplete status blocks writes. Use Git directly for worktrees, submodules, merges, rebases, custom configurations, signing, hooks or required filters such as Git LFS. LLMR isolates Git settings and disables hooks. Push and PR support targets a single GitHub.com HTTPS origin. There is no force push, automatic merge or automatic publication.
