import { createStudio } from "./studio.js";
import { createPairing } from "./pairing.js";

const toolsByName = { claude: "Claude Code", codex: "Codex" };
const accountStates = {
  signed_in: "Signed in", signed_out: "Signed out", unknown: "Sign-in unverified", missing: "Not installed",
};
const forms = {
  open: ["Open folder", "Enter the absolute path of a folder on this computer."],
  create: ["Create folder", "Choose the parent folder for your new project."],
  clone: ["Clone from GitHub", "Clone the repository into a folder on this computer."],
};

export function createProjects({ $, node, icon, button, iconButton, tag, api, copy, toast, openChat, openAgents, forgetChat }) {
  const studio = createStudio({ $, node, icon, button, api, copy });
  const pairing = createPairing({ $, node, iconButton, request, api, copy });
  let projects = [], accounts = [], active, mode = "chat", form, browse = false, visible = false;
  let session = new AbortController(), listVersion = 0, entriesVersion = 0, toolVersion = 0;
  let requestedProject, pendingLogin, reviewChanges, desktopTeam;
  function offerTeam(data) {
    desktopTeam = data;
    $("desktop-team").hidden = !data;
    $("desktop-team-name").textContent = data ? "Team chat · " + data.members.map(m => m.label).join(", ") : "";
    $("desktop-team-open").disabled = $("project-editor").disabled || !active?.available;
  }
  let githubSignIn = false, formVersion = 0;
  let pendingClone, reviewAction, mutating = false, browsing = false, checking = false, loginBusy = "";

  function request(operation, body, signal = session.signal) {
    return api("projects" + (operation ? "/" + operation : ""), body, { signal });
  }

  function message(id, text = "") {
    $(id).textContent = text;
    $(id).hidden = !text;
  }

  function setMode(next) {
    mode = next;
    for (const name of ["chat", "claude", "codex", "pair"]) {
      $("project-mode-" + name).setAttribute("aria-pressed", String(name === mode));
    }
    const account = accounts.find(item => item.name === mode);
    const name = toolsByName[mode];
    const start = $("project-start");
    start.disabled = !active?.available || mutating || Boolean(requestedProject);
    $("desktop-team-open").disabled = $("project-editor").disabled = $("project-agents").disabled = start.disabled;
    $("project-single-mode").hidden = mode === "pair";
    pairing.sync(mode === "pair" && visible && !requestedProject && $("studio").hidden ? active : undefined);
    if (mode === "pair") return;
    let label = "Open chat";
    if (mode === "chat") {
      $("project-destination").textContent = "Chat with an LLMR model";
      $("project-mode-note").textContent = "Choose a model in Chat. Only text you share reaches the model.";
    } else {
      const billing = account?.state === "signed_in" ? account.billing : "";
      $("project-destination").textContent = [name, billing].filter(Boolean).join(" · ");
      const note = $("project-mode-note");
      label = "Start " + name;
      start.disabled ||= !account?.installed || checking || Boolean(loginBusy);
      if (checking) note.textContent = "Checking installed tools…";
      else if (!account) note.textContent = "Refresh Coding tools to check availability.";
      else if (!account.installed) note.textContent = "Install the official " + name + " CLI, then refresh Coding tools.";
      else if (!account.can_launch) {
        const command = account.state === "signed_out" ? loginCommand(mode) : mode;
        note.replaceChildren("In a terminal in this folder, run ", node("code", "", command), ".");
        label = "Copy command";
      } else if (account.state === "signed_out") {
        note.textContent = "Sign in with your account in the official CLI.";
        label = "Sign in to " + name;
      } else note.textContent = "Opens a terminal in the selected folder using your " + name + " account.";
    }
    start.replaceChildren(label, icon(label === "Copy command" ? "copy" : "arrow"));
  }

  function pathLabel(path) {
    const label = node("code");
    for (const part of path.split(/([\\/])/)) {
      label.append(part);
      if (part === "/" || part === "\\") label.append(node("wbr"));
    }
    return label;
  }

  function render() {
    $("project-title").textContent = active?.name || "Open your first project";
    const location = $("project-location");
    location.replaceChildren();
    if (active) {
      location.append(pathLabel(active.path), iconButton("Copy project path", "copy", () => copy(active.path)));
      if (active.branch) {
        const branch = node("span", "project-branch");
        branch.append(icon("branch"), active.branch);
        location.append(branch);
      }
      if (!active.available) location.append(tag("Folder unavailable", "pending"));
    } else {
      location.textContent = "Choose a local folder, clone a GitHub repository, or start with an empty folder.";
    }
    $("project-editor").hidden = $("project-agents").hidden = $("project-forget").hidden = $("project-modes").hidden = !active;
    $("project-files").hidden = !active?.available;
    $("project-add-actions").classList.toggle("has-project", Boolean(active));
    $("project-recents-section").hidden = !projects.length;
    const recent = $("project-recent");
    recent.replaceChildren();
    for (const project of projects) {
      const row = button("", "project-recent-row", "folder", () => select(project));
      row.setAttribute("aria-current", String(project.id === active?.id));
      const detail = node("span");
      detail.append(node("strong", "", project.name), pathLabel(project.path));
      row.append(detail, project.id === active?.id ? icon("check") : icon("arrow"));
      recent.append(row);
    }
    setMode(mode);
  }

  async function select(project) {
    active = project;
    const version = ++entriesVersion;
    const signal = session.signal;
    render();
    message("project-error", project && !project.available ? "This folder is unavailable. Open its new location or forget the saved project." : "");
    const list = $("project-entries");
    list.replaceChildren();
    $("project-entry-count").textContent = "";
    if (!project?.available) return;
    list.textContent = "Reading folder…";
    try {
      const result = await request("entries", { id: project.id });
      if (signal.aborted || version !== entriesVersion) return;
      if (result.project) {
        active = result.project;
        projects = projects.map(p => p.id === active.id ? active : p);
        render();
      }
      list.replaceChildren();
      const entries = result.entries || [];
      $("project-entry-count").textContent = entries.length + " shown";
      for (const item of entries) {
        const row = node("div", "project-file");
        row.append(icon(item.dir ? "folder" : "document"), node("code", "", item.name));
        list.append(row);
      }
      if (!entries.length) list.textContent = "No visible items.";
    } catch (error) {
      if (!signal.aborted && version === entriesVersion) {
        list.replaceChildren(node("p", "", error.message), button("Retry", "bare small", "refresh", () => select(project)));
      }
    }
  }

  async function load() {
    const version = ++listVersion, signal = session.signal;
    message("project-status", "Loading projects…");
    try {
      const result = await request("");
      if (signal.aborted || version !== listVersion) return;
      const updated = result.projects || [];
      for (const previous of projects) {
        if (!updated.some(p => p.id === previous.id)) {
          forgetChat(previous.id);
          studio.forget(previous.id);
        }
      }
      projects = updated;
      browse = Boolean(result.browse);
      githubSignIn = Boolean(result.github_sign_in);
      const requested = requestedProject;
      requestedProject = undefined;
      const target = requested || active?.id;
      const match = projects.find(p => p.id === target);
      select(match || (requested ? undefined : projects[0]));
      if (requested && !match) message("project-error", "This project is no longer in your recent list. Open its folder to continue.");
      if (visible && reviewChanges && reviewChanges === match?.id && match.available) {
        pairing.sync(undefined);
        studio.open(match);
        studio.showChanges();
      }
      reviewChanges = undefined;
    } catch (error) {
      if (!signal.aborted && version === listVersion) {
        message("project-error", error.message + " ");
        $("project-error").append(button("Retry", "bare small", "refresh", load));
      }
    } finally {
      if (!signal.aborted && version === listVersion) message("project-status");
    }
  }

  function loginCommand(tool) {
    return tool === "claude" ? "claude auth login" : "codex login";
  }

  function renderAccounts() {
    const list = $("project-accounts");
    list.replaceChildren();
    for (const account of accounts) {
      const name = toolsByName[account.name];
      if (!name) continue;
      const row = node("div", "project-account");
      const detail = node("div");
      const status = node("small", "", accountStates[account.state] || "Unverified");
      status.classList.toggle("signed-in", account.state === "signed_in");
      detail.append(node("strong", "", name), status);
      if (account.state === "signed_in" && account.billing) detail.append(node("small", "project-billing", account.billing));
      row.append(icon(account.name), detail);
      if (account.installed && account.state !== "signed_in") {
        const manual = !account.can_launch;
        if (manual) detail.append(node("code", "project-billing", loginCommand(account.name)));
        const control = manual
          ? button("Copy command", "subtle small", "copy", () => copy(loginCommand(account.name)))
          : button("Sign in", "subtle small", "", () => login(account.name));
        control.id = "project-login-" + account.name;
        control.disabled = Boolean(loginBusy);
        row.append(control);
      }
      list.append(row);
    }
    setMode(mode);
  }

  async function refreshTools() {
    const version = ++toolVersion, signal = session.signal;
    checking = true;
    setMode(mode);
    $("project-refresh-tools").disabled = true;
    if (!accounts.length) $("project-accounts").textContent = "Checking installed tools…";
    try {
      const result = await request("tools", {});
      if (signal.aborted || version !== toolVersion) return;
      accounts = result.tools || [];
      if (pendingLogin && accounts.some(a => a.name === pendingLogin && a.state === "signed_in")) {
        message("project-status");
        toast(toolsByName[pendingLogin] + " is signed in.");
        pendingLogin = undefined;
      }
      renderAccounts();
    } catch (error) {
      if (!signal.aborted && version === toolVersion) {
        accounts = [];
        renderAccounts();
        $("project-accounts").textContent = error.message + " Refresh to try again.";
      }
    } finally {
      if (!signal.aborted && version === toolVersion) {
        checking = false;
        setMode(mode);
        $("project-refresh-tools").disabled = false;
      }
    }
  }

  async function login(tool) {
    if (loginBusy) return;
    const signal = session.signal;
    loginBusy = tool;
    renderAccounts();
    try {
      await request("login", { tool });
      if (!signal.aborted) {
        pendingLogin = tool;
        message("project-status", "Complete " + toolsByName[tool] + " sign-in in the terminal, then refresh Coding tools.");
      }
    } catch (error) {
      if (!signal.aborted) message("project-error", error.message + " In a terminal, run " + loginCommand(tool) + ".");
    } finally {
      if (!signal.aborted) { loginBusy = ""; renderAccounts(); }
    }
  }

  function openForm(action) {
    ++formVersion;
    form = action;
    $("project-form").reset();
    message("project-form-error");
    $("project-dialog-title").textContent = $("project-submit").textContent = forms[action][0];
    $("project-dialog-note").textContent = action === "clone" && !githubSignIn
      ? "Clone a public GitHub repository. For private repositories, clone with your Git client and choose Open folder."
      : forms[action][1];
    $("project-github-field").hidden = action !== "clone" || !githubSignIn;
    $("project-path-label").textContent = action === "open" ? "Folder path" : "Parent folder path";
    $("project-name-field").hidden = action !== "create";
    $("project-name").required = action === "create";
    $("project-repo-field").hidden = action !== "clone";
    $("project-repo").required = action === "clone";
    $("project-browse").hidden = !browse;
    $("project-dialog").showModal();
    $(action === "open" ? "project-path" : action === "clone" ? "project-repo" : "project-name").focus();
  }

  function review(title, lines, label, action) {
    $("project-review-title").textContent = title;
    $("project-review-body").replaceChildren(...lines.map(line => node("p", "", line)));
    $("project-confirm").textContent = label;
    reviewAction = action;
    $("project-review").showModal();
  }

  function start() {
    if (!active?.available || requestedProject) return;
    if (mode === "chat") return openChat(active);
    const tool = mode, project = active, name = toolsByName[tool];
    const account = accounts.find(a => a.name === tool);
    if (!account?.installed || checking) return;
    if (!account.can_launch) return copy(account.state === "signed_out" ? loginCommand(tool) : tool);
    if (account.state === "signed_out") return login(tool);
    review("Start " + name + "?", [
      project.path,
      name + " will open in this folder. It can read files and share code with its provider.",
      "Sign-in method: " + (account?.billing || "Check in CLI") + ". This terminal uses the default CLI account. Project settings can affect billing and actual costs.",
      "Gateway Local only applies to LLMR requests. This external terminal uses its own network settings.",
    ], "Start " + name, async () => {
      await request("launch", { tool, id: project.id });
      return name + " terminal opened.";
    });
  }

  async function submit(event) {
    event.preventDefault();
    if (mutating || browsing) return;
    const signal = session.signal;
    const path = $("project-path").value.trim();
    const payload = form === "open" ? { path } : { parent: path };
    if (form === "create") payload.name = $("project-name").value.trim();
    if (form === "clone") {
      payload.repo = $("project-repo").value.trim();
      if (githubSignIn && $("project-github-sign-in").checked) payload.signed_in = true;
    }
    const clone = form === "clone" ? new AbortController() : null;
    pendingClone = clone;
    setBusy(true);
    $("project-submit").textContent = { open: "Opening…", create: "Creating…", clone: "Cloning…" }[form];
    if (clone) for (const cancel of $("project-dialog").querySelectorAll("[data-close]")) cancel.disabled = false;
    message("project-form-error");
    try {
      const result = await request(form, payload, clone?.signal || signal);
      if (signal.aborted || clone?.signal.aborted) return;
      ++listVersion;
      message("project-status");
      projects = [result.project, ...projects.filter(p => p.id !== result.project.id)];
      select(result.project);
      $("project-dialog").close();
    } catch (error) {
      if (!signal.aborted && !clone?.signal.aborted) message("project-form-error", error.message);
      if (!signal.aborted && clone?.signal.aborted) load();
    } finally {
      if (!signal.aborted) {
        pendingClone = null;
        setBusy(false);
        $("project-submit").textContent = forms[form][0];
      }
    }
  }

  function setBusy(value) {
    mutating = value;
    for (const dialog of [$("project-review"), $("project-dialog")]) {
      for (const control of dialog.querySelectorAll("input, button")) control.disabled = value;
    }
    setMode(mode);
  }

  function bind() {
    studio.bind();
    pairing.bind();
    $("desktop-team-dismiss").onclick = () => offerTeam(null);
    $("desktop-team-open").onclick = () => {
      if (!visible || !active?.available || !desktopTeam || requestedProject || mutating || !$("studio").hidden) return;
      pairing.sync(undefined);
      studio.open(active, undefined, desktopTeam);
      offerTeam(null);
    };
    $("project-editor").onclick = () => {
      if (active?.available && visible) { pairing.sync(undefined); studio.open(active); }
    };
    $("project-agents").onclick = () => {
      if (active?.available && visible && !requestedProject) openAgents(active);
    };
    $("pair-native").onclick = () => {
      if (!visible || !active?.available || mutating || requestedProject) return;
      const workflow = $("pair-workflows").querySelector("input:checked").value;
      pairing.sync(undefined);
      studio.open(active, workflow);
    };
    $("studio-back").addEventListener("click", () => setMode(mode));
    $("studio-dialog-pair").onclick = $("studio-open-pair").onclick = () => {
      if (!studio.leaveForPair()) return;
      setMode("pair");
      $("project-mode-pair").focus();
    };
    for (const action of Object.keys(forms)) $("project-" + action).onclick = () => openForm(action);
    for (const tool of ["chat", "claude", "codex", "pair"]) $("project-mode-" + tool).onclick = () => setMode(tool);
    $("project-form").onsubmit = submit;
    $("project-refresh-tools").onclick = refreshTools;
    window.addEventListener("focus", () => { if (visible && !checking) refreshTools(); });
    $("project-start").onclick = start;
    $("project-forget").onclick = () => {
      const project = active, signal = session.signal;
      review("Forget " + project.name + "?", ["Remove this project from recents and clear its chats and drafts in this tab. Its files stay on disk."], "Forget project", async () => {
        await request("forget", { id: project.id });
        if (!signal.aborted) {
          ++listVersion;
          projects = projects.filter(p => p.id !== project.id);
          forgetChat(project.id);
          studio.forget(project.id);
          select(projects[0]);
        }
        return "Project forgotten.";
      });
    };
    $("project-confirm").onclick = async () => {
      if (!reviewAction || mutating) return;
      const signal = session.signal;
      setBusy(true);
      try {
        const result = await reviewAction();
        if (!signal.aborted) { $("project-review").close(); toast(result); }
      } catch (error) {
        if (!signal.aborted) {
          $("project-review").close();
          message("project-error", error.message);
        }
      } finally { if (!signal.aborted) setBusy(false); }
    };
    $("project-review").oncancel = event => { if (mutating) event.preventDefault(); };
    $("project-dialog").oncancel = event => {
      if (pendingClone) pendingClone.abort();
      else if (mutating) event.preventDefault();
    };
    for (const cancel of $("project-dialog").querySelectorAll("[data-close]")) {
      cancel.addEventListener("click", () => pendingClone?.abort());
    }
    $("project-browse").onclick = async () => {
      const signal = session.signal, dialog = $("project-dialog"), version = formVersion;
      browsing = true;
      $("project-browse").disabled = $("project-submit").disabled = true;
      try {
        const result = await request("browse", {});
        if (!signal.aborted && dialog.open && version === formVersion && result.path) $("project-path").value = result.path;
      } catch (error) {
        if (!signal.aborted && dialog.open) message("project-form-error", error.message);
      } finally {
        if (!signal.aborted) {
          browsing = false;
          $("project-browse").disabled = $("project-submit").disabled = false;
        }
      }
    };
  }

  function reset() {
    offerTeam(null);
    studio.reset();
    session.abort();
    pendingClone?.abort();
    pendingClone = null;
    session = new AbortController();
    visible = browsing = checking = browse = githubSignIn = false;
    accounts = []; projects = []; active = reviewAction = undefined;
    requestedProject = pendingLogin = reviewChanges = undefined;
    loginBusy = ""; mode = "chat";
    $("project-form").reset();
    $("project-dialog").close(); $("project-review").close();
    $("project-review-body").replaceChildren();
    $("project-review-title").replaceChildren();
    $("project-entries").replaceChildren();
    for (const id of ["project-status", "project-error", "project-form-error"]) message(id);
    setBusy(false);
    render(); renderAccounts();
  }
  function fromChat(tool, project) {
    requestedProject = project?.id;
    if (project) {
      active = projects.find(p => p.id === project.id);
      render();
    }
    setMode(tool);
  }

  return { bind, reset, fromChat, offerTeam, fromAgents(id) { reviewChanges = requestedProject = id; setMode("chat"); if (visible) load(); },
    hasUnsavedFiles:studio.hasUnsavedFiles, setVisible(value) {
    if (visible === value) return;
    visible = value;
    if (!visible) { reviewChanges = undefined; offerTeam(null); studio.leave(); pairing.sync(undefined); }
    if (visible) { load(); if (!checking) refreshTools(); }
  } };
}
