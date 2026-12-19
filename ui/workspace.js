import { createProviders, providerName, providerIsLocal } from "./providers.js";

// Each transcript lives only in this tab. A model selection is a snapshot of the
// destination and account revision the user approved, never the gateway pin.
export function createWorkspace(ui) {
  const { $, node, icon, button, iconButton, tag, api, toast, copy, openConfirm, navigate, refresh } = ui;
  const providers = createProviders(ui, {
    getCatalog: () => catalog,
    isVisible: () => visible,
    load,
    showPicker,
    update: request,
  });
  let catalog = null;
  let visible = false;
  let openProviders = false;
  let loading = 0;
  let gatewayKey = "";
  let session = new AbortController();
  let project = null;
  let threads = [];
  const scoped = () => threads.filter(thread => thread.project === project?.id);
  let current;
  let switching;
  let timer;
  let retryTimer;
  let checking;
  let pendingCheck;
  const autoChecks = new Map();

  function showError(id, text) {
    $(id).hidden = !text;
    $(id).textContent = text || "";
  }

  function request(operation, body, signal = session.signal) {
    return api("workspace/" + operation, body, { signal });
  }

  async function load() {
    const serial = ++loading;
    const signal = session.signal;
    try {
      const result = await api("workspace", undefined, { signal });
      if (signal.aborted || serial !== loading) return;
      catalog = { ...result, models: result.models || [], accounts: result.accounts || [] };
      $("chat-banner").hidden = true;
      if ($("chat-picker-retry")) showError("chat-picker-error", "");
      if (!current) newThread(defaultModel(), false);
      renderControls();
      if ($("chat-picker").open) renderModels();
      providers.sync();
      if (visible && openProviders) {
        openProviders = false;
        if (!document.querySelector(".chat-dialog[open]")) providers.show();
      }
      scheduleAvailability();
      schedule();
    } catch (error) {
      if (signal.aborted || serial !== loading) return;
      $("chat-banner").hidden = false;
      $("chat-banner").querySelector("span").textContent = "Couldn’t refresh your models. " + error.message;
      $("chat-loading").hidden = true;
      if (!catalog) $("chat-providers").disabled = true;
      if ($("chat-picker").open) renderModels();
      providers.offline();
      openProviders = false;
      schedule();
    }
  }

  // A rate window expiring only warrants a new local snapshot. Never replay
  // the failed turn, run a check, or ask the provider to refresh its catalog.
  function scheduleAvailability() {
    clearTimeout(retryTimer);
    if (!visible) return;
    const now = Date.now();
    let next = Infinity;
    for (const { health } of catalog.models) {
      if (health?.state !== "limited") continue;
      const retry = Date.parse(health.retry_at);
      if (retry > now) next = Math.min(next, retry);
    }
    if (Number.isFinite(next)) retryTimer = setTimeout(load, Math.min(next - now + 100, 2147483647));
  }

  function schedule() {
    clearTimeout(timer);
    if (!visible || !catalog) return;
    timer = setTimeout(() => {
      if (catalog.login?.pending) load();
      else autoRefresh();
    }, catalog.login?.pending ? 2000 : 60000);
  }

  // Refresh only opted-in providers. Never let a failed sync turn into a tight retry loop.
  async function autoRefresh() {
    const now = Date.now();
    if (visible && !document.hidden && !catalog?.login?.pending) {
      for (const account of catalog?.accounts || []) {
        const provider = account.provider;
        if (!visible || document.hidden || !catalog) break;
        if (!account.auto || (catalog.local_only && !providerIsLocal(provider))) continue;
        if (now - Date.parse(account.updated) < 6 * 3600000 || now - (autoChecks.get(provider) || 0) < 900000) continue;
        autoChecks.set(provider, now);
        const signal = session.signal;
        try { await request("refresh", { provider }); }
        catch { /* Account status carries the provider-specific cause. */ }
        if (signal.aborted) return;
        await load();
      }
    }
    schedule();
  }

  function setVisible(active) {
    if (visible === active) return;
    visible = active;
    if (active) {
      $("chat-loading").hidden = Boolean(catalog);
      load().then(autoRefresh);
    } else {
      clearTimeout(timer);
      clearTimeout(retryTimer);
      pendingCheck = null;
      openProviders = false;
      for (const dialog of document.querySelectorAll(".chat-dialog[open]")) dialog.close();
    }
  }

  function sync(state) {
    const key = JSON.stringify([state.local_only, state.models]);
    if (gatewayKey !== key && visible) load();
    gatewayKey = key;
  }

  function reset() {
    setVisible(false);
    session.abort();
    session = new AbortController();
    providers.reset();
    for (const thread of threads) thread.send?.abort();
    project = null;
    $("chat-file-input").value = "";
    threads = [];
    current = switching = catalog = null;
    checking = pendingCheck = null;
    gatewayKey = "";
    autoChecks.clear();
    for (const id of ["chat-input", "chat-search"]) $(id).value = "";
    for (const id of ["chat-log", "chat-threads", "chat-destination", "chat-target", "chat-context", "chat-options", "chat-welcome-title", "chat-welcome-copy", "chat-count"]) $(id).replaceChildren();
    $("chat-choose").querySelector("span").textContent = "Choose model";
    showError("chat-error", "");
    showError("chat-picker-error", "");
    showError("chat-check-status", "");
    $("chat-check-target").replaceChildren();
    $("chat-check-cost").replaceChildren();
    $("chat-banner").hidden = $("chat-welcome").hidden = $("chat-log").hidden = true;
    renderControls();
  }

  function usable(model) {
    return ["ready", "discovered"].includes(model?.status) &&
      (model.provider === "demo" || model.local || !catalog.local_only);
  }

  function defaultModel() {
    return catalog.models.find(model => model.provider === "demo") || catalog.models.find(usable);
  }

  function same(a, b) {
    return Boolean(a && b && a.id === b.id && a.revision === b.revision);
  }

  function selected() {
    return catalog?.models.find(model => same(model, current?.model));
  }

  function destination(model) {
    if (model.provider === "demo") return "Simulation · No provider request";
    if (model.provider === "chatgpt") return "Using ChatGPT plan";
    const place = model.destination || providerName(model.provider);
    return model.local ? "Local · " + place : place + " · API charges may apply";
  }

  function latency(ms) {
    return ms >= 1000 ? (ms / 1000).toFixed(1) + " s" : Math.round(ms) + " ms";
  }

  function timestamp(value, seconds = false) {
    const date = new Date(value);
    if (!Number.isFinite(date.getTime())) return "";
    const today = new Date();
    const format = {hour:"numeric", minute:"2-digit"};
    if (seconds) format.second = "2-digit";
    if (date.toDateString() !== today.toDateString()) Object.assign(format, {month:"short", day:"numeric"});
    if (date.getFullYear() !== today.getFullYear()) format.year = "numeric";
    return date.toLocaleString(undefined, format);
  }

  function replyStatus(health, compact = false) {
    const { state, checked_at, last_success, retry_at, latency_ms } = health;
    const [symbol, label, evidence] = {
      untested: ["search", "Catalog checked", "Reply untested"],
      ready: ["check", "Replied", timestamp(last_success || checked_at)],
      issue: ["info", "Reply failed", timestamp(checked_at)],
      stale: ["clock", "Outdated", last_success && "Last reply " + timestamp(last_success)],
      limited: ["clock", "Rate limited", retry_at && "Wait until " + timestamp(retry_at, true)],
      blocked: ["lock", "Blocked"],
      unavailable: ["info", "Unavailable"],
    }[state] || ["info", "Unknown"];
    const status = node("span", "chat-health");
    status.dataset.state = state;
    const summary = node("span");
    summary.append(icon(symbol), label);
    status.append(summary);
    const info = [evidence];
    if (!compact && state === "ready" && Number.isFinite(latency_ms)) info.push(latency(latency_ms));
    if (!compact && state === "issue" && last_success) info.push("Last reply " + timestamp(last_success));
    if (info.some(Boolean)) status.append(node("span", "", info.filter(Boolean).join(" · ")));
    return status;
  }

  function recovery(model) {
    if (!model || model.provider === "demo") return;
    const action = model.health?.action;
    let control;
    if (["usage", "billing"].includes(action) && model.provider === "chatgpt") {
      control = providers.usageLink();
    } else if (action === "billing" && model.provider === "anthropic") {
      control = node("a", "chat-usage", "Claude billing");
      control.href = "https://platform.claude.com/settings/billing";
      control.target = "_blank";
      control.rel = "noopener noreferrer";
    } else if (model.provider === "saved" && !usable(model)) {
      control = button("Open Models", "bare small", "", () => {
        $("chat-picker").close();
        navigate("models");
      });
    } else if (["provider", "refresh", "policy", "usage", "billing"].includes(action)) {
      control = button(action === "policy" ? "Review policy" : "Manage provider", "bare small", "", () => {
        $("chat-picker").close();
        providers.show(model.provider);
      });
    }
    control?.classList.add("chat-recovery");
    return control;
  }

  function newThread(model = selected() || defaultModel(), focus = true) {
    const thread = { model, project: project?.id, draft: "", messages: [] };
    threads.unshift(thread);
    selectThread(thread, focus);
  }

  function selectThread(thread, focus = true) {
    if (!threads.includes(thread) || thread.project !== project?.id) return;
    for (const sibling of scoped()) sibling.lastSelected = sibling === thread;
    current = thread;
    $("chat-input").value = thread.draft;
    renderTranscript();
    renderControls();
    if (focus) $("chat-input").focus();
  }

  function showThreads() {
    const list = $("chat-threads");
    list.replaceChildren();
    for (const thread of scoped()) {
      const title = thread.messages[0]?.content || thread.draft.trim() || "New chat";
      const row = node("div", "chat-list-row");
      const open = button("", "chat-open", "chat", () => {
        $("chat-list").close();
        selectThread(thread);
      });
      const detail = node("span");
      detail.append(node("strong", "", title.slice(0, 80)), node("small", "", (thread.draft ? "Draft · " : "") + (thread.model?.label || "No model")));
      open.append(detail);
      if (thread === current) {
        open.setAttribute("aria-current", "true");
        open.append(icon("check"));
      }
      const remove = iconButton("Delete chat " + title.slice(0, 30), "trash", () => {
        openConfirm("Delete this chat?", ["This removes its messages and draft from this tab."], "Delete chat", () => {
          threads = threads.filter(t => t !== thread);
          if (!scoped().length) newThread(defaultModel(), false);
          else if (current === thread) selectThread(scoped()[0], false);
          renderControls();
          showThreads();
        }, true);
      });
      remove.classList.add("remove");
      row.append(open, remove);
      list.append(row);
    }
    if (!$("chat-list").open) $("chat-list").showModal();
  }

  function renderControls() {
    const model = selected();
    const busy = Boolean(current?.send);
    const draft = current?.draft.trim();
    const chosen = $("chat-choose");
    const isDemo = model?.provider === "demo";
    const empty = current && !current.messages.length && !busy;
    const haveOther = catalog?.models.some(m => m.provider !== "demo" && usable(m));
    $("chat-loading").hidden = Boolean(catalog);
    $("chat-count").textContent = scoped().length;
    $("chat-project-bar").hidden = $("chat-add-file").hidden = !project;
    $("chat-project-chip").replaceChildren(icon("folder"), project?.name || "");
    $("chat-add-file").disabled = !current || busy;
    showError("chat-file-review", !busy && draft && current?.fileNotice || "");
    $("chat-history").disabled = $("chat-new").disabled = chosen.disabled = !current || busy;
    $("chat-providers").disabled = !catalog || busy;
    $("chat-input").disabled = !current || busy;
    $("chat-stop").hidden = !busy;
    $("chat-send").hidden = busy;
    $("chat-send").disabled = !draft || busy || !usable(model);
    chosen.querySelector("span").textContent = model?.label || "Choose model";
    chosen.title = model ? "Change model · " + model.model : "Choose a model";
    const dest = $("chat-destination");
    dest.replaceChildren();
    if (model) dest.append(icon(isDemo || model.local ? "cpu" : "globe"), node("span", "", destination(model)));
    if (model?.provider === "chatgpt" && !current.planWarning) dest.append(providers.usageLink());
    if (model?.health) dest.append(replyStatus(model.health, true));
    const unavailable = current && !usable(model) ? model?.detail || "This model is unavailable or has changed. Choose a model to continue." : "";
    showError("chat-error", current?.error || unavailable);
    if (!busy && (current?.sendFailed || unavailable)) {
      const actions = node("div", "chat-recovery-actions");
      if (current.planWarning) {
        $("chat-error").append(" Check your ChatGPT allowance before retrying.");
        actions.append(providers.usageLink());
      } else {
        const fix = recovery(model);
        if (fix) actions.append(fix);
      }
      actions.append(button("Choose another model", "bare small", "models", () => showPicker()));
      $("chat-error").append(actions);
    }
    $("chat-welcome").hidden = !empty;
    $("chat-log").hidden = !current || empty;
    if (!empty) return;
    const demo = isDemo && !haveOther;
    $("chat-welcome-title").textContent = demo ? "Start a conversation" : usable(model) && !isDemo ? "Chat with " + model.label : "Which model would you like to use?";
    $("chat-welcome-copy").textContent = demo
      ? "Connect an account or discover models on this device. You can also try a simulated reply with no setup."
      : isDemo ? "Choose a model for this chat. Your other chats and connected apps keep their own models."
      : usable(model) ? "Your messages go to this model when you send. You can switch at any time."
      : "Choose an available model or connect a new provider.";
    $("chat-connect").hidden = !demo && (haveOther || usable(model));
    $("chat-browse").hidden = demo;
    $("chat-try").hidden = !isDemo || Boolean(draft);
  }

  function renderTranscript() {
    const log = $("chat-log");
    log.replaceChildren();
    const messages = [...current.messages];
    if (current.send) messages.push({ role: "user", content: current.draft });
    for (const message of messages) {
      const el = node("article", "chat-turn chat-" + message.role);
      const header = node("header");
      header.append(node("strong", "", message.label || "You"), iconButton("Copy message", "copy", () => copy(message.content)));
      el.append(header, node("div", "chat-text", message.content));
      log.append(el);
    }
    if (current.send) log.append(node("p", "chat-pending", "Waiting for " + current.model.label + "…"));
    requestAnimationFrame(() => { log.scrollTop = log.scrollHeight; });
  }

  async function send(event) {
    event.preventDefault();
    const model = selected();
    if (current?.send || !current?.draft.trim() || !usable(model)) return;
    const thread = current;
    if (thread.project !== project?.id || !threads.includes(thread)) return;
    const user = { role: "user", content: thread.draft };
    const messages = thread.messages.map(({ role, content }) => ({ role, content })).concat(user);
    const encoder = new TextEncoder();
    if (messages.length > 64 || messages.reduce((n, m) => n + encoder.encode(m.content).length, 0) > 65536) {
      thread.error = "This chat exceeds 64 messages or 64 KiB. Shorten your message or start a new chat. Your draft is still here.";
      renderControls();
      return;
    }
    const operation = thread.send = new AbortController();
    thread.error = "";
    thread.sendFailed = false;
    thread.planWarning = false;
    $("chat-input").value = "";
    renderControls();
    renderTranscript();
    $("chat-stop").focus({ preventScroll: true });
    try {
      const result = await request("send", { id: model.id, revision: model.revision, messages }, operation.signal);
      operation.signal.throwIfAborted();
      if (!threads.includes(thread)) return;
      thread.messages.push(user, { role: "assistant", label: model.label, content: result.text });
      thread.draft = "";
      thread.fileNotice = "";
    } catch (error) {
      thread.error = operation.signal.aborted ? "Stopped. Your draft is here. The provider may have processed the request." : error.message;
      thread.sendFailed = !operation.signal.aborted;
      thread.planWarning = model.provider === "chatgpt" && !operation.signal.aborted &&
        ["subscription_sharing_usage_limit_exceeded", "insufficient_quota"].includes(error.code);
    } finally {
      thread.send = null;
      if (thread === current) {
        const shouldFocus = document.activeElement === $("chat-stop");
        selectThread(thread, shouldFocus && visible);
        load();
      }
    }
  }

  function showPicker(filter = "") {
    $("chat-search").value = filter;
    showError("chat-picker-error", "");
    if (!checking) showError("chat-check-status", "");
    renderModels();
    $("chat-picker").showModal();
    $("chat-search").focus();
    $("chat-options").scrollTop = 0;
    // Another tab may have started a rate wait since we last opened the picker.
    load();
  }

  function choose(model) {
    if (!usable(model)) return;
    $("chat-picker").close();
    if (current.messages.length && !same(current.model, model)) {
      switching = model;
      $("chat-target").textContent = model.label + " · " + destination(model);
      $("chat-context").textContent = "Start fresh to leave this chat and its draft here. If you share history, your next send will include all " + current.messages.length + " previous messages with the new model.";
      $("chat-transfer").showModal();
      return;
    }
    current.model = model;
    current.error = "";
    current.sendFailed = false;
    current.planWarning = false;
    selectThread(current);
  }

  async function favorite(model, trigger) {
    trigger.disabled = true;
    const signal = session.signal;
    try {
      await request("favorite", { id: model.id });
      if (signal.aborted) return;
      await load();
      const row = [...$("chat-options").children].find(el => el.dataset.model === model.id);
      row?.querySelector(".chat-star")?.focus();
    } catch (error) {
      if (!signal.aborted) showError("chat-picker-error", error.message);
    } finally { trigger.disabled = false; }
  }

  function addToGateway(model) {
    openConfirm("Add " + model.label + " to the gateway?", [
      destination(model),
      "Saves this connection in Models. You’ll need to verify it before using it with apps. Your gateway pin stays the same.",
    ], "Add to gateway", async () => {
      const signal = session.signal;
      await request("add", { id: model.id, revision: model.revision });
      if (signal.aborted) return;
      await refresh(true);
      if (signal.aborted) return;
      $("chat-picker").close();
      navigate("models");
      toast("Connection added. Verify it before use.");
    });
  }

  function canCheck(model) {
    return usable(model) && model.health?.can_check && Boolean(model.health.check_id);
  }

  function confirmCheck(model) {
    if (checking || !canCheck(model) || !$("chat-banner").hidden) return;
    pendingCheck = model;
    const names = model.label === model.model ? model.label : model.label + " (" + model.model + ")";
    $("chat-check-target").textContent = names + " · " + providerName(model.provider);
    $("chat-check-cost").textContent = model.provider === "chatgpt"
      ? "This uses your ChatGPT plan allowance or approved credits."
      : model.local ? "The test goes to " + model.destination + ". Your runtime controls its own network access."
      : "This goes to " + model.destination + ". API charges may apply.";
    $("chat-check").showModal();
  }

  async function checkReply() {
    const model = pendingCheck;
    if (!model || checking || !visible || !$("chat-check").open || !$("chat-picker").open) return;
    pendingCheck = null;
    $("chat-check").close();
    const latest = catalog.models.find(m => same(m, model));
    if (!canCheck(latest) || latest.health.check_id !== model.health.check_id || !$("chat-banner").hidden) {
      showError("chat-picker-error", "This connection changed. Review the model before checking again.");
      return;
    }
    const signal = session.signal;
    checking = model;
    showError("chat-picker-error", "");
    const progress = $("chat-check-status");
    progress.className = "";
    showError("chat-check-status", "Checking " + model.label + "…");
    renderModels();
    try {
      // Only send the approved snapshot. This request never includes a turn.
      const result = await request("check", {
        id: model.id, revision: model.revision, confirm: true, check_id: model.health.check_id,
      });
      if (signal.aborted) return;
      if (!result.ok) throw new Error("No reply confirmed.");
      progress.className = "success";
      progress.textContent = model.label + " replied" + (Number.isFinite(result.latency_ms) ? " in " + latency(result.latency_ms) : "") + ".";
    } catch (error) {
      if (signal.aborted) return;
      progress.className = "failure";
      progress.textContent = model.label + " · " + error.message;
    } finally {
      if (!signal.aborted) {
        await load();
        if (!signal.aborted) {
          checking = null;
          if ($("chat-picker").open) renderModels();
        }
      }
    }
  }

  function updateScrollCue() {
    const list = $("chat-options");
    const last = list.lastElementChild;
    list.classList.toggle("has-more", Boolean(last && last.getBoundingClientRect().bottom > list.getBoundingClientRect().bottom + 1));
  }

  function renderModels() {
    const list = $("chat-options");
    const active = document.activeElement;
    const focused = active.closest("#chat-options [data-model]")?.dataset.model;
    if (!$("chat-banner").hidden) {
      showError("chat-picker-error", "Model status may be out of date. ");
      const retry = button("Reload status", "subtle small", "refresh", load);
      retry.id = "chat-picker-retry";
      $("chat-picker-error").append(retry);
    }
    const query = $("chat-search").value.trim().toLowerCase();
    const groups = new Map([["Favorites", []]]);
    for (const m of catalog.models) {
      const name = providerName(m.provider);
      if (![name, m.provider, m.label, m.model, m.protocol].some(s => String(s).toLowerCase().includes(query))) continue;
      const group = m.favorite ? "Favorites" : name;
      if (!groups.has(group)) groups.set(group, []);
      groups.get(group).push(m);
    }
    const rows = document.createDocumentFragment();
    for (const [name, models] of groups) {
      if (!models.length) continue;
      rows.append(node("h3", "chat-section", name));
      for (const m of models) {
        const row = node("div", "chat-list-row");
        row.dataset.model = m.id;
        const pick = button("", "chat-pick", "", () => choose(m));
        const text = node("span", "chat-model-name");
        const title = node("span", "chat-model-title");
        title.append(node("strong", "", m.label));
        if (m.fresh) title.append(tag("New", "pinned"));
        if (m.favorite) title.append(node("span", "chat-model-provider", providerName(m.provider)));
        if (same(current.model, m)) {
          title.append(icon("check"));
          pick.setAttribute("aria-current", "true");
        }
        text.append(title);
        if (m.provider !== "demo" && m.label !== m.model) text.append(node("small", "", m.model));
        if (m.health) text.append(replyStatus(m.health));
        if (m.detail) text.append(node("small", "", m.detail));
        pick.append(text);
        if (m.provider === "demo") pick.append(tag("Simulated", "simulated"));
        else if (!m.health) {
          const status = { ready: "Ready", blocked: "Blocked", unavailable: "Unavailable", discovered: "Discovered" }[m.status] || m.status;
          pick.append(tag(status, m.status === "ready" ? "local" : usable(m) ? "" : "pending"));
        }
        pick.disabled = !usable(m);
        row.append(pick);
        const fix = recovery(m);
        if (fix) row.append(fix);
        if (canCheck(m)) {
          const pending = same(checking, m);
          const check = button(pending ? "Checking…" : "Check reply", "small chat-check-reply", "activity", () => confirmCheck(m));
          check.setAttribute("aria-label", (pending ? "Checking " : "Check reply for ") + m.label + " · " + providerName(m.provider));
          check.setAttribute("aria-haspopup", "dialog");
          if (checking || !$("chat-banner").hidden) check.setAttribute("aria-disabled", "true");
          row.append(check);
        }
        if (!["saved", "demo", "chatgpt"].includes(m.provider) && usable(m)) {
          const add = iconButton("Add " + m.label + " to gateway", "plus", () => addToGateway(m));
          add.classList.add("chat-export");
          row.append(add);
        }
        const star = iconButton((m.favorite ? "Unfavorite " : "Favorite ") + m.label, "star", event => favorite(m, event.currentTarget));
        star.classList.add("chat-star");
        star.setAttribute("aria-pressed", String(!!m.favorite));
        row.append(star);
        rows.append(row);
      }
    }
    if (!rows.childElementCount) rows.append(node("p", "chat-empty", "No matching models. Try another name or connect a provider."));
    list.replaceChildren(rows);
    if (focused) {
      const row = [...list.children].find(el => el.dataset.model === focused);
      const control = ["chat-pick", "chat-star", "chat-export", "chat-check-reply", "chat-recovery"].find(c => active.classList.contains(c));
      const target = row?.querySelector("." + control + ":not(:disabled)") || row?.querySelector(".chat-recovery, .chat-star") || $("chat-search");
      target.focus({preventScroll:true});
      target.scrollIntoView({block:"nearest"});
    }
    updateScrollCue();
  }

  function setProject(next) {
    if (next?.id === project?.id) return;
    for (const id of ["chat-list", "chat-transfer", "chat-check", "chat-picker"]) {
      if ($(id).open) $(id).close();
    }
    switching = pendingCheck = null;
    project = next;
    current = scoped().find(t => t.lastSelected) || scoped()[0];
    if (current) selectThread(current, false);
    else if (catalog) newThread(defaultModel(), false);
    else {
      $("chat-log").replaceChildren();
      $("chat-input").value = "";
      renderControls();
    }
  }

  function forgetProject(id) {
    for (const thread of threads.filter(t => t.project === id)) thread.send?.abort();
    threads = threads.filter(t => t.project !== id);
    if (project?.id === id) setProject(null);
  }

  async function addFile(event) {
    const input = event.target, file = input.files[0], thread = current;
    input.value = "";
    if (!file || !project || !thread || thread.send) return;
    try {
      if (file.size > 24 * 1024) throw new Error("Choose a text file of 24 KiB or less.");
      if (file.name.startsWith(".") || /^(?:auth|control)\.json$/i.test(file.name) || /(?:secret|credential|passwd|password|token|private[-_]?key|id_(?:rsa|dsa|ecdsa|ed25519)|^env(?:$|[._-])|\.(?:env|pem|key|p12|pfx|kdbx|jks|keystore)$)/i.test(file.name)) {
        throw new Error("Choose a visible text file without credentials.");
      }
      let text;
      try { text = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer()); }
      catch { throw new Error("Choose a UTF-8 text file."); }
      if (/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/.test(text)) throw new Error("Choose a plain text file.");
      if (/-----BEGIN [^-]*PRIVATE KEY-----|(?:sk-(?:ant-|proj-)?[a-z0-9_-]{16,}|gh[pousr]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|AKIA[A-Z0-9]{16}|AIza[a-zA-Z0-9_-]{20,}|(?:llmr_|admin_)[a-zA-Z0-9_-]{8,})|(?:api[_-]?key|access[_-]?token|password|client[_-]?secret)["']?\s*[:=]\s*["']?[^\s"'{}]{6,}/i.test(text)) {
        throw new Error("This file appears to contain credentials. Choose a different file.");
      }
      if (/data:(?:text\/(?:html|javascript)|application\/(?:javascript|wasm|x-msdownload))[,;]/i.test(text)) {
        throw new Error("Choose a text file without embedded executable data.");
      }
      if (thread !== current || thread.project !== project?.id || thread.send) return;
      thread.draft += (thread.draft ? "\n\n" : "") + file.name + "\n" + text;
      $("chat-input").value = thread.draft;
      thread.fileNotice = file.name + " added to your draft. Review the text before sending.";
      showError("chat-file-review", thread.fileNotice);
      $("chat-input").dispatchEvent(new Event("input"));
      $("chat-input").focus();
    } catch (error) {
      if (thread === current) showError("chat-error", error.message);
    }
  }

  function bind() {
    $("chat-project-chip").onclick = () => ui.openTool("chat", project);
    $("chat-exit-project").onclick = () => { setProject(null); $("chat-input").focus(); };
    $("chat-add-file").onclick = () => $("chat-file-input").click();
    $("chat-file-input").onchange = addFile;
    for (const tool of ["claude", "codex"]) $("chat-tool-" + tool).onclick = () => {
      $("chat-picker").close();
      ui.openTool(tool, project);
    };
    renderControls();
    providers.bind();
    $("chat-check-confirm").onclick = checkReply;
    $("chat-check").onclose = () => { pendingCheck = null; };
    $("chat-options").addEventListener("scroll", updateScrollCue, { passive: true });
    new ResizeObserver(updateScrollCue).observe($("chat-options"));
    $("chat-choose").onclick = $("chat-browse").onclick = () => showPicker();
    $("chat-connect").onclick = $("chat-providers").onclick = () => providers.show();
    $("project-providers").onclick = () => { openProviders = true; navigate("chat"); };
    $("chat-more").onclick = () => {
      $("chat-picker").close();
      providers.show();
    };
    $("chat-retry").onclick = load;
    $("chat-search").oninput = () => { renderModels(); $("chat-options").scrollTop = 0; };
    $("chat-search").onkeydown = event => {
      if (event.key === "ArrowDown" || event.key === "Enter") {
        event.preventDefault();
        const match = $("chat-options").querySelector(".chat-pick:enabled");
        if (event.key === "Enter") match?.click();
        else match?.focus();
      }
    };
    $("chat-transfer").onclose = () => { switching = null; };
    $("chat-fresh").onclick = () => {
      $("chat-transfer").close();
      newThread(switching);
    };
    $("chat-share").onclick = () => {
      current.model = switching;
      current.error = "";
      current.sendFailed = false;
      current.planWarning = false;
      $("chat-transfer").close();
      selectThread(current);
    };
    $("chat-new").onclick = () => newThread();
    $("chat-history").onclick = showThreads;
    $("chat-try").onclick = () => {
      if (selected()?.provider !== "demo" || current.draft.trim()) return;
      current.draft = $("chat-input").value = "Show me how the local demo works.";
      $("chat-composer").requestSubmit();
    };
    $("chat-composer").onsubmit = send;
    $("chat-stop").onclick = () => current?.send?.abort();
    $("chat-input").oninput = event => {
      current.draft = event.target.value;
      if (!current.draft.trim()) {
        current.fileNotice = "";
        showError("chat-file-review", "");
      }
      if (!current.planWarning) {
        current.error = "";
        current.sendFailed = false;
      }
      $("chat-send").disabled = !current.draft.trim() || !usable(selected());
      $("chat-try").hidden = selected()?.provider !== "demo" || Boolean(current.draft.trim());
      if (!current.planWarning && usable(selected())) showError("chat-error", "");
    };
    $("chat-input").onkeydown = event => {
      if (event.key === "Enter" && !event.isComposing && !event.shiftKey) {
        event.preventDefault();
        $("chat-composer").requestSubmit();
      }
    };
    document.addEventListener("visibilitychange", () => {
      if (visible && !document.hidden) load().then(autoRefresh);
    });
  }

  return { bind, reset, setVisible, sync, setProject, forgetProject };
}
