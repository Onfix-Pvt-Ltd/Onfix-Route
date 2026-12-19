import { diffRows } from "./studio-changes.js";

const actions = {
  init:"Initialize repository", branch:"Create branch", switch:"Switch branch",
  commit:"Commit staged", origin:"Add origin", push:"Push branch", pr:"Create pull request",
};
const names = { added:"Added", modified:"Modified", deleted:"Deleted", conflict:"Conflict" };

export function createGit({ $, node, icon, button, owner, request, api, changes, dirty, refreshEditor, busy }) {
  const el = name => $("git-" + name);
  const pane = el("pane"), form = el("form"), toggle = $("studio-git");
  const narrow = matchMedia("(max-width:820px)");
  let generation = 0, detail = 0, state, selected, lines, operation, review;
  let working = false, applying = false, split = false;
  const active = () => !pane.hidden;
  const unsaved = () => [...owner().state.docs.values()].some(dirty);

  function notice(text, warning = false, url = "") {
    const status = el("status");
    status.textContent = text;
    status.classList.toggle("warning", warning);
    if (/^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/\d+$/.test(url)) {
      const link = node("a", "", "View on GitHub ↗");
      link.href = url;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      status.append(" ", link);
    }
  }

  function lock(value) {
    working = value;
    el("repo").inert = el("setup").inert = value;
    el("refresh").disabled = value;
    el("pr").disabled = el("index").disabled = value;
    pane.setAttribute("aria-busy", String(value));
  }

  function empty(title, reason) {
    el("view").hidden = true;
    el("diff").replaceChildren();
    el("counts").replaceChildren();
    lines = null;
    el("empty").hidden = false;
    el("empty").querySelector("h3").textContent = title;
    el("empty").querySelector("p").textContent = reason;
  }

  function layout() {
    if (!lines) return;
    const pair = split && !narrow.matches;
    el("split").setAttribute("aria-pressed", String(pair));
    el("unified").setAttribute("aria-pressed", String(!pair));
    el("diff").classList.toggle("split", pair);
    el("diff").replaceChildren(diffRows(node, lines, pair).content);
  }

  async function select(file, open = false) {
    const epoch = ++detail;
    selected = file;
    for (const row of el("files").querySelectorAll("[data-path]")) {
      row.parentElement.setAttribute("aria-current", String(row.dataset.path === file.path && row.dataset.staged === String(file.staged)));
    }
    if (open) {
      pane.classList.add("detail");
      if (narrow.matches) el("back").focus();
    }
    el("filename").textContent = el("filename").title = file.path;
    el("index").textContent = file.staged ? "Unstage file" : "Stage file";
    el("index").hidden = Boolean(file.blocked || file.kind === "conflict");
    if (el("index").hidden) return empty("Review in Git", file.blocked || "Resolve this conflict in Git and refresh.");
    empty("Reading changes…", "");
    try {
      const data = await request("git-diff", { path:file.path, staged:file.staged, version:state.version });
      if (epoch !== detail) return;
      if (!data.diff?.length) return empty("No changed lines", "Only file metadata or formatting changed, or this file is empty.");
      el("counts").replaceChildren(node("span", "change-add", "+" + data.added), node("span", "change-remove", "−" + data.removed));
      el("from").textContent = file.staged ? "Last commit" : "Index";
      el("to").textContent = file.staged ? "Staged" : "Working tree";
      lines = data.diff;
      layout();
      el("empty").hidden = true;
      el("view").hidden = false;
      el("diff").scrollTop = 0;
    } catch (error) {
      if (epoch === detail) {
        el("index").hidden = true;
        empty("Couldn’t compare file", error.message);
      }
    }
  }

  function group(staged) {
    const files = state.files.filter(f => f.staged === staged);
    const group = node("section", "git-group");
    const head = node("h3", "", staged ? "Staged changes" : "Unstaged changes");
    head.append(node("span", "", files.length));
    group.append(head);
    if (!files.length) group.append(node("p", "", staged ? "Nothing staged" : "No unstaged changes"));
    for (const file of files) {
      const row = node("div", "git-row");
      const selectFile = node("button", "git-file");
      const badge = node("span", "change-badge", names[file.kind]?.[0] || "!");
      const name = node("bdi", "", file.path.split("/").pop());
      const dir = node("small", "", file.path.slice(0, file.path.lastIndexOf("/") + 1));
      badge.dataset.kind = file.kind;
      selectFile.dataset.path = file.path;
      selectFile.dataset.staged = staged;
      selectFile.title = file.path;
      selectFile.setAttribute("aria-label", (names[file.kind] || "Changed") + " " + file.path);
      selectFile.append(badge, name, dir);
      selectFile.onclick = () => select(file, true);
      const action = node("button", "icon-button");
      action.append(icon(staged ? "minus" : "plus"));
      action.dataset[staged ? "unstage" : "stage"] = file.path;
      action.disabled = Boolean(file.blocked || file.kind === "conflict");
      action.title = file.blocked || (staged ? "Unstage " : "Stage ") + file.path;
      action.setAttribute("aria-label", action.title);
      action.onclick = () => index(file);
      row.append(selectFile, action);
      group.append(row);
    }
    return group;
  }

  function commitControls() {
    if (!state?.initialized) return;
    const staged = state.files.filter(f => f.staged);
    const reason = state.partial ? "Partial Git status. Resolve the listed limits before committing."
      : !state.branch ? "Create or switch to a branch before committing."
      : state.files.some(f => f.kind === "conflict") ? "Resolve merge conflicts in Git before committing."
      : staged.some(f => f.blocked) ? "Review excluded staged files in Git before committing."
      : !staged.length && state.files.length ? "Select + beside a file to stage it." : "";
    el("guide").textContent = reason;
    el("commit").querySelector("span").textContent = "Commit staged" + (staged.length ? " (" + staged.length + ")" : "");
    el("commit").disabled = !staged.length || Boolean(reason) || !el("message").value.trim();
  }

  function render(previous) {
    const s = state;
    el("repo").hidden = !s.initialized;
    el("setup").hidden = s.initialized;
    el("history").hidden = !s.recent?.length;
    el("pr").hidden = !(s.origin && s.branch && s.head);
    $("studio-branch").textContent = owner().project.branch = s.branch || "";
    $("studio-branch").hidden = !s.branch;
    el("index").hidden = true;
    if (!s.initialized) {
      pane.classList.remove("detail");
      el("filename").textContent = "Local folder";
      return empty("Ready for your first commit?", "Initialize Git here or open a repository from Projects. Your files stay local until you push.");
    }
    s.files ||= [];
    el("branch").querySelector("span").textContent = s.branch || "Detached HEAD";
    el("branch").title = "Create or switch branches · " + (s.branch || s.head);
    el("origin").hidden = s.has_origin;
    el("push").hidden = !s.has_origin;
    el("push").disabled = !(s.origin && s.branch && s.head);
    const remote = s.origin?.replace("https://github.com/", "").replace(/\.git$/, "");
    el("tracking").textContent = !s.has_origin ? "Local repository" : !s.origin ? "Publishing requires a GitHub HTTPS origin."
      : remote + (s.upstream ? "   ↑ " + s.ahead + "   ↓ " + s.behind : " · No upstream");
    el("tracking").title = s.upstream ? s.upstream + " · Comparison uses local tracking refs" : s.origin || "";
    commitControls();
    el("files").replaceChildren(group(true), group(false));
    el("history").querySelector("ol").replaceChildren(...(s.recent || []).map(commit => {
      const item = node("li");
      item.append(icon("commit"), node("span", "", commit.subject), node("code", "", commit.id.slice(0,7)));
      item.title = commit.id + " · " + commit.subject;
      return item;
    }));
    const match = s.files.find(f => f.path === previous?.path && f.staged === previous?.staged)
      || s.files.find(f => f.path === previous?.path) || s.files.find(f => !f.blocked) || s.files[0];
    if (match) select(match);
    else {
      pane.classList.remove("detail");
      el("filename").textContent = s.head ? "Working tree" : "New repository";
      if (s.partial) empty("Partial status", "Some changes couldn’t be listed. Check Git before publishing.");
      else if (s.head) empty("Working tree clean", "All saved changes are committed. Open the editor to keep working.");
      else empty("No files to commit", "Add and save a file in the editor. Then return here to stage it.");
    }
  }

  async function refresh(result) {
    if (!active()) return;
    const epoch = ++generation, prior = selected;
    ++detail;
    lock(true);
    notice("Reading Git status…");
    try {
      const data = await request("git-status", {});
      if (epoch !== generation) return;
      selected = null;
      state = data;
      render(prior);
      const hint = unsaved() ? "Drafts stay in the editor. Git uses saved files." : data.partial ? "Partial Git status. Check the repository in Git."
        : data.initialized ? "Git uses files saved on disk." : "This folder has no repository yet.";
      notice(result?.message || hint, Boolean(data.partial || result?.warning), result?.url);
    } catch (e) {
      if (epoch !== generation) return;
      state = selected = null;
      el("repo").hidden = el("setup").hidden = el("history").hidden = el("pr").hidden = el("index").hidden = true;
      el("filename").textContent = "";
      pane.classList.remove("detail");
      empty("Can’t read Git status", e.message);
      notice([result?.message,e.message].filter(Boolean).join(" "), true, result?.url);
    } finally {
      if (epoch === generation) lock(false);
    }
  }

  async function index(file) {
    if (!file || working || !state) return;
    const epoch = generation;
    const action = file.staged ? "unstage" : "stage";
    if (state.files.some(f => f.path === file.path && f.staged !== file.staged) &&
        !window.confirm("This file has separate staged and working changes. " +
          (file.staged ? "Unstage the existing version" : "Replace the staged version with the saved file") + "?")) return;
    lock(true);
    notice(file.staged ? "Unstaging…" : "Staging saved file…");
    let result;
    try { result = await request("git-index", { action, path:file.path, version:state.version }); }
    catch (error) { result = { message:error.message, warning:true }; }
    if (epoch === generation) refresh(result);
  }

  function release(token, project) {
    if (token) api("studio/reject", { id:project, token }).catch(() => {});
  }

  function resetForm() {
    if (review) release(review.token, operation.project);
    review = null;
    el("token").value = "";
    el("auth").open = false;
    el("error").textContent = "";
    el("items").replaceChildren();
    el("fields").replaceChildren();
    operation = null;
    applying = false;
  }

  function dismiss() {
    resetForm();
    form.close();
  }

  function controls(waiting = false) {
    el("fields").inert = waiting;
    el("close").disabled = el("cancel").disabled = applying;
    el("token").disabled = el("edit").disabled = el("preview").disabled = el("apply").disabled = waiting;
    el("fields").hidden = el("preview").hidden = Boolean(review);
    el("edit").hidden = !review || operation.action === "push";
    el("apply").hidden = el("confirm").hidden = !review;
    el("auth").hidden = operation.action !== "pr";
    el("apply").textContent = actions[operation.action];
    el("title").textContent = review?.title || operation.title;
    el("hint").textContent = review?.detail || operation.hint;
  }

  function field(key, label, value, limit, type = "text") {
    const input = node(type === "textarea" ? "textarea" : "input");
    input.id = "git-field-" + key;
    input.autocomplete = "off";
    const wrap = node("label", "git-field");
    if (type === "checkbox") {
      input.type = "checkbox";
      input.checked = value;
      wrap.append(input, label);
    } else {
      if (type === "textarea") input.rows = 5;
      else input.type = type;
      input.value = value || "";
      input.maxLength = limit;
      input.required = key !== "body";
      wrap.append(label, input);
    }
    el("fields").append(wrap);
    operation.inputs[key] = input;
    return input;
  }

  function start(action, branch) {
    if (working || !state) return;
    resetForm();
    operation = { action, title:actions[action], project:owner().project.id, inputs:{}, branch };
    el("context").textContent = [owner().project.name, state.branch].filter(Boolean).join(" / ");
    if (!form.open) form.showModal();
    if (action === "branches") {
      operation.title = "Branches";
      const create = button("New branch", "subtle small", "plus", () => start("branch"));
      create.id = "git-new-branch";
      create.disabled = !state.head || unsaved() || state.partial || state.files.some(f => f.kind === "conflict");
      const list = node("select");
      list.id = "git-switch";
      list.setAttribute("aria-label","Switch to a local branch");
      list.add(new Option("Switch to a local branch…",""));
      for (const branch of state.branches || []) if (branch !== state.branch) list.add(new Option(branch,branch));
      list.disabled = list.length < 2 || create.disabled || state.files.length > 0;
      list.onchange = () => { if (list.value) start("switch", list.value); };
      el("fields").append(create,list);
      operation.hint = unsaved() ? "Save your editor drafts before changing branches."
        : !state.head ? "Make a first commit to start branching."
        : create.disabled ? "Resolve conflicts or incomplete status in Git before branching."
        : state.files.length ? "A new branch keeps your staged and unstaged changes. Commit them before switching to an existing branch."
        : "Create a branch from the current commit or choose a different local branch.";
      controls();
      el("preview").hidden = true;
      return (create.disabled ? el("cancel") : create).focus();
    }
    if (action === "switch") {
      operation.hint = "Switch your working folder to " + branch + ".";
    } else if (action === "init" || action === "branch") {
      operation.hint = action === "init" ? "Choose a name for your initial branch. Your files will stay unstaged."
        : "Create and switch to a branch from " + state.head.slice(0,7) + "." +
          (state.files.length ? " Your staged and unstaged changes move with you." : "");
      field("branch","Branch name",action === "init" ? "main" : "",180).placeholder = "feature/new-booking";
    } else if (action === "commit") {
      operation.hint = "This commit includes only the staged versions. These details will be part of Git history.";
      field("author","Author",state.author || owner().state.gitAuthor,200);
      field("email","Email",state.email || owner().state.gitEmail,200,"email");
    } else if (action === "origin") {
      operation.hint = "Enter the HTTPS URL of an existing GitHub repository. This saves the remote locally.";
      field("origin","Repository URL","",256,"url").placeholder = "https://github.com/owner/repository";
    } else if (action === "pr") {
      operation.hint = "Open a pull request from " + state.branch + " on " + state.origin + ". Push the latest commit first.";
      operation.key = JSON.stringify([state.origin,state.branch,state.head]);
      const previous = owner().state.gitPull;
      const saved = previous?.key === operation.key ? previous : null;
      field("base","Base branch",saved?.base || "main",180);
      field("title","Title",saved?.title ?? state.recent?.[0]?.subject?.slice(0,200),200);
      field("body","Description (optional)",saved?.body,6000,"textarea");
      field("draft","Create as draft",saved?.draft || false,0,"checkbox");
    } else if (action === "push") {
      operation.hint = "Checking the local branch…";
      controls();
      preview();
      return;
    }
    controls();
    el("fields").querySelector("input")?.focus();
  }

  async function preview() {
    const op = operation;
    if (!op || review || el("preview").disabled) return;
    const input = { action:op.action, version:state.version };
    if (op.action === "commit") input.message = el("message").value;
    if (op.action === "switch") input.branch = op.branch;
    for (const [key,control] of Object.entries(op.inputs)) {
      if (!control.reportValidity()) return;
      input[key] = control.type === "checkbox" ? control.checked : control.value.trim();
    }
    el("error").textContent = "";
    controls(true);
    try {
      const data = await request("git-preview", input);
      if (op !== operation) return release(data.token, op.project);
      if (!data.token) throw new Error("Review expired. Refresh source control and try again.");
      review = data;
      for (const text of data.items || []) el("items").append(node("li", "", text));
      if (op.action === "pr") el("items").append(node("li", "", "Git Credential Manager on Windows is the default. You can supply a GitHub token below."));
      controls();
      el("title").focus();
    } catch (error) {
      if (op !== operation) return;
      el("error").textContent = error.message;
      controls();
    }
  }

  async function apply() {
    const op = operation;
    if (!op || !review || applying) return;
    const input = { token:review.token };
    if (op.action === "pr" && el("auth").open && el("token").value.trim()) input.github_token = el("token").value.trim();
    el("token").value = "";
    applying = true;
    controls(true);
    el("apply").textContent = "Working…";
    let result;
    try {
      result = await request("git-apply", input);
      if (op !== operation) return;
      if (op.action === "commit") {
        owner().state.gitMessage = el("message").value = "";
        owner().state.gitAuthor = op.inputs.author.value;
        owner().state.gitEmail = op.inputs.email.value;
      }
      if (op.action === "pr") delete owner().state.gitPull;
      if (["switch","branch","init"].includes(op.action)) refreshEditor();
    } catch (error) {
      if (op !== operation) return;
      if (op.action === "pr") {
        const { base, title, body, draft } = op.inputs;
        owner().state.gitPull = { key:op.key, base:base.value, title:title.value, body:body.value, draft:draft.checked };
      }
      result = { warning:true, message:error.message };
    }
    if (op !== operation) return;
    review = null;
    dismiss();
    refresh(result);
  }

  function close() {
    if (!active()) return;
    ++generation;
    ++detail;
    dismiss();
    lock(false);
    state = selected = lines = null;
    pane.hidden = true;
    pane.classList.remove("detail");
    toggle.setAttribute("aria-pressed","false");
    $("studio-changes-close").setAttribute("aria-pressed","true");
    for (const name of ["files","diff","status","filename","counts","tracking","context","hint","error","title","guide"]) el(name).replaceChildren();
    el("filename").title = el("branch").title = el("tracking").title = "";
    el("branch").querySelector("span").textContent = "";
    el("history").querySelector("ol").replaceChildren();
    el("message").value = "";
    toggle.focus();
  }

  function open() {
    if (active() || !owner()) return;
    if (busy()) return;
    changes.hide(false);
    pane.hidden = false;
    toggle.setAttribute("aria-pressed","true");
    $("studio-changes-close").setAttribute("aria-pressed","false");
    el("setup").hidden = el("repo").hidden = el("history").hidden = el("pr").hidden = el("index").hidden = true;
    el("message").value = owner().state.gitMessage || "";
    empty("Reading Git status…", "");
    refresh();
  }

  function back() {
    pane.classList.remove("detail");
    (el("files").querySelector('[aria-current="true"] button') || el("refresh")).focus();
  }

  function bind() {
    toggle.onclick = open;
    for (const key of ["changes","changes-close"]) $("studio-" + key).addEventListener("click", close, true);
    el("refresh").onclick = () => refresh();
    el("back").onclick = back;
    el("index").onclick = () => index(selected);
    el("message").oninput = () => { owner().state.gitMessage = el("message").value; commitControls(); };
    for (const action of ["init","origin","commit","push","pr"]) el(action).onclick = () => start(action);
    el("branch").onclick = () => start("branches");
    el("preview").onclick = preview;
    el("apply").onclick = apply;
    el("edit").onclick = () => {
      release(review.token, operation.project);
      review = null;
      el("items").replaceChildren();
      el("auth").open = false;
      el("token").value = "";
      controls();
      el("fields").querySelector("input")?.focus();
    };
    el("cancel").onclick = el("close").onclick = dismiss;
    el("auth").ontoggle = () => { if (!el("auth").open) el("token").value = ""; };
    form.oncancel = event => { event.preventDefault(); if (!applying) dismiss(); };
    form.onclose = () => { if (!form.open && operation) resetForm(); };
    el("unified").onclick = () => { split = false; layout(); };
    el("split").onclick = () => { split = true; layout(); };
    narrow.addEventListener("change", layout);
    $("studio").addEventListener("keydown", event => {
      if (!owner() || event.isComposing || $("studio").querySelector("dialog[open]")) return;
      if ((event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === "g") {
        event.preventDefault();
        open();
      } else if (active() && event.key === "Escape") {
        event.preventDefault();
        if (narrow.matches && pane.classList.contains("detail")) back();
        else close();
      }
    });
  }

  return { bind, active, close };
}
