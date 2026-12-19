# LLMR Desktop for Windows

Open the LLMR Desktop shortcut. Team chat opens in a native Windows window. Workspace keeps your existing Chat, projects, editor and integrations inside the app. Press F1 for this guide, Ctrl+1 for Team chat or Ctrl+2 for Workspace.

## 1. Combine Codex, Claude Code and local models

In Team chat, select + Codex + Claude Code. Sign in through Workspace → Projects → Coding tools if either check fails. Use ChatGPT for Codex and a Claude plan for Claude Code. The ChatGPT account in Workspace → Chat is separate.

Choose a lead and specialties. Start with Discuss for a question or screenshot without project tools. Choose Use team → Add local models, then discover and select up to four local specialists. On Team, the lead proposes a solution, local models contribute in order, the partner challenges it and the lead decides. Auto sends to a single specialist chosen by task and role.

Try “How can SmartServe prevent double bookings? Check the risks and agree on one approach.” Choose Review task. Check who receives the task, then Start team. Read each report and select Continue handoff or Stop. Turn off Pause in Edit subscription team for automatic handoffs. Reports may be shortened. Aim for a short task of up to 2,000 characters. The mixed task, attachment text and history together must fit 48 KiB including formatting.

This team blocks API-key routes and paid API fallback. Both CLI logins use plan allowances. Verify available allowance and disable extra usage or automatic credit purchases in your accounts first. LLMR cannot see or cap paid credits, third-party tool charges or local proxies. Turning off Local only affects the entire gateway. You can turn it back on in Workspace.

## Attach screenshots, documents and project files

In Team chat, paste a screenshot with Ctrl+V or drag files into the conversation. Attach opens the multi-file picker. Drop a folder to choose individual files. Pasting a full local file path asks whether to attach the contents or paste the path as text. Pasting as text shares the path if you send the message.

Type @ and part of a file name or select Project file. Pick a saved project, then select a result or press Enter. This attaches a copy of the saved text. Reattach after editing. A typed path alone does not load a file. Search checks up to 60 folders and 2,000 names. Use Attach if the result is missing.

Select a file chip to preview it. Use × to remove it. Open an image preview and choose Save description to provide text for participants who cannot see the image. The app sends visible text extracted from PDFs and Word .docx files. For diagrams, scans, tables or page layout, paste a screenshot of the relevant pages. Always review the extracted text.

Review task checks image support where local servers report it. Confirm which participants should receive pixels. For unknown models, check image support first. Text-only participants get your descriptions. Reports and final answers may also describe the images. Auto sends to the selected specialist only. No task is sent until you approve the final review.

Attach up to eight items including four images. Text and descriptions have a combined 32 KiB limit. Images are normalized to PNG with a maximum long edge of 2,048 pixels and 6 MiB total. Source images and documents can each be up to 12 MiB. Codex may need temporary PNG files during its turn. Remove sensitive details before attaching, especially in screenshots.

## 2. Add local models

Start Ollama, LM Studio or llama.cpp with a text model available. For LM Studio, enable its local server. Open Team chat → Add models and choose Discover Ollama, Discover LM Studio or Discover llama.cpp. Discovery requests the model list. It does not install weights or run a prompt.

LLMR checks the default loopback ports 11434, 1234 and 8080 respectively. For a custom port or another compatible runtime, open Workspace → Models → Add model and verify the endpoint. If only one model is available, try Auto first. Load a second distinct model to use Team.

For local work, keep Local only enabled in the workspace and check that every destination in Review task is local. Verify your runtime actually runs inference on this computer. A local proxy can still forward data elsewhere.

## 3. Use a local or API team without the pair

Check two to four different models and select Use models. Assign a specialty under each name. Try a local coding model for Performance, a second local model for Tests and a third model for Review. If you connect Gemini or another API through Manage providers, hosted API charges can apply.

Choose Team for one draft, an independent review from each other participant and a revision by the lead. Three models make four calls. Auto picks one specialist per turn. The prompt and specialty influence the choice. Read the reason and destinations before approving.

Try asking “How can SmartServe prevent two guests from reserving the last table at the same time? Give the smallest safe fix, one counterexample and a test.” Attach files or paste an image, then check every preview. Keep keys and customer data out.

Press Ctrl+Enter or Review task. Inspect the exact message, attachment, prior turns, model order and estimate. Back sends nothing. Start task sends the reviewed request. Expand each step to compare the draft and critiques. Stop cancels remaining work. Started calls can still count toward usage.

## 4. Continue or switch specialists

Select Share recent turns if you want to send up to three previous questions and final answers to this turn’s participants. Previous attachments and raw reviews are excluded, although answers may quote them. Changing membership turns sharing off. Review again before sending.

Choose + New for a separate conversation with the same roster. Project and tool grants reset. Switch conversations using the list on the left. Copy answers you need before closing the app. Team chats live in memory. Mixed tasks stop after 30 minutes including pauses. For teams without the subscription pair, Task limits allows up to 300 seconds and an optional USD cap that rejects unknown prices.

## 5. Make real project changes

Open a trusted folder or clone a repository in Workspace → Projects. Save pending changes before starting. In Team chat → Edit subscription team, select Investigate to examine the project or Build & review to edit it. Select the folder, check its path and branch at review, and keep interactive tools off for project-only access.

For Build & review the lead plans, local specialists advise, the partner edits, then the lead reviews the saved work. Choose Codex as lead for Claude to edit, or Claude Code as lead for Codex to edit. Enable one correction round to let the editor respond to a revision request. A blocked or inconclusive review stops the run. View changes opens the project diff. Check the files and run your own tests before committing. Stop leaves saved edits on disk.

For a local or API team without the pair, choose Continue in editor under a final answer, select the project and choose Open team draft. Check the editable answer before sending. No old attachment or history goes with it.

You can also start from Workspace → Projects → Open editor. In the assistant choose Team, add your API or local models and assign roles.

Select a file, check Attach and choose Agent. Try “Prevent duplicate reservations in this file. Propose the smallest change and one focused test.” Review task → Start task. Inspect Review edit before applying it. Check Review command separately. Approved commands have your Windows permissions. Inspect Changes and run the test before committing.

## 6. Keep native tool access

Select Open interactive native tools in this chat for a trusted project when you need the installed CLIs and their own integrations. Respond to prompts inside Team chat. Show conversation hides the terminal. Show native tools brings it back. Check permissions carefully. Even during an investigation, connected tools may change files or reach other services.

Each native turn starts a fresh session. The next participant gets a report, never a terminal transcript or the other tool’s permissions. Desktop-only plugins, browser tabs and private app history are excluded. For the separate two-agent workflows, use Workspace → Group chat or Native agents.

Local models can receive images when enabled. They can also request up to two small file or directory reads each if you allow them. Each read triggers another local inference. Their reports can quote these files to the subscription tools. They cannot execute commands, write files or use the CLIs’ plugins. If a run stops, New local-only draft copies the task into a fresh chat with your local participants. Review before sending.

## 7. Troubleshoot the desktop app

If a model is unavailable, refresh its catalog in Manage providers. Re-select it after changing a connection. API reply checks can incur charges. In a subscription team, use a local server without a key. For a login or quota failure, check both CLI accounts before reviewing again. LLMR never retries a failed team through an API.

Desktop uses your usual LLMR profile. It reuses a compatible running gateway. Otherwise it starts a private background process and stops it on exit. Save drafts and finish tasks before closing. A shared gateway stays running. External sign-in and approved links can open in your browser.

If you see Earlier gateway running, choose Open separate profile for the newest features without interrupting active work. That window starts with separate settings, so discover your local models and open your project there. Reopen that profile from Guide at any time. Your existing CLI sign-ins are still managed by their own tools.

You can also keep using the shared gateway. Select a project on the left for coding Q&A. No files are automatically attached. Copy answers manually to Native agents. For folder-free chat and draft buttons on the usual profile, save your work, close Desktop, stop the older service and reopen Desktop first.
