const names = { codex: "Codex", claude: "Claude", user: "You" };
const phases = {
  open: "Opening", respond: "Response", critique: "Critique", conclude: "Final answer",
  independent: "First take", rebut: "Rebuttal", check: "Check", direct: "Direct reply",
};
const modes = {
  quick: ["open", "respond"],
  discuss: ["open", "critique", "conclude"],
  independent: ["independent", "independent", "conclude"],
  debate: ["open", "critique", "rebut", "check", "conclude"],
};
const samples = {
  architecture: "Our small team needs a background job queue. Should we start with a database table or a dedicated broker? Compare reliability, cost and operational work, then recommend a starting point.",
  review: "We plan to replace our sign-in system over a weekend and move everyone at once. Find the biggest risks and suggest a safer rollout with a rollback plan.",
};
const mention = /^\s*@(both|claude|codex|chatgpt)(?=[\s,:]|$)[\s,:]*/i;
const other = tool => tool === "codex" ? "claude" : "codex";
const title = mode => mode[0].toUpperCase() + mode.slice(1);
const length = value => Array.from(value).length;

function plan(room, text) {
  const target = text.match(mention)?.[1].toLowerCase();
  if (target && target !== "both") return [{ tool: target === "chatgpt" ? "codex" : target, phase: "direct" }];
  return modes[room.mode].map((phase, i) => ({ tool: i % 2 ? other(room.lead) : room.lead, phase }));
}

function explain(mode, lead) {
  const a = names[lead], b = names[other(lead)];
  return {
    quick: a + " opens, then " + b + " responds.",
    discuss: a + " proposes an answer, " + b + " critiques it and " + a + " gives the final answer.",
    independent: "Each gives a first take without seeing the other’s. Then " + a + " combines both answers.",
    debate: a + " opens, " + b + " challenges it, then they respond and check the argument before " + a + " concludes.",
  }[mode];
}

export function renderSubscriptions(tools, node, icon, status, checking) {
  tools.replaceChildren();
  const stateLabels = { signed_in: "Signed in", signed_out: "Sign in needed", missing: "Not installed", unknown: "Unverified" };
  for (const tool of ["codex", "claude"]) {
    const account = status?.tools?.find(t => t.name === tool);
    const label = tool === "codex" ? "Codex" : "Claude Code";
    const item = node("div", "group-tool");
    const info = node("div");
    const detail = node("small", "", checking ? "Checking…" : stateLabels[account?.state] || "Unavailable");
    if (!checking && account?.state === "signed_in") {
      const subscription = tool === "codex" ? account.billing === "ChatGPT" : /^Claude (Pro|Max|Ultra|Team|Enterprise)$/.test(account.billing);
      if (subscription) {
        detail.className = "signed-in";
        if (tool === "claude") detail.append(node("span", "", " · " + account.billing));
      } else {
        detail.className = "ineligible";
        detail.textContent = account.billing === "API key" ? "API key blocked" : "Check plan";
      }
    }
    const heading = node("strong", "", label);
    if (tool === "codex") heading.append(node("span", "", " · ChatGPT"));
    info.append(heading, detail);
    const mark = node("span", "group-mark " + tool);
    mark.append(icon(tool));
    item.append(mark, info);
    tools.append(item);
  }
}

// One in-memory controller per signed-in session. A run belongs to its original
// room even when a different room (or another page) is on screen.
export function createGroups({ $, node, icon, iconButton, api, copy, confirmPolicy, refresh, navigate, openAgents }) {
  const prompt = $("group-prompt"), log = $("group-log");
  const mentions = [...$("group-composer").querySelectorAll("[data-mention]")];
  const drafts = new Map(), warnings = new Map(), skipped = new Map(), positions = new Map();
  let session = new AbortController(), rooms = [], active = "", visible = false;
  let status, statusError = "", localOnly = false, checking = false, loaded = false;
  let run, stopping = "", editing, saving = false, listRequest = 0, statusRequest = 0, poll;
  let shownID, shownMessages = [];
  const current = () => rooms.find(room => room.id === active);
  const running = () => rooms.find(room => room.id === run?.id || room.running);
  const revision = ({ id, version }) => ({ id, version });
  const canSend = () => status?.ready && status.can_launch && !status.local_only && !localOnly && !checking;
  function replace(room) {
    const index = rooms.findIndex(r => r.id === room.id);
    if (index < 0) rooms.unshift(room);
    else rooms[index] = room;
  }

  function message(id, text = "") {
    if ($(id).textContent !== text) $(id).textContent = text;
    $(id).hidden = !text;
  }

  function mark(tool) {
    const el = node("span", "group-mark " + tool);
    el.append(icon(tool));
    return el;
  }

  function readiness() {
    const tools = $("group-tools");
    renderSubscriptions(tools, node, icon, status, checking);
    const local = localOnly || status?.local_only;
    let reason = statusError;
    if (local) reason = "Local only blocks group chat. Hosted access lets both providers receive your text.";
    else if (!checking && !canSend() && !reason) reason = status?.reason || "Sign in to both coding tools in Projects, then refresh here.";
    $("group-policy").hidden = !localOnly;
    $("group-guidance").hidden = !reason;
    $("group-reason").textContent = reason;
    $("group-refresh").disabled = checking;
    $("group-refresh").setAttribute("aria-busy", String(checking));
    $("group-status").classList.toggle("needs-setup", Boolean(reason));
    controls();
  }

  async function checkStatus() {
    const request = ++statusRequest, signal = session.signal;
    statusError = "";
    checking = true;
    readiness();
    try {
      const result = await api("groups/status", undefined, { signal });
      if (signal.aborted || request !== statusRequest) return;
      status = result;
      if (Boolean(status.local_only) !== localOnly) await refresh();
    } catch (error) {
      if (signal.aborted || request !== statusRequest) return;
      status = undefined;
      statusError = "Couldn’t check readiness. " + error.message;
    } finally {
      if (!signal.aborted && request === statusRequest) {
        checking = false;
        readiness();
      }
    }
  }

  function schedule() {
    clearTimeout(poll);
    // A different tab may own the stream. Only observe its saved messages.
    if (visible && !run && running()) poll = setTimeout(load, 1800);
  }

  async function load() {
    if (run || saving) return;
    clearTimeout(poll);
    const request = ++listRequest, signal = session.signal;
    try {
      const result = await api("groups", undefined, { signal });
      if (signal.aborted || request !== listRequest) return;
      rooms = result.rooms || [];
      for (const map of [drafts, warnings, skipped, positions]) {
        for (const id of map.keys()) if (!rooms.some(r => r.id === id)) map.delete(id);
      }
      loaded = true;
      message("group-load-error");
      select(current()?.id || rooms[0]?.id || "");
    } catch (error) {
      if (signal.aborted || request !== listRequest) return;
      message("group-load-error", "Couldn’t load your groups. " + error.message + " Use Refresh to check again.");
      $("group-loading").hidden = true;
    } finally {
      if (request === listRequest && !signal.aborted) schedule();
    }
  }

  function select(id) {
    if (active !== id) {
      if (active && current()) positions.set(active, atBottom() ? null : log.scrollTop);
      active = id;
      prompt.value = drafts.get(id) || "";
    }
    render();
  }

  function renderList() {
    const list = $("group-rooms"), picker = $("group-picker");
    const focused = document.activeElement?.dataset.room, scroll = list.scrollTop;
    list.replaceChildren();
    picker.replaceChildren();
    $("group-total").textContent = rooms.length + " / 10";
    for (const room of rooms) {
      const btn = node("button");
      btn.type = "button";
      btn.dataset.room = room.id;
      btn.title = room.name;
      if (room.id === active) btn.setAttribute("aria-current", "true");
      btn.append(node("strong", "", room.name), node("small", "", summary(room)));
      btn.onclick = () => select(room.id);
      list.append(btn);
      picker.add(new Option(room.name, room.id, false, room.id === active));
      if (room.id === focused) btn.focus({ preventScroll: true });
    }
    list.scrollTop = scroll;
  }

  function summary(room) {
    const n = room.messages?.length || 0;
    const detail = running()?.id === room.id ? "In progress" : drafts.get(room.id) ? "Draft" : n + (n === 1 ? " message" : " messages");
    return title(room.mode) + " · " + detail;
  }

  // Treat the transcript as plain text. Only complete, fenced blocks opt in to
  // code styling. No links, markup or media in a reply get interpreted.
  function body(text) {
    const result = node("div", "group-text");
    let start = 0;
    for (const match of text.matchAll(/^```[^\r\n`]*\r?\n([\s\S]*?)^```[ \t]*\r?$/gm)) {
      if (match.index > start) result.append(text.slice(start, match.index).trimEnd());
      const block = node("pre", "", match[1].trimEnd());
      block.tabIndex = 0;
      result.append(block);
      start = match.index + match[0].length;
    }
    if (start < text.length) result.append(text.slice(start).replace(/^\r?\n/, ""));
    return result;
  }

  function turn({ author, phase, text }) {
    const article = node("article", "group-turn");
    article.dataset.author = author;
    article.dataset.phase = phase || "";
    const header = node("header");
    if (author !== "user") header.append(mark(author));
    header.append(node("strong", "", names[author]));
    if (phase) header.append(node("small", "", phases[phase] || phase));
    const draft = iconButton("Use this message in Native agents", "agents", () => openAgents(text));
    draft.classList.add("group-to-agents");
    draft.append(node("span", "", "Use as task"));
    header.append(draft);
    if (author !== "user") {
      const action = iconButton("Copy " + names[author] + " reply", "copy", () => copy(text));
      action.dataset.copyReply = "";
      header.append(action);
    }
    article.append(header, body(text));
    return article;
  }

  const atBottom = () => log.scrollHeight - log.clientHeight - log.scrollTop < 48;
  function follow() {
    $("group-latest").hidden = atBottom() || !shownMessages.length;
  }

  function transcript(room) {
    const messages = room.messages || [], changed = shownID !== room.id;
    const followNew = !changed && atBottom();
    const reset = changed || shownMessages.some((m, i) =>
      m.text !== messages[i]?.text || m.author !== messages[i].author || m.phase !== messages[i].phase);
    $("group-starters").hidden = Boolean(messages.length);
    log.hidden = !messages.length;
    if (reset) log.replaceChildren();
    for (const item of messages.slice(reset ? 0 : shownMessages.length)) log.append(turn(item));
    shownID = room.id;
    shownMessages = messages.slice();
    if (changed) log.scrollTop = positions.get(room.id) ?? log.scrollHeight;
    else if (followNew) log.scrollTop = log.scrollHeight;
    follow();
  }

  function order(room, steps, live) {
    const direct = steps.length === 1;
    $("group-starting-mode").textContent = direct
      ? names[steps[0].tool] + " will reply once. Start with @both to bring the group back in."
      : explain(room.mode, room.lead);
    $("group-mode-label").textContent = direct ? "Direct · 1 turn" : title(room.mode) + " · " + steps.length + " turns";
    const list = $("group-order");
    list.replaceChildren();
    for (const [i, { tool, phase }] of steps.entries()) {
      const item = node("li", tool);
      if (live?.index === i + 1 && i >= live.done) item.setAttribute("aria-current", "step");
      const number = node("span", "group-step-number", i + 1);
      number.setAttribute("aria-hidden", "true");
      if (i < live?.done) {
        item.classList.add("done");
        number.replaceChildren(icon("check"));
      }
      item.append(number, node("span", "", names[tool]), node("small", "", phases[phase] || phase));
      list.append(item);
    }
    $("group-steps").classList.toggle("long", steps.length > 3);
    const audience = direct
      ? names[steps[0].tool] + " gets your message and recent history. Both can see this exchange later."
      : "Codex and Claude receive your message and recent history.";
    $("group-audience").textContent = audience;
  }

  function progress(room) {
    if (run?.id === room.id) return run;
    if (!room.running) return;
    // Another tab owns the stream. Its latest user message fixes the order,
    // regardless of mentions being typed in this tab.
    const last = room.messages.findLastIndex(m => m.author === "user");
    if (last < 0) return;
    const done = room.messages.length - last - 1;
    return { steps: plan(room, room.messages[last].text), index: done + 1, done, started: true };
  }

  function controls() {
    const room = current();
    if (!room) return;
    const live = progress(room);
    const busy = running();
    const text = prompt.value, size = length(text);
    const steps = plan(room, text);
    order(room, live?.steps || steps, live);
    const target = text.match(mention)?.[1].toLowerCase();
    const invalidMention = !target && text.trimStart().startsWith("@");
    for (const button of mentions) {
      button.setAttribute("aria-pressed", String(button.dataset.mention === (target === "chatgpt" ? "codex" : target)));
      button.disabled = Boolean(live && !live.started);
    }
    $("group-edit").disabled = $("group-delete").disabled = busy?.id === active || saving;
    const full = (room.messages?.length || 0) + 1 + steps.length > 60;
    const empty = !text.replace(mention, "").trim();
    $("group-count").textContent = size >= 3500 ? size + " / 4000" : "";
    $("group-count").classList.toggle("over", size > 4000);
    prompt.readOnly = Boolean(live && !live.started);
    $("group-send").disabled = Boolean(empty || invalidMention || size > 4000 || saving || full || busy || !canSend());
    let note = warnings.get(active) || room.notice || "";
    if (note === $("group-reason").textContent) note = "";
    if (skipped.has(active)) note += " The last exchange left out " + skipped.get(active) + (skipped.get(active) === 1 ? " older message." : " older messages.");
    if (full && !live) note = "This exchange would exceed 60 messages. Try a shorter mode or start a new group.";
    if (target && empty) note = "Add a message after the mention.";
    if (invalidMention) note = "Start with @codex, @chatgpt, @claude or @both, then add your message.";
    if (size > 4000) note = "Shorten your message to 4,000 characters or fewer.";
    message("group-notice", note.trim());

    $("group-running").hidden = !busy;
    if (busy) {
      const step = live?.steps[live.index - 1];
      const who = busy.id !== active ? "Running in “" + busy.name + "”" :
        !live ? "This group is running in another tab." :
        step ? names[step.tool] + " is replying · Turn " + live.index + " of " + live.steps.length + (run ? "" : " in another tab") :
        live.done ? "Finishing…" : "Starting…";
      message("group-progress", stopping ? "Stopping…" : who);
      $("group-stop").disabled = Boolean(stopping);
      $("group-stop").title = "Stop “" + busy.name + "”";
    }
  }

  function render() {
    const room = current();
    $("group-loading").hidden = loaded;
    $("group-start").hidden = !loaded || Boolean(room);
    $("group-layout").hidden = !room;
    const add = $("group-new"), home = room ? $("group-head") : $("group-first");
    if (add.parentNode !== home) home.append(add);
    add.disabled = saving || rooms.length >= 10;
    add.title = rooms.length >= 10 ? "Delete a group to create another. This session has 10 groups." : "Create a group";
    if (!room) {
      shownID = undefined;
      shownMessages = [];
      for (const id of ["group-title", "group-rooms", "group-log", "group-picker", "group-notice", "group-progress"]) $(id).replaceChildren();
      return;
    }
    $("group-title").textContent = $("group-title").title = room.name;
    renderList();
    controls();
    transcript(room);
  }

  function explainSettings() {
    $("group-mode-help").textContent = explain($("group-mode").value, $("group-lead").value);
  }

  function settings(room) {
    editing = room && revision(room);
    $("group-settings-title").textContent = room ? "Edit group" : "New group";
    $("group-save").textContent = room ? "Save changes" : "Create group";
    $("group-mode").value = room?.mode || "discuss";
    $("group-lead").value = room?.lead || "codex";
    let next = rooms.length + 1;
    while (rooms.some(r => r.name.toLowerCase() === "discussion " + next)) next++;
    $("group-name").value = room?.name || "Discussion " + next;
    for (const tool of ["codex", "claude"]) $("group-" + tool + "-role").value = room?.[tool + "_role"] || "";
    message("group-form-error");
    explainSettings();
    $("group-settings").showModal();
    $("group-name").select();
  }

  function saveState(busy) {
    saving = busy;
    $("group-save").disabled = $("group-delete-confirm").disabled = busy;
    for (const input of $("group-form").elements) input.disabled = busy;
    $("group-delete-dialog").querySelector("[data-close]").disabled = busy;
  }

  async function save(remove = false) {
    if (saving) return;
    const dialog = remove ? $("group-delete-dialog") : $("group-settings");
    const errorID = remove ? "group-delete-error" : "group-form-error";
    const data = { ...editing };
    if (!remove) {
      for (const field of ["name", "mode", "lead", "codex_role", "claude_role"]) {
        const input = $("group-" + field.replace("_", "-"));
        const value = input.value.trim();
        if ((field === "name" && !value) || length(value) > 60) {
          message(errorID, "Use a name of 1–60 characters and keep each role to 60 characters or fewer.");
          input.focus();
          return;
        }
        data[field] = value;
      }
    }
    const signal = session.signal;
    saveState(true);
    message(errorID);
    ++listRequest;
    try {
      const result = await api("groups/" + (remove ? "delete" : editing ? "edit" : "create"), data, { signal });
      if (signal.aborted) return;
      if (remove) {
        rooms = rooms.filter(room => room.id !== data.id);
        for (const map of [drafts, warnings, skipped, positions]) map.delete(data.id);
      } else replace(result);
      dialog.close();
      saveState(false);
      message("group-load-error");
      select(remove ? rooms[0]?.id || "" : result.id);
      if (visible) (current() ? prompt : $("group-new")).focus();
    } catch (error) {
      if (signal.aborted) return;
      saveState(false);
      if (error.code !== "group_settings" && (error.status === 409 || error.status === 404)) {
        dialog.close();
        await load();
        if (!signal.aborted) message("group-load-error", error.message);
      } else message(errorID, error.message);
    } finally {
      if (!signal.aborted) schedule();
    }
  }

  function draft(value) {
    if (prompt.readOnly) return;
    prompt.value = value;
    updateDraft();
    prompt.focus();
  }

  function updateDraft() {
    if (prompt.value) drafts.set(active, prompt.value);
    else drafts.delete(active);
    const detail = $("group-rooms").querySelector("[aria-current] small");
    if (detail && current()) detail.textContent = summary(current());
    controls();
  }

  function receive(task, event) {
    const invalid = () => new Error("The reply stream was interrupted. Check the latest messages before sending again.");
    if (event.type === "alive") return;
    const room = rooms.find(r => r.id === task.id);
    if (!room || task.ended) throw invalid();
    if (event.type === "start") {
      if (task.started || event.room?.id !== task.id || !event.steps?.length) throw invalid();
      task.started = true;
      task.steps = event.steps;
      task.version = event.room.version;
      replace(event.room);
      drafts.delete(task.id);
      if (active === task.id) prompt.value = "";
      if (event.skipped > 0) skipped.set(task.id, event.skipped);
      else skipped.delete(task.id);
    } else if (!task.started) throw invalid();
    else if (event.type === "turn") {
      const step = task.steps[task.done];
      if (event.index !== task.done + 1 || !step || step.tool !== event.tool || step.phase !== event.phase) throw invalid();
      task.index = event.index;
    } else if (event.type === "reply") {
      if (event.index !== task.index || task.index !== task.done + 1 || event.message?.author !== task.steps[task.done]?.tool) throw invalid();
      room.messages.push(event.message);
      task.done = task.index;
    } else if (event.type === "end") {
      if (event.room?.id !== task.id || !["complete", "stopped", "failed", "timeout"].includes(event.state)) throw invalid();
      if (event.state === "complete" && task.done !== task.steps.length) throw invalid();
      task.ended = true;
      replace(event.room);
      warnings.delete(task.id);
      if (!event.room.notice && event.state !== "complete") {
        warnings.set(task.id, { failed: "The exchange failed.", stopped: "Stopped.", timeout: "The reply timed out." }[event.state]);
      }
    } else throw invalid();
    if (event.type === "turn") controls();
    else render();
  }

  async function consume(task, response) {
    const reader = response.body.pipeThrough(new TextDecoderStream("utf-8", { fatal: true })).getReader();
    let pending = "";
    try {
      while (!task.ended) {
        const { value, done } = await reader.read();
        task.controller.signal.throwIfAborted();
        if (done) {
          if (pending.trim()) receive(task, JSON.parse(pending));
          break;
        }
        const lines = (pending + value).split("\n");
        pending = lines.pop();
        for (const line of lines) if (line.trim()) receive(task, JSON.parse(line));
      }
      if (!task.ended) throw new Error("Connection closed before the exchange finished.");
    } finally {
      await reader.cancel().catch(() => {});
    }
  }

  async function send() {
    const room = current(), text = prompt.value;
    if (!room || $("group-send").disabled || running()) return;
    const task = { id: active, steps: plan(room, text), index: 0, done: 0, controller: new AbortController() };
    run = task;
    ++listRequest;
    warnings.delete(active);
    render();
    prompt.focus();
    log.scrollTop = log.scrollHeight;
    try {
      const response = await api("groups/send", { ...revision(room), text }, { raw: true, signal: task.controller.signal });
      await consume(task, response);
    } catch (error) {
      if (task !== run) return;
      warnings.set(task.id, task.controller.signal.aborted ? "Stopped. Check the conversation before sending again." :
        task.started || error instanceof SyntaxError ? "Connection interrupted. Check the latest messages before sending again." : error.message);
    } finally {
      if (task === run) {
        run = undefined;
        stopping = "";
        if (!task.ended) {
          // Resolve an uncertain/stale result before enabling another send.
          await load();
          if (visible) checkStatus();
        }
        render();
      }
    }
  }

  async function stop() {
    const room = running(), task = run, signal = session.signal;
    if (!room || stopping) return;
    stopping = room.id;
    controls();
    if (task && !task.started) {
      task.controller.abort();
      return;
    }
    try {
      await api("groups/stop", revision(task || room), { signal });
      if (!signal.aborted && !task) await load();
    } catch (error) {
      if (signal.aborted || run !== task) return;
      message("group-load-error", error.message);
      if (!task) await load();
      else stopping = "";
    } finally {
      if (!signal.aborted && !task && !run) stopping = "";
      if (!signal.aborted) controls();
    }
  }

  function bind() {
    $("group-new").onclick = () => settings();
    $("group-edit").onclick = () => settings(current());
    $("group-delete").onclick = () => {
      editing = revision(current());
      $("group-delete-copy").textContent = "“" + current().name + "” and its messages will be removed from this session. You can’t undo this.";
      message("group-delete-error");
      $("group-delete-dialog").showModal();
    };
    $("group-delete-confirm").onclick = () => save(true);
    for (const id of ["group-settings", "group-delete-dialog"]) {
      $(id).oncancel = event => { if (saving) event.preventDefault(); };
    }
    $("group-info").onclick = () => $("group-about").showModal();
    $("group-form").onsubmit = event => { event.preventDefault(); save(); };
    $("group-mode").onchange = $("group-lead").onchange = explainSettings;
    $("group-picker").onchange = event => select(event.target.value);
    $("group-refresh").onclick = () => { load(); checkStatus(); };
    $("group-projects").onclick = () => {
      navigate("projects");
      $("project-refresh-tools").focus();
      $("project-accounts").scrollIntoView({ block: "center" });
    };
    $("group-policy").onclick = () => { if (localOnly) confirmPolicy(); };
    for (const btn of $("group-starters").querySelectorAll("[data-sample]")) {
      btn.onclick = () => draft(prompt.value + (prompt.value.trim() ? "\n" : "") + samples[btn.dataset.sample]);
    }
    for (const btn of mentions) {
      btn.onclick = () => draft("@" + btn.dataset.mention + " " + prompt.value.replace(mention, "").trimStart());
    }
    prompt.oninput = updateDraft;
    prompt.onkeydown = event => {
      if (event.key !== "Enter" || event.shiftKey || event.isComposing || event.keyCode === 229) return;
      event.preventDefault();
      if (!event.repeat) send();
    };
    $("group-composer").onsubmit = event => { event.preventDefault(); send(); };
    $("group-stop").onclick = stop;
    log.onscroll = follow;
    new ResizeObserver(follow).observe(log);
    $("group-latest").onclick = () => { log.scrollTop = log.scrollHeight; log.focus(); };
  }

  function setVisible(value) {
    if (visible === value) return;
    visible = value;
    if (value) {
      load();
      checkStatus();
      if (current() && positions.get(active) == null) log.scrollTop = log.scrollHeight;
    } else {
      clearTimeout(poll);
      for (const dialog of $("groups").querySelectorAll("dialog[open]")) dialog.close();
    }
  }

  function sync(state) {
    const changed = localOnly !== Boolean(state?.local_only);
    localOnly = Boolean(state?.local_only);
    if (changed && visible) checkStatus();
  }

  function reset() {
    visible = false;
    clearTimeout(poll);
    session.abort();
    run?.controller.abort();
    session = new AbortController();
    for (const map of [drafts, warnings, skipped, positions]) map.clear();
    for (const dialog of $("groups").querySelectorAll("dialog[open]")) dialog.close();
    rooms = [];
    active = statusError = stopping = prompt.value = "";
    run = editing = status = undefined;
    loaded = checking = localOnly = false;
    saveState(false);
    $("group-form").reset();
    for (const id of ["group-load-error", "group-delete-error", "group-delete-copy", "group-form-error"]) message(id);
    $("group-delete-copy").hidden = false;
    $("group-title").title = $("group-stop").title = "";
    render();
    readiness();
  }

  return { bind, setVisible, sync, reset };
}
