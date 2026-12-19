import { mountNative } from "./native-bridge.js";
import { createTimeline, streamLoop } from "./studio-loop.js";
import { renderPairChecks, workflows } from "./pairing.js";
import { specialties } from "./studio-team.js";

const keys = { enter:"\r", esc:"\x1b", up:"\x1b[A", down:"\x1b[B" };
const tools = { claude:"Claude Code", codex:"Codex" };
const reviewHint = "Review the route locally before opening a session.";

export function createStudioNative({ $, node, icon, api, setRouting, afterSession, viewChanges }) {
  const el = name => $("native-" + name);
  const dialog = el("dialog"), host = el("host");
  const keyButtons = dialog.querySelectorAll("[data-native-key]");
  const timeline = createTimeline({ el, node, icon });
  let view;

  function note(text, error = false) {
    el("note").textContent = text;
    el("note").classList.toggle("warning", error);
  }

  function controls() {
    const { checking, pending, ready, draft } = view;
    el("refresh").disabled = checking || pending;
    el("copy-task").hidden = !view.disconnected || !draft.task.trim();
    el("review").disabled = checking || pending || !ready || !draft.task.trim();
    for (const name of ["task", "claude-role", "codex-role", "workflows", "loop", "rounds", "lead-tool", "check"]) el(name).disabled = pending;
    el("mode").disabled = pending || Boolean(view.plan);
    el("count").textContent = draft.task.length + " / 2000";
  }

  function disconnected(op) {
    op.ready = false;
    op.disconnected = true;
    renderPairChecks(el("checks"), node, null, { accountsOnly:op.loop });
    el("status").textContent = "Can’t reach local LLMR. Try Refresh.";
    el("status").className = "warning";
    el("help").hidden = true;
    note("No task started. If LLMR stopped, copy your task, reopen Start LLMR Projects.cmd and use the new tab.", true);
  }

  function config() {
    const { draft, mode, loop } = view, team = mode === "team";
    el("mode").value = mode;
    el("loop").checked = loop;
    el("settings").hidden = !loop;
    el("lead-label").hidden = !team;
    el("heading").textContent = team ? loop ? "Team roles" : "Pair with Claude Code and Codex" : "Assign specialties";
    el("workflows").hidden = !team || loop;
    el("lead").hidden = el("partner").hidden = !team;
    el("handoff").querySelector(".pair-connector").hidden = !team && !loop;
    el("handoff").classList.toggle("loop-pair", loop);
    el("or").hidden = team || loop;
    el("claude-role").hidden = el("codex-role").hidden = team;
    el("claude-role").value = draft.claude_role;
    el("codex-role").value = draft.codex_role;
    const workflow = workflows[draft.workflow];
    el("workflow-" + draft.workflow).checked = true;
    const claudeEdits = el("lead-tool").value === "claude";
    el("lead").textContent = loop ? (claudeEdits ? "Editor" : "Reviewer") : "Lead";
    el("partner").textContent = loop ? (claudeEdits ? "Reviewer" : "Editor") : workflow.role;
    el("description").textContent = loop
      ? team ? "The reviewer reads the changes and sends any issues back to the editor for another round."
        : "Auto picks the editor by specialty. The other tool reviews the changes and can request another round."
      : team
      ? "The official Codex plugin supports this workflow. " + workflow.description
      : "Auto matches each task to one specialist locally. You can check the choice before starting.";
    el("task").placeholder = loop ? "What should change? Include what must be true when it’s done." : "Describe the change or question…";
  }

  function show(stage) {
    const live = stage === "live", preview = stage === "preview", timeline = stage === "timeline";
    dialog.dataset.stage = stage;
    el("title").textContent = live || timeline ? (view.mode === "team" ? "Team" : "Auto") : preview ? "Review task" : "Subscriptions";
    el("body").hidden = el("actions").hidden = dialog.querySelector(".native-mode-picker").hidden = live || timeline;
    el("loop-choice").hidden = preview;
    el("timeline").hidden = !timeline;
    el("setup").hidden = el("readiness").hidden = el("review").hidden = preview;
    el("preview").hidden = el("consent").hidden = el("edit").hidden = el("start").hidden = !preview;
    el("live").hidden = el("expand").hidden = !live;
    el("stop").hidden = !live && !timeline;
    el("stop").lastChild.textContent = timeline ? "Stop task" : "End session";
    el("body").scrollTop = 0;
    controls();
  }

  async function refresh() {
    const op = view;
    if (!op || op.checking || op.pending || op.plan || op.run) return;
    const loop = op.loop;
    op.checking = true;
    op.ready = false;
    op.disconnected = false;
    el("copy-task").textContent = "Copy task";
    el("status").textContent = loop ? "Checking your subscriptions…" : "Checking both accounts and the plugin…";
    el("status").className = "";
    el("help").hidden = true;
    renderPairChecks(el("checks"), node, null, { accountsOnly:loop });
    controls();
    note(reviewHint);
    try {
      const result = await api(loop ? "studio/loop-check" : "projects/pair-check", { id:op.id }, { signal:op.controller.signal });
      if (op !== view || op.loop !== loop) return;
      const valid = renderPairChecks(el("checks"), node, result, { accountsOnly:loop });
      op.ready = valid && result.ready && result.can_launch;
      el("status").textContent = op.ready ? "Ready to start in the editor." : result.reason ||
        (result.ready && !result.can_launch ? "This system can’t start an embedded session." :
          loop ? "Check both subscription sign-ins." : "Check both subscription sign-ins and the plugin.");
    } catch (error) {
      if (op !== view || op.loop !== loop) return;
      if (error.code === "gateway_unreachable") return disconnected(op);
      el("status").textContent = error.message + " Refresh to check again.";
    } finally {
      if (op === view) {
        op.checking = false;
        // Finish a pending probe before switching readiness requirements.
        if (op.loop !== loop) return refresh();
        el("status").className = op.ready ? "ready" : "warning";
        el("help").hidden = op.ready || op.disconnected;
        controls();
      }
    }
  }

  function reject(id, token) {
    if (token) api("studio/reject", { id, token }).catch(() => {});
  }

  function edit() {
    reject(view.id, view.plan?.token);
    view.plan = null;
    show("setup");
    note(reviewHint);
    el("task").focus();
  }

  async function review() {
    const op = view;
    if (!op || el("review").disabled || op.plan || op.run) return;
    const { id, mode, draft, loop } = op, team = mode === "team";
    const input = { id, mode, task:draft.task, claude_role:team ? "" : draft.claude_role,
      codex_role:team ? "" : draft.codex_role };
    if (loop) {
      input.lead = team ? el("lead-tool").value : "";
      input.rounds = Number(el("rounds").value);
      input.check = el("check").value;
    } else input.workflow = team ? draft.workflow : "";
    op.pending = true;
    controls();
    note("Checking the route locally…");
    try {
      const plan = await api(loop ? "studio/loop-preview" : "studio/native-preview", input, { signal:op.controller.signal });
      if (op !== view || !dialog.open) return reject(id, plan.token);
      if (!plan.token || !Object.hasOwn(tools, plan.target) || (team && plan.target !== (loop ? input.lead : "claude")) ||
          (loop && (plan.rounds !== input.rounds || plan.check !== input.check ||
            !Object.hasOwn(tools, plan.reviewer) || plan.reviewer === plan.target))) {
        reject(id, plan.token);
        throw new Error("Couldn’t confirm this route. Review the task again.");
      }
      op.plan = plan;
      const target = loop ? tools[plan.target] + " edits · " + tools[plan.reviewer] + " reviews" :
        team ? "Claude Code → Codex · " + workflows[draft.workflow].name : tools[plan.target];
      el("route").replaceChildren(icon(plan.target), target);
      el("target").textContent = target;
      el("reason").textContent = plan.reason;
      el("prompt").textContent = input.task;
      el("provider").textContent = loop
        ? "Both tools use your subscriptions directly. Your task, code and feedback can go to Anthropic and OpenAI."
        : team
        ? "Claude Code and Codex can read this project and share code with Anthropic and OpenAI."
        : plan.target === "claude"
          ? "Claude Code can read this project and share code with Anthropic. If Claude invokes Codex through the installed plugin, OpenAI can also receive code."
          : "Codex can read this project and share code with OpenAI.";
      el("guidance").hidden = !team || loop;
      el("terms").hidden = el("auto-access").hidden = !loop;
      el("manual-access").hidden = loop;
      el("start").firstChild.textContent = loop ? "Allow & start " : "Start session ";
      if (loop) {
        el("criteria").textContent = plan.check
          ? "The read-only reviewer must approve the work and this PowerShell check must pass. Only the pass or fail result is shared."
          : "The read-only reviewer must approve the work. No local check is configured.";
        el("command").hidden = !plan.check;
        el("command").textContent = plan.check;
        el("limits").textContent = (plan.rounds > 1 ? "Feedback returns to the editor for fixes. " : "") +
          "LLMR stops after " + plan.rounds + (plan.rounds === 1 ? " round" : " rounds") +
          " or 30 minutes, whichever comes first." +
          (plan.check ? " The check runs once per round. Use an offline check to avoid external charges." : "");
      }
      show("preview");
      note(loop ? "Starting sends your task and allows edits without further prompts." : "You’ll insert the task once the tool is ready.");
      el("title").focus();
    } catch (error) {
      if (op !== view) return;
      if (error.code === "gateway_unreachable") return disconnected(op);
      note(error.message, true);
    } finally {
      if (op === view) { op.pending = false; controls(); }
    }
  }

  function connected(value) {
    el("insert").disabled = !value;
    for (const button of keyButtons) button.disabled = !value;
    el("connection").textContent = value ? "Connected" : "Connecting…";
    el("connection").classList.toggle("ready", value);
  }

  function disposeRun(op) {
    const run = op.run;
    if (!run) return;
    op.run = null;
    run.live?.stop();
    run.controller.abort();
    host.replaceChildren();
    el("draft").replaceChildren();
    el("expand").setAttribute("aria-pressed", "false");
    el("expand").textContent = "Expand";
    dialog.classList.remove("expanded");
  }

  function finish(message, failed = false) {
    disposeRun(view);
    if (failed) {
      view.ready = false;
      el("status").textContent = "Refresh readiness before starting again.";
      el("status").className = "warning";
    }
    show("setup");
    note(message, failed);
    el("title").focus();
    afterSession();
  }

  function finishLoop(result) {
    disposeRun(view);
    timeline.finish(result);
    el("stop").hidden = true;
    if (document.activeElement === document.body || document.activeElement === el("stop")) el("title").focus();
    afterSession();
  }

  async function start() {
    const op = view;
    if (!op?.plan || op.run || !dialog.open) return;
    const plan = op.plan, { token } = plan;
    op.plan = null;
    const run = { controller:new AbortController() };
    op.run = run;
    if (op.loop) {
      show("timeline");
      timeline.begin(op.draft.task, plan);
      el("title").focus();
      try {
        const result = await streamLoop({ api, id:op.id, token, signal:run.controller.signal, onProgress:timeline.progress });
        if (view?.run === run) finishLoop(result);
      } catch (error) {
        if (view?.run !== run) return;
        reject(op.id, token);
        finishLoop({ state:"failed", message:error.message || "Check your sign-ins and saved files before starting again." });
      }
      return;
    }
    connected(false);
    el("draft").textContent = op.draft.task;
    el("handoff-help").hidden = op.mode !== "team";
    el("instruction").textContent = "Handle any trust prompts. When the tool asks for a task, insert it and press Enter to send.";
    show("live");
    el("title").focus();
    try {
      run.live = mountNative({ api, host, id:op.id, token, signal:run.controller.signal, onReady() {
        if (view?.run !== run) return;
        connected(true);
        run.live?.focus();
      } });
      await run.live.done;
      if (view?.run === run) finish("Session ended. Your task is still here.");
    } catch (error) {
      if (view?.run !== run) return;
      reject(op.id, token);
      finish(error.message || "The session couldn’t continue.", true);
    }
  }

  function open(owner, mode, workflow, unsaved, onClose, importedTask) {
    if (view) return;
    const draft = owner.state.native ||= { task:"", workflow:"review", claude_role:"performance", codex_role:"ui" };
    if (importedTask !== undefined) draft.task = importedTask;
    if (workflow) draft.workflow = workflow;
    view = { id:owner.project.id, draft, mode, loop:false, controller:new AbortController(), onClose };
    el("rounds").value = "3";
    el("lead-tool").value = "claude";
    setRouting(mode);
    el("project").textContent = owner.project.name;
    el("path").textContent = owner.project.path;
    el("task").value = draft.task;
    el("disk").textContent = unsaved ? "The tools read saved files on disk. Your unsaved changes stay in the editor." : "The tools read saved files on disk.";
    el("disk").classList.toggle("warning", unsaved);
    config();
    show("setup");
    dialog.showModal();
    el("title").focus();
    refresh();
  }

  function leave() {
    if (!view) return;
    const op = view;
    view = null;
    op.controller.abort();
    reject(op.id, op.plan?.token);
    disposeRun(op);
    dialog.close();
    el("task").value = el("check").value = "";
    timeline.clear();
    for (const name of ["project", "path", "route", "reason", "prompt", "checks", "target", "note", "status", "command"]) el(name).replaceChildren();
  }

  function close() {
    if (!view) return;
    const { run, onClose } = view;
    if (dialog.open && run && !window.confirm("End this session and clear its output? The task draft stays in this tab.")) return;
    leave();
    if (run) afterSession();
    onClose();
  }

  function bind() {
    for (const name of ["claude", "codex"]) {
      const select = el(name + "-role");
      for (const value of specialties) {
        const option = node("option", "", value === "ui" ? "UI" : value[0].toUpperCase() + value.slice(1));
        option.value = value;
        select.append(option);
      }
      select.onchange = () => { view.draft[name + "_role"] = select.value; };
    }
    el("mode").onchange = () => {
      view.mode = el("mode").value;
      setRouting(view.mode);
      config();
    };
    el("loop").onchange = () => {
      view.loop = el("loop").checked;
      config();
      refresh();
    };
    el("lead-tool").onchange = config;
    el("workflows").onchange = e => { view.draft.workflow = e.target.value; config(); };
    el("task").oninput = () => {
      view.draft.task = el("task").value;
      el("copy-task").textContent = "Copy task";
      controls();
    };
    el("copy-task").onclick = async () => {
      const op = view, task = op.draft.task;
      try {
        await navigator.clipboard.writeText(task);
        if (view === op && op.draft.task === task) el("copy-task").textContent = "Task copied";
      } catch {
        if (view !== op || !op.disconnected) return;
        el("task").focus();
        el("task").select();
        el("copy-task").textContent = "Press Ctrl+C";
      }
    };
    el("refresh").onclick = refresh;
    el("review").onclick = review;
    el("edit").onclick = edit;
    el("start").onclick = start;
    el("stop").onclick = () => {
      if (!view?.run) return;
      if (view.loop) finishLoop({ state:"stopped", message:"Any saved edits remain in the project. Review them before starting again." });
      else finish("Session stopped. You can edit the task or change routing.");
    };
    el("revise").onclick = () => { timeline.clear(); edit(); refresh(); };
    el("dismiss").onclick = close;
    el("view-changes").onclick = () => {
      if (!view || view.run) return;
      const { onClose } = view;
      leave();
      viewChanges(onClose);
    };
    el("expand").onclick = () => {
      const expanded = dialog.classList.toggle("expanded");
      el("expand").setAttribute("aria-pressed", String(expanded));
      el("expand").textContent = expanded ? "Restore" : "Expand";
      view.run.live?.fit();
    };
    el("insert").onclick = () => {
      const live = view.run.live;
      live.insert(view.draft.task);
      live.focus();
      el("instruction").textContent = "When you insert a task, check the text and press Enter to send it.";
    };
    for (const button of keyButtons) button.onclick = () => {
      const live = view.run.live;
      live.key(keys[button.dataset.nativeKey]);
      live.focus();
    };
    dialog.addEventListener("keydown", event => {
      if (view?.run && !view.loop && event.ctrlKey && event.shiftKey && event.code === "Space") {
        event.preventDefault();
        event.stopPropagation();
        if (!host.contains(event.target)) view.run.live?.focus();
        else el("insert").focus();
      }
    }, true);
    el("close").onclick = close;
    dialog.oncancel = event => {
      event.preventDefault();
      if (view?.run && host.contains(document.activeElement)) return;
      if (view?.plan) edit();
      else close();
    };
    dialog.onclose = () => { if (!dialog.open) close(); };
  }

  return { bind, open, leave, running:() => Boolean(view?.run) };
}
