import { createComparison } from "./compare.js";
import { createLab } from "./lab.js";
import { createRollout } from "./rollout.js";
import { createOutcomes } from "./outcomes.js";
import { createPractice } from "./practice.js";
import { createProjects } from "./projects.js";
import { createWorkspace } from "./workspace.js";
import { createGroups } from "./groups.js";
import { createAgents } from "./agents.js";

const $ = (id) => document.getElementById(id);
const all = (selector, root = document) => [...root.querySelectorAll(selector)];
const pages = ["overview", "projects", "chat", "groups", "agents", "models", "compare", "rollout", "lab", "connect", "codex", "claude", "activity", "outcomes", "practice"];
let state = null;
let page = "overview";
let activeStream = null;
let editID = "";
let editingModel = null;
let confirmAction = null;
let snippetLanguage = "python";
let toastTimer = null;
let sessionExpired = false;
let visibleKey = false;
let busyRequests = 0;
let lastRenderedState = "";
let lastModelRender = "";
let lastReceiptRender = "";
let lastCodexRender = "";
let lastClaudeRender = "";
let claudeSelection = "";
let modelReturnPage = "models";
const lab = createLab({ $, node, api, number, duration, asDate });
const comparison = createComparison({ $, node, icon, button, tag, api, number, duration, cost, asDate, openConfirm, getState: () => state, openLab: id => { lab.selectRun(id); navigate("lab"); }, openRollout: () => navigate("rollout") });
const rollout = createRollout({ $, node, icon, button, tag, api, number, duration, cost, asDate, openConfirm, toast });
const outcomes = createOutcomes({ $, node, icon, button, tag, api, number, asDate, openConfirm, toast, copy });
const practice = createPractice({ $, node, icon, api, confirm: message => window.confirm(message), isSignedIn: () => Boolean(state && !sessionExpired) });
const projects = createProjects({ $, node, icon, button, iconButton, tag, api, toast, copy,
  openChat(project) { workspace.setProject(project); navigate("chat"); },
  openAgents(project) { agents.draft({ project }); },
  forgetChat(id) { workspace.forgetProject(id); agents.forget(id); },
});
const workspace = createWorkspace({ openTool(tool, project) { projects.fromChat(tool, project); navigate("projects"); }, $, node, icon, button, iconButton, tag, api, toast, copy, asDate, openConfirm, confirmPolicy, refresh, navigate });
const groups = createGroups({ $, node, icon, iconButton, api, copy, confirmPolicy, refresh, navigate,
  openAgents(task) { agents.draft({ task }); },
});
const agents = createAgents({ $, node, icon, api, copy, toast, confirmPolicy, refresh, navigate,
  openChanges(id) { projects.fromAgents(id); navigate("projects"); },
});

function node(tag, className, content) {
  const el = document.createElement(tag);
  if (className) el.className = className;
  if (content !== undefined) el.textContent = String(content);
  return el;
}

function icon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS(ns, "use");
  use.setAttribute("href", "#i-" + name);
  svg.appendChild(use);
  return svg;
}

function button(label, type, glyph, handler) {
  const el = node("button", "button " + type);
  el.type = "button";
  if (glyph) el.append(icon(glyph));
  el.append(document.createTextNode(label));
  el.addEventListener("click", handler);
  return el;
}

function iconButton(label, glyph, handler) {
  const el = node("button", "icon-button");
  el.type = "button";
  el.title = label;
  el.setAttribute("aria-label", label);
  el.append(icon(glyph));
  el.addEventListener("click", handler);
  return el;
}

function tag(text, tone = "") {
  return node("span", "tag " + tone, text);
}

function errorText(error) {
  return error instanceof Error ? error.message : "Something went wrong. Try again.";
}

class APIError extends Error {
  constructor(message, status = 0, code = "", decisionID = "") {
    super(message);
    this.status = status;
    this.code = code;
    this.decisionID = decisionID;
  }
}

async function api(path, body, options = {}) {
  const headers = new Headers(options.headers || {});
  if (body !== undefined) headers.set("Content-Type", "application/json");
  const response = await fetch("/admin/" + path, {
    method: body === undefined ? "GET" : "POST",
    body: body === undefined ? undefined : JSON.stringify(body),
    cache: "no-store",
    credentials: "same-origin",
    headers,
    signal: options.signal,
  }).catch(error => {
    options.signal?.throwIfAborted();
    if (!(error instanceof TypeError)) throw error;
    throw new APIError("Can’t reach the local LLMR server. Check that LLMR is running.", 0, "gateway_unreachable");
  });
  options.signal?.throwIfAborted();
  if (!response.ok) {
    let error;
    try { error = (await response.json()).error; } catch { /* non-JSON failure */ }
    options.signal?.throwIfAborted();
    if (response.status === 401 && path !== "login") showLogin("Your session expired. Sign in again.");
    throw new APIError(error?.message || `Gateway returned HTTP ${response.status}.`, response.status, error?.code, response.headers.get("X-LLMR-Decision-ID") || "");
  }
  if (options.raw) return response;
  return response.json();
}

function notice(message, isError = false) {
  $("global-message").textContent = message;
  $("global-message").className = "message" + (isError ? " error" : "");
  $("global-message").hidden = !message;
}

function toast(message) {
  clearTimeout(toastTimer);
  $("toast").textContent = message;
  $("toast").hidden = false;
  toastTimer = setTimeout(() => { $("toast").hidden = true; }, 2800);
}

function hideKey() {
  visibleKey = false;
  $("key-text").textContent = "••••••••••••••••";
  $("key-reveal").setAttribute("aria-pressed", "false");
  $("key-reveal").setAttribute("aria-label", "Reveal inference key");
}

function showLogin(error = "") {
  sessionExpired = true;
  confirmAction = null;
  comparison.reset();
  lab.reset();
  rollout.reset();
  outcomes.reset();
  practice.reset();
  workspace.reset();
  groups.reset();
  agents.reset();
  projects.reset();
  if (activeStream) activeStream.abort();
  for (const dialog of all("dialog[open]")) dialog.close();
  state = null;
  lastRenderedState = "";
  lastModelRender = "";
  lastReceiptRender = "";
  lastCodexRender = "";
  lastClaudeRender = "";
  claudeSelection = "";
  $("claude-model").replaceChildren();
  hideKey();
  $("model-secret").value = "";
  for (const id of ["model-list","recent-list","receipt-list","codex-session-list","codex-message","codex-options","codex-route-facts","codex-attention","codex-primary","claude-session-list","claude-message"]) $(id).replaceChildren();
  $("test-result").replaceChildren();
  $("test-result").hidden = true;
  $("test-prompt").value = "Say hello in one short sentence.";
  delete $("test-prompt").dataset.previousPrompt;
  $("loading").hidden = true;
  $("app").hidden = true;
  $("login").hidden = false;
  $("login-error").hidden = !error;
  $("login-error").textContent = error;
}

async function signIn(token, resume = false) {
  await api("login", resume ? { token, resume: true } : { token });
  sessionExpired = false;
  await refresh(true);
  $("admin-token").value = "";
  $("login").hidden = true;
  $("loading").hidden = true;
  $("app").hidden = false;
  navigateFromHash();
}

function applyHealth(healthy) {
  $("health-label").textContent = healthy ? "Gateway ready" : "Gateway unavailable";
  $("health-label").parentElement.classList.toggle("offline", !healthy);
}

async function refresh(force = false) {
  const next = await api("state");
  if (sessionExpired) return;
  state = next;
  const snapshot = JSON.stringify(next);
  if (force || snapshot !== lastRenderedState) {
    renderState();
    lastRenderedState = snapshot;
  }
  applyHealth(true);
}

function updateNav(alignActive = false) {
  const nav = document.querySelector(".navigation");
  if (alignActive && nav.scrollWidth > nav.clientWidth) {
    const active = nav.querySelector('[aria-current="page"]');
    if (active) {
      const bounds = nav.getBoundingClientRect(), link = active.getBoundingClientRect();
      if (link.left < bounds.left) nav.scrollLeft += link.left - bounds.left - 12;
      else if (link.right > bounds.right - 16) nav.scrollLeft += link.right - bounds.right + 16;
    }
  }
  nav.classList.toggle("more-links", nav.scrollLeft + nav.clientWidth < nav.scrollWidth - 1);
}

function navigate(target, updateHash = true) {
  if (!pages.includes(target)) target = "overview";
  if (target !== "agents" && agents.blockLeaving()) {
    if (location.hash !== "#agents") history.replaceState(null, "", "#agents");
    return;
  }
  if (target !== "connect") hideKey();
  const changed = target !== page;
  page = target;
  comparison.setVisible(target === "compare" && Boolean(state));
  for (const section of pages) $(section).hidden = section !== target;
  lab.setVisible(target === "lab" && Boolean(state));
  rollout.setVisible(target === "rollout" && Boolean(state));
  outcomes.setVisible(target === "outcomes" && Boolean(state));
  practice.setVisible(target === "practice" && Boolean(state));
  projects.setVisible(target === "projects" && Boolean(state));
  workspace.setVisible(target === "chat" && Boolean(state));
  groups.setVisible(target === "groups" && Boolean(state));
  agents.setVisible(target === "agents" && Boolean(state));
  for (const link of all("[data-page]")) {
    if (link.dataset.page === target) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  }
  updateNav(true);
  $("page-crumb").textContent = target === "agents" ? "Native agents" : target === "groups" ? "Group chat" : target === "lab" ? "Routing Lab" : target === "claude" ? "Claude Code" : target === "practice" ? "Practice setup" : target[0].toUpperCase() + target.slice(1);
  document.title = $("page-crumb").textContent + " · LLMR";
  if (updateHash && location.hash !== "#" + target) history.pushState(null, "", "#" + target);
  if (changed) {
    window.scrollTo(0, 0);
    $("main").focus({ preventScroll: true });
  }
}

function navigateFromHash() {
  const target = location.hash.slice(1);
  navigate(pages.includes(target) ? target : "overview", false);
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast("Copied to clipboard");
  } catch {
    toast("Clipboard unavailable. Select and copy the value manually.");
  }
}

function safeOrigin(value) {
  try { return new URL(value).origin; } catch { return String(value || "Unknown"); }
}

function duration(value) {
  if (value === undefined || value === null || !Number.isFinite(Number(value))) return "Unknown";
  return value >= 1000 ? (value / 1000).toFixed(2) + " s" : Math.max(0, value).toFixed(1) + " ms";
}

function cost(value) {
  if (value === undefined || value === null || !Number.isFinite(Number(value))) return "Unknown";
  if (Number(value) === 0) return "$0.00";
  return Number(value) < .01 ? "$" + Number(value).toFixed(6) : "$" + Number(value).toFixed(3);
}

function number(value) {
  if (value === undefined || value === null) return "Unknown";
  return Number.isFinite(Number(value)) ? Number(value).toLocaleString() : "Unknown";
}

function asDate(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "Unknown time" : date.toLocaleString(undefined, {
    month: "short", day: "numeric", hour: "numeric", minute: "2-digit",
  });
}

function statusLabel(status) {
  const labels = { completed: "Completed", failed: "Failed", interrupted: "Interrupted", blocked: "Blocked" };
  return labels[status] || "Unknown";
}

function currentModel() {
  return state?.models?.find((model) => model.id === state.pinned);
}

function modelReady(model) {
  return Boolean(model?.verified && !model.needs_key && (!state?.local_only || model.local || model.kind === "demo"));
}

function usesResponses(model) {
  return model?.protocol === "responses" && model?.kind !== "demo";
}

function usesMessages(model) {
  return model?.protocol === "messages" && model.kind !== "demo";
}

function protocolLabel(model) {
  return usesResponses(model) ? "Responses" : usesMessages(model) ? "Messages" : "Chat Completions";
}

function probeLimit(defaultLimit, model = currentModel()) {
  return Math.min(defaultLimit, model?.output_limit || defaultLimit);
}

function modelDescription(model) {
  if (!model) return "Choose a model";
  if (model.kind === "demo") return "Simulated · No inference";
  return model.local ? "Trusted loopback · " + safeOrigin(model.base_url) : "Hosted · " + safeOrigin(model.base_url);
}

function renderSetup(model) {
  const real = (state.models || []).filter(item => item.kind !== "demo");
  const demo = !model || model.kind === "demo";
  const setup = $("setup-entry");
  let title, detail, label, action;
  let kicker = "Getting started · 1 of 3";
  if (demo) {
    if (!real.length) {
      title = "Add your first real model";
      detail = "Add a connection to a model you run locally or a provider you trust.";
      label = "Add a model";
      action = "add";
    } else if (real.some(modelReady)) {
      title = "Choose a verified real model";
      detail = "Select a verified connection in Models to replace the simulated route.";
      label = "Choose model";
      action = "models";
    } else {
      title = "Verify a real model";
      detail = "Review the policy and credential, then verify your saved connection.";
      label = "Review models";
      action = "models";
    }
  } else if (!modelReady(model)) {
    kicker = "Connection needs attention";
    title = "Review your current model";
    detail = "Check the connection, credential and routing policy before testing.";
    label = "Review models";
    action = "models";
  } else {
    const latest = (state.receipts || []).find(receipt =>
      model.revision && receipt.model_id === model.id && receipt.model_revision === model.revision &&
      !receipt.demo && receipt.stream && !receipt.experiment &&
      (receipt.scope === "request" || receipt.scope === "session")
    );
    const appReady = Boolean((state.codex?.connected && state.codex.current && state.codex.ready && !state.codex.conflict) || (state.claude?.connected && state.claude.current && state.claude.ready));
    if (latest?.status === "completed") {
      kicker = appReady ? "Your gateway" : "Getting started · 3 of 3";
      title = appReady ? "A launcher connection is saved" : "Connect an app";
      detail = appReady ? "Review your client settings or run another gateway test." : "A recent request completed on this model. Open the client instructions to continue.";
      label = "Connection settings";
      action = "connect";
    } else {
      kicker = latest ? "Connection needs attention" : "Getting started · 2 of 3";
      title = latest ? "Review and test your route" : "Test your verified model";
      detail = latest ? "The most recent recorded request for this model did not complete." : "Send a short test to confirm the gateway can return a response.";
      label = "Go to test";
      action = "test";
    }
  }
  $("setup-kicker").textContent = kicker;
  $("setup-title").textContent = title;
  $("setup-detail").textContent = detail;
  $("setup-next-label").textContent = label;
  $("setup-next").dataset.action = action;
  setup.classList.toggle("is-compact", !demo);
  setup.hidden = false;
}

function renderState() {
  workspace.sync(state);
  groups.sync(state);
  agents.sync(state);
  const model = currentModel();
  renderSetup(model);
  const demo = model?.kind === "demo";
  const local = Boolean(model?.local);
  $("nav-count").textContent = (state.models || []).length;
  $("model-count").textContent = (state.models || []).length;
  $("overview-url").textContent = state.base_url;
  $("connect-url").textContent = state.base_url;
  $("dest-label").textContent = model?.label || "Choose a model";
  $("source-protocol").textContent = protocolLabel(model) + " client";
  $("dest-detail").textContent = modelDescription(model);
  $("dest-icon").setAttribute("href", local || demo ? "#i-cpu" : "#i-globe");
  $("route-kind").textContent = demo ? "Simulated" : local ? "Local route" : "Hosted route";
  $("route-kind").className = "tag " + (demo ? "simulated" : local ? "local" : "hosted");
  $("dest-indicator").textContent = modelReady(model) ? "Ready" : "Check setup";
  $("dest-indicator").classList.toggle("offline", !modelReady(model));
  $("route-note").textContent = demo
    ? "Try a simulated request before adding your first model."
    : modelReady(model) ? "Using your chosen model · Quality unverified." : "Check the connection or its credential before sending a request.";
  const profile = state.profile;
  const runningPilot = profile?.mode === "pilot";
  const pausedPilot = profile?.mode === "paused";
  const shadowPilot = profile?.mode === "shadow";
  $("overview-rollout").hidden = !(runningPilot || pausedPilot || shadowPilot);
  $("overview-route-mode").textContent = runningPilot ? `Invoice allocation · ${profile.percent}% challenger` : shadowPilot ? "Shadow forecast" : pausedPilot ? "Rollout paused · pin" : "Pinned routing";
  $("overview-route-description").textContent = runningPilot ? "The pin serves other jobs. Eligible invoice traffic also uses the challenger." : "Requests use the pinned model through the auto alias.";
  if (runningPilot || pausedPilot || shadowPilot) {
    const challenger = profile.candidate_label || profile.candidate;
    $("overview-rollout-title").textContent = runningPilot ? `Invoice rollout · ${profile.percent}% active` : pausedPilot ? "Invoice rollout paused" : "Invoice shadow forecast";
    $("overview-rollout-detail").textContent = runningPilot ? `${challenger} serves a stable ${profile.percent}% share of eligible invoice tasks. Review evidence and control expansion.` : pausedPilot ? (profile.reason || "New jobs use the pin. Review the previous rollout in Rollout.") : "The reference serves all requests while the gateway forecasts challenger selection.";
  }
  $("test-description").textContent = demo ? "Test the workflow without a provider or API key." : "Send a short streaming request to the pinned destination.";
  $("overview-undo").hidden = $("models-undo").hidden = !state.undo_available;
  $("overview-add-model").hidden = !demo || $("setup-next").dataset.action === "add";
  $("overview-policy").textContent = $("sidebar-policy-title").textContent = state.local_only ? "Local only" : "Hosted routes allowed";
  $("sidebar-policy-detail").textContent = state.local_only ? "Routes stay on trusted loopback endpoints." : "Your pinned hosted model may receive requests.";
  $("models-policy-title").textContent = $("overview-policy").textContent;
  $("models-policy-description").textContent = state.local_only
    ? "Only trusted loopback endpoints are eligible. LLMR cannot verify the runtime's own network access."
    : "Chat can contact providers you choose. Other apps use verified routes.";
  $("connect-dest").textContent = model?.label || "No selected model";
  $("connect-dest-description").textContent = demo ? "Simulated · No inference, no cost" : modelDescription(model) + " · Quality unverified";
  $("snippet-protocol").textContent = protocolLabel(model);
  $("snippet-foot").textContent = usesResponses(model)
    ? "This model accepts Responses. Chat Completions applications need a compatible Chat route."
    : "Configure the base URL, key and model alias in your existing SDK or environment.";
  $("chat-cli-panel").hidden = usesResponses(model) || usesMessages(model);
  if (usesMessages(model)) {
    $("snippet-foot").textContent = "Send to /v1/messages with anthropic-version: 2023-06-01. Either X-API-Key or Authorization: Bearer can carry the inference key.";
  }
  if (!activeStream) {
    const prompt = $("test-prompt");
    const fixedPrompt = "Reply with just the word ready.";
    if (usesMessages(model) && prompt.dataset.previousPrompt === undefined) {
      prompt.dataset.previousPrompt = prompt.value;
      prompt.value = fixedPrompt;
    } else if (!usesMessages(model) && prompt.dataset.previousPrompt !== undefined) {
      prompt.value = prompt.dataset.previousPrompt;
      delete prompt.dataset.previousPrompt;
    }
    prompt.readOnly = usesMessages(model);
  }
  $("receipt-count").textContent = (state.receipts || []).length + " recent";
  $("clear-history").disabled = !(state.receipts || []).length;
  if (!activeStream) $("send-test").disabled = !modelReady(model);
  const modelRender = JSON.stringify([state.models, state.pinned, state.local_only, state.claude?.id, state.claude?.connected]);
  if (modelRender !== lastModelRender) {
    renderModels();
    lastModelRender = modelRender;
  }
  const receiptRender = JSON.stringify(state.receipts);
  if (receiptRender !== lastReceiptRender) {
    renderRecent();
    renderReceipts();
    lastReceiptRender = receiptRender;
  }
  const codexRender = JSON.stringify([state.codex, state.sessions, state.models, state.pinned, state.local_only, state.receipts?.find(r => r.protocol === "responses")]);
  if (codexRender !== lastCodexRender) {
    renderCodex();
    lastCodexRender = codexRender;
  }
  const claudeRender = JSON.stringify([state.claude, state.models, state.local_only, state.sessions]);
  if (claudeRender !== lastClaudeRender) {
    renderClaude();
    lastClaudeRender = claudeRender;
  }
  renderSnippet();
}

function emptyState(title, copyText) {
  const section = node("div", "empty-state");
  const graphic = node("span", "empty-icon");
  graphic.append(icon("activity"));
  section.append(graphic, node("strong", "", title), node("p", "", copyText));
  return section;
}

function receiptIcon(receipt) {
  const el = node("span", "recent-icon " + (["completed", "failed", "interrupted", "blocked"].includes(receipt.status) ? receipt.status : ""));
  el.append(icon(receipt.status === "completed" ? "check" : receipt.status === "interrupted" ? "clock" : "info"));
  return el;
}

function renderRecent() {
  const list = $("recent-list");
  list.replaceChildren();
  const receipts = state.receipts || [];
  if (!receipts.length) {
    list.append(emptyState("No requests yet", "Send a test to see your first decision receipt."));
    return;
  }
  for (const receipt of receipts.slice(0, 3)) {
    const row = node("button", "recent-row");
    row.type = "button";
    const summary = node("div", "recent-name");
    summary.append(node("strong", "", receipt.label || receipt.model || "Request"), node("small", "", duration(receipt.total_ms) + " · " + asDate(receipt.at)));
    row.append(receiptIcon(receipt), summary, tag(statusLabel(receipt.status), receipt.status));
    row.addEventListener("click", () => openReceipt(receipt.id));
    list.append(row);
  }
}

function addFact(list, label, value) {
  const pair = node("div");
  pair.append(node("dt", "", label), node("dd", "", value ?? "Unknown"));
  list.append(pair);
}

function codexStep(step, title, detail, ready) {
  $("codex-" + step + "-status").textContent = title;
  $("codex-" + step + "-status").className = "tag " + (ready ? "completed" : "pending");
  $("codex-" + step + "-detail").textContent = detail;
  $("codex-step-" + step).classList.toggle("is-ready", ready);
}

function confirmCodexConnection(checkOnly = false) {
  const model = currentModel();
  if (!state?.codex?.ready || !usesResponses(model)) return;
  const destination = modelDescription(model);
  const details = [
    model.label + " · " + model.model + " · " + destination,
    state.local_only ? "Local only is active. Confirm the runtime's own network policy." : "Hosted routes are allowed by the current data policy.",
    responsesProbe,
  ];
  if (!checkOnly) details.push("Installs the named profile for the Codex CLI at " + (state.codex.profile || "llmr.config.toml") + " with web search disabled. Your default Codex settings remain available.");
  const selected = state.pinned;
  openConfirm(checkOnly ? "Check Codex connection?" : "Connect Codex?", details, checkOnly ? "Run checks" : "Connect profile", async () => {
    if (selected !== state?.pinned) throw new Error("The selected model changed. Review the current route first.");
    await action(checkOnly ? "codex/check" : "codex/connect", { id: selected }, checkOnly ? "Connection checks passed" : "Codex profile connected");
  });
}

function confirmCodexDisconnect() {
  openConfirm("Disconnect the Codex profile?", [
    "LLMR will remove its own unmodified named profile. Active Codex processes may retain their current configuration.",
    "Your default Codex settings and other profiles remain available.",
  ], "Disconnect", () => action("codex/disconnect", {}, "Codex profile disconnected"), true);
}

function confirmSessionEnd(session) {
  const agentName = session.protocol === "messages" ? "Claude Code" : "Codex";
  openConfirm("Close this session?", [
    session.label || session.model || session.id,
    "Check any outstanding tool effects in " + agentName + " before closing. The session will block further retries and keep uncertain charges.",
    "Start a fresh " + agentName + " thread when ready to continue.",
  ], "Close session", () => action("sessions/end", { id: session.id }, "Session closed"), true);
}

function renderCodex() {
  const codex = state.codex || {};
  const launcher = codex.launch_command || "llmr codex run";
  const previewCommand = launcher.replace(/ codex run(?= |$)/, " codex connect");
  const commands = {
    launch: launcher,
    exec: launcher + ' -- exec "Explain this project"',
    preview: previewCommand,
    apply: previewCommand + " -apply",
    disconnect: launcher.replace(/ codex run(?= |$)/, " codex disconnect"),
  };
  for (const [name, command] of Object.entries(commands)) {
    $("codex-" + name + "-text").textContent = command;
    $("codex-" + name + "-copy").dataset.copy = command;
  }
  const powerShell = launcher.startsWith("&");
  $("codex-shell").textContent = powerShell ? "POWERSHELL" : "TERMINAL";
  $("codex-shell-prompt").textContent = powerShell ? ">" : "$";
  $("codex-run-help").textContent = codex.launch_command
    ? "Run this command in your project directory. The launcher supplies a temporary launch key to that Codex process."
    : "Run in your project directory with llmr on your PATH. The launcher supplies a temporary launch key to that Codex process.";
  const model = currentModel();
  const profileName = (codex.profile || "llmr").split(/[\\/]/).pop();
  const installed = Boolean(codex.installed);
  const ready = Boolean(codex.ready && usesResponses(model) && modelReady(model));
  const connected = Boolean(codex.connected && !codex.conflict);
  const staleProfile = connected && codex.current === false;
  const healthy = installed && ready && connected && !staleProfile;
  const health = $("codex-health");
  health.textContent = codex.conflict ? "Profile conflict" : staleProfile ? "Profile needs update" : healthy ? "Connected" : "Setup required";
  health.className = "tag " + (healthy ? "completed" : "pending");
  codexStep("client", installed ? "Installed" : "Required", installed ? "Available on this device" : "Install Codex and add it to PATH", installed);
  codexStep("model", ready ? "Ready" : "Required", model && usesResponses(model) ? model.label + " · " + model.model : "Pin a verified Responses connection", ready);
  codexStep("profile", codex.conflict ? "Conflict" : staleProfile ? "Outdated" : connected ? "Connected" : "Pending", codex.conflict
    ? "Existing profile needs review"
    : staleProfile ? "Profile points to a different gateway address"
    : connected ? profileName + " · Ready to launch" : "Install a dedicated LLMR profile", connected && !staleProfile);
  const message = $("codex-message");
  message.textContent = codex.message || "";
  message.hidden = !message.textContent;
  message.classList.toggle("warning", Boolean(codex.conflict));
  $("codex-setup-message").textContent = healthy ? "Everything is ready for your next coding session." : "Complete these steps to route Codex through LLMR.";
  $("codex-run-note").textContent = healthy ? "Your profile is ready. Open a terminal in the project you want to work on." : "Complete the connection to use these commands.";
  const next = $("codex-primary");
  next.replaceChildren();
  const options = $("codex-options");
  options.replaceChildren();
  options.hidden = true;
  const candidateModels = (state.models || []).filter(usesResponses);
  if (codex.conflict) {
    next.append(node("strong", "", "Review the existing profile"), node("p", "", "Run the preview command for details. Resolve the conflict in your own Codex configuration before connecting again."));
    next.append(button("Copy preview command", "primary", "copy", () => copy(commands.preview)));
  } else if (staleProfile) {
    next.append(node("strong", "", "Update the profile"), node("p", "", "Disconnect the existing LLMR profile, then connect it to this gateway address."));
    next.append(button("Disconnect profile", "primary", "undo", confirmCodexDisconnect));
  } else if (!installed) {
    next.append(node("strong", "", "Install the Codex CLI"), node("p", "", "Make Codex available on PATH, then start LLMR from that environment."));
    next.append(button("Refresh setup", "subtle", "search", async () => {
      try { await refresh(true); toast("Setup refreshed"); }
      catch (error) { if (!sessionExpired) notice(errorText(error), true); }
    }));
  } else if (!ready && usesResponses(model) && !modelReady(model)) {
    next.append(node("strong", "", "Restore connection readiness"), node("p", "", "Review the selected model and its credential to verify the Responses route."));
    next.append(button("Review model", "primary", "arrow", () => navigate("models")));
  } else if (!ready) {
    next.append(node("strong", "", "Choose a Responses model"), node("p", "", candidateModels.length ? "Add a compatible endpoint or choose a saved model below." : "Add an endpoint that supports native Responses and streamed tool calls."));
    next.append(button("Add Responses model", "primary", "plus", () => openModel(null, "", "responses", "codex")));
    if (candidateModels.length) {
      options.hidden = false;
      options.append(node("h3", "", "Saved Responses models"));
      for (const candidate of candidateModels) {
        const row = node("div", "codex-candidate");
        const info = node("div", "codex-candidate-info");
        info.append(node("strong", "", candidate.label), node("p", "", candidate.model + " · " + safeOrigin(candidate.base_url)));
        const blocked = !candidate.local && state.local_only;
        const control = blocked
          ? button("Change policy", "subtle small", "shield", confirmPolicy)
          : candidate.needs_key
            ? button("Review", "subtle small", "edit", () => navigate("models"))
            : candidate.verified
              ? button("Use model", "subtle small", "arrow", () => confirmPin(candidate))
              : button("Verify", "subtle small", "check", () => confirmVerify(candidate));
        row.append(info, control);
        options.append(row);
      }
    }
  } else if (!connected) {
    next.append(node("strong", "", "Connect your profile"), node("p", "", "Run two short tool checks before installing the reversible profile."));
    next.append(button("Connect Codex", "primary", "connect", () => confirmCodexConnection()));
  } else {
    next.append(node("strong", "", "Ready when you are"), node("p", "", "Run the launch command in your project's terminal."));
    next.append(button("Copy launch command", "primary", "copy", () => copy(launcher)));
  }
  if (!staleProfile && (connected || (ready && installed && !codex.conflict))) {
    const controls = node("div", "codex-control-row");
    if (ready && installed) controls.append(button("Run checks", "subtle small", "check", () => confirmCodexConnection(true)));
    if (connected) controls.append(button("Disconnect profile", "bare small", "undo", confirmCodexDisconnect));
    next.append(controls);
  }
  const facts = $("codex-route-facts");
  facts.replaceChildren();
  const details = node("dl");
  addFact(details, "New sessions", ready ? model.label : "Awaiting Responses route");
  addFact(details, "Data policy", state.local_only ? "Local only" : "Hosted allowed");
  addFact(details, "Budget", ready && model.budget_usd ? cost(model.budget_usd) : "No custom cap");
  const latestCheck = state.receipts?.find(receipt => receipt.protocol === "responses" && receipt.scope === "check");
  if (latestCheck) addFact(details, "Latest check request", statusLabel(latestCheck.status) + " · " + asDate(latestCheck.at));
  facts.append(details);
  renderSessions();
  const attention = $("codex-attention");
  const paused = (state.sessions || []).filter(session => session.status === "paused" && session.protocol !== "messages");
  attention.replaceChildren();
  attention.hidden = !paused.length;
  if (paused.length) {
    const info = node("div", "row");
    info.append(icon("info"), node("strong", "", paused.length === 1 ? "A session needs your attention" : paused.length + " sessions need your attention"));
    attention.append(info, button("Review", "subtle small", "arrow", () => {
      const row = all(".session-row").find(item => item.dataset.session === String(paused[0].id));
      if (!row) return;
      row.open = true;
      row.scrollIntoView({ block: "nearest" });
      row.querySelector("summary").focus({ preventScroll: true });
    }));
  }
}

function selectedClaude() {
  return (state?.models || []).find(model => model.id === claudeSelection && usesMessages(model));
}

function confirmClaudeConnection(checkOnly = false) {
  const model = selectedClaude();
  if (!modelReady(model) || !usesMessages(model)) return;
  const target = model.model + " at " + safeOrigin(model.base_url);
  const details = checkOnly
    ? ["LLMR will check " + target + ".", messagesProbe]
    : ["Future Claude Code launches will use " + target + ".", model.local ? "This route uses a trusted loopback endpoint." : "Claude Code requests will be sent to the selected hosted provider.", "LLMR saves this choice independently of your default model pin and Codex profile. Connecting sends zero provider calls."];
  const title = checkOnly ? "Check " + model.label + "?" : "Connect Claude Code to " + model.label + "?";
  openConfirm(title, details, checkOnly ? "Run check" : "Connect launcher", () => action(checkOnly ? "claude/check" : "claude/connect", { id: model.id }, checkOnly ? "Connection check passed" : "Claude Code launcher connected"));
}

function confirmClaudeDisconnect() {
  if (!state?.claude?.connected) return;
  openConfirm("Disconnect Claude Code?", [
    "This revokes the LLMR launcher access for future requests. You can reconnect a verified Messages deployment at any time.",
    "Your Claude Code settings and saved login are preserved.",
  ], "Disconnect", () => action("claude/disconnect", { id: state.claude.id }, "Claude Code launcher disconnected"), true);
}

function renderClaude() {
  const claude = state.claude || {};
  const candidates = (state.models || []).filter(usesMessages);
  const select = $("claude-model");
  const bound = candidates.find(model => model.id === claude.id);
  const connected = Boolean(claude.connected);
  if (!candidates.some(model => model.id === claudeSelection)) {
    claudeSelection = bound?.id || candidates.find(modelReady)?.id || candidates[0]?.id || "";
  }
  const selected = selectedClaude();
  const options = candidates.map(model => {
    const option = node("option", "", model.label + (model.needs_key ? " · Credential required" : !model.verified ? " · Verify first" : !model.local && state.local_only ? " · Blocked by policy" : " · Verified"));
    option.value = model.id;
    return option;
  });
  const signature = JSON.stringify(options.map(option => [option.value, option.textContent]));
  if (select.dataset.signature !== signature || select.options.length === 0) {
    select.replaceChildren(...(options.length ? options : [node("option", "", "No Messages models yet")]));
    select.dataset.signature = signature;
  }
  select.disabled = !options.length;
  if (options.length) select.value = claudeSelection;
  const model = connected ? bound : selected;
  const ready = modelReady(selected);
  const current = Boolean(connected && claude.current && claude.ready && claude.installed && modelReady(bound));
  const stale = connected && !current;
  const changing = connected && selected?.id !== claude.id;
  const launcher = claude.launch_command || "llmr claude run";
  $("claude-launch-text").textContent = launcher;
  $("claude-oneshot-text").textContent = launcher + ' -- -p "Explain this project"';
  $("claude-oneshot-copy").dataset.copy = $("claude-oneshot-text").textContent;
  $("claude-oneshot-copy").disabled = !current || !claude.launch_command;
  $("claude-quick").firstChild.textContent = current && claude.launch_command ? "Copy launch command " : "Continue setup ";
  $("claude-launch-copy").disabled = !current || !claude.launch_command;
  $("claude-shell").textContent = launcher.startsWith("&") ? "POWERSHELL" : "TERMINAL";
  $("claude-shell-prompt").textContent = launcher.startsWith("&") ? ">" : "$";
  $("claude-health").textContent = stale ? "Action required" : current ? "Connected" : "Setup required";
  $("claude-health").className = "tag " + (current ? "completed" : "pending");
  $("claude-client-detail").textContent = claude.installed ? "Available on this device" : "Install Claude Code on PATH";
  $("claude-client-status").textContent = claude.installed ? "Installed" : "Required";
  $("claude-client-status").className = "tag " + (claude.installed ? "completed" : "pending");
  $("claude-route-state").textContent = stale ? "Needs attention" : current ? "Connected" : "Awaiting connection";
  $("claude-route-state").className = "tag " + (current ? "completed" : "pending");
  $("claude-route-label").textContent = model?.label || "Messages model";
  $("claude-route-detail").textContent = model ? model.model + " · " + safeOrigin(model.base_url) : "Choose a deployment";
  $("claude-dest-icon").setAttribute("href", model ? model.local ? "#i-cpu" : "#i-globe" : "#i-models");
  $("claude-route-status").textContent = modelReady(model) ? "Verified" : model ? "Unavailable" : "Awaiting model";
  $("claude-route-status").className = "tag " + (modelReady(model) ? "completed" : "pending");
  $("claude-boundary").textContent = model ? model.local ? "Trusted loopback" : "Hosted route" : "Awaiting model";
  $("claude-boundary").className = "tag " + (model ? model.local ? "local" : "hosted" : "");
  $("claude-path-note").textContent = stale ? "The saved connection needs attention before it can route new launches." : connected ? "Requests from new launches use the saved destination." : "Preview the route before saving a launcher connection.";
  $("claude-model-detail").textContent = selected ? selected.model + " · " + modelDescription(selected) : "Add an endpoint that implements the native Messages API.";
  const connect = $("claude-connect");
  connect.hidden = !selected || !claude.installed || !ready || (current && !changing);
  connect.querySelector("span").textContent = changing ? "Change destination" : stale ? "Reconnect launcher" : "Connect launcher";
  $("claude-check").hidden = !ready;
  $("claude-disconnect").hidden = !connected;
  $("claude-verify").hidden = !selected || selected.verified || selected.needs_key || (state.local_only && !selected.local);
  $("claude-review").hidden = !selected || (!selected.needs_key && (!state.local_only || selected.local));
  $("claude-review").firstChild.textContent = selected && state.local_only && !selected.local ? "Change policy " : "Review connection ";
  let title, detail;
  if (!claude.installed) {
    title = "Install Claude Code";
    detail = "Make the claude executable available on PATH, restart LLMR from that environment, then refresh this page.";
  } else if (!selected) {
    title = "Add a Messages model";
    detail = "Connect an Anthropic or compatible server and verify it before saving the launcher.";
  } else if (selected.needs_key) {
    title = "Restore the provider credential";
    detail = "Update this saved connection before verifying or reconnecting it.";
  } else if (!selected.local && state.local_only) {
    title = "Hosted destination is blocked";
    detail = "Choose a local Messages model or update your data policy before sending requests.";
  } else if (!selected.verified) {
    title = "Verify the connection";
    detail = "Confirm the Messages and tool exchange work before using this deployment.";
  } else if (changing) {
    title = "Change the launch destination";
    detail = "Confirm the selected deployment to direct future Claude Code launches to it.";
  } else if (stale) {
    title = "Restore the launcher";
    detail = "The saved destination needs attention. Review it, run a check if needed, and reconnect the launcher.";
  } else if (!connected) {
    title = "Ready to connect";
    detail = "Save this verified deployment for Claude Code. You can change it later.";
  } else {
    title = "Ready to launch";
    detail = "Copy the launch command and run it in the project you want to work on.";
  }
  $("claude-next-title").textContent = title;
  $("claude-next-detail").textContent = detail;
  $("claude-run-note").textContent = current ? "The saved connection is ready for a new Claude Code process." : "Connect a verified Messages deployment to enable the launcher.";
  $("claude-message").textContent = claude.message || "";
  $("claude-message").hidden = !claude.message;
  $("claude-message").classList.toggle("warning", stale);
  renderSessions("claude");
}

function renderSessions(agent = "codex") {
  const list = $(agent + "-session-list");
  const open = new Set(all(".session-row[open]", list).map(row => row.dataset.session));
  list.replaceChildren();
  const sessions = (state.sessions || []).filter(session => agent === "claude" ? session.protocol === "messages" : session.protocol !== "messages");
  const agentName = agent === "claude" ? "Claude Code" : "Codex";
  $(agent + "-session-count").textContent = sessions.length;
  if (!sessions.length) {
    list.append(emptyState("No bound sessions yet", "Start a " + agentName + " session to see its route, limits and tool recovery status."));
    return;
  }
  const titles = { active: "Active", waiting: "Waiting", paused: "Paused", expired: "Expired", closed: "Closed", ended: "Closed" };
  for (const session of sessions) {
    const row = node("details", "session-row");
    row.dataset.session = session.id;
    row.open = open.has(session.id);
    const summary = node("summary");
    const badge = node("span", "recent-icon " + (session.status === "paused" ? "interrupted" : "completed"));
    badge.append(icon(session.status === "paused" ? "info" : "terminal"));
    const label = node("div", "recent-name");
    label.append(node("strong", "", session.label || session.model || agentName + " session"), node("small", "", session.model || session.id));
    summary.append(badge, label, node("small", "session-updated", asDate(session.updated_at)), tag(titles[session.status] || "Unknown", session.status === "paused" || session.status === "expired" ? "pending" : session.status === "active" ? "completed" : ""), icon("chevron"));
    const body = node("div", "receipt-body");
    if (session.status === "paused") {
      const warning = node("div", "session-warning");
      warning.append(icon("info"), node("p", "", "Action status unknown. Check outstanding tool effects in " + agentName + " before closing this session or starting new work."));
      body.append(warning);
    }
    const facts = node("dl");
    addFact(facts, "Session", session.id);
    addFact(facts, "Protocol", protocolLabel(session));
    addFact(facts, "Spent estimate", cost(session.spent_usd));
    addFact(facts, "Reserved", cost(session.reserved_usd));
    addFact(facts, "Budget", Number(session.budget_usd) > 0 ? cost(session.budget_usd) : "No custom cap");
    if (session.deadline) {
      addFact(facts, "Deadline", asDate(session.deadline));
      addFact(facts, "Time remaining", "Calculating");
      facts.lastElementChild.lastElementChild.dataset.deadline = session.deadline;
    }
    if (session.gpu_group) addFact(facts, "Shared GPU", session.gpu_group);
    if (session.calls?.length) addFact(facts, "Outstanding tool IDs", session.calls.join(", "));
    if (session.tool_names?.length) addFact(facts, "Tool names", session.tool_names.join(", "));
    body.append(facts);
    if (["paused", "active", "waiting", "expired"].includes(session.status)) {
      const footer = node("div", "session-actions");
      footer.append(button("Close session", "danger-outline small", "stop", () => confirmSessionEnd(session)));
      body.append(footer);
    }
    row.append(summary, body);
    list.append(row);
  }
  updateSessionCountdowns();
}

function updateSessionCountdowns() {
  for (const value of all("#codex-session-list [data-deadline], #claude-session-list [data-deadline]")) {
    const deadline = new Date(value.dataset.deadline).getTime();
    if (!Number.isFinite(deadline)) {
      value.textContent = "Unknown";
      continue;
    }
    const seconds = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
    const hours = Math.floor(seconds / 3600);
    const minutes = Math.floor((seconds % 3600) / 60);
    const parts = [];
    if (hours) parts.push(hours + " h");
    if (minutes) parts.push(minutes + " min");
    if (seconds % 60 || !parts.length) parts.push((seconds % 60) + " s");
    value.textContent = parts.join(" ");
  }
}

function renderReceipts() {
  const list = $("receipt-list");
  const openIDs = new Set(all("details[open]", list).map((row) => row.dataset.id));
  list.replaceChildren();
  if (!state.receipts?.length) {
    list.append(emptyState("No decision receipts yet", "Each request records its destination, timing and outcome."));
    return;
  }
  for (const receipt of state.receipts) {
    const row = node("details", "receipt");
    row.dataset.id = receipt.id;
    row.open = openIDs.has(receipt.id);
    const summary = node("summary");
    const destination = node("div", "recent-name");
    destination.append(node("strong", "", receipt.label || "Request"), node("small", "", receipt.demo ? "Simulated" : receipt.destination || receipt.model || "Unknown destination"));
    summary.append(receiptIcon(receipt), destination, node("small", "", asDate(receipt.at)), tag(statusLabel(receipt.status), receipt.status), icon("chevron"));
    const body = node("div", "receipt-body");
    if (receipt.reason) body.append(node("p", "", receipt.reason));
    if (receipt.detail) body.append(node("p", "", receipt.detail));
    const facts = node("dl");
    addFact(facts, "Decision ID", receipt.id);
    addFact(facts, "Provider model", receipt.model);
    addFact(facts, "Protocol", protocolLabel(receipt));
    addFact(facts, "Destination", receipt.demo ? "Simulated in LLMR" : receipt.destination);
    addFact(facts, "First output", receipt.first_ms > 0 ? duration(receipt.first_ms) : "Unavailable");
    addFact(facts, "Completion time", duration(receipt.total_ms));
    addFact(facts, "Provider usage", receipt.usage_known ? number(receipt.input_tokens) + " in · " + number(receipt.output_tokens) + " out" : "Unknown");
    addFact(facts, "Estimated cost", receipt.demo ? "$0.00 · simulated" : cost(receipt.cost_usd));
    addFact(facts, "Upstream attempts", number(receipt.attempts));
    addFact(facts, "Data boundary", receipt.demo ? "Simulated" : receipt.local ? "Trusted loopback" : "Hosted");
    if (receipt.scope) addFact(facts, "Limits scope", receipt.scope);
    if (receipt.session) addFact(facts, "Session", receipt.session);
    if (receipt.experiment) addFact(facts, "Experiment version", receipt.experiment);
    if (receipt.workload) addFact(facts, "Workload", receipt.workload);
    if (receipt.shadow) addFact(facts, "Shadow forecast", receipt.shadow);
    if (receipt.reserved_usd != null) addFact(facts, "Reserved at dispatch", cost(receipt.reserved_usd));
    if (receipt.tool_ids?.length) addFact(facts, "Tool call IDs", receipt.tool_ids.join(", "));
    if (receipt.tool_names?.length) addFact(facts, "Tool names", receipt.tool_names.join(", "));
    body.append(facts);
    row.append(summary, body);
    list.append(row);
  }
}

function openReceipt(id) {
  navigate("activity");
  const row = all(".receipt").find((item) => item.dataset.id === String(id));
  if (!row) return;
  row.open = true;
  row.scrollIntoView({ block: "nearest" });
  row.querySelector("summary").focus({ preventScroll: true });
}

function renderModels() {
  const container = $("model-list");
  container.replaceChildren();
  for (const model of state.models || []) {
    const demo = model.kind === "demo";
    const pinned = state.pinned === model.id;
    const row = node("article", "model-row" + (pinned ? " is-current" : ""));
    const badge = node("span", "model-row-icon");
    badge.append(icon(demo || model.local ? "cpu" : "globe"));
    const info = node("div", "model-info");
    const title = node("div", "row");
    title.append(node("strong", "", model.label));
    if (pinned) title.append(tag("Pinned", "pinned"));
    if (state.claude?.connected && state.claude.id === model.id) title.append(tag("Claude Code", "pinned"));
    title.append(tag(demo ? "Simulated" : model.local ? "Local" : "Hosted", demo ? "simulated" : model.local ? "local" : "hosted"));
    info.append(title);
    info.append(node("p", "", modelDescription(model)));
    if (!demo) {
      info.append(node("code", "", model.model));
      const statuses = node("div", "row");
      statuses.append(tag(protocolLabel(model), usesResponses(model) || usesMessages(model) ? "pinned" : ""));
      if (model.connection && model.has_key) statuses.append(tag("Linked provider"));
      if (model.needs_key) statuses.append(tag("Credential unavailable", "pending"));
      else statuses.append(tag(model.verified ? "Connection verified" : "Not verified", model.verified ? "local" : "pending"));
      info.append(statuses);
      const guardrails = [];
      if (Number(model.budget_usd) > 0) guardrails.push(cost(model.budget_usd) + " budget");
      if (Number(model.deadline_seconds) > 0) guardrails.push(model.deadline_seconds + " s deadline");
      if (model.gpu_group) guardrails.push("GPU " + model.gpu_group);
      if (guardrails.length) info.append(node("p", "", guardrails.join(" · ")));
      if (pinned && model.needs_key) info.append(node("p", "", "Select Demo model temporarily to update this credential."));
    }
    const controls = node("div", "model-controls");
    const eligible = demo || model.local || !state.local_only;
    if (!pinned) {
      const pinButton = button("Use model", "subtle small", "arrow", () => confirmPin(model));
      pinButton.disabled = !modelReady(model) || !eligible;
      pinButton.title = !eligible ? "Change the data policy to enable hosted routes" : !modelReady(model) ? "Verify the connection first" : "Pin this model";
      controls.append(pinButton);
    }
    if (!demo) {
      const verify = button(model.verified ? "Verify again" : "Verify", "subtle small", "check", () => confirmVerify(model));
      verify.disabled = !eligible || model.needs_key;
      verify.title = !eligible ? "Change the data policy first" : model.needs_key ? "Update the provider credential first" : "Verify connection with a short test";
      const edit = iconButton("Edit " + model.label, "edit", () => openModel(model));
      const remove = iconButton("Remove " + model.label, "trash", () => confirmDelete(model));
      remove.classList.add("remove");
      edit.disabled = remove.disabled = pinned;
      if (pinned) {
        edit.title = remove.title = "Pin another model before changing this active connection";
      }
      controls.append(verify, edit, remove);
    } else if (pinned) {
      controls.append(button("Add real model", "subtle small", "plus", () => openModel()));
    }
    row.append(badge, info, controls);
    container.append(row);
  }
}

async function action(path, body, success) {
  busyRequests++;
  try {
    const result = await api(path, body);
    await refresh(true);
    if (success) toast(success);
    return result;
  } finally {
    busyRequests--;
  }
}

function openConfirm(title, text, buttonText, handler, danger = false) {
  $("action-title").textContent = title;
  $("action-body").replaceChildren(...text.map((paragraph) => node("p", "", paragraph)));
  $("action-error").hidden = true;
  $("action-error").textContent = "";
  $("action-confirm").textContent = buttonText;
  $("action-confirm").className = "button " + (danger ? "danger-outline" : "primary");
  $("action-confirm").disabled = false;
  for (const el of all('[data-close="action-dialog"]')) el.disabled = false;
  confirmAction = handler;
  $("action-dialog").showModal();
}

function confirmPin(model) {
  const description = model.kind === "demo" ? "The demo returns a simulated reply without inference." : `Future requests to auto will be sent to ${model.model} at ${safeOrigin(model.base_url)}. Model quality remains unverified.`;
  openConfirm("Use " + model.label + "?", [description, "New requests using auto will use this route. Bound agent sessions can retain their model. You can undo the pin from Overview or Models."], "Use model", () => action("pin", { id: model.id }, "Pinned " + model.label));
}

const messagesProbe = "One token count and two short Messages turns exercise a synthetic llmr_check tool exchange with no real side effects, using up to 128 generated tokens per turn. Provider charges may apply. The check establishes connection readiness.";

const responsesProbe = "Two streamed checks use a forced harmless llmr_check function and its ready result, with up to 128 generated tokens per check. Provider charges may apply. The check establishes connection readiness.";

function confirmVerify(model) {
  const text = [
    `LLMR will send a synthetic verification prompt to ${model.model} at ${safeOrigin(model.base_url)}.`,
    model.local ? "The selected endpoint is on loopback. Your runtime may still have its own network access." : "This sends a request to the hosted provider. It may incur a charge.",
    usesResponses(model) ? responsesProbe : usesMessages(model) ? messagesProbe : "The test allows up to 32 generated tokens and checks the connection. Model quality remains unverified.",
  ];
  openConfirm("Verify " + model.label + "?", text, "Verify connection", () => action("verify", { id: model.id }, "Connection verified"));
}

function confirmDelete(model) {
  openConfirm("Remove " + model.label + "?", [
    "This removes the saved model connection from LLMR. The provider and model files are unaffected.",
    state.pinned === model.id ? "Choose another model first if the gateway requires an active pin." : "Existing receipts remain available.",
  ], "Remove connection", () => action("delete", { id: model.id }, "Connection removed"), true);
}

function confirmPolicy() {
  const enable = !state.local_only;
  const title = enable ? "Enable Local only?" : "Allow hosted routes?";
  const copy = enable
    ? ["Only trusted loopback destinations will be eligible. If the current pin is hosted, LLMR will switch it to the demo.", "LLMR can control its own destination. The local runtime may still have network access."]
    : ["Hosted models may receive prompts when you choose them in Chat or pin verified models for apps.", "This keeps your current selection. Chat may refresh connected provider lists if you enabled automatic updates."];
  openConfirm(title, copy, enable ? "Enable Local only" : "Allow hosted routes", () => action("policy", { local_only: enable }, "Data policy updated"));
}

function confirmUndo() {
  const target = state.undo_target;
  const text = target ? [
    `Model to restore · ${target.label || "Previous model"}`,
    `Destination · ${target.base_url || "Simulated in LLMR"}`,
    `Data policy to restore · ${target.local_only ? "Local only" : "Hosted routes allowed"}`,
  ] : ["This restores the previous saved model and data policy where eligible."];
  if (!target || !target.local_only) {
    text.push("The restored policy may allow hosted requests again.");
  }
  openConfirm("Undo the previous route change?", text, "Undo change", () => action("undo", {}, "Previous route restored"));
}

function keyPlaceholder() {
  if ($("kind").value === "gemini") return "GEMINI_API_KEY";
  return $("model-protocol").value === "messages" ? "ANTHROPIC_API_KEY" : "OPENAI_API_KEY";
}

function updateProtocol() {
  const kind = $("kind").value;
  const protocol = $("model-protocol");
  for (const option of protocol.options) {
    option.disabled = (kind === "anthropic" && option.value !== "messages") || (kind === "openai" && option.value === "messages") || (kind === "gemini" && option.value !== "chat");
  }
  if (protocol.selectedOptions[0]?.disabled) protocol.value = kind === "anthropic" ? "messages" : "chat";
  const responses = protocol.value === "responses";
  const messages = protocol.value === "messages";
  $("protocol-helper").textContent = responses
    ? "Codex requires native Responses support, including streamed tool calls and their results."
    : messages ? "Claude Code requires native Messages support, token counting and streamed tool calls with tool results." : "Use Chat Completions for chat applications and local servers that support it.";
  if (kind === "openai") {
    $("model-id").placeholder = responses ? "Responses model ID" : "gpt-4.1-mini";
  }
  $("model-key-env").placeholder = keyPlaceholder();
}

function updateCredential() {
  const kind = $("credential-type").value;
  $("key-env-wrap").hidden = kind !== "env";
  $("secret-wrap").hidden = kind !== "secret";
  $("model-key-env").placeholder = keyPlaceholder();
  $("model-key-env").required = kind === "env";
}

function updateModelDestination() {
  const value = $("model-url").value.trim();
  const hint = $("destination-preview");
  const label = hint.querySelector("span");
  $("gpu-group").disabled = true;
  $("gpu-slots").disabled = true;
  if (!value) {
    label.textContent = "Enter an API base URL to preview the destination.";
    return;
  }
  try {
    const url = new URL(value);
    const local = ["127.0.0.1", "[::1]", "localhost"].includes(url.hostname);
    const allowed = url.protocol === "https:" || (url.protocol === "http:" && local);
    if (!allowed || url.username || url.password || url.search || url.hash) {
      label.textContent = "Use HTTPS or plain HTTP on 127.0.0.1 or [::1], without credentials, query or fragment.";
      return;
    }
    $("gpu-group").disabled = !local;
    $("gpu-slots").disabled = !local;
    label.textContent = local
      ? `Destination ${url.origin} · Trusted loopback. Check the runtime's own network settings.`
      : `Destination ${url.origin} · Hosted.` + (state.local_only ? " Enable hosted routes before verification." : "");
  } catch {
    label.textContent = "Enter an absolute API base URL.";
  }
}

function updateKind() {
  const kind = $("kind").value;
  $("model-secret").value = "";
  $("model-key-env").value = "";
  if (kind === "ollama") {
    $("model-url").value = "http://127.0.0.1:11434/v1";
    $("model-id").placeholder = "llama3.2";
    $("credential-type").value = "none";
  } else if (["lmstudio", "llamacpp", "vllm"].includes(kind)) {
    const ports = { lmstudio: 1234, llamacpp: 8080, vllm: 8000 };
    $("model-url").value = "http://127.0.0.1:" + ports[kind] + "/v1";
    $("model-id").placeholder = "served-model-id";
    $("credential-type").value = "none";
  } else if (kind === "anthropic") {
    $("model-url").value = "https://api.anthropic.com/v1";
    $("model-id").placeholder = "Claude model ID";
    $("credential-type").value = "env";
    $("model-key-env").value = "ANTHROPIC_API_KEY";
    $("model-protocol").value = "messages";
  } else if (kind === "gemini") {
    $("model-url").value = "https://generativelanguage.googleapis.com/v1beta/openai";
    $("model-id").placeholder = "Gemini model ID";
    $("credential-type").value = "secret";
    $("model-key-env").value = "GEMINI_API_KEY";
    $("model-protocol").value = "chat";
  } else if (kind === "openai") {
    $("model-url").value = "https://api.openai.com/v1";
    $("model-id").placeholder = "gpt-4.1-mini";
    $("credential-type").value = "env";
    $("model-key-env").value = "OPENAI_API_KEY";
  } else {
    $("model-url").value = "";
    $("model-id").placeholder = "your-model-id";
    $("credential-type").value = "none";
  }
  updateCredential();
  updateProtocol();
  updateModelDestination();
}

function openModel(model = null, discoveredID = "", protocol = "chat", destinationPage = "models", discoveredKind = "") {
  editingModel = model;
  editID = model?.id || "";
  modelReturnPage = destinationPage;
  $("model-dialog-title").textContent = editID ? "Edit connection" : "Add a model";
  $("model-form").reset();
  $("credential-linked").hidden = $("credential-linked").disabled = !(model?.connection && model.has_key);
  $("limit-fields").open = Boolean(model?.gpu_group || model?.budget_usd || model?.output_limit || model?.deadline_seconds);
  $("model-protocol").value = model?.protocol || protocol;
  $("model-form-error").hidden = true;
  $("save-model").disabled = false;
  if (model) {
    $("kind").value = model.kind;
    $("model-label").value = model.label;
    $("model-id").value = model.model;
    $("model-url").value = model.base_url;
    $("credential-type").value = model.connection && model.has_key ? "linked" : model.key_env ? "env" : model.has_key || model.needs_key ? "secret" : "none";
    $("model-key-env").value = model.key_env || "";
    $("model-secret").placeholder = model.temporary && model.has_key ? "Leave blank to keep on this endpoint" : "Enter provider key";
    $("input-rate").value = model.input_rate ?? "";
    $("output-rate").value = model.output_rate ?? "";
    $("budget-usd").value = model.budget_usd || "";
    $("output-limit").value = model.output_limit || "";
    $("deadline-seconds").value = model.deadline_seconds || "";
    $("gpu-group").value = model.gpu_group || "";
    $("gpu-slots").value = model.gpu_slots || 1;
    updateProtocol();
    updateCredential();
    updateModelDestination();
  } else {
    $("kind").value = discoveredKind || (protocol !== "chat" ? "custom" : "ollama");
    updateKind();
    $("model-secret").placeholder = "Enter provider key";
    if (discoveredID) {
      $("model-id").value = discoveredID;
      $("model-label").value = discoveredID;
    }
  }
  $("model-dialog").showModal();
}

async function submitModel(event) {
  event.preventDefault();
  const save = $("save-model");
  if (save.disabled) return;
  const auth = $("credential-type").value;
  const url = $("model-url").value.trim();
  const payload = {
    label: $("model-label").value.trim(),
    kind: $("kind").value,
    model: $("model-id").value.trim(),
    base_url: url,
    key_env: auth === "env" ? $("model-key-env").value.trim() : "",
    input_rate: $("input-rate").value === "" ? null : Number($("input-rate").value),
    output_rate: $("output-rate").value === "" ? null : Number($("output-rate").value),
    protocol: $("model-protocol").value,
    budget_usd: Number($("budget-usd").value || 0),
    output_limit: Number($("output-limit").value || 0),
    deadline_seconds: Number($("deadline-seconds").value || 0),
    gpu_group: $("gpu-group").disabled ? "" : $("gpu-group").value.trim(),
    gpu_slots: $("gpu-group").disabled || !$("gpu-group").value.trim() ? 0 : Number($("gpu-slots").value || 1),
  };
  if (editID) payload.id = editID;
  const secret = $("model-secret").value;
  if (payload.kind === "gemini" && (url.replace(/\/+$/, "") !== "https://generativelanguage.googleapis.com/v1beta/openai" || auth === "none" || payload.protocol !== "chat")) {
    $("model-form-error").textContent = "Gemini requires its preset base URL, Chat Completions and a provider credential.";
    $("model-form-error").hidden = false;
    return;
  }
  if (payload.kind === "anthropic" && (url.replace(/\/+$/, "") !== "https://api.anthropic.com/v1" || auth === "none" || payload.protocol !== "messages")) {
    $("model-form-error").textContent = "Anthropic requires https://api.anthropic.com/v1, Messages, and a provider credential.";
    $("model-form-error").hidden = false;
    return;
  }
  if ((payload.input_rate === null) !== (payload.output_rate === null)) {
    $("model-form-error").textContent = "Enter both token prices or leave both blank.";
    $("model-form-error").hidden = false;
    return;
  }
  if (payload.budget_usd > 0 && (payload.input_rate === null || payload.output_rate === null || payload.output_limit < 1)) {
    $("limit-fields").open = true;
    $("model-form-error").textContent = "For a budget, enter both token prices and a maximum output token count.";
    $("model-form-error").hidden = false;
    return;
  }
  if (auth === "linked") {
    if (!editingModel?.connection || !editingModel.has_key || editingModel.model !== payload.model ||
        editingModel.base_url !== url || editingModel.kind !== payload.kind || editingModel.protocol !== payload.protocol) {
      $("model-form-error").textContent = "This provider credential belongs to the original model. Choose another credential or add a different model from Chat.";
      $("model-form-error").hidden = false;
      return;
    }
  } else if (auth === "secret") {
    if (secret) payload.secret = secret;
    else if (!editingModel?.temporary || !editingModel.has_key || editingModel.base_url !== url) {
      $("model-form-error").textContent = "Enter a provider key for this endpoint.";
      $("model-form-error").hidden = false;
      return;
    }
  } else {
    payload.secret = "";
  }
  $("model-form-error").hidden = true;
  save.disabled = true;
  for (const el of all('[data-close="model-dialog"]')) el.disabled = true;
  try {
    const existingIDs = new Set((state.models || []).map(model => model.id));
    await action("models", payload, editID ? "Connection updated" : "Connection saved. Verify it before use.");
    if (modelReturnPage === "claude") {
      const saved = state.models?.find(model => model.id === editID || (!existingIDs.has(model.id) && model.kind === payload.kind && model.model === payload.model));
      if (saved) {
        claudeSelection = saved.id;
        renderClaude();
      }
    }
    $("model-dialog").close();
    navigate(modelReturnPage);
  } catch (error) {
    $("model-form-error").textContent = errorText(error);
    $("model-form-error").hidden = false;
  } finally {
    save.disabled = false;
    for (const el of all('[data-close="model-dialog"]')) el.disabled = false;
  }
}

async function discover(kind = "ollama") {
  const name = { ollama: "Ollama", lmstudio: "LM Studio", llamacpp: "llama.cpp" }[kind];
  const trigger = $(kind === "ollama" ? "discover" : "discover-" + kind);
  $("discover-title").textContent = name + " discovery";
  const content = $("discover-body");
  content.replaceChildren(node("p", "", "Looking for models at the local " + name + " runtime…"));
  $("discover-dialog").showModal();
  trigger.disabled = true;
  busyRequests++;
  try {
    const result = kind === "ollama" ? await api("discover", {}) : await api("discover?kind=" + kind);
    content.replaceChildren();
    const models = Array.isArray(result.models) ? result.models : [];
    if (!models.length) content.append(node("p", "", "No models were found on this " + name + " runtime. Start the local server and load a model, or add an endpoint manually."));
    else {
      content.append(node("p", "", "Choose a model to add its local connection. This does not send an inference request."));
      for (const model of models) {
        const option = node("button", "discovered-model");
        option.type = "button";
        option.append(document.createTextNode(model), icon("plus"));
        option.addEventListener("click", () => {
          $("discover-dialog").close();
          openModel(null, model, "chat", "models", kind);
        });
        content.append(option);
      }
    }
  } catch (error) {
    content.replaceChildren(node("p", "message error", errorText(error)), node("p", "", "Check that " + name + " is running locally, then try again or add its endpoint manually."));
  } finally {
    trigger.disabled = false;
    busyRequests--;
  }
}

function renderSnippet() {
  if (!state) return;
  const base = state.base_url;
  const maxOutput = probeLimit(128);
  const examples = {
    python: `from openai import OpenAI
import os

client = OpenAI(
    base_url="${base}",
    api_key=os.environ["LLMR_KEY"],
    max_retries=0,
)

reply = client.chat.completions.create(
    model="auto",
    messages=[
        {"role": "user", "content": "Hello!"}
    ],
)
print(reply.choices[0].message.content)`,
    js: `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${base}",
  apiKey: process.env.LLMR_KEY,
  maxRetries: 0
});

const reply =
  await client.chat.completions.create({
    model: "auto",
    messages: [
      { role: "user", content: "Hello!" }
    ]
  });
console.log(
  reply.choices[0].message.content
);`,
    curl: `curl "${base}/chat/completions" \\
  -H "Authorization: Bearer $LLMR_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model":"auto",
    "messages":[
      {"role":"user","content":"Hello!"}
    ]
  }'`,
    powershell: `$base = "${base}"
$headers = @{
  Authorization = "Bearer $env:LLMR_KEY"
}
$body = @{
  model = "auto"
  messages = @(
    @{
      role = "user"
      content = "Hello!"
    }
  )
} | ConvertTo-Json -Depth 5

$params = @{
  Uri = "$base/chat/completions"
  Method = "Post"
  Headers = $headers
  ContentType = "application/json"
  Body = $body
}
$reply = Invoke-RestMethod @params
$reply.choices[0].message.content`,
  };
  const responsesExamples = {
    python: `from openai import OpenAI
import os

client = OpenAI(
    base_url="${base}",
    api_key=os.environ["LLMR_KEY"],
    max_retries=0,
)

reply = client.responses.create(
    model="auto",
    input="Hello!",
    store=False,
    max_output_tokens=${maxOutput},
)
print(reply.output_text)`,
    js: `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${base}",
  apiKey: process.env.LLMR_KEY,
  maxRetries: 0
});

const reply = await client.responses.create({
  model: "auto",
  input: "Hello!",
  store: false,
  max_output_tokens: ${maxOutput}
});
console.log(reply.output_text);`,
    curl: `curl "${base}/responses" \\
  -H "Authorization: Bearer $LLMR_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model":"auto",
    "input":"Hello!",
    "store":false,
    "max_output_tokens":${maxOutput}
  }'`,
    powershell: `$base = "${base}"
$headers = @{
  Authorization = "Bearer $env:LLMR_KEY"
}
$body = @{
  model = "auto"
  input = "Hello!"
  store = $false
  max_output_tokens = ${maxOutput}
} | ConvertTo-Json

$params = @{
  Uri = "$base/responses"
  Method = "Post"
  Headers = $headers
  ContentType = "application/json"
  Body = $body
}
$reply = Invoke-RestMethod @params
$reply.output.content |
  Where-Object type -eq "output_text" |
  Select-Object -ExpandProperty text`,
  };
  const messagesBase = base.replace(/\/v1\/?$/, "");
  const messagesExamples = {
    python: `from anthropic import Anthropic
import os

client = Anthropic(
    base_url="${messagesBase}",
    api_key=os.environ["LLMR_KEY"],
    max_retries=0,
)

reply = client.messages.create(
    model="auto",
    max_tokens=${maxOutput},
    messages=[{"role": "user", "content": "Hello!"}],
)
print(reply.content[0].text)`,
    js: `import Anthropic from "@anthropic-ai/sdk";

const client = new Anthropic({
  baseURL: "${messagesBase}",
  apiKey: process.env.LLMR_KEY,
  maxRetries: 0
});

const reply = await client.messages.create({
  model: "auto",
  max_tokens: ${maxOutput},
  messages: [{role: "user", content: "Hello!"}]
});
console.log(reply.content[0].text);`,
    curl: `curl "${messagesBase}/v1/messages" \\
  -H "X-API-Key: $LLMR_KEY" \\
  -H "anthropic-version: 2023-06-01" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model":"auto",
    "max_tokens":${maxOutput},
    "messages":[{"role":"user","content":"Hello!"}]
  }'`,
    powershell: `$base = "${messagesBase}"
$headers = @{
  "X-API-Key" = $env:LLMR_KEY
  "anthropic-version" = "2023-06-01"
}
$body = @{
  model = "auto"
  max_tokens = ${maxOutput}
  messages = @(
    @{role = "user"; content = "Hello!"}
  )
} | ConvertTo-Json -Depth 5
$params = @{
  Uri = "$base/v1/messages"
  Method = "Post"
  Headers = $headers
  ContentType = "application/json"
  Body = $body
}
$reply = Invoke-RestMethod @params
$reply.content |
  Where-Object type -eq "text" |
  Select-Object -ExpandProperty text`,
  };
  $("snippet").textContent = (usesResponses(currentModel()) ? responsesExamples : usesMessages(currentModel()) ? messagesExamples : examples)[snippetLanguage];
  for (const tab of all("[data-lang]")) {
    tab.setAttribute("aria-selected", String(tab.dataset.lang === snippetLanguage));
    tab.tabIndex = tab.dataset.lang === snippetLanguage ? 0 : -1;
  }
  $("code-content").setAttribute("aria-labelledby", "tab-" + snippetLanguage);
}

function requestBody() {
  if (usesMessages(currentModel())) {
    return { model: "auto", max_tokens: 128, stream: true, messages: [{ role: "user", content: "Reply with just the word ready." }] };
  }
  if (usesResponses(currentModel())) {
    return { model: "auto", input: $("test-prompt").value, stream: true, store: false, max_output_tokens: probeLimit(128) };
  }
  return { model: "auto", messages: [{ role: "user", content: $("test-prompt").value }], stream: true };
}

function showResult(title, message = "") {
  const result = $("test-result");
  result.replaceChildren(node("strong", "", title));
  if (message) result.append(node("p", "", message));
  result.hidden = false;
  return result;
}

async function preview() {
  if (!$("test-form").reportValidity() || activeStream) return;
  const trigger = $("preview");
  trigger.disabled = true;
  busyRequests++;
  try {
    const reply = await api("preview", requestBody(), { headers: { "X-LLMR-Expected-Model": state.pinned } });
    const result = showResult("Route preview · No requests sent", (reply.label || "No route") + " · " + (reply.demo ? "Simulated in LLMR" : reply.destination || "No destination"));
    if (reply.reason) result.append(node("p", "", reply.reason));
    if (reply.exclusions?.length) {
      const details = node("details", "pricing");
      details.append(node("summary", "", `${reply.exclusions.length} other route${reply.exclusions.length === 1 ? "" : "s"} excluded`));
      for (const excluded of reply.exclusions) details.append(node("p", "", `${excluded.label} · ${excluded.reason}`));
      result.append(details);
    }
  } catch (error) {
    if (!sessionExpired) showResult("Route unavailable", errorText(error));
  } finally {
    busyRequests--;
    trigger.disabled = false;
  }
}

// Decode SSE frames across arbitrary TCP chunks, including a split CRLF.
// Only display model content as plain text.
async function readStream(response, output, responsesMode = false, messagesMode = false) {
  if (!response.body) throw new Error("The response did not contain a stream.");
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let data = [];
  let done = false;
  let finish = false;
  let outputSize = 0;
  const textItems = new Set();
  function appendText(partial) {
    if (typeof partial !== "string" || !partial) return;
    outputSize += partial.length;
    if (outputSize > 1000000) throw new Error("Test response exceeded the display limit.");
    output.append(document.createTextNode(partial));
  }
  function showResponseMessage(item, outputIndex) {
    if (item?.type !== "message" || item.role !== "assistant") return;
    const key = item.id || String(outputIndex);
    if (textItems.has(key)) return;
    const text = (item.content || []).filter(part => part.type === "output_text").map(part => part.text).join("");
    if (text) {
      appendText(text);
      textItems.add(key);
    }
  }
  function dispatch() {
    const joined = data.join("\n");
    data = [];
    if (!joined) return;
    if (joined.trim() === "[DONE]") {
      if (!responsesMode && !messagesMode) done = true;
      return;
    }
    let chunk;
    try { chunk = JSON.parse(joined); } catch { throw new Error("The gateway returned an invalid stream."); }
    if (chunk.error) throw new Error(chunk.error.message || "The upstream stream failed.");
    if (messagesMode) {
      if (chunk.type === "content_block_delta" && chunk.delta?.type === "text_delta") appendText(chunk.delta.text);
      if (chunk.type === "message_stop") {
        finish = true;
        done = true;
      }
      if (chunk.type === "error") throw new Error(chunk.error?.message || "The Messages stream failed.");
      return;
    }
    if (responsesMode) {
      switch (chunk.type) {
        case "response.output_text.delta":
          if (chunk.delta) {
            textItems.add(chunk.item_id || String(chunk.output_index));
            appendText(chunk.delta);
          }
          break;
        case "response.output_item.done":
          showResponseMessage(chunk.item, chunk.output_index);
          break;
        case "response.completed":
          (chunk.response?.output || []).forEach(showResponseMessage);
          finish = true;
          done = true;
          break;
        case "response.failed":
        case "response.incomplete":
        case "error":
          throw new Error("The Responses request ended without completing. Check the decision receipt.");
      }
      return;
    }
    for (const choice of chunk.choices || []) {
      if (choice.finish_reason) finish = true;
      const partial = choice.delta?.content;
      appendText(partial);
    }
  }
  try {
    while (!done) {
      const part = await reader.read();
      buffer += decoder.decode(part.value, { stream: !part.done });
      if (buffer.length > 2000000) throw new Error("Gateway event exceeded the display limit.");
      let newline;
      while (!done && (newline = buffer.indexOf("\n")) >= 0) {
        let line = buffer.slice(0, newline);
        buffer = buffer.slice(newline + 1);
        if (line.endsWith("\r")) line = line.slice(0, -1);
        if (!line) dispatch();
        else if (line.startsWith("data:")) data.push(line.slice(5).replace(/^ /, ""));
      }
      if (part.done) break;
    }
    if (!done || !finish) throw new Error("The response ended before the stream completed.");
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

function addTestReceipt(result, id) {
  if (!id) return;
    const row = state?.receipts?.find((r) => r.id === id);
  if (row) {
    const metrics = node("div", "result-metrics");
    const facts = [
      ["Status", statusLabel(row.status)], ["Elapsed", duration(row.total_ms)],
      ["Tokens", row.usage_known ? number(Number(row.input_tokens || 0) + Number(row.output_tokens || 0)) : "Unknown"],
      ["Est. cost", row.demo ? "$0.00" : cost(row.cost_usd)],
    ];
    for (const [key, value] of facts) {
      const fact = node("span");
      fact.append(document.createTextNode(key + " "), node("strong", "", value));
      metrics.append(fact);
    }
    result.append(metrics);
  }
  const link = node("button", "receipt-link", "View decision receipt");
  link.type = "button";
  link.addEventListener("click", () => openReceipt(id));
  result.append(link);
}

async function send(event) {
  event.preventDefault();
  if (activeStream || !state || !modelReady(currentModel())) return;
  const request = requestBody();
  const pinned = state.pinned;
  const destination = currentModel();
  const responsesMode = usesResponses(destination);
  const messagesMode = usesMessages(destination);
  const controller = new AbortController();
  activeStream = controller;
  $("send-test").hidden = true;
  $("preview").disabled = true;
  $("stop-test").hidden = false;
  $("stop-test").disabled = false;
  $("test-prompt").readOnly = true;
  $("route-map").classList.add("testing");
  const result = showResult(destination.kind === "demo" ? "Simulated response" : "Waiting for model", destination.kind === "demo" ? "No inference or cost." : modelDescription(destination));
  const heading = result.querySelector("strong");
  const output = node("pre", "stream-output");
  result.append(output);
  let decisionID = "";
  try {
    const payload = responsesMode || messagesMode ? request : { ...request, max_tokens: probeLimit(128, destination), stream_options: { include_usage: true } };
    const response = await api(responsesMode ? "responses" : messagesMode ? "messages" : "chat", payload, {
      signal: controller.signal,
      raw: true,
      headers: { "X-LLMR-Expected-Model": pinned },
    });
    decisionID = response.headers.get("X-LLMR-Decision-ID") || "";
    if (destination.kind !== "demo") heading.textContent = "Streaming response";
    await readStream(response, output, responsesMode, messagesMode);
    heading.textContent = destination.kind === "demo" ? "Simulated response complete" : "Response complete";
    if (!output.textContent && (responsesMode || messagesMode)) output.textContent = "Completed without displayable text.";
  } catch (error) {
    if (error.decisionID) decisionID = error.decisionID;
    heading.textContent = controller.signal.aborted ? "Test stopped" : "Test interrupted";
    result.append(node("p", "result-note", controller.signal.aborted ? "LLMR requested cancellation. The upstream may have already processed some tokens." : errorText(error)));
  } finally {
    $("route-map").classList.remove("testing");
    $("test-prompt").readOnly = messagesMode;
    $("preview").disabled = false;
    $("stop-test").hidden = true;
    $("send-test").hidden = false;
    activeStream = null;
    if (!sessionExpired) {
      try {
        await refresh(true);
        if (decisionID && !state?.receipts?.find((r) => r.id === decisionID)) {
          await new Promise((resolve) => setTimeout(resolve, 250));
          await refresh(true);
        }
        addTestReceipt(result, decisionID);
      } catch (error) {
        if (!sessionExpired) notice("Unable to refresh receipts. " + errorText(error), true);
      }
    }
  }
}

function bind() {
  practice.bind();
  workspace.bind();
  groups.bind();
  agents.bind();
  projects.bind();
  const nav = document.querySelector(".navigation");
  nav.addEventListener("scroll", () => updateNav(), { passive: true });
  new ResizeObserver(() => updateNav(true)).observe(nav);
  $("setup-next").addEventListener("click", () => {
    const action = $("setup-next").dataset.action;
    if (action === "add") openModel();
    else if (action === "test") {
      $("test-prompt").scrollIntoView({ block: "center" });
      $("test-prompt").focus({ preventScroll: true });
    } else if (action === "models" || action === "connect") navigate(action);
  });
  $("login-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    const submit = event.currentTarget.querySelector("button");
    submit.disabled = true;
    $("login-error").hidden = true;
    try { await signIn($("admin-token").value.trim()); }
    catch (error) { $("login-error").textContent = errorText(error); $("login-error").hidden = false; }
    finally { submit.disabled = false; }
  });
  $("logout").addEventListener("click", async () => {
    if (agents.blockLeaving()) return;
    if (projects.hasUnsavedFiles() && !window.confirm("Sign out and discard unsaved file changes in this tab?")) return;
    outcomes.setVisible(false);
    try { await api("logout", {}); showLogin(); }
    catch (error) { if (!sessionExpired) { outcomes.setVisible(page === "outcomes" && Boolean(state)); notice(errorText(error), true); } }
  });
  window.addEventListener("hashchange", navigateFromHash);
  window.addEventListener("popstate", navigateFromHash);
  window.addEventListener("pagehide", () => { outcomes.reset(); workspace.reset(); groups.reset(); agents.reset(); projects.reset(); });
  window.addEventListener("pageshow", event => {
    if (event.persisted) {
      outcomes.setVisible(page === "outcomes" && Boolean(state));
      projects.setVisible(page === "projects" && Boolean(state));
      workspace.setVisible(page === "chat" && Boolean(state));
      groups.sync(state);
      groups.setVisible(page === "groups" && Boolean(state));
      agents.sync(state);
      agents.setVisible(page === "agents" && Boolean(state));
    }
  });
  history.scrollRestoration = "manual";
  for (const link of all("[data-page],.sidebar .brand")) {
    link.addEventListener("click", (event) => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      if (link.dataset.page === "chat") workspace.setProject(null);
      navigate(link.dataset.page || "overview");
    });
  }
  for (const el of all("[data-go]")) el.addEventListener("click", () => {
    if (el.dataset.go === "chat") workspace.setProject(null);
    navigate(el.dataset.go);
  });
  for (const el of all("[data-copy]")) el.addEventListener("click", () => copy(el.dataset.copy));
  for (const el of all("[data-close]")) el.addEventListener("click", () => $(el.dataset.close).close());
  $("overview-copy").addEventListener("click", () => copy(state.base_url));
  $("connect-copy").addEventListener("click", () => copy(state.base_url));
  $("alias-copy").addEventListener("click", () => copy("auto"));
  $("key-reveal").addEventListener("click", async () => {
    if (visibleKey) return hideKey();
    try {
      const reply = await api("key");
      if (page !== "connect" || sessionExpired) return;
      $("key-text").textContent = reply.key;
      visibleKey = true;
      $("key-reveal").setAttribute("aria-pressed", "true");
      $("key-reveal").setAttribute("aria-label", "Hide inference key");
    } catch (error) { if (!sessionExpired) notice(errorText(error), true); }
  });
  $("key-copy").addEventListener("click", async () => {
    try { await copy((await api("key")).key); }
    catch (error) { if (!sessionExpired) notice(errorText(error), true); }
  });
  $("snippet-copy").addEventListener("click", () => copy($("snippet").textContent));
  for (const tab of all("[data-lang]")) {
    tab.addEventListener("click", () => { snippetLanguage = tab.dataset.lang; renderSnippet(); });
    tab.addEventListener("keydown", (event) => {
      const langs = ["python", "js", "curl", "powershell"];
      if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
      event.preventDefault();
      let index = langs.indexOf(snippetLanguage);
      if (event.key === "Home") index = 0;
      else if (event.key === "End") index = langs.length - 1;
      else index = (index + (event.key === "ArrowRight" ? 1 : -1) + langs.length) % langs.length;
      snippetLanguage = langs[index];
      renderSnippet();
      $("tab-" + snippetLanguage).focus();
    });
  }
  $("policy-action").addEventListener("click", confirmPolicy);
  $("model-policy-action").addEventListener("click", confirmPolicy);
  $("overview-undo").addEventListener("click", confirmUndo);
  $("models-undo").addEventListener("click", confirmUndo);
  $("add-model").addEventListener("click", () => openModel());
  $("project-add-model").onclick = () => { navigate("models"); openModel(null, "", "chat", "models", "custom"); };
  $("overview-add-model").addEventListener("click", () => openModel());
  $("discover").addEventListener("click", () => discover());
  $("discover-lmstudio").addEventListener("click", () => discover("lmstudio"));
  $("discover-llamacpp").addEventListener("click", () => discover("llamacpp"));
  $("claude-add").addEventListener("click", () => openModel(null, "", "messages", "claude"));
  $("claude-model").addEventListener("change", () => { claudeSelection = $("claude-model").value; renderClaude(); });
  $("claude-connect").addEventListener("click", () => confirmClaudeConnection());
  $("claude-check").addEventListener("click", () => confirmClaudeConnection(true));
  $("claude-verify").addEventListener("click", () => { const model = selectedClaude(); if (model) confirmVerify(model); });
  $("claude-disconnect").addEventListener("click", confirmClaudeDisconnect);
  $("claude-review").addEventListener("click", () => {
    const model = selectedClaude();
    if (model && state.local_only && !model.local) confirmPolicy();
    else if (model && state.pinned !== model.id) openModel(model, "", "messages", "claude");
    else navigate("models");
  });
  $("claude-refresh").addEventListener("click", async () => {
    try { await refresh(true); toast("Setup refreshed"); }
    catch (error) { if (!sessionExpired) notice(errorText(error), true); }
  });
  $("claude-launch-copy").addEventListener("click", () => copy($("claude-launch-text").textContent));
  $("claude-quick").addEventListener("click", () => {
    if (!$("claude-launch-copy").disabled) {
      copy($("claude-launch-text").textContent);
      return;
    }
    const target = ["claude-verify", "claude-connect", "claude-review", "claude-add"].map($).find(button => !button.hidden);
    target?.focus();
  });
  $("kind").addEventListener("change", updateKind);
  $("model-protocol").addEventListener("change", updateProtocol);
  $("credential-type").addEventListener("change", updateCredential);
  $("model-url").addEventListener("input", () => {
    $("model-secret").value = "";
    updateModelDestination();
  });
  $("model-form").addEventListener("submit", submitModel);
  $("model-dialog").addEventListener("close", () => { $("model-secret").value = ""; });
  $("action-confirm").addEventListener("click", async () => {
    const trigger = $("action-confirm");
    if (!confirmAction || trigger.disabled) return;
    const handler = confirmAction;
    trigger.disabled = true;
    for (const el of all('[data-close="action-dialog"]')) el.disabled = true;
    $("action-error").hidden = true;
    try {
      await handler();
      if (confirmAction === handler && $("action-dialog").open) $("action-dialog").close();
    } catch (error) {
      if (confirmAction === handler && $("action-dialog").open) {
        $("action-error").textContent = errorText(error);
        $("action-error").hidden = false;
      }
    } finally {
      if (confirmAction === handler) {
        trigger.disabled = false;
        for (const el of all('[data-close="action-dialog"]')) el.disabled = false;
      }
    }
  });
  $("action-dialog").addEventListener("cancel", (event) => { if ($("action-confirm").disabled) event.preventDefault(); });
  $("model-dialog").addEventListener("cancel", (event) => { if ($("save-model").disabled) event.preventDefault(); });
  $("preview").addEventListener("click", preview);
  $("test-form").addEventListener("submit", send);
  $("stop-test").addEventListener("click", () => { if (activeStream) { $("stop-test").disabled = true; activeStream.abort(); } });
  $("clear-history").addEventListener("click", () => openConfirm("Clear decision history?", ["LLMR will remove stored Activity receipts, app ratings and reviews outside the rollout sample. The current activation's sampled verdicts, grader access, active routes and model settings will be retained."], "Clear history", () => action("clear", {}, "Decision history cleared"), true));
}

async function start() {
  bind();
  // Desktop may request a saved project's Changes view or offer a draft.
  // Neither message starts a task or grants permission.
  window.chrome?.webview?.addEventListener("message", ({data}) => {
    if (data?.type === "mixed-changes" && typeof data.id === "string" && data.id && state && !sessionExpired && !agents.blockLeaving()) {
      if (!$("studio").hidden) return toast("Close the current editor before opening this project's Changes.");
      projects.fromAgents(data.id);
      navigate("projects");
      return;
    }
    if (!state || sessionExpired || typeof data?.text !== "string" || !data.text.trim() ||
        data.text.length > 65536 || agents.blockLeaving()) return;
    if (!$("studio").hidden) {
      toast("Return to Projects from the editor before importing a new draft.");
      return;
    }
    if (data.type === "native-draft") agents.draft({task:data.text, desktop:true});
    if (data.type === "editor-team" && Array.isArray(data.members) &&
        ["auto", "team"].includes(data.strategy) && data.members.length <= 4 &&
        data.members.length >= (data.strategy === "team" ? 2 : 1)) {
      navigate("projects");
      projects.offerTeam(data);
    }
  });
  const fragment = new URLSearchParams(location.hash.slice(1));
  const token = fragment.get("token");
  if (token !== null) {
    // Remove credentials from the visible address before any network request.
    const destination = ["chat", "projects", "groups", "agents"].includes(fragment.get("page")) ? "#" + fragment.get("page") : "";
    history.replaceState(null, "", location.pathname + location.search + destination);
    try { await signIn(token, true); }
    catch (error) { showLogin(errorText(error)); }
  } else {
    try {
      await refresh(true);
      $("loading").hidden = true;
      $("app").hidden = false;
      navigateFromHash();
    } catch (error) {
      showLogin(error.status === 401 ? "" : errorText(error));
    }
  }
  setInterval(async () => {
    if (!state || sessionExpired || activeStream || busyRequests || document.querySelector("dialog[open]")) return;
    try { await refresh(); }
    catch { if (!sessionExpired) applyHealth(false); }
  }, 4500);
  setInterval(() => {
    if (state && !sessionExpired && ["codex", "claude"].includes(page)) updateSessionCountdowns();
  }, 1000);
}

start();
