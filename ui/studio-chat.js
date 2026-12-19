import { assist } from "./studio-actions.js";
import { createStudioTeam } from "./studio-team.js";
import { createHandoff } from "./studio-handoff.js";

export function createStudioChat({ $, el, node, button, api, current, owner, shell, proposeEdit, reviewCommand, catalogReady }) {
  let models = [], inventory = [], turn, loaded = false, catalogError = "";
  const proposalControls = new WeakMap();
  const state = () => owner()?.state.chat;
  const model = () => models.find(item => item.id === state()?.modelID);
  const team = createStudioTeam({ el, node, button, api, owner, current, state, proposalAction,
    catalog:() => ({ models, inventory, loaded, error:catalogError }), loadModels, messages, controls });
  const handoff = createHandoff({ $, owner, state, shell, importDraft });
  const modes = {
    ask:{ placeholder:"Ask about your code…", help:"Ask a question about your project. Attach the open file to share its current contents." },
    plan:{ placeholder:"Describe the change you’re planning…", help:"Describe a change to get an implementation plan." },
    agent:{ placeholder:"Describe an edit or command…", help:"Request an edit or a shell command. Review each proposal before applying it." },
  };
  function destination(item) {
    if (item.provider === "demo") return "Simulated";
    if (item.provider === "chatgpt") return "ChatGPT plan";
    return item.local ? "Local" : "Hosted API · usage charges may apply";
  }

  function selectThread(item) {
    if (!item) return;
    const chat = state();
    const key = JSON.stringify([item.id, item.revision]);
    if (chat.key === key) return;
    if (chat.key) chat.threads.set(chat.key, { messages:chat.messages, prompt:chat.prompt });
    const thread = chat.threads.get(key);
    chat.messages = thread?.messages || [];
    chat.prompt = thread?.prompt || "";
    chat.key = key;
    chat.modelID = item.id;
    if (!team.active()) {
      el("prompt").value = chat.prompt;
      el("attach").checked = false;
    }
  }

  function controls() {
    const chat = state();
    if (!chat) return;
    const selected = model(), file = current(), busy = Boolean(turn) || team.busy();
    el("routing").disabled = busy;
    el("routing").value = chat.routing;
    el("manual-config").hidden = team.active();
    el("handoff").hidden = team.active();
    el("handoff").disabled = busy || !loaded;
    el("group-config").hidden = !team.active();
    el("prompt").disabled = team.active() && (busy || !team.group());
    el("model").disabled = busy || !models.length;
    el("new-chat").disabled = busy;
    for (const b of $("studio").querySelectorAll("[data-studio-mode]")) {
      b.setAttribute("aria-pressed", String(b.dataset.studioMode === chat.mode));
      b.disabled = busy;
    }
    el("destination").textContent = selected ? [destination(selected), selected.destination].filter(Boolean).join(" · ") : catalogError || (loaded ? "No eligible models" : "Loading models…");
    el("prompt").placeholder = modes[chat.mode].placeholder;
    el("send").disabled = busy || !selected || !el("prompt").value.trim();
    el("send").hidden = busy;
    el("stop").hidden = !busy;
    el("attach").disabled = !file || busy;
    if (!file) el("attach").checked = false;
    el("scope").textContent = file ? "Attach " + file.path : "Attach current file (open a file first)";
    const sharing = el("attach").checked ? "Message + file" : "Message only";
    el("sharing").textContent = busy ? "Waiting for response…" : sharing + (chat.messages.some(m => m.complete) ? " + chat history" : "");
    if (team.active()) team.updateControls();
  }

  function proposalAction(message, kind) {
    const wrapper = node("span", "studio-proposal");
    const status = node("small", "studio-proposal-status");
    const label = "Review " + kind;
    const action = button(label, "subtle small", kind === "edit" ? "edit" : "terminal", () => {
      if (kind === "edit") proposeEdit(message.edit, message.snapshot, report);
      else reviewCommand(message.command, report);
    });
    function report(phase, detail) {
      message.progress ||= {};
      message.progress[kind] = { phase, detail };
      proposalControls.get(message)?.[kind]?.();
    }
    function paint() {
      const progress = message.progress?.[kind];
      const phase = progress?.phase;
      status.textContent = progress?.detail || "";
      status.dataset.phase = phase || "";
      status.hidden = !progress;
      action.disabled = phase === "running" || phase === "applied";
      action.lastChild.textContent = phase === "applied" ? "Edit applied" : phase === "running" ? "Running command" : label + (progress ? " again" : "");
    }
    if (!proposalControls.has(message)) proposalControls.set(message, {});
    proposalControls.get(message)[kind] = paint;
    wrapper.append(action, status);
    paint();
    return wrapper;
  }

  function messages() {
    const chat = state();
    if (team.active()) { team.render(); return; }
    const log = el("messages");
    log.replaceChildren();
    if (!chat.messages.length) log.append(node("p", "studio-chat-empty", modes[chat.mode].help));
    if (loaded && models.every(item => item.provider === "demo") && !catalogError) {
      const hint = node("p", "studio-model-help", "For more models, open ");
      const link = node("a", "", "Chat");
      link.href = "#chat";
      hint.append(link, " and choose Providers.");
      log.append(hint);
    }
    if (catalogError) log.append(button("Retry model list", "subtle small", "refresh", loadModels));
    for (const message of chat.messages) {
      const article = node("article", "studio-message");
      article.append(node("strong", "", message.role === "user" ? "You" : message.modelLabel), node("p", "", message.text));
      if (message.attachment) article.append(node("small", "", "Attached " + message.attachment));
      if (message.edit || message.command) {
        const actions = node("div", "studio-proposals");
        if (message.edit) actions.append(proposalAction(message, "edit"));
        if (message.command) actions.append(proposalAction(message, "command"));
        article.append(actions);
      }
      if (message.error) {
        article.append(node("p", "", message.error));
        const retry = button("Retry message", "subtle small", "refresh", () => {
          if (turn) return;
          if (chat.prompt && chat.prompt !== message.text && !window.confirm("Replace the current draft with this earlier message?")) return;
          el("prompt").value = chat.prompt = message.text;
          el("attach").checked = false;
          controls();
          el("prompt").focus();
        });
        retry.disabled = Boolean(turn);
        article.append(retry);
      }
      log.append(article);
    }
    log.scrollTop = log.scrollHeight;
  }

  async function loadModels() {
    const session = owner();
    if (!session) return;
    loaded = false;
    catalogError = "";
    controls();
    try {
      const catalog = await api("workspace", undefined, { signal:session.controller.signal });
      if (session !== owner()) return;
      inventory = catalog.models || [];
      models = inventory.filter(item => ["ready","discovered"].includes(item.status) && (!catalog.local_only || item.local || item.provider === "demo"));
      const chat = state();
      const selected = models.find(m => m.id === chat.modelID) || models.find(m => m.provider === "demo") || models[0];
      selectThread(selected);
      const selector = el("model");
      selector.replaceChildren();
      for (const item of models) {
        const option = node("option", "", item.label || item.model || item.id);
        option.value = item.id;
        selector.append(option);
      }
      if (!models.length) selector.append(node("option", "", "No models available"));
      if (selected) selector.value = selected.id;
    } catch (error) {
      if (session !== owner()) return;
      catalogError = error.message;
    } finally {
      if (session === owner()) { loaded = true; team.catalogReady(); messages(); controls(); catalogReady?.(); }
    }
  }

  async function send(event) {
    event.preventDefault();
    if (team.active()) { await team.send(); return; }
    const session = owner(), chat = state(), item = model();
    const prompt = el("prompt").value;
    if (!session || turn || !item || !prompt.trim()) return;
    const file = el("attach").checked && current();
    const snapshot = file ? { doc:file, path:file.path, revision:file.revision, version:file.version } : null;
    const document = file ? { path:file.path, text:file.text, revision:file.revision } : null;
    const history = chat.messages.filter(m => m.complete).slice(-12).map(m => ({ role:m.role, content:m.text }));
    const message = { role:"user", text:prompt, attachment:file?.path };
    chat.messages.push(message);
    const operation = new AbortController();
    turn = operation;
    chat.prompt = el("prompt").value = "";
    el("attach").checked = false;
    messages();
    controls();
    try {
      const result = await assist(api, { mode:chat.mode, model:item, prompt, document, history, shell:shell(), signal:operation.signal });
      operation.signal.throwIfAborted();
      if (owner() !== session || turn !== operation) return;
      message.complete = true;
      const reply = { role:"assistant", text:result.text, modelLabel:item.label || item.model || item.id, complete:true };
      if (chat.mode === "agent") Object.assign(reply, { edit:result.edit, command:result.command, snapshot });
      chat.messages.push(reply);
    } catch (error) {
      if (owner() !== session || turn !== operation) return;
      message.error = operation.signal.aborted ? "Response stopped." : error.message;
      if (!chat.prompt) chat.prompt = el("prompt").value = prompt;
    } finally {
      if (owner() === session && turn === operation) { turn = null; messages(); controls(); }
    }
  }

  function bind() {
    team.bind();
    handoff.bind();
    for (const b of $("studio").querySelectorAll("[data-studio-mode]")) b.onclick = () => {
      state().mode = b.dataset.studioMode;
      messages();
      controls();
    };
    el("model").onchange = () => {
      selectThread(models.find(item => item.id === el("model").value));
      messages();
      controls();
    };
    el("attach").onchange = controls;
    el("new-chat").onclick = () => {
      if (team.active()) { team.clear(); return; }
      const chat = state();
      if ((chat.prompt || chat.messages.length) && !window.confirm("Clear this conversation and start a new chat?")) return;
      chat.messages = [];
      el("prompt").value = chat.prompt = "";
      el("attach").checked = false;
      messages();
      controls();
      el("prompt").focus();
    };
    el("prompt").oninput = () => {
      const thread = team.active() ? team.group() : state();
      if (thread) thread.prompt = el("prompt").value;
      controls();
    };
    el("prompt").onkeydown = event => {
      if (event.key !== "Enter" || event.isComposing || event.keyCode === 229 || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return;
      event.preventDefault();
      if (!event.repeat && !el("send").disabled) el("compose").requestSubmit(el("send"));
    };
    el("compose").onsubmit = send;
    el("stop").onclick = () => team.active() ? team.stop() : turn?.abort();
  }

  function open(desktopTeam) {
    const project = owner().state;
    project.chat ||= { messages:[], threads:new Map(), prompt:"", mode:"ask", modelID:"" };
    if (desktopTeam) {
      const chat = project.chat;
      chat.groups ||= [];
      let number = chat.groups.length + 1;
      while (chat.groups.some(g => g.name === "Desktop team " + number)) number++;
      chat.routing = desktopTeam.strategy;
      chat.mode = "plan";
      chat.groupID = crypto.randomUUID();
      chat.groups.push({ id:chat.groupID, name:"Desktop team " + number,
        members:desktopTeam.members, seconds:desktopTeam.seconds, budget:desktopTeam.budget,
        prompt:desktopTeam.text, turns:[], useHistory:false });
    }
    team.open();
    el("attach").checked = false;
    messages();
    loadModels();
  }

  function leave() {
    handoff.close();
    team.leave();
    if (turn) {
      const chat = state();
      const last = chat.messages[chat.messages.length - 1];
      if (last?.role === "user") {
        last.error = "Response stopped.";
        if (!chat.prompt) chat.prompt = last.text;
      }
      turn.abort();
    }
    turn = null;
    models = [];
    inventory = [];
    catalogError = "";
    loaded = false;
    el("prompt").value = "";
    el("attach").checked = false;
    for (const name of ["messages","model","scope","sharing","destination"]) el(name).replaceChildren();
  }
  function recipient() {
    const item = model();
    if (!loaded || catalogError || !item) return "";
    return [item.label || item.model || item.id, destination(item), item.destination].filter(Boolean).join(" · ");
  }

  function importDraft(text) {
    team.setRouting("manual");
    el("attach").checked = false;
    el("prompt").value = state().prompt = text;
    controls();
    el("prompt").focus();
    el("prompt").setSelectionRange(0, 0);
    el("prompt").scrollTop = 0;
  }

  return { bind, open, leave, controls, recipient, importDraft, setRouting:team.setRouting, busy:() => Boolean(turn) || team.busy() };
}
