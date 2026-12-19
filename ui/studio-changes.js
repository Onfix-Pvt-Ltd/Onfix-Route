// Read-only comparisons of saved files. A server-issued version binds the
// selected path to the exact list the user saw, independently of open drafts.
const labels = { added:"Added", modified:"Modified", deleted:"Deleted" };
const edited = line => line.kind === "add" || line.kind === "remove";

// Git and saved snapshots use the same line model and alignment rules.
export function diffRows(node, lines, paired) {
  const content = document.createDocumentFragment();
  const header = node("div", "change-labels");
  header.append(node("span", "", "Before"), node("span", "", "After"));
  content.append(header);
  const blocks = [];
  function column(line, side) {
    if (!line) return node("div", "change-line absent");
    const row = node("div", "change-line " + line.kind);
    if (side !== "right") row.append(node("span", "change-number", line.old || ""));
    if (side !== "left") row.append(node("span", "change-number", line.new || ""));
    row.append(node("span", "change-sign", line.kind === "add" ? "+" : line.kind === "remove" ? "−" : ""),
      node("code", "", line.text));
    return row;
  }
  function columns(left, right) {
    if (!paired) return column(left);
    const row = node("div", "change-pair");
    row.append(column(left,"left"), column(right,"right"));
    return row;
  }
  for (let i = 0; i < lines.length;) {
    const line = lines[i++];
    if (line.kind === "gap") {
      content.append(node("div", "gap", line.text));
    } else if (!edited(line)) {
      content.append(columns(line, line));
    } else {
      const start = i - 1;
      while (i < lines.length && edited(lines[i])) i++;
      const group = lines.slice(start, i);
      const block = node("div", "change-block");
      block.tabIndex = -1;
      blocks.push(block);
      if (paired) {
        const old = group.filter(row => row.kind === "remove"), next = group.filter(row => row.kind === "add");
        for (let j = 0; j < Math.max(old.length, next.length); j++) block.append(columns(old[j], next[j]));
      } else {
        for (const row of group) block.append(column(row));
      }
      content.append(block);
    }
  }
  return { content, blocks };
}

function lineMarkers(rows, count) {
  const marks = new Map();
  let group = 0;
  for (let i = 0; i < rows.length;) {
    if (!edited(rows[i])) { i++; continue; }
    const arrivals = [];
    let removed = 0;
    while (i < rows.length && edited(rows[i])) {
      const row = rows[i++];
      if (row.kind === "remove") removed++;
      else arrivals.push(row.new);
    }
    arrivals.forEach((n, j) => marks.set(n, { kind:j < removed ? "modified" : "added", group }));
    // Deleted lines have no new number. Mark where they used to be, or
    // the last visible line if the deletion reached the end of the file.
    if (removed > arrivals.length) {
      const at = rows[i]?.new || count;
      if (!marks.has(at)) marks.set(at, { kind:"deleted", group });
    }
    group++;
  }
  return marks;
}

export function createChanges({ $, el, node, api, request, owner, renderTree, renderLines, openFile, reloadTabs }) {
  const pane = el("changes-pane"), list = el("changes-list"), diff = el("change-diff");
  const scope = el("changes-scope"), reference = el("changes-reference"), status = el("changes-status");
  const narrow = matchMedia("(max-width:820px)");
  let scan = 0, detail = 0, retry, pending = Promise.resolve(), snapshot, selected, lines, mode = "";
  let changes = new Map(), blocks = [], current = 0, split = false, afterClose;
  const cache = new Map(), shortcut = el("show-change");
  let activeFile, markers;

  // Each snapshot owns fresh file objects. Share a pending read between
  // the active editor and the comparison without caching an entire project.
  function readDiff(file) {
    if (cache.has(file)) return cache.get(file);
    if (cache.size >= 2) cache.delete(cache.keys().next().value);
    const read = request("change-diff", { version:snapshot.version, path:file.path });
    cache.set(file, read);
    read.catch(() => { if (cache.get(file) === read) cache.delete(file); });
    return read;
  }

  function clearGutter() {
    activeFile = markers = undefined;
    shortcut.hidden = true;
    shortcut.title = "";
    shortcut.removeAttribute("aria-label");
    shortcut.lastChild.replaceChildren();
  }

  function paintGutter(doc, first, last, count) {
    let file = doc && snapshot && changes.get(doc.path);
    if (!file || !file.revision || file.revision !== doc.revision) file = undefined;
    if (activeFile !== file) {
      clearGutter();
      if (file) {
        activeFile = file;
        shortcut.hidden = false;
        shortcut.title = "View saved changes to " + file.path;
        shortcut.setAttribute("aria-label", shortcut.title);
        shortcut.lastChild.replaceChildren(file.reason ? labels[file.kind] : counts(file));
        if (!file.reason) readDiff(file).then(result => {
          if (activeFile !== file) return;
          markers = lineMarkers(result.diff, count);
          renderLines();
        }, () => { /* The shortcut can retry or show an expired comparison. */ });
      }
    }
    if (!markers?.size) return false;
    const rows = document.createDocumentFragment();
    for (let n = first + 1; n <= last; n++) {
      if (n > first + 1) rows.append("\n");
      const marker = markers.get(n);
      if (!marker) { rows.append(String(n)); continue; }
      const row = node("span", "change-marker", n);
      row.dataset.kind = marker.kind;
      row.dataset.line = n;
      row.title = labels[marker.kind] + " · View change";
      rows.append(row);
    }
    el("gutter").replaceChildren(rows);
    return true;
  }

  function counts({ added, removed }) {
    const text = node("span", "change-counts");
    const plus = node("span", "change-add", "+" + added), minus = node("span", "change-remove", "−" + removed);
    plus.title = added + " lines added";
    minus.title = removed + " lines removed";
    text.append(plus, minus);
    return text;
  }

  function mark(row, path) {
    const kind = changes.get(path)?.kind;
    if (!kind) return;
    const badge = node("span", "change-badge", labels[kind][0]);
    badge.dataset.kind = kind;
    badge.title = labels[kind];
    badge.setAttribute("aria-label", labels[kind]);
    row.append(badge);
  }

  function empty(title, message) {
    const panel = el("change-empty");
    panel.querySelector("h3").textContent = title;
    panel.querySelector("p").textContent = message;
    panel.hidden = false;
    diff.hidden = el("change-tools").hidden = true;
    diff.replaceChildren();
    lines = null;
    blocks = [];
  }

  function position(index, scroll) {
    current = index;
    el("change-position").textContent = "Change " + (index + 1) + " of " + blocks.length;
    el("change-prev").disabled = el("change-next").disabled = blocks.length < 2;
    if (scroll) {
      const block = blocks[index];
      diff.scrollTop += block.getBoundingClientRect().top - diff.getBoundingClientRect().top - 80;
      block.focus({ preventScroll:true });
    }
  }

  // Align contiguous replacement groups for a split view. Blank cells have
  // no line number so an absent row never looks like an actual empty line.
  function renderDiff() {
    if (!lines) return;
    const paired = split && !narrow.matches;
    el("change-split").setAttribute("aria-pressed", String(paired));
    el("change-unified").setAttribute("aria-pressed", String(!paired));
    const rows = diffRows(node, lines, paired);
    blocks = rows.blocks;
    if (!blocks.length) return empty("No changed lines", "This file has no visible text differences.");
    diff.classList.toggle("split", paired);
    diff.replaceChildren(rows.content);
    el("change-empty").hidden = true;
    diff.hidden = el("change-tools").hidden = false;
    if (!current) diff.scrollTop = 0;
    position(current, current > 0);
  }

  async function select(file, focus = false, group = 0) {
    const id = ++detail;
    selected = file;
    current = group;
    for (const row of list.children) row.setAttribute("aria-current", String(row.dataset.path === file.path));
    el("change-heading").hidden = false;
    el("change-path").textContent = el("change-path").title = file.path;
    el("change-kind").dataset.kind = file.kind;
    el("change-kind").textContent = labels[file.kind];
    el("change-counts").replaceChildren(...(file.reason ? [] : [counts(file)]));
    el("change-open").hidden = file.kind === "deleted";
    const doc = owner().state.docs.get(file.path);
    el("change-open").lastChild.textContent = doc && (doc.fresh || doc.text !== doc.base) ? "Open draft" : "Open file";
    if (focus) {
      pane.classList.add("detail");
      if (narrow.matches) el("change-path").focus();
    }
    if (file.reason) return empty("Preview unavailable", file.reason);
    empty("Loading changes…", "");
    try {
      const response = await readDiff(file);
      if (id !== detail) return;
      lines = response.diff;
      renderDiff();
    } catch (error) {
      if (id !== detail) return;
      empty(error.status === 409 ? "Refresh this comparison" : "Couldn’t load changes", error.message);
    }
  }

  function showList(previous, group = 0) {
    const rows = document.createDocumentFragment();
    let added = 0, removed = 0;
    for (const file of changes.values()) {
      const row = node("button");
      row.dataset.path = row.title = file.path;
      row.dataset.kind = file.kind;
      mark(row, file.path);
      const slash = file.path.lastIndexOf("/");
      const name = node("span", "change-name");
      name.append(node("bdi", "", file.path.slice(slash + 1)));
      if (slash !== -1) name.append(node("small", "", file.path.slice(0, slash)));
      row.append(name);
      if (!file.reason) {
        row.append(counts(file));
        added += file.added;
        removed += file.removed;
      }
      row.onclick = () => select(file, true);
      rows.append(row);
    }
    list.replaceChildren(rows);
    el("changes-summary").replaceChildren(changes.size + (changes.size === 1 ? " file" : " files"), counts({added,removed}));
    if (!changes.size) {
      const title = snapshot.partial ? "No changes found in scanned files" : "No saved changes";
      const help = snapshot.scope === "editor" ? "Run a task or save an edit to see it here. For older work, compare against an original folder."
        : snapshot.scope === "task" ? "No saved text edits were found during the latest task." : "Compared files have the same text.";
      return prompt(title, help);
    }
    select(changes.get(previous) || snapshot.files[0], false, group);
  }

  function prompt(title, text) {
    pane.classList.remove("detail");
    status.append(node("span", "change-hint", title + ". " + text));
    empty(title, text);
  }

  function clearDetails() {
    ++detail;
    list.replaceChildren();
    el("changes-summary").replaceChildren();
    el("change-heading").hidden = true;
    el("change-path").textContent = el("change-path").title = "";
    selected = null;
    empty("", "");
  }

  async function folders(id) {
    reference.disabled = true;
    reference.replaceChildren(new Option("Choose a project…", ""));
    const data = await api("projects", undefined, { signal:owner().controller.signal });
    if (id !== scan) return;
    for (const project of data.projects) {
      if (project.id === owner().project.id || !project.available) continue;
      reference.add(new Option(project.name + " · " + project.path, project.id));
    }
    reference.disabled = reference.length === 1;
    changes.clear();
    renderTree();
    el("changes-count").textContent = "–";
    if (reference.disabled) prompt("Open an original folder first", "Add the original folder via Projects → Open folder. Then return here to compare.");
    else prompt("Choose an original folder", "Select an earlier copy of this project to see what changed.");
  }

  function refresh(requested = "", attempt = 0) {
    clearTimeout(retry);
    const id = ++scan, view = owner(), previous = selected?.path;
    mode = requested;
    const folder = requested === "folder";
    const ref = folder && reference.value;
    if (!folder) reference.replaceChildren();
    el("changes-choose").hidden = !folder;
    el("changes-refresh").disabled = true;
    el("changes-context").textContent = folder ? "Compare the original with this project on disk." : "";
    status.textContent = "";
    status.classList.remove("warning");
    cache.clear();
    snapshot = null;
    if (activeFile) renderLines();
    clearDetails();
    empty("Checking saved files…", "");
    // Serialize scans so a late reply can't invalidate a newer diff version.
    pending = pending.then(async () => {
      if (view !== owner()) return;
      try {
        if (folder && !ref) return await folders(id);
        const input = { scope:requested };
        if (folder) input.reference = ref;
        const result = await request("changes", input, view);
        if (id !== scan) return;
        snapshot = result;
        mode = result.scope;
        scope.querySelector('[value="task"]').disabled = !result.has_task;
        scope.value = result.scope;
        const task = result.scope === "task";
        el("changes-context").textContent = task ? "All saved edits during the latest subscription task, including outside edits."
          : folder ? "Original folder → " + view.project.name : "Saved edits since the editor first opened in this session.";
        changes = new Map(result.files.map(file => [file.path,file]));
        el("changes-count").textContent = changes.size;
        if (result.partial) {
          status.classList.add("warning");
          status.textContent = "Partial comparison. Some files exceeded scan limits or couldn’t be read.";
        }
        if (task && result.running) {
          status.textContent += " Task in progress. Refresh for the latest changes.";
          if (attempt < 5) retry = setTimeout(() => refresh("task", attempt + 1), 750);
        } else if (attempt) reloadTabs();
        renderTree();
        if (changes.has(view.state.path)) renderLines();
        if (!pane.hidden) showList(previous);
      } catch (error) {
        if (id !== scan) return;
        el("changes-count").textContent = "!";
        changes.clear();
        renderTree();
        prompt("Couldn’t compare files", error.message + " Try refreshing.");
      } finally {
        if (id === scan) el("changes-refresh").disabled = false;
      }
    });
  }

  function show(restore, file, group = 0) {
    if (!pane.hidden) return;
    afterClose = restore;
    pane.hidden = false;
    el("changes").setAttribute("aria-pressed", "true");
    el("changes-close").setAttribute("aria-pressed", "false");
    if (file && snapshot) {
      pane.classList.add("detail");
      showList(file.path, group);
    } else if (!el("changes-refresh").disabled) refresh(mode);
    reloadTabs();
    if (file) el("change-path").focus();
    else scope.focus();
  }

  function hide(restore = true) {
    if (pane.hidden) return;
    pane.hidden = true;
    pane.classList.remove("detail");
    el("changes").setAttribute("aria-pressed", "false");
    el("changes-close").setAttribute("aria-pressed", "true");
    clearDetails();
    renderLines();
    el("changes").focus();
    if (restore) afterClose?.();
    afterClose = undefined;
  }

  function leave() {
    ++scan;
    clearTimeout(retry);
    pending = Promise.resolve();
    afterClose = undefined;
    hide();
    clearDetails();
    scope.value = "editor";
    scope.querySelector('[value="task"]').disabled = true;
    reference.replaceChildren();
    changes.clear();
    cache.clear();
    clearGutter();
    status.textContent = el("changes-context").textContent = "";
    el("changes-count").textContent = "…";
    snapshot = null;
    mode = "";
  }

  function files() {
    pane.classList.remove("detail");
    (list.querySelector('[aria-current="true"]') || scope).focus();
  }

  function bind() {
    shortcut.onclick = () => show(undefined, activeFile);
    el("gutter").onclick = event => {
      const marker = markers?.get(Number(event.target.dataset.line));
      if (marker) show(undefined, activeFile, marker.group);
    };
    el("changes").onclick = () => show();
    el("changes-close").onclick = hide;
    el("change-files").onclick = files;
    el("changes-refresh").onclick = () => { refresh(scope.value); reloadTabs(); };
    el("change-open").onclick = () => {
      const path = selected.path;
      hide();
      openFile(path);
    };
    scope.onchange = () => refresh(scope.value);
    reference.onchange = () => refresh("folder");
    el("change-unified").onclick = () => { split = false; renderDiff(); };
    el("change-split").onclick = () => { split = true; renderDiff(); };
    narrow.addEventListener("change", () => {
      renderDiff();
      // The selected file can disappear with its sidebar at this breakpoint.
      // Keep keyboard navigation, including Escape, inside the visible pane.
      if (pane.hidden || $("studio").querySelector("dialog[open]")) return;
      if (document.activeElement === document.body || !document.activeElement.getClientRects().length) {
        if (pane.classList.contains("detail") && selected) el("change-path").focus();
        else files();
      }
    });
    el("change-prev").onclick = () => position((current + blocks.length - 1) % blocks.length, true);
    el("change-next").onclick = () => position((current + 1) % blocks.length, true);
    $("studio").addEventListener("keydown", event => {
      if (pane.hidden || event.isComposing || event.key !== "Escape" || $("studio").querySelector("dialog[open]")) return;
      event.preventDefault();
      if (narrow.matches && pane.classList.contains("detail")) files();
      else hide();
    });
  }

  return { bind, refresh, show, leave, mark, paintGutter, hide };
}
