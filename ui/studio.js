import { runCommand } from "./studio-actions.js";
import { createStudioChat } from "./studio-chat.js";
import { createCodeSurface } from "./studio-source.js";
import { createStudioNative } from "./studio-native.js";
import { createChanges } from "./studio-changes.js";
import { createGit } from "./studio-git.js";
import { createAtlassian } from "./studio-atlassian.js";

export function createStudio({ $, node, icon, button, api, copy }) {
  const sessions = new Map();
  const el = name => $("studio-" + name);
  const surface = createCodeSurface(el("code"), edit);
  let view, run, review, reviewing = false, shell = "";
  let treeVersion = 0, readVersion = 0, reloadVersion = 0;
  const current = () => view?.state.docs.get(view.state.path);
  const dirty = doc => doc.fresh || doc.text !== doc.base;
  const pathName = path => path.split("/").pop();
  const dialog = () => el("review");

  function note(message = "", action) {
    el("error").classList.remove("studio-tip");
    el("error").setAttribute("role", "alert");
    el("error").textContent = message;
    if (action) el("error").append(action);
    el("error").hidden = !message;
  }

  async function request(name, body, owner = view) {
    const signal = owner.controller.signal;
    const result = await api("studio/" + name, body && { ...body, id:owner.project.id }, { signal });
    signal.throwIfAborted();
    return result;
  }

  function pane(name) {
    $("studio").dataset.pane = name;
    for (const b of $("studio").querySelectorAll("[data-studio-pane]")) {
      b.setAttribute("aria-pressed", String(b.dataset.studioPane === name));
    }
    if (name === "terminal") terminal(true);
  }

  function terminal(open) {
    view.state.terminal = open;
    el("terminal-body").hidden = !open;
    el("toggle-terminal").setAttribute("aria-expanded", String(open));
    el("terminal-arrow").textContent = open ? "▾" : "▴";
  }

  function renderTree() {
    const state = view.state;
    const root = el("files");
    const focusPath = root.contains(document.activeElement) ? document.activeElement.dataset.path : undefined;
    root.replaceChildren();
    function visit(path, depth) {
      const entries = state.folders.get(path);
      if (!entries?.length) {
        const hint = node("p", "studio-tree-note", entries ? "Empty folder" : "Loading files…");
        hint.style.paddingLeft = (14 + depth * 12) + "px";
        root.append(hint);
        return;
      }
      for (const item of entries) {
        const key = path ? path + "/" + item.name : item.name;
        const expanded = state.expanded.has(key);
        const row = node("button");
        row.dataset.path = key;
        row.style.paddingLeft = (9 + depth * 12) + "px";
        row.title = key;
        row.append(node("span", "studio-twist", item.dir ? expanded ? "▾" : "▸" : ""), icon(item.dir ? "folder" : "document"), node("span", "studio-entry-name", item.name));
        if (item.dir) {
          row.setAttribute("aria-expanded", String(expanded));
          row.onclick = () => {
            if (expanded) state.expanded.delete(key);
            else state.expanded.add(key);
            renderTree();
            if (!expanded) loadFolder(key);
          };
        } else {
          row.setAttribute("aria-current", String(key === state.path));
          changes.mark(row, key);
          row.onclick = () => openFile(key);
        }
        root.append(row);
        if (key === focusPath) row.focus({ preventScroll:true });
        if (expanded && item.dir) visit(key, depth + 1);
      }
      if (entries.length >= 100) {
        const hint = node("p", "studio-tree-note", "Up to 100 items shown. ");
        hint.append(button("Open file by path", "bare small", "search", () => el("open-file").click()));
        root.append(hint);
      }
    }
    visit("", 0);
  }

  async function loadFolder(path, version = treeVersion) {
    const owner = view;
    try {
      const reply = await request("list", { path }, owner);
      if (version !== treeVersion || owner !== view) return;
      owner.state.folders.set(path, reply.entries || []);
      renderTree();
    } catch (error) {
      if (owner === view && version === treeVersion) note(error.message, button("Retry", "subtle small", "refresh", () => loadFolder(path)));
    }
  }

  function refreshFiles(scope = "") {
    note();
    const version = ++treeVersion;
    for (const path of ["", ...view.state.expanded]) loadFolder(path, version);
    changes.refresh(scope);
  }

  // A process can replace a file without going through our save flow. Refresh
  // only clean documents that have stayed unchanged throughout the read.
  async function reloadTabs() {
    const owner = view, docs = owner.state.docs, pass = ++reloadVersion;
    const failures = [];
    for (const [path, doc] of [...docs]) {
      if (view !== owner || pass !== reloadVersion) return;
      if (dirty(doc)) continue;
      const { version, revision } = doc;
      const untouched = () => owner === view && pass === reloadVersion && docs.get(path) === doc &&
        doc.version === version && doc.revision === revision && !dirty(doc);
      try {
        const disk = await request("read", { path }, owner);
        if (!untouched() || disk.revision === revision && !doc.unavailable) continue;
        docs.set(path, { ...disk, base:disk.text, fresh:false });
      } catch {
        if (!untouched()) continue;
        // Keep the previous text available to copy when a file disappears.
        doc.unavailable = true;
        doc.previous = undefined;
        failures.push(path);
      }
      if (owner.state.path === path) el("attach").checked = false;
      renderDocument();
    }
    if (view === owner && pass === reloadVersion && failures.length && el("error").hidden) note("Couldn’t reload " + failures[0] + ". The last open copy is still in the editor.");
  }

  function activate(path) {
    ++readVersion;
    view.state.path = path;
    el("attach").checked = false;
    renderTree();
    renderDocument();
    pane("editor");
    el("code").focus();
  }

  async function openFile(path, byPath = false) {
    const owner = view, version = ++readVersion;
    note();
    try {
      if (!owner.state.docs.has(path)) {
        if (byPath) el("open-status").textContent = "Opening file…";
        const file = await request("read", { path }, owner);
        if (owner !== view || version !== readVersion || (byPath && !el("open-dialog").open)) return;
        owner.state.docs.set(path, { ...file, base:file.text, fresh:false });
      }
      if (byPath) el("open-dialog").close();
      activate(path);
    } catch (error) {
      if (owner !== view || version !== readVersion) return;
      if (byPath) el("open-status").textContent = error.message;
      else note(error.message);
    }
  }

  function closeFile(path) {
    const state = view.state;
    if (dirty(state.docs.get(path)) && !window.confirm("Discard unsaved changes to " + path + "?")) return;
    state.docs.delete(path);
    if (state.path === path) state.path = Array.from(state.docs.keys()).pop() || "";
    ++readVersion;
    el("attach").checked = false;
    renderTree();
    renderDocument();
    (state.path ? el("code") : el("welcome-new")).focus();
  }

  function renderDocument() {
    const doc = current();
    el("tabs").replaceChildren();
    for (const [path, file] of view.state.docs) {
      const tab = node("div", "studio-tab" + (file === doc ? " selected" : ""));
      tab.classList.toggle("dirty", dirty(file));
      const select = button(pathName(path) + (dirty(file) ? " •" : ""), "", "document", () => activate(path));
      select.title = path;
      select.setAttribute("aria-label", path + (dirty(file) ? ", unsaved changes" : ""));
      select.setAttribute("aria-pressed", String(file === doc));
      const close = button("", "", "close", () => closeFile(path));
      close.setAttribute("aria-label", "Close " + path);
      tab.append(select, close);
      el("tabs").append(tab);
    }
    el("welcome").hidden = Boolean(doc);
    el("document").hidden = !doc;
    el("filename").textContent = doc?.path || "";
    if (el("code").value !== (doc?.text || "")) el("code").value = doc?.text || "";
    surface.sync(doc?.path || "");
    el("undo").hidden = !doc || doc.previous === undefined || dirty(doc);
    el("save").disabled = !doc || !dirty(doc) || reviewing;
    renderLines();
    chat.controls();
  }

  function renderLines() {
    const doc = current();
    const count = doc ? doc.text.split("\n").length : 0;
    const gutter = el("gutter");
    // Paint labels for the viewport; large files do not need a second full copy.
    const offset = el("code").scrollTop;
    const first = Math.floor(offset / 22);
    const last = Math.min(count, first + Math.ceil(el("code").clientHeight / 22) + 2);
    if (!changes.paintGutter(doc && !dirty(doc) && !doc.unavailable ? doc : null, first, last, count)) {
      gutter.textContent = Array.from({ length:Math.max(0, last - first) }, (_, i) => first + i + 1).join("\n");
    }
    gutter.style.paddingTop = "14px";
    gutter.scrollTop = offset % 22;
    el("buffer-status").textContent = doc ? (dirty(doc) ? "Unsaved" : doc.unavailable ? "Last open copy" : "Saved") + " · " + count + (count === 1 ? " line" : " lines") : "No file open";
  }

  function edit() {
    const doc = current();
    if (!doc) return;
    const wasDirty = dirty(doc);
    doc.text = el("code").value;
    doc.version = (doc.version || 0) + 1;
    if (wasDirty !== dirty(doc)) renderDocument();
    else renderLines();
  }

  function createDraft(event) {
    event.preventDefault();
    const path = el("new-path").value;
    if (!validPath(path) || view.state.docs.has(path)) {
      el("new-path").setCustomValidity("Choose a new relative file path using forward slashes.");
      el("new-path").reportValidity();
      return;
    }
    view.state.docs.set(path, { path, revision:"", base:"", text:"", fresh:true });
    el("new-dialog").close();
    activate(path);
  }

  function validPath(path) {
    return typeof path === "string" && !path.includes("\\") && !path.includes(":") && path.split("/").every(p => p && p !== "." && p !== "..");
  }

  function rejectReview() {
    const pending = review;
    review = null;
    if (pending) {
      pending.report?.("rejected", "Rejected");
      api("studio/reject", { id:pending.id, token:pending.token }).catch(() => {});
    }
  }

  function showReview(result, kind, approve, report) {
    review = { id:view.project.id, token:result.token, approve, report };
    el("review-title").textContent = kind === "command" ? "Review command" : "Review file changes";
    el("apply").textContent = kind === "command" ? "Run command" : "Apply changes";
    el("apply").disabled = false;
    const diff = el("diff");
    diff.replaceChildren();
    if (kind === "command") {
      el("review-target").textContent = view.project.name + " · " + result.shell + " · " + result.folder;
      diff.classList.add("studio-command-preview");
      diff.textContent = result.command;
      el("review-note").textContent = "This command runs with your user permissions, outside the editor’s file and network safeguards. It can change files and contact external services. Unsaved editor changes are excluded.";
    } else {
      diff.classList.remove("studio-command-preview");
      el("review-target").textContent = view.project.name + " / " + result.path + "   +" + result.added + "  −" + result.removed;
      const lines = document.createDocumentFragment();
      for (const line of result.diff || []) {
        const prefix = line.kind === "add" ? "+" : line.kind === "remove" ? "−" : " ";
        const label = n => String(n || "").padStart(4, " ");
        lines.append(node("div", line.kind, label(line.old) + " " + label(line.new) + "  " + prefix + " " + line.text));
      }
      diff.append(lines);
      el("review-note").textContent = "Apply to write this version to the project folder.";
    }
    dialog().showModal();
    el("reject").focus();
  }

  async function recover(doc) {
    const owner = view;
    try {
      const disk = await request("read", { path:doc.path }, owner);
      if (view !== owner || owner.state.docs.get(doc.path) !== doc) return;
      doc.base = disk.text;
      doc.revision = disk.revision;
      doc.fresh = false;
      doc.unavailable = false;
      doc.previous = undefined;
      activate(doc.path);
      if (dirty(doc)) previewFile(doc);
      else note("The draft matches the version on disk.");
    } catch (error) { if (view === owner) note(error.message); }
  }

  function fileError(error, doc) {
    if (error.code === "stale_file" && view.state.docs.get(doc.path) === doc) {
      note("The file changed on disk. Your draft is still open.", button("Compare with disk", "subtle small", "refresh", () => recover(doc)));
    } else note(error.message);
  }

  async function previewFile(doc, text = doc.text, guard = () => true, report) {
    if (!view || reviewing || review || !guard()) return;
    const owner = view, version = doc.version, revision = doc.revision;
    const original = owner.state.docs.get(doc.path);
    const matches = () => owner === view && owner.state.docs.get(doc.path) === original && doc.version === version && doc.revision === revision && guard();
    reviewing = true;
    note();
    try {
      const result = await request("preview", { path:doc.path, revision, text });
      if (!matches()) {
        api("studio/reject", { id:owner.project.id, token:result.token }).catch(() => {});
        if (owner === view) note("The draft changed. Review the current version again.");
        report?.("failed", "Draft changed");
        return;
      }
      showReview(result, "edit", async () => {
        if (!matches()) {
          report?.("failed", "Draft changed");
          await request("reject", { token:result.token });
          throw new Error("The draft changed. Review the current version again.");
        }
        try {
          const saved = await request("apply", { token:result.token });
          if (view !== owner) return;
          report?.("applied", "Applied · " + doc.path);
          // Preserve typing that arrived while the write was in flight.
          const draft = owner.state.docs.get(doc.path);
          if (draft !== original) return;
          const changed = doc.version !== version;
          const old = doc.fresh ? undefined : doc.base;
          Object.assign(doc, saved, { text:changed ? doc.text : saved.text, base:saved.text, fresh:false, previous:old, unavailable:false });
          owner.state.docs.set(doc.path, doc);
          if (!changed) activate(doc.path);
          else renderDocument();
          refreshFiles("editor");
        } catch (error) { if (view === owner) previewError(error); }
      }, report);
    } catch (error) { if (view === owner) previewError(error); }
    finally { if (view === owner) { reviewing = false; renderDocument(); } }
    function previewError(error) {
      report?.("failed", error.code === "stale_file" ? "File changed on disk" : "Could not apply edit");
      if (report && error.code === "stale_file") {
        const reload = async () => {
          if (view?.state.docs.get(doc.path) !== doc) return;
          if (dirty(doc)) return recover(doc);
          const owner = view, version = doc.version;
          try {
            const disk = await request("read", { path:doc.path });
            if (view !== owner || owner.state.docs.get(doc.path) !== doc || doc.version !== version) return;
            Object.assign(doc, disk, { base:disk.text, previous:undefined, fresh:false });
            activate(doc.path);
            note("The latest version is open. Attach it to request a new edit.");
          } catch (error) { if (view === owner) note(error.message); }
        };
        const action = original ? button(dirty(doc) ? "Compare my draft" : "Load latest version", "subtle small", "refresh", reload) : undefined;
        note("The file changed on disk. Your draft and the proposal are still available.", action);
      } else fileError(error, doc);
    }
  }

  function proposeEdit(proposal, snapshot, report) {
    if (!validPath(proposal.path) || typeof proposal.text !== "string") return note("This proposal has an invalid file path or content.");
    const existing = view.state.docs.get(proposal.path);
    const sameAttachment = proposal.path === snapshot?.path;
    const valid = () => sameAttachment
      ? existing && view.state.docs.get(proposal.path) === snapshot.doc && existing.version === snapshot.version && existing.revision === snapshot.revision
      : !view.state.docs.has(proposal.path) && !proposal.revision;
    if (!valid()) {
      report("failed", "Draft changed");
      return note("The file differs from the proposed starting point. Attach its current version and request a new edit.");
    }
    const doc = existing || { path:proposal.path, text:"", base:"", revision:"", fresh:true };
    previewFile(doc, proposal.text, valid, report);
  }

  function renderTerminal() {
    const state = view.state;
    el("output").textContent = state.output;
    el("command").value = state.command;
    el("exit").textContent = state.exit;
    el("exit").dataset.tone = state.tone || "";
    el("review-command").disabled = Boolean(run) || !state.command.trim();
    el("cancel-command").hidden = !run;
    terminal(state.terminal);
  }

  async function reviewCommand(command, report) {
    if (!command?.trim() || run || reviewing || review) return;
    const owner = view;
    reviewing = true;
    note();
    try {
      const result = await request("command", { command });
      if (owner === view) showReview(result, "command", () => execute(owner, result, report), report);
    } catch (error) {
      if (owner === view) { report?.("failed", "Could not review command"); note(error.message); }
    }
    finally { if (owner === view) reviewing = false; }
  }

  async function execute(owner, result, report) {
    if (owner !== view || run) return;
    const operation = new AbortController();
    run = operation;
    report?.("running", "Running…");
    operation.signal.addEventListener("abort", () => report?.("stopping", "Cancellation requested"), { once:true });
    const state = owner.state;
    pane("terminal");
    state.exit = "Running…";
    state.tone = "";
    state.output = (state.output + (state.output ? "\n" : "") + "> " + result.command + "\n").slice(-262144);
    renderTerminal();
    try {
      const response = await runCommand(api, { id:owner.project.id, token:result.token, signal:operation.signal, onOutput(chunk) {
        if (owner !== view || run !== operation) return;
        state.output = (state.output + chunk).slice(-262144);
        el("output").textContent = state.output;
        el("output").scrollTop = el("output").scrollHeight;
      } });
      if (owner !== view) return;
      state.exit = [response.state, response.exit_code != null ? "exit " + response.exit_code : "", response.truncated ? "output truncated" : ""].filter(Boolean).join(" · ");
      state.tone = response.exit_code === 0 ? "ok" : "warn";
      report?.(state.tone === "ok" ? "completed" : "failed", state.exit);
      if (response.detail) state.output += "\n" + response.detail;
    } catch (error) {
      if (owner !== view) return;
      state.exit = operation.signal.aborted ? "Cancelled" : "Failed";
      state.tone = "warn";
      report?.("failed", state.exit);
      state.output += "\n" + (operation.signal.aborted ? "Command cancelled." : error.message);
    } finally {
      if (owner === view && run === operation) { run = null; renderTerminal(); refreshFiles("editor"); reloadTabs(); }
    }
  }

  const chat = createStudioChat({ $, el, node, button, api, current, owner:() => view, shell:() => shell, proposeEdit, reviewCommand,
    catalogReady:() => atlassian.updateDestination() });
  const changes = createChanges({ $, el, node, api, request, owner:() => view, renderTree, renderLines, openFile, reloadTabs });
  const git = createGit({ $, node, icon, button, owner:() => view, request, api, changes, dirty,
    refreshEditor() { refreshFiles("editor"); reloadTabs(); },
    busy() {
      if (!run && !review && !reviewing && !chat.busy()) return false;
      note("Finish the current operation before opening Source Control.");
      return true;
    },
  });
  const native = createStudioNative({ $, node, icon, api, setRouting:chat.setRouting, viewChanges:changes.show, afterSession() {
    refreshFiles();
    reloadTabs();
    if ([...view.state.docs.values()].some(dirty)) note("Your drafts are preserved. Changes shows saved files only.");
  } });

  const atlassian = createAtlassian({ $, node, owner:() => view, request, recipient:chat.recipient,
    busy() {
      if (!run && !review && !reviewing && !chat.busy()) return false;
      note("Finish the current operation before opening Atlassian.");
      return true;
    },
    importTask(mode, text) {
      git.close();
      changes.hide(false);
      if (mode === "manual") {
        pane("assistant");
        chat.importDraft(text);
        return;
      }
      chat.setRouting(mode);
      openNative(undefined, text);
    },
  });

  function openNative(workflow, text) {
    const group = el("group-dialog");
    if (!view || $("native-dialog").open) return;
    if (run || reviewing || review || chat.busy()) {
      const warning = "Finish or stop the current operation before opening subscriptions.";
      if (group.open) el("group-error").textContent = warning;
      else note(warning);
      return;
    }
    const restoreGroup = group.open && el("group-form").dataset.changed;
    group.close();
    pane("assistant");
    native.open(view, workflow ? "team" : el("routing").value, workflow,
      [...view.state.docs.values()].some(dirty), () => {
        if (restoreGroup) group.showModal();
        el(restoreGroup ? "dialog-native" : "native").focus();
      }, text);
  }

  function bind() {
    native.bind();
    changes.bind();
    git.bind();
    atlassian.bind();
    el("group-form").oninput = () => { el("group-form").dataset.changed = "true"; };
    el("group-form").onreset = () => { delete el("group-form").dataset.changed; };
    el("native").onclick = el("dialog-native").onclick = () => openNative();
    el("back").onclick = () => { leave(); $("project-editor").focus(); };
    for (const b of $("studio").querySelectorAll("[data-studio-pane]")) b.onclick = () => { pane(b.dataset.studioPane); renderLines(); };
    el("refresh").onclick = () => { refreshFiles(); reloadTabs(); };
    el("open-file").onclick = () => {
      ++readVersion;
      el("open-path").value = "";
      el("open-status").textContent = "";
      el("open-dialog").showModal();
      el("open-path").focus();
    };
    el("open-cancel").onclick = () => el("open-dialog").close();
    el("open-path").oninput = () => { ++readVersion; el("open-status").textContent = ""; };
    el("open-form").onsubmit = event => {
      event.preventDefault();
      const path = el("open-path").value.replaceAll("\\", "/");
      if (validPath(path)) openFile(path, true);
      else el("open-status").textContent = "Enter a path inside the project folder.";
    };
    el("new").onclick = el("welcome-new").onclick = () => {
      el("new-path").value = "";
      el("new-path").setCustomValidity("");
      el("new-dialog").showModal();
      el("new-path").focus();
    };
    el("new-cancel").onclick = () => el("new-dialog").close();
    el("new-form").onsubmit = createDraft;
    el("new-path").oninput = () => el("new-path").setCustomValidity("");
    el("save").onclick = () => previewFile(current());
    el("undo").onclick = () => previewFile(current(), current().previous);
    el("code").oninput = edit;
    el("code").onscroll = renderLines;
    el("code").onkeydown = event => {
      if (event.key === "Tab" && !event.shiftKey && !event.ctrlKey && !event.metaKey) {
        event.preventDefault();
        const input = event.target;
        input.setRangeText("  ", input.selectionStart, input.selectionEnd, "end");
        edit();
        surface.sync(current().path);
      } else if (event.key === "Escape") el("back").focus();
    };
    $("studio").addEventListener("keydown", e => {
      if (e.isComposing || e.shiftKey || e.altKey || !(e.ctrlKey || e.metaKey) || $("studio").querySelector("dialog[open]") || !el("changes-pane").hidden || git.active()) return;
      if (e.key.toLowerCase() === "p") {
        e.preventDefault();
        el("open-file").click();
      } else if (e.key.toLowerCase() === "s") {
        e.preventDefault();
        if (current() && dirty(current())) previewFile(current());
      }
    });
    window.addEventListener("resize", () => { if (view) renderLines(); });
    el("reject").onclick = () => { rejectReview(); dialog().close(); };
    dialog().addEventListener("cancel", rejectReview);
    el("apply").onclick = async () => {
      const pending = review, owner = view;
      if (!pending) return;
      review = null;
      dialog().close();
      reviewing = true;
      try { await pending.approve(); }
      catch (error) { if (owner === view) note(error.message); }
      finally { if (owner === view) { reviewing = false; renderDocument(); } }
    };
    el("toggle-terminal").onclick = () => {
      if (window.matchMedia("(max-width:820px)").matches) pane("editor");
      else terminal(!view.state.terminal);
    };
    el("command").oninput = () => {
      view.state.command = el("command").value;
      el("review-command").disabled = Boolean(run) || !view.state.command.trim();
    };
    el("review-command").onclick = () => reviewCommand(el("command").value);
    el("cancel-command").onclick = () => run?.abort();
    el("copy-output").onclick = () => copy(view.state.output);
    el("clear-output").onclick = () => { view.state.output = ""; el("output").textContent = ""; };
    window.addEventListener("beforeunload", event => {
      if (!hasUnsavedFiles() && !native.running() && ![...sessions.values()].some(s => s.native?.task.trim() || s.gitMessage?.trim())) return;
      event.preventDefault();
      event.returnValue = "";
    });
    chat.bind();
  }

  function open(project, workflow, desktopTeam) {
    leave();
    if (!sessions.has(project.id)) sessions.set(project.id, { docs:new Map(), path:"", folders:new Map(), expanded:new Set(), command:"", output:"", exit:"", terminal:false });
    const owner = { project, state:sessions.get(project.id), controller:new AbortController() };
    view = owner;
    $("projects").setAttribute("aria-labelledby", "studio-title");
    $("studio").hidden = false;
    shell = "";
    el("title").textContent = el("root").textContent = project.name;
    el("branch").textContent = project.branch || "";
    el("branch").hidden = !project.branch;
    el("location").textContent = project.path;
    el("shell").textContent = "";
    note();
    chat.open(desktopTeam);
    renderDocument();
    renderTree();
    refreshFiles();
    reloadTabs();
    renderTerminal();
    pane(!owner.state.path && window.matchMedia("(max-width:820px)").matches ? "files" : "editor");
    el("back").focus();
    if (desktopTeam) {
      pane("assistant");
      el("prompt").focus();
      el("error").classList.add("studio-tip");
      el("error").setAttribute("role", "status");
      el("error").textContent = "Draft ready. Review the text and attach a file if needed. Choose Agent to request an edit.";
      el("error").hidden = false;
    }
    if (workflow) openNative(workflow);
    request("info", undefined, owner).then(result => {
      if (view === owner) { shell = result.shell; el("shell").textContent = shell; }
    }).catch(error => { if (view === owner) note(error.message); });
  }

  function leave() {
    if (!view) return;
    native.leave();
    atlassian.close();
    git.close();
    changes.leave();
    rejectReview();
    dialog().close();
    el("new-dialog").close();
    el("open-dialog").close();
    el("open-path").value = el("open-status").textContent = "";
    view.controller.abort();
    chat.leave();
    if (run) { view.state.exit = "Cancelled"; view.state.tone = "warn"; run.abort(); }
    view = null;
    run = null;
    reviewing = false;
    $("studio").hidden = true;
    $("projects").setAttribute("aria-labelledby", "projects-title");
    for (const name of ["code","command","new-path"]) el(name).value = "";
    surface.sync("");
    for (const name of ["files","tabs","output","diff","title","root","location","branch","filename","review-target","review-note","buffer-status","exit","gutter"]) el(name).replaceChildren();
    note();
  }

  function hasUnsavedFiles() {
    for (const state of sessions.values()) if ([...state.docs.values()].some(dirty)) return true;
    return false;
  }
  function leaveForPair() {
    if (!view) return false;
    if (run || reviewing || chat.busy()) {
      const warning = "Finish or stop the current operation before opening pair programming.";
      if (el("group-dialog").open) el("group-error").textContent = warning;
      else note(warning);
      return false;
    }
    if ([...view.state.docs.values()].some(dirty) && !window.confirm("The pair terminal reads saved files on disk. Your unsaved drafts will stay in this editor tab. Continue to pair programming?")) return false;
    leave();
    return true;
  }
  return { bind, open, leave, leaveForPair, showChanges:changes.show, hasUnsavedFiles, forget(id) { if (view?.project.id === id) leave(); sessions.delete(id); }, reset() { leave(); sessions.clear(); } };
}
