# Phase 20.1 · Team chat attachments

[Illustrated guide](LLMR-Desktop-Guide.pdf) · [Composer](screenshots/desktop-files-composer.png) · [Image sharing](screenshots/desktop-files-sharing.png) · [Test instructions](../desktop/README.md)

## Windows desktop checks

The Release build passed three four-turn attachment scenarios in disposable profiles. The harness loads the same WPF assembly as Desktop. It supplies synthetic paste events for PNG data, quoted Windows paths and a folder file list. The system clipboard, the physical keyboard shortcut and dragging from Explorer were outside this test.

| Scenario | Result |
| --- | --- |
| Discuss | Review stopped when the screenshot needed a description. After adding one, we removed and reattached the saved project file. The text-only local participant received the description. |
| Project tools | The simulated local runtime advertised vision. It received the PNG. The task finished with an approved change in the disposable project. |
| Interactive tools | The simulated native sessions exchanged reports with three manual handoffs. The local participant received the description. The approved edit appeared in Changes. |

Each task included a screenshot, extracted PDF and DOCX text, one Markdown file from a folder and a saved project file. The folder contained a hidden environment file that stayed out of the picker. Windows UI Automation checked the preview, sharing and final review steps. The harness checked that the simulated model had no generation requests before approval.

The six regular Desktop regression runs passed across mixed teams, a legacy gateway, a separate profile and the normal test profile. They included automatic routing, conversation isolation, explicit history, Workspace and draft handoffs. Seven embedded Workspace browser checks passed. The full Go suite and `go vet ./...` passed.

## Routing and limits

The gateway tests cover malformed image data, recipient validation, missing descriptions, duplicate file names, unsafe paths, combined text size, local capability metadata and image payloads on Chat Completions, Responses and Messages routes. The local capability tests use fixture responses for Ollama, LM Studio and llama.cpp. Missing metadata leaves image support unconfirmed.

The tests used simulated CLIs and local endpoints. They establish how LLMR routes and displays attachments. Live model performance, provider billing, real account limits and interpretation of image contents remain unverified. A team member may describe image details in a report shared with the rest of the team.

The Windows package has 21 entries including the guide and dependency licenses. Each entry was checked against its source file. Its SHA-256 digest is `EEAE66EA006933F3C704CA95CDEFCAA34337B377D2E6B55CC4A26CF131B79968`.
