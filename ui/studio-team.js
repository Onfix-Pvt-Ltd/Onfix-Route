import { previewTask, runTask } from "./studio-collab.js";

export const specialties = ["general", "ui", "performance", "tests", "architecture", "review"];
const stages = { solo:"Response", draft:"Lead draft", review:"Independent review", final:"Final revision" };
const proposalPhases = {
  edit:new Set(["applied", "rejected", "failed"]),
  command:new Set(["running", "stopping", "completed", "rejected", "failed"]),
};
const labelOf = member => member.label || member.model || member.id;
const title = value => value === "ui" ? "UI" : value[0].toUpperCase() + value.slice(1);
const price = value => value == null ? "Unknown" : new Intl.NumberFormat("en-US", {
  style:"currency", currency:"USD", maximumFractionDigits:8,
}).format(value);

export function createStudioTeam({ el, node, button, api, owner, current, state, catalog, loadModels, proposalAction, messages, controls }) {
  let operation = null;
  const group = () => state()?.groups?.find(g => g.id === state().groupID);
  const active = () => Boolean(state() && state().routing !== "manual");
  const busy = () => Boolean(operation);
  const eligible = () => catalog().models.filter(m => m.revision && !["chatgpt", "demo"].includes(m.provider));
  function validGroup(g) {
    const { inventory, loaded, error } = catalog();
    if (!g || !loaded || error) return false;
    const matches = (member, items) => items.some(item => item.id === member.id && item.revision === member.revision);
    if (!g.members.every(member => matches(member, inventory))) return false;
    const available = eligible();
    return state().routing === "team"
      ? g.members.every(member => matches(member, available))
      : g.members.some(member => matches(member, available));
  }
  function history(g) {
    if (g.useHistory === false) return [];
    return g.turns.filter(t => t.reply).slice(-3).map(turn => {
      const { reply } = turn;
      const actions = [];
      for (const [kind, phases] of Object.entries(proposalPhases)) {
        if (!reply[kind]) continue;
        const phase = reply.progress?.[kind]?.phase;
        actions.push(title(kind) + ": " + (phases.has(phase) ? phase : "proposed") + ".");
      }
      // The review callbacks own progress. Never replay command output, action
      // payloads, or free-form details as evidence of an applied change.
      const role = turn.steps[0].role;
      const receipt = actions.length ? "\n\n[Lead role: " + role + ". " + actions.join(" ") + "]" : "";
      return { question:turn.prompt, answer:reply.text + receipt };
    });
  }

  function option(value, label) {
    const item = node("option", "", label);
    item.value = value;
    return item;
  }

  function providerHint() {
    const p = node("p", "studio-model-help", "Choose Subscriptions above or connect an API or local model in ");
    const link = node("a", "", "Chat → Providers");
    link.href = "#chat";
    p.append(link, " to create a group.");
    return p;
  }

  function refresh() {
    const chat = state();
    el("group-title").textContent = "Choose a setup for " + title(chat.routing);
    el("group").replaceChildren(...chat.groups.map(g => option(g.id, g.name)));
    if (!chat.groups.length) el("group").append(option("", "No group yet"));
    el("group").value = chat.groupID;
    el("prompt").value = (active() ? group()?.prompt : chat.prompt) || "";
    el("attach").checked = false;
    el("history-option").hidden = true;
    const label = active() ? "Clear group conversation" : "New chat";
    el("new-chat").title = label;
    el("new-chat").setAttribute("aria-label", label);
    el("new-chat").querySelector("use").setAttribute("href", active() ? "#i-refresh" : "#i-plus");
    el("send").firstChild.textContent = active() ? "Review task" : "Send";
    el("send-hint").textContent = (active() ? "Enter to review" : "Enter to send") + " · Shift+Enter for a new line";
    messages();
    controls();
  }

  function open() {
    const chat = state();
    chat.routing ||= "manual";
    chat.groups ||= [];
    chat.groupID ||= "";
    refresh();
  }

  function updateControls() {
    const g = group();
    const hasHistory = g?.turns.some(turn => turn.reply);
    el("history-option").hidden = !hasHistory;
    el("use-history").disabled = !hasHistory || busy();
    el("use-history").checked = g?.useHistory !== false;
    el("group").disabled = busy() || !g;
    el("group-add").disabled = busy();
    el("native").disabled = el("open-pair").disabled = busy();
    el("group-remove").disabled = el("new-chat").disabled = busy() || !g;
    el("send").disabled = busy() || !validGroup(g) || !g.prompt.trim() || (state().routing === "team" && g.members.length < 2);
    el("sharing").textContent = operation
      ? (operation.turn ? "Task in progress…" : "Preparing task…")
      : (el("attach").checked ? "Message + file" : "Message only") + (hasHistory && g.useHistory !== false ? " + group context" : "");
  }

  function selectionChanged() {
    const checks = [...el("members").querySelectorAll("[data-member-id]")];
    const count = checks.filter(check => check.checked).length;
    el("member-count").textContent = count + " / 4 selected";
    for (const check of checks) {
      check.disabled = count >= 4 && !check.checked;
      const row = check.closest(".studio-member");
      row.dataset.selected = String(check.checked);
      row.querySelector("select").disabled = !check.checked;
    }
    el("group-save").disabled = count < 1 || count > 4;
    el("group-error").textContent = "";
  }

  function renderMembers() {
    const root = el("members");
    root.replaceChildren();
    const items = eligible();
    el("group-save").disabled = true;
    for (const m of items) {
      const row = node("div", "studio-member");
      const check = node("input");
      check.type = "checkbox";
      check.dataset.memberId = m.id;
      check.onchange = selectionChanged;
      const info = node("span", "studio-member-info");
      info.append(node("strong", "", labelOf(m)), node("small", "", m.provider + " · " + (m.local ? "Local" : "Hosted API")),
        node("code", "", m.destination || "Endpoint unavailable"));
      const label = node("label");
      label.append(check, info);
      const role = node("select");
      role.dataset.memberRole = m.id;
      role.setAttribute("aria-label", "Specialty for " + labelOf(m));
      role.append(...specialties.map(s => option(s, title(s))));
      row.append(label, role);
      root.append(row);
    }
    if (!items.length) {
      if (catalog().error) root.append(node("p", "", catalog().error), button("Retry model list", "subtle small", "refresh", loadModels));
      else if (!catalog().loaded) root.append(node("p", "", "Loading available models…"));
      else root.append(providerHint());
    }
    selectionChanged();
  }

  function configure() {
    if (!owner() || busy()) return;
    const form = el("group-form");
    form.reset();
    let number = state().groups.length + 1;
    let name = "Coding group";
    while (state().groups.some(g => g.name === name)) name = "Coding group " + number++;
    el("group-name").value = name;
    renderMembers();
    el("group-dialog").showModal();
    el("group-name").focus();
    el("group-name").select();
  }

  function createGroup(event) {
    event.preventDefault();
    if (!owner() || busy()) return;
    const name = el("group-name").value.trim();
    if (!name || state().groups.some(g => g.name.toLowerCase() === name.toLowerCase())) {
      el("group-error").textContent = name ? "Choose a distinct group name." : "Enter a group name.";
      el("group-name").focus();
      return;
    }
    const members = [], destinations = new Set();
    for (const row of el("members").children) {
      const check = row.querySelector("[data-member-id]");
      if (!check?.checked) continue;
      const m = eligible().find(item => item.id === check.dataset.memberId);
      if (!m) return;
      const identity = JSON.stringify([(m.destination || "").toLowerCase(), m.model]);
      if (destinations.has(identity)) {
        el("group-error").textContent = "Two selections use the same model at the same endpoint. Choose distinct models.";
        check.focus();
        return;
      }
      destinations.add(identity);
      members.push({ id:m.id, revision:m.revision, role:row.querySelector("select").value, label:labelOf(m) });
    }
    if (!members.length || members.length > 4) return;
    const g = { id:crypto.randomUUID(), name, members, seconds:el("group-seconds").valueAsNumber,
      budget:el("group-budget").value === "" ? null : el("group-budget").valueAsNumber, prompt:"", turns:[] };
    state().groups.push(g);
    state().groupID = g.id;
    el("group-dialog").close();
    refresh();
    el("prompt").focus();
  }

  function clear() {
    const g = group();
    if (!g || busy() || !window.confirm("Clear the conversation and draft in “" + g.name + "”?")) return;
    g.turns = [];
    g.prompt = "";
    g.useHistory = true;
    refresh();
    el("prompt").focus();
  }

  function remove() {
    const g = group();
    if (!g || busy() || !window.confirm("Remove “" + g.name + "” and its conversation from this project?")) return;
    const chat = state();
    chat.groups = chat.groups.filter(item => item !== g);
    chat.groupID = chat.groups[0]?.id || "";
    refresh();
    el("group-add").focus();
  }

  function renderEmpty(root, g) {
    const team = state().routing === "team";
    const empty = node("div", "studio-group-empty");
    const heading = !g ? "Choose your collaborators" : team ? "Work through a change together" : "Route a task to a specialist";
    empty.append(node("h3", "", heading));
    let copy = team ? "A lead drafts the answer, teammates review it, and the lead revises it." : "Auto picks a member for each task using its specialty and available pricing.";
    if (!g) copy = team
      ? "Choose Subscriptions for Claude Code and Codex, or create a group of API or local models to draft and review together."
      : "Choose Subscriptions to route between Claude Code and Codex, or create a group of API or local models.";
    empty.append(node("p", "", copy));
    if (g) {
      const roster = node("ul", "studio-roster");
      for (const member of g.members) {
        const li = node("li");
        li.append(marker(member.role, member.label), node("strong", "", member.label), node("small", "", title(member.role)));
        roster.append(li);
      }
      empty.append(roster);
    } else empty.append(button("Create a group", "subtle small", "plus", configure));
    root.append(empty);
  }

  function marker(role, label) {
    const mark = node("span", "studio-initial", Array.from(label.trim())[0]?.toUpperCase() || "•");
    mark.dataset.role = role;
    mark.setAttribute("aria-hidden", "true");
    return mark;
  }

  function trace(step, index) {
    const row = node("li", "studio-trace-step");
    row.dataset.stepIndex = index;
    row.dataset.state = step.state;
    const body = node("div");
    const heading = node("div", "studio-trace-heading");
    heading.append(node("strong", "", labelOf(step)), node("small", "studio-step-status", title(step.state)));
    body.append(heading, node("small", "", stages[step.stage] + " · " + title(step.role)));
    if (step.error) body.append(node("p", "studio-team-error", step.error));
    if (step.text && ["draft","review"].includes(step.stage)) {
      const details = node("details", "studio-evidence");
      details.open = Boolean(step.open);
      details.ontoggle = () => { step.open = details.open; };
      details.append(node("summary", "", step.stage === "draft" ? "Read draft" : "Read review"), node("pre", "", step.text));
      body.append(details);
    }
    row.append(marker(step.role, labelOf(step)), body);
    return row;
  }

  function renderTurn(turn) {
    const article = node("article", "studio-group-turn");
    const question = node("div", "studio-message");
    question.append(node("strong", "", "You"), node("p", "", turn.prompt));
    if (turn.attachment) question.append(node("small", "", "Attached " + turn.attachment));
    article.append(question);
    if (turn.steps.length) {
      const route = node("details", "studio-route-note");
      route.open = Boolean(turn.routeOpen);
      route.ontoggle = () => { turn.routeOpen = route.open; };
      route.append(node("summary", "", title(turn.strategy) + " · " + title(turn.task)), node("p", "", turn.reason));
      article.append(route);
      const list = node("ol", "studio-trace");
      list.append(...turn.steps.map(trace));
      article.append(list);
    }
    if (turn.error) article.append(node("p", "studio-team-error", turn.error));
    if (turn.reply) {
      const answer = node("div", "studio-message studio-final");
      answer.append(node("strong", "", "Final answer"), node("p", "", turn.reply.text));
      const actions = node("div", "studio-proposals");
      for (const kind of ["edit", "command"]) if (turn.reply[kind]) actions.append(proposalAction(turn.reply, kind));
      if (actions.childElementCount) answer.append(actions);
      article.append(answer);
    }
    return article;
  }

  function render() {
    const root = el("messages"), g = group();
    root.replaceChildren();
    if (!g?.turns.length) renderEmpty(root, g);
    if (g?.turns.length) root.append(...g.turns.map(renderTurn));
    if (catalog().error) root.append(node("p", "studio-team-error", catalog().error), button("Retry model list", "subtle small", "refresh", loadModels));
    else if (catalog().loaded && !eligible().length) root.append(providerHint());
    else if (g && catalog().loaded && !validGroup(g)) root.append(node("p", "studio-team-error", "A member changed or is unavailable. Create a new group to choose different members."));
    else if (g && state().routing === "team" && g.members.length < 2) root.append(node("p", "studio-team-error", "Team needs at least two members. Choose Auto or create another group."));
    root.scrollTop = root.scrollHeight;
  }

  function review(op, input, plan) {
    const body = el("task-body");
    const facts = node("dl", "studio-task-facts");
    for (const [label, value] of [["Model calls", String(plan.calls)], ["Task limit", plan.seconds + " s"], ["API estimate", price(plan.cost_usd)]]) {
      const fact = node("div");
      fact.append(node("dt", "", label), node("dd", "", value));
      if (label === "API estimate") fact.append(node("small", "", input.budget === null ? "No task cap" : "Task cap " + price(input.budget)));
      facts.append(fact);
    }
    const scope = ["Your message", input.document?.path, input.history.length + " previous group exchange" + (input.history.length === 1 ? "" : "s")].filter(Boolean).join(" · ");
    body.replaceChildren(facts, node("h3", "", "Shared context"), node("p", "", scope));
    if (plan.steps.some(s => !s.local)) body.append(node("p", "studio-bill-note", "Hosted API usage may incur charges, including calls started before a task stops."));
    if (input.strategy === "team") body.append(node("p", "", "Reviewers receive the lead’s draft. The lead receives their reviews for the final revision."));
    const shared = node("details", "studio-shared");
    shared.id = "studio-shared-content";
    shared.append(node("summary", "", "Show shared content"), node("h4", "", "Your message"), node("pre", "", input.prompt));
    if (input.document) shared.append(node("h4", "", input.document.path), node("pre", "studio-shared-file", input.document.text));
    for (const [index, pair] of input.history.entries()) {
      shared.append(node("h4", "", "Previous question " + (index + 1)), node("pre", "studio-shared-question", pair.question),
        node("h4", "", "Final answer " + (index + 1)), node("pre", "studio-shared-answer", pair.answer));
    }
    body.append(shared, node("h3", "", "Task · " + title(plan.task)), node("p", "studio-task-prompt", input.prompt),
      node("h3", "", "Lead · " + labelOf(plan.steps[0])), node("p", "", plan.reason));
    const list = node("ol", "studio-task-destinations");
    for (const step of plan.steps) {
      const row = node("li");
      const info = node("div");
      info.append(node("strong", "", labelOf(step)), node("small", "", [stages[step.stage], title(step.role), step.local ? "Local" : "Hosted API", price(step.cost_usd)].join(" · ")),
        node("code", "", step.destination));
      row.append(marker(step.role, labelOf(step)), info);
      list.append(row);
    }
    body.append(node("h3", "", "Destinations"), list);
    return new Promise(resolve => {
      op.choose = accepted => {
        op.choose = null;
        el("task-dialog").close();
        el("task-body").replaceChildren();
        resolve(accepted);
      };
      el("task-dialog").showModal();
      el("task-cancel").focus();
    });
  }

  function reject(op) {
    if (!op.token) return;
    const token = op.token;
    op.token = null;
    api("studio/reject", { id:op.id, token }).catch(() => {});
  }

  function stopped(turn, message) {
    for (const step of turn.steps) {
      if (step.state === "queued") step.state = "skipped";
      if (step.state === "running") step.state = "stopped";
    }
    const usage = !/usage|charge/i.test(message) && turn.steps.some(s => !s.local);
    turn.error = message + (usage ? " Started API calls may incur charges." : "");
  }

  async function send() {
    const session = owner(), g = group();
    if (!session || busy() || !validGroup(g) || el("send").disabled) return;
    const file = el("attach").checked ? current() : null;
    const snapshot = file ? { doc:file, path:file.path, revision:file.revision, version:file.version } : null;
    const document = file ? { path:file.path, text:file.text, revision:file.revision } : null;
    const op = { id:session.project.id, controller:new AbortController(), group:g };
    const input = { id:op.id, strategy:state().routing, members:g.members.map(({ id, revision, role }) => ({ id, revision, role })),
      seconds:g.seconds, budget:g.budget, mode:state().mode, prompt:g.prompt, document, history:history(g), signal:op.controller.signal };
    operation = op;
    controls();
    try {
      const plan = await previewTask(api, input);
      op.token = plan.token;
      input.signal.throwIfAborted();
      if (operation !== op || owner() !== session || !await review(op, input, plan)) return;
      input.signal.throwIfAborted();
      const turn = { prompt:input.prompt, attachment:document?.path, strategy:input.strategy, task:plan.task, reason:plan.reason,
        steps:plan.steps.map(s => ({ ...s, state:"queued" })) };
      op.turn = turn;
      g.turns.push(turn);
      g.prompt = el("prompt").value = "";
      el("attach").checked = false;
      render();
      controls();
      const token = op.token;
      op.token = null;
      const result = await runTask(api, { id:op.id, token, plan, mode:input.mode, document, signal:input.signal, onEvent(event) {
        if (operation !== op || input.signal.aborted) return;
        const step = turn.steps[event.index];
        if (!step) return;
        Object.assign(step, event);
        const row = el("messages").lastElementChild?.querySelector('[data-step-index="' + event.index + '"]');
        row?.replaceWith(trace(step, event.index));
      } });
      input.signal.throwIfAborted();
      if (operation !== op) return;
      turn.reply = { text:result.text };
      g.useHistory = true;
      if (input.mode === "agent") Object.assign(turn.reply, { edit:result.edit, command:result.command, snapshot });
    } catch (error) {
      if (operation !== op || session !== owner()) return;
      if (!op.turn) { op.turn = { prompt:input.prompt, attachment:document?.path, steps:[] }; g.turns.push(op.turn); }
      stopped(op.turn, input.signal.aborted ? "Task stopped." : String(error.message || error));
      g.prompt = el("prompt").value = input.prompt;
    } finally {
      reject(op);
      if (operation === op) {
        operation = null;
        render();
        controls();
        if (session === owner() && el("prompt").isConnected && !el("prompt").disabled && !window.document.querySelector("dialog[open]") &&
            (window.document.activeElement === window.document.body || el("compose").contains(window.document.activeElement))) el("prompt").focus();
      }
    }
  }

  function stop() {
    if (!operation) return;
    operation.choose?.(false);
    operation.controller.abort();
    reject(operation);
  }

  function leave() {
    if (operation?.turn) {
      stopped(operation.turn, "Task stopped.");
      operation.group.prompt = operation.turn.prompt;
    }
    stop();
    operation = null;
    el("group-dialog").close();
    el("task-dialog").close();
    el("group-form").reset();
    for (const name of ["members", "group", "task-body", "member-count", "group-error"]) el(name).replaceChildren();
  }

  function bind() {
    el("use-history").onchange = () => {
      const g = group();
      if (!g || !active() || busy()) return;
      g.useHistory = el("use-history").checked;
      controls();
    };
    el("routing").onchange = () => {
      if (!state() || busy()) return;
      state().routing = el("routing").value;
      refresh();
      if (active() && !group()) configure();
    };
    el("group").onchange = () => {
      if (!state() || busy()) return;
      state().groupID = el("group").value;
      refresh();
    };
    el("group-add").onclick = configure;
    el("group-remove").onclick = remove;
    el("group-form").onsubmit = createGroup;
    el("group-cancel").onclick = () => el("group-dialog").close();
    el("task-start").onclick = () => operation?.choose?.(true);
    el("task-cancel").onclick = () => operation?.choose?.(false);
    el("task-dialog").oncancel = event => { event.preventDefault(); operation?.choose?.(false); };
  }

  return { bind, open, leave, clear, active, group, busy, send, stop, render, updateControls,
    setRouting(mode) {
      if (state().routing === mode || busy()) return;
      state().routing = mode;
      refresh();
    },
    catalogReady() { if (el("group-dialog").open) renderMembers(); } };
}
