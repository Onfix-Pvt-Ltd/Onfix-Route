import { renderSubscriptions } from "./groups.js";
import { startAgents } from "./agents-run.js";

const names = { codex:"Codex", claude:"Claude Code" };
const workflows = { decide:["investigate","challenge","decide"], build:["plan","implement","review"] };
const phases = {
  investigate:["Investigate", "Check the project and propose a solution."],
  challenge:["Challenge", "Look for risks and test the proposal."],
  decide:["Decide", "Weigh the feedback and recommend a path."],
  plan:["Plan", "Map out the changes and checks."],
  implement:["Implement", "Make the changes and report what passed."],
  review:["Review", "Check the saved work against the plan."],
};
const keys = { enter:"\r", esc:"\x1b", up:"\x1b[A", down:"\x1b[B" };
const length = value => Array.from(value).length;

function steps({workflow,lead}) {
  const other = lead === "codex" ? "claude" : "codex";
  return workflows[workflow].map((phase,i) => ({phase, tool:i === 1 ? other : lead}));
}

export function createAgents({ $, node, icon, api, copy, toast, confirmPolicy, refresh, navigate, openChanges }) {
  const el = name => $("agents-" + name);
  const page = $("agents"), form = el("form"), task = el("task"), picker = el("project");
  const keyButtons = page.querySelectorAll("[data-agents-key], #agents-focus");
  let visible = false, localOnly = false, checking = false, reviewing = false;
  let session = new AbortController(), revision = 0, folders = [], selected = "", status;
  let plan, run, reports = [], stage = "setup", turn = 0;

  function settings() {
    return { id:picker.value, task:task.value.trim(), workflow:form.elements.workflow.value,
      lead:form.elements.lead.value, pause:el("pause").checked, connected:el("connected").checked };
  }

  function message(text = "", diagnostic) {
    const box = el("error");
    box.textContent = text;
    box.hidden = !text;
    if (text && typeof diagnostic === "string" && diagnostic.length > 0 && diagnostic.length <= 500) {
      const details = node("details", "agents-diagnostic");
      const button = node("button", "button bare small");
      button.type = "button";
      button.append(icon("copy"), "Copy details");
      button.onclick = () => copy(diagnostic);
      details.append(node("summary", "", "Diagnostic details"), node("code", "", diagnostic), button);
      box.append(details);
    }
  }

  function mark(tool) {
    const result = node("span", "group-mark " + tool);
    result.append(icon(tool));
    return result;
  }

  function location(target, project) {
    target.replaceChildren();
    if (!project) return;
    target.append(node("code", "", project.path));
    if (project.branch) {
      const branch = node("span", "project-branch");
      branch.append(icon("branch"), project.branch);
      target.append(branch);
    }
  }

  function moveTo(target) {
    if (!visible) return;
    window.scrollTo(0, 0);
    target.focus({preventScroll:true});
  }

  function show(next) {
    stage = page.dataset.stage = next;
    for (const [ids, stages] of [
      ["intro refresh accounts form review", ["setup"]],
      ["context", ["review","live","paused","result"]],
      ["preview start edit", ["review"]],
      ["usage", ["setup","review"]],
      ["progress", ["live"]],
      ["original", ["live","paused","result"]],
      ["stop", ["live","paused"]],
      ["actions", ["setup","review","paused","result"]],
      ["continue", ["paused"]],
      ["output", ["paused","result"]],
      ["revise changes new", ["result"]],
    ]) for (const id of ids.split(" ")) el(id).hidden = !stages.includes(next);
  }

  function path() {
    const config = plan || settings(), itinerary = config.steps || steps(config);
    const list = el("path");
    const expanded = [...list.children].map(item => item.querySelector("details")?.open);
    list.replaceChildren();
    el("mode").textContent = config.pause ? "Review each" : "Automatic";
    for (const [index,{phase,tool}] of itinerary.entries()) {
      const item = node("li", tool);
      item.dataset.turn = index + 1;
      const slot = node("div","agents-station"), label = node("div","agents-phase");
      slot.append(mark(tool));
      label.append(node("span","", (index + 1) + " · " + phases[phase][0]), node("h3","",names[tool]));
      slot.append(label);
      item.append(slot);
      if (reports[index]) {
        item.classList.add("done");
        const check = node("span","agents-done");
        check.append(icon("check"));
        slot.append(check);
        const detail = node("details");
        const summary = node("summary", "", "Summary");
        summary.setAttribute("aria-label", phases[phase][0] + " summary from " + names[tool]);
        const copyReport = node("button", "button bare small");
        copyReport.type = "button";
        copyReport.append(icon("copy"), "Copy summary");
        copyReport.onclick = () => copy(reports[index]);
        detail.append(summary, node("p","agents-summary",reports[index]), copyReport);
        detail.open = Boolean(expanded[index]);
        item.append(detail);
      } else {
        const active = stage === "live" && turn === index + 1;
        if (active) item.setAttribute("aria-current","step");
        const note = stage === "result" ? (turn === index + 1 ? "No report received" : "Didn’t start") :
          stage === "paused" && index === reports.length ? "Up next" : phases[phase][1];
        item.append(node("p", "agents-step-note", note));
      }
      list.append(item);
    }
    el("hint").textContent = stage === "result" ?
      (reports.length ? "Copy reports before editing, starting a new task, reloading or signing out." : "No handoffs were made.") :
      stage === "paused" ? "Continue to share the task and summaries with " + names[itinerary[reports.length].tool] + "." :
      config.pause ? "Review the summary before the next agent starts." :
      "The next agent gets your task and all earlier summaries automatically.";
  }

  function configure() {
    const { connected, workflow } = settings();
    el("scope").textContent = connected ? "Use CLI integrations and native permissions." :
      workflow === "build" ? "Project only. Edits limited to implementation." :
        "Project only. Agents read saved files.";
    path();
    controls();
  }

  function controls() {
    const size = length(task.value), over = size > 2000;
    el("count").textContent = size + " / 2,000" + (over ? " · Shorten task" : "");
    task.setAttribute("aria-invalid", String(over));
    el("setup").disabled = reviewing;
    picker.disabled = reviewing || checking || !folders.length;
    el("refresh").disabled = checking || reviewing;
    el("refresh").setAttribute("aria-busy", String(checking));
    el("review").disabled = !picker.value || picker.disabled || localOnly || status?.local_only ||
      !status?.ready || !status?.can_launch || !task.value.trim() || over;
    el("review").firstChild.textContent = reviewing ? "Reviewing…" : "Review task";
  }

  function chooseFolder() {
    selected = picker.value;
    location(el("folder"), folders.find(p => p.id === selected));
    controls();
  }

  function readiness(error = "") {
    renderSubscriptions(el("tools"), node, icon, status, checking);
    const local = localOnly || status?.local_only;
    let reason = error;
    if (local) reason = "Local only is on. Both providers need hosted access to this task and project.";
    else if (!checking && !reason) {
      if (!status?.can_launch) reason = "Native agents require the Windows desktop gateway.";
      else if (!status.ready) reason = status.reason || "Sign in to both coding tools in Projects, then refresh here.";
      else if (!folders.length) reason = "Open a trusted project folder to get started.";
    }
    el("policy").hidden = !localOnly;
    el("reason").textContent = reason;
    el("guidance").hidden = !reason;
    controls();
  }

  async function load() {
    const version = ++revision, { signal } = session;
    checking = true;
    message();
    readiness();
    if (!picker.value) picker.replaceChildren(new Option("Checking projects…", ""));
    let issue = "";
    try {
      const [accounts, projects] = await Promise.all([
        api("groups/status", undefined, {signal}), api("projects", undefined, {signal}),
      ]);
      if (version !== revision || signal.aborted) return;
      status = accounts;
      folders = (projects.projects || []).filter(project => project.available);
      picker.replaceChildren();
      if (!folders.length) picker.add(new Option("No available project", ""));
      else if (selected && !folders.some(p => p.id === selected)) {
        picker.add(new Option("Previous folder unavailable. Choose a project", ""));
      }
      for (const project of folders) picker.add(new Option(project.name, project.id, false, project.id === selected));
      if (picker.value) chooseFolder();
      else location(el("folder"));
      if (Boolean(status.local_only) !== localOnly) await refresh();
    } catch (error) {
      if (version !== revision || signal.aborted) return;
      status = undefined;
      issue = error.message + " Refresh to try again.";
      if (!picker.value) picker.replaceChildren(new Option("Projects unavailable", ""));
    } finally {
      if (version === revision && !signal.aborted) {
        checking = false;
        readiness(issue);
      }
    }
  }

  function reject(token, id) {
    if (token) api("studio/reject", { id, token }, { signal:session.signal }).catch(() => {});
  }

  function clear() {
    el("verdict").hidden = true;
    if (stage === "review") reject(plan.token, plan.project.id);
    plan = undefined;
    reports = [];
    turn = 0;
    for (const id of ["status","location","confirm-task","original-task","report","report-title","terminal","speaker","path"]) el(id).replaceChildren();
    el("original").open = el("help").open = false;
    message();
    show("setup");
    configure();
  }

  function reviewText() {
    const build = plan.workflow === "build";
    const agent = names[plan.steps[1].tool];
    el("status").textContent = "Review task";
    location(el("location"), plan.project);
    el("confirm-task").textContent = el("original-task").textContent = plan.task;
    el("access").textContent = plan.connected ? "Connected tools · Native permissions" : "Project only · Saved files";
    el("permissions").textContent = plan.connected ?
      "Use a trusted folder with saved files. CLI settings govern edits, commands and installed integrations at every step. Answer native permission prompts here. LLMR never sends approval keys. Desktop-only apps may be unavailable. External services can charge separately." :
      "Use a trusted folder. Unsaved editor drafts are excluded. " +
      (build ? "Only " + agent + " can write during implementation." : "All three turns have read-only project access.") +
      " Codex can run sandboxed local commands. Claude uses file tools only. External integrations are off.";
    el("sharing").textContent = plan.pause ? "Review before each handoff" : "Automatic handoffs";
    show("review");
    path();
    moveTo(el("status"));
  }

  async function review() {
    if (!visible || stage !== "setup" || el("review").disabled) return;
    const version = ++revision, { signal } = session, data = settings();
    reviewing = true;
    message();
    controls();
    try {
      const result = await api("studio/agents-preview", data, {signal});
      if (signal.aborted) return;
      if (version !== revision || localOnly) return reject(result.token, data.id);
      const expected = steps(data);
      if (!result.token || result.project?.id !== data.id || result.steps?.length !== expected.length ||
          expected.some(({tool,phase},i) => result.steps[i].tool !== tool || result.steps[i].phase !== phase) ||
          ["task","workflow","lead","pause","connected"].some(k => result[k] !== data[k])) {
        reject(result.token, data.id);
        throw new Error("The review changed. Refresh and review the task again.");
      }
      plan = result;
      reviewText();
    } catch (error) {
      if (version === revision && !signal.aborted) message(error.message);
    } finally {
      if (version === revision && !signal.aborted) { reviewing = false; controls(); }
    }
  }

  function output() {
    const latest = reports.length - 1;
    const step = plan.steps[latest];
    el("copy").hidden = !step;
    el("report-title").textContent = step ? names[step.tool] + " · " + phases[step.phase][0] : "No summary received";
    el("report").textContent = reports[latest] || "Check any saved changes. Edit the task to review it again, or start a new task.";
    path();
    moveTo(el("status"));
  }

  function enableKeys(active) {
    for (const btn of keyButtons) btn.disabled = !active;
  }

  function event(row) {
    if (row.turn) {
      const paused = stage === "paused";
      turn = row.turn;
      const {tool,phase} = plan.steps[turn - 1];
      show("live");
      el("status").textContent = "Turn " + turn + " of 3 · " + phases[phase][0] + (plan.connected ? " with " + names[tool] : "");
      el("action").textContent = names[tool] + " · " + phases[phase][0];
      el("speaker").replaceChildren(mark(tool));
      el("detail").textContent = "Starting " + names[tool] + "…";
      el("help").open = false;
      path();
      if (paused) moveTo(el("status"));
    } else if (row.ready) {
      enableKeys(plan.connected);
      el("detail").textContent = plan.connected ? "Waiting for get_task. Check for native prompts." : "Delivering the task…";
    } else if (row.picked) {
      el("detail").textContent = plan.connected ? "Task picked up. Waiting for submit_result." : "Working in the project. Waiting for the report.";
    } else if (row.report) {
      reports.push(row.summary);
      enableKeys(false);
      if (row.waiting) {
        show("paused");
        el("status").textContent = "Paused · Review handoff " + turn + " of 2";
        el("continue").disabled = false;
        el("continue").firstChild.textContent = "Continue to " + names[plan.steps[turn].tool];
        output();
      } else {
        el("detail").textContent = turn === 3 ? "Finishing…" : "Passing the summary to the next agent…";
        path();
      }
    }
  }

  async function start() {
    if (!visible || stage !== "review" || run || localOnly) return;
    show("live");
    message();
    el("status").textContent = "Starting task…";
    el("action").textContent = "Preparing the first turn";
    el("detail").textContent = plan.connected ? "Opening the terminal…" : "Checking the project…";
    el("interactive").hidden = !plan.connected;
    el("stop").disabled = false;
    enableKeys(false);
    moveTo(el("status"));
    const owned = startAgents({ api, plan, host:el("terminal"), event });
    run = owned;
    const result = await owned.done;
    if (run !== owned) return;
    run = undefined;
    enableKeys(false);
    show("result");
    const labels = {complete:"Three reports received", failed:"Task failed", stopped:"Task stopped", timeout:"Task timed out"};
    el("status").textContent = labels[result.result];
    el("verdict").hidden = result.result !== "complete";
    if (result.result !== "complete") message(result.message || "Review any saved changes before starting again.", result.diagnostic);
    output();
  }

  function edit(fresh) {
    if (run) return;
    if (fresh) {
      task.value = "";
      el("connected").checked = false;
      el("source").hidden = true;
    }
    const completed = stage === "result";
    clear();
    if (completed) load();
    moveTo(task);
  }

  function bind() {
    el("refresh").onclick = load;
    el("projects").onclick = () => {
      navigate("projects");
      $("project-refresh-tools").focus();
      $("project-accounts").scrollIntoView({block:"center"});
    };
    el("folders").onclick = () => { navigate("projects"); $("project-open").click(); };
    el("policy").onclick = () => { if (localOnly) confirmPolicy(); };
    picker.onchange = chooseFolder;
    task.oninput = () => { message(); controls(); };
    form.onchange = event => { if (event.target.type === "radio" || event.target.type === "checkbox") configure(); };
    form.onsubmit = event => event.preventDefault();
    el("review").onclick = review;
    el("edit").onclick = el("revise").onclick = () => edit(false);
    el("new").onclick = () => edit(true);
    el("start").onclick = start;
    el("stop").onclick = () => {
      el("stop").disabled = true;
      run?.stop();
    };
    el("continue").onclick = () => {
      el("continue").disabled = true;
      run?.resume();
    };
    el("copy").onclick = () => copy(el("report").textContent);
    el("changes").onclick = () => openChanges(plan.project.id);
    el("focus").onclick = () => run?.focus();
    for (const btn of page.querySelectorAll("[data-agents-key]")) btn.onclick = () => run?.key(keys[btn.dataset.agentsKey]);
    el("terminal").addEventListener("keydown", e => {
      if (e.ctrlKey && e.shiftKey && e.code === "Space") { e.preventDefault(); el("focus").focus(); }
    });
    window.addEventListener("beforeunload", e => {
      if (run) { e.preventDefault(); e.returnValue = ""; }
    });
    configure();
  }

  function draft({project,task:text,desktop=false}) {
    if (run) return;
    if (stage === "result") {
      if (!window.confirm("Replace the current Native agents reports with a draft?")) return;
      task.value = "";
      el("connected").checked = false;
      el("source").hidden = true;
    }
    if (text !== undefined) {
      if (task.value && task.value !== text && !window.confirm("Replace your Native agents draft with just this message?")) return;
      task.value = text;
      el("source").textContent = desktop
        ? "Only the selected Team chat answer is here. Check it before sharing. Shorten to 2,000 characters if needed."
        : "Only the selected group message is here. Edit it before sharing.";
      if (desktop) {
        el("workflow-decide").checked = true;
        el("connected").checked = false;
        el("pause").checked = true;
      }
      el("source").hidden = false;
    }
    if (project) {
      if (task.value && selected && selected !== project.id && !window.confirm("Keep your draft and switch its project to " + project.name + "?")) return;
      selected = project.id;
    }
    clear();
    navigate("agents");
    task.focus({preventScroll:true});
  }

  function blockLeaving() {
    if (!run) return false;
    toast("Wait for the task to finish or choose Stop before leaving.");
    moveTo(el("status"));
    return true;
  }

  function setVisible(value) {
    if (visible === value) return;
    visible = value;
    if (visible) {
      if (stage === "setup") load();
    } else {
      ++revision;
      reviewing = checking = false;
      if (stage === "review") clear();
    }
  }

  function sync(state) {
    if (Boolean(state?.local_only) === localOnly) return;
    localOnly = Boolean(state?.local_only);
    if (!visible || run || stage === "result") return;
    reviewing = false;
    if (stage === "review") clear();
    load();
  }

  function reset() {
    ++revision;
    session.abort();
    run?.stop();
    run = plan = status = undefined;
    session = new AbortController();
    visible = localOnly = checking = reviewing = false;
    folders = [];
    selected = "";
    form.reset();
    picker.replaceChildren();
    for (const id of ["tools","folder","reason","action","detail"]) el(id).replaceChildren();
    el("source").hidden = true;
    show("setup");
    clear();
  }

  function forget(id) {
    if (selected === id || plan?.project.id === id) reset();
  }

  return { bind, draft, blockLeaving, setVisible, sync, reset, forget };
}
