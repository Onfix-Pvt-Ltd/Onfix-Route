# Projects and coding tools

[First project](screenshots/projects-empty.png) · [Desktop](screenshots/projects.png) · [Mobile](screenshots/projects-mobile.png) · [Launch review](screenshots/projects-launch.png) · [Project Chat](screenshots/projects-chat.png)

## Start a project

On Windows, double-click **Start LLMR Projects.cmd**. You can also select **Projects** in your dashboard or run `llmr start -projects`. Leave the LLMR terminal running while using the dashboard.

- **Open folder** lets you browse on Windows or paste an absolute local path. Choose the root of a project you trust.
- **Create folder** asks for a parent folder and a new name. It creates an empty folder without modifying existing files.
- **Clone from GitHub** accepts a repository link like `https://github.com/OWNER/REPOSITORY.git`. Choose its parent folder. Git creates a new child named after the repository. Use a fresh destination. LLMR leaves existing folders alone.

**Recent projects** keeps the folder location on this device. Click an entry to return to it. Missing or replaced folders need to be opened again. Forgetting a project removes it from the list and clears its conversations in this tab. Its files stay on disk.

## Choose how to work

For automatic model switching or a group of coding models, select **Open editor** and choose **Auto** or **Team** in the assistant's **Routing** menu. For Claude and ChatGPT subscriptions, choose **Subscriptions → Work until reviewed** for [automatic handoffs](subscriptions.md). Both CLI logins are required and this option works without a plugin. See [Coding with multiple models](teams.md) for local and API groups.

| Choice | What happens | Account and usage |
|---|---|---|
| [**Open editor**](editor.md) | Browse files, review changes, chat and run commands in the dashboard | Editing works offline. The assistant uses your selected LLMR Chat model. Commands run as your user. |
| **LLMR Chat** | Chat in the dashboard, choose any available model, and share selected text | The composer shows the model and billing context. The LLMR data policy applies. |
| **Claude Code** | Open the installed Claude Code CLI in a new terminal in your project on Windows | The official CLI uses its default configuration and handles sign-in. |
| **Codex** | Open the installed Codex CLI in a new terminal in your project on Windows | Codex handles its own account and permissions. |
| [**Claude + Codex**](pairing.md) | Choose **Open Team in editor** for [in-app collaboration](subscriptions.md) or **Open pair terminal** for an independent window. | Requires both CLI subscription logins and the OpenAI plugin. Check optional paid credits on both accounts. |

**Coding tools** checks local installation and sign-in when you open Projects. If your account is recognized, select its tool and review **Start**. If you are signed out, choose **Sign in** and complete the steps in the official tool and your browser. Return to Projects and refresh if needed. Keep codes, keys and sign-in links out of Chat.

The login method is a hint about the account. The CLI, its project settings and the provider decide the actual usage limits and charges. A Claude Pro sign-in does not replenish API credits. A ChatGPT connection in LLMR Chat and a Codex CLI login are separate. No sign-in token is copied from a coding tool into the router.

Only start a coding tool in a trusted project. It can see project instructions, request file changes, execute commands and send code to a provider. **Local only** governs the gateway. Independent terminals have their own permissions and network settings. Starting in a project folder does not limit the tool's access to that folder. LLMR doesn't grant automatic approvals or pass your chat history. Closing LLMR leaves independent terminals alone.

On macOS or Linux, or if the terminal cannot open, run the corresponding command in the project directory. If installation isn't detected, check that the executable is on PATH in the terminal where you start LLMR.

| Tool | Sign in | Start |
|---|---|---|
| Claude Code | `claude auth login` | `claude` |
| Codex | `codex login` | `codex` |

The **Claude Code** and **Codex** pages under **Integrations** configure optional [Messages](claude.md) and [Responses](codex.md) gateway routes. You can use the independent tools in Projects without setting those up. Their saved routes, gateway pin and provider credentials stay separate.

## Keep project context under control

The folder preview lists up to 100 visible names from the first 512 top-level entries. It omits common secret filenames, dotfiles and links. LLMR reads the local branch name for a conventional Git checkout. It does not automatically index the source tree or put project metadata in a chat.

Project conversations and drafts are separate within the tab. To share code, choose **Add text file** in a [project conversation](screenshots/projects-chat-mobile.png). The system file picker can select a file anywhere you can access. It must be plain UTF-8 text up to 24 KiB. LLMR inserts the name and text into your editable draft. Review it before sending, especially when using a hosted model. The checks for common secrets can miss sensitive values. The whole conversation still has a 64 KiB limit.

Switch models with the Chat picker. It asks before carrying previous messages to a different model. Choosing a coding tool there opens Projects so you can confirm the folder and destination. Switching modes doesn't synchronize the tools' conversations. Reloading the dashboard or signing out clears chats and drafts. Your project list stays in the profile.

## GitHub sign-in

Public HTTPS cloning is the default and uses no Git credential helper. When the bundled Git Credential Manager is available in a standard Git for Windows installation, you can opt in to GitHub sign-in for an individual clone. Git handles the credentials and may open a browser through [Git Credential Manager](https://github.com/git-ecosystem/git-credential-manager/blob/main/docs/environment.md#gcm_github_authmodes). Never include a token in a repository URL.

Cloning contacts GitHub independently of the gateway data policy. The built-in flow disables submodule checkout, custom Git hooks, URL rewrites and redirects. It never pushes changes. If cloning fails or you cancel, inspect any folder left in the destination before retrying. For other Git hosts, enterprise authentication or an existing private checkout, clone with your usual Git client and choose **Open folder**.
