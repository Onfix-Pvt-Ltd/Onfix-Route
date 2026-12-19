# Code in a project

[Projects and sign-in](projects.md) · [Review edits](screenshots/editor-review.png) · [Review commands](screenshots/editor-command.png) · [Terminal](screenshots/editor-terminal.png) · [Mobile editor](screenshots/editor-mobile.png) · [Mobile assistant](screenshots/editor-assistant-mobile.png)

## Try one change

1. Open **Start LLMR Projects.cmd** on Windows or run `llmr start -projects`. Open a trusted folder, create one or clone a GitHub repository. Choose **Open editor**. If a previous version is running, save your work, stop its terminal with Ctrl+C and launch again.
2. In **Explorer**, pick a file. You can edit, create a file in an existing folder and run local commands without connecting a model.
3. For AI assistance, pick a model under **LLMR Chat**. Check the destination beneath it. If only the demo appears, open **Chat → Providers** to connect or discover a model. The demo simulates conversation and cannot generate actionable proposals.
4. Choose **Agent**, check **Attach** for the open file and describe one small task. For example, “Allow a party to book a table with exactly enough seats. Suggest a command to run the existing tests in tests/availability.test.cjs.”
5. Choose **Review edit**, check the path and every changed line, then **Apply changes** or **Reject**. If a command was suggested, **Review command** separately. Check the shell, working directory, command and any project scripts it invokes before choosing **Run command**.
6. See the exit code and output in **Terminal**. The model receives no automatic follow-up. To ask about a failure, share a redacted excerpt yourself.

![Local fixture showing a proposed edit in the SmartServe example](screenshots/editor.png)

## See what changed

To compare saved files with Git, open [Source Control](source-control.md) with **Ctrl+Shift+G**. It shows the working tree, staging area and recent commits. The **Changes** view below also works in folders without a repository.

Select **Changes** beside **Editor**. After an automatic subscription run you can also choose **View changes** directly from its result.

| Compare | What you see |
|---|---|
| Latest task | The net change to saved files between the start and end of the latest in-editor subscription run, including a stopped run. This includes changes from other programs or checks during that time. |
| Since first open | Saved edits since the first editor snapshot in this dashboard session. Use this for manual edits, approved model proposals and commands. |
| Against another folder | Differences between an original copy and this project. Open the original once in Projects, return to your working project, then select the original as the reference. |

Choose a file marked **A** (added), **M** (modified) or **D** (deleted). Read **Unified** for inline additions and removals or **Split** on wider screens to compare before and after side by side. The arrows jump between changes. In a clean editor tab, select a colored marker beside a line number to jump to its diff. Green indicates additions, blue marks replacements and red marks deleted lines. Markers disappear when your draft differs from the saved version.

The comparison is read-only and works for GitHub clones, repositories with no commits and ordinary folders. LLMR compares files on disk independently of Git staging and history. A rename appears as a deletion and an addition. Earlier work needs an original copy if no snapshot exists.

LLMR scans eligible text files locally when the editor opens, when it refreshes saved files and around subscription runs. Comparisons send no file content to a model and never stage, commit or push. The gateway keeps snapshots in memory for up to six dashboard/project pairs. Starting another subscription task replaces the previous task comparison. Snapshots can expire after one hour of inactivity, on sign-out, when forgetting the project or on restart. Keep Git history or backups for long-term recovery.

Each snapshot covers up to 2,048 text files, 8 MiB of text, 8,192 directory entries and 20 directory levels with a three-second scan budget. The editor’s 256 KiB limit per file and its hidden-file, credential and link exclusions apply. A partial comparison flags skipped or unreadable files. Very large diffs can be unavailable. Unsaved drafts stay in the tab.

[Line markers](screenshots/changes-editor.png) · [Unified](screenshots/changes-desktop.png) · [Split](screenshots/changes-split.png) · [Mobile](screenshots/changes-mobile.png)

## Pick a mode and a model

| Mode | What you get |
|---|---|
| Ask | An explanation of the question and any shared code. |
| Plan | An implementation plan with risks and suggested tests. |
| Agent | A proposal for one file, one shell command or both. Some models may reply with text only. |

**Routing** chooses who answers. Manual uses your chosen model. For Claude and ChatGPT accounts choose Auto or Team, then [Subscriptions → Work until reviewed](subscriptions.md). This allows the native tools to alternate edits and reviews on disk. Save any open drafts first.

[Auto and Team](teams.md) also work with a named group of local or API connections. Auto chooses one member for each task. Team has the lead draft a solution, the other members review it, then the lead revise it. Only the final response in Agent mode can offer actions.

If a suggestion doesn't parse, needs a missing file or contains an ambiguous replacement, ask for a smaller edit against the exact attachment. An unattached path may only be proposed as a new file. Commands can affect many files.

The model selector uses eligible [LLMR Chat connections](workspace.md) and respects **Local only**. Switching models keeps separate conversations and drafts per project and connection in this tab. The gateway's pinned route stays unchanged. Claude Code and Codex sign-ins belong to their independent tools. Launch them from [Projects](projects.md) to work directly in their terminals. The in-app assistant needs a model available in Chat.

**Manual** sends your request, the shell type, instructions for the mode and up to six recent pairs of messages on the same thread. Checking **Attach** adds the current file's project-relative path and text, including unsaved changes, for that turn. The check clears after sending. Earlier replies and prompts may quote code. Choose **New chat** for a fresh conversation. LLMR doesn't automatically attach other files, shell output or a repository index. Inspect sensitive text before sending. The credential checks are heuristics.

**Auto and Team** use a separate conversation per group. Review the [sharing rules and limits](teams.md) before using a hosted member. Attachments have a 32 KiB limit in these modes, compared with 48 KiB for Manual.

## Edit and recover

| Action | Shortcut or control |
|---|---|
| Open by relative path | Ctrl/Cmd+P in the workspace, or the Explorer search icon. Use `src/file.js`. |
| Find in the active file | Ctrl/Cmd+F in the editor, then Enter or Shift+Enter. Escape closes Find. |
| Review your draft | Ctrl/Cmd+S or **Review changes**. Applying the diff writes to disk. |
| Undo the last save to an existing file | **Review revert** while that tab is still open and clean. Review and apply the previous contents. |
| Send a message | Enter sends. Shift+Enter adds a line. |

A review expires after five minutes and can be applied once. If the file changed on disk, **Compare with disk** keeps your draft and shows how it differs from the newer version. Reject the comparison and merge any outside work into your draft before reviewing again. For a stale model suggestion, open the latest file and request a fresh edit. Clean tabs reload after editor commands and subscription sessions. Use Explorer refresh to check for outside edits.

**Back to projects** keeps drafts in the same dashboard tab. Save before reloading, closing, forgetting the project or signing out. Chats, unsaved edits, terminal output and the last-save revert are temporary. Files already saved stay on disk. Use version control for long-term recovery. LLMR does not automatically commit or push.

## Limits and permissions

- Explorer shows up to 100 visible entries from the first 512 per directory. Open by path can reach eligible files beyond this list. Dotfiles, common credential names, links and some generated folders are excluded. The editor works with UTF-8 text files up to 256 KiB. Large buffers use plain text. File attachments have a 48 KiB limit and the whole model request must fit the 64 KiB conversation limit.
- A diff collapses long unchanged regions. A missing final newline and invisible format characters are marked. Split very large changes into smaller reviews. The editor supports creating and updating files in existing folders.
- **Commands run as your operating system user.** They can read private data, change files outside the project and use the network, including when Chat is set to **Local only**. Run commands only in trusted projects. Inspect scripts and dependencies first. Reject anything you don't understand.
- Each command starts a fresh non-interactive PowerShell on Windows or `sh` on Linux and macOS at the project root. A restricted environment may affect tools that rely on profile settings. Saved files are visible to commands. Each run accepts up to 8 KiB of script, streams up to 128 KiB of combined output and times out after two minutes. **Cancel command** or leaving the editor requests termination. Cancellation cannot reverse work already done or guarantee that a deliberately detached process stops.
