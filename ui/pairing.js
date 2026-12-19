export const workflows = {
  review: {
    name:"Review code", role:"Reviewer", command:"/codex:review",
    description:"Ask Claude to implement the change, request a read-only review from Codex and reconcile the findings.",
  },
  challenge: {
    name:"Challenge plan", role:"Plan reviewer", command:"/codex:rescue --wait Review the proposed approach in read-only mode. Identify risks and alternatives without editing files.",
    description:"Ask Claude to draft a plan and invite Codex to challenge it before either tool changes files.",
  },
  delegate: {
    name:"Delegate", role:"Partner", command:"/codex:rescue",
    description:"Ask Claude to get permission before delegating a specific edit to Codex, then check the result.",
  },
};

const setupCommands = [
  "/plugin marketplace add openai/codex-plugin-cc",
  "/plugin install codex@openai-codex",
  "/reload-plugins",
  "/codex:setup",
];
const setupLabels = { ready:"Ready", missing:"Missing", disabled:"Disabled", conflict:"Conflict", old:"Update needed", unknown:"Unverified" };
const loginLabels = { signed_in:"Signed in", signed_out:"Signed out", missing:"Missing CLI", unknown:"Unverified" };

export function renderPairChecks(root, node, status, { accountsOnly = false } = {}) {
  function row(label, detail, state) {
    const line = node("div");
    line.dataset.state = state;
    line.append(node("dt", "", label), node("dd", "", detail));
    return line;
  }
  const checks = [];
  for (const [key, title] of [["claude", "Claude Code"], ["codex", "Codex"]]) {
    const account = status?.tools?.find(tool => tool.name === key);
    const validBilling = key === "codex" ? account?.billing === "ChatGPT" : /^Claude (Pro|Max|Ultra|Team|Enterprise)$/.test(account?.billing);
    const detail = account ? [loginLabels[account.state] || "Unverified", account.state === "signed_in" && account.billing].filter(Boolean).join(" · ") : "—";
    checks.push(row(title, detail, account?.state === "signed_in" && validBilling ? "ready" : "unknown"));
  }
  if (!accountsOnly) {
    for (const [key, title] of [["plugin", "OpenAI plugin"], ["node", "Node.js"]]) {
      checks.push(row(title, status ? setupLabels[status[key]] || "Unverified" : "—", status?.[key]));
    }
  }
  root.replaceChildren(...checks);
  return checks.every(check => check.dataset.state === "ready");
}

export function createPairing({ $, node, iconButton, request, api, copy }) {
  const el = name => $("pair-" + name);
  let project, status, pending, busy = false, version = 0, workflow = "review";

  function commandControl(command) {
    const item = node("span", "pair-command");
    item.append(node("code", "", command), iconButton("Copy " + command, "copy", () => copy(command)));
    return item;
  }

  function showWorkflow() {
    const item = workflows[workflow];
    el("role").textContent = item.role;
    el("description").textContent = item.description;
    const label = workflow === "review" ? "Manual Git review" : "Manual handoff";
    el("command").replaceChildren(node("small", "", label), commandControl(item.command));
    el("manual-workflow").textContent = "After setup, enter your task in Claude Code and describe the workflow. " + item.description + " The command above lets you request the handoff manually.";
    el("workflow-" + workflow).checked = true;
  }

  function controls() {
    el("refresh").disabled = !project?.available || busy;
    el("install").hidden = !status?.can_install;
    el("install").disabled = busy;
    el("launch").disabled = busy || !status?.ready || !status.can_launch;
    el("native").disabled = busy || !project?.available;
    el("workflows").disabled = busy;
  }

  function renderChecks() {
    renderPairChecks(el("checks"), node, status);
  }

  async function refresh(resultMessage = "") {
    if (!project?.available || busy) return;
    const current = ++version;
    busy = true;
    status = undefined;
    el("result").textContent = resultMessage;
    controls();
    renderChecks();
    el("status").textContent = "Checking this project…";
    try {
      const result = await request("pair-check", { id:project.id });
      if (current !== version) return;
      status = result;
      renderChecks();
      el("status").textContent = result.reason || (result.ready ? "Ready to pair." : "Open setup for the next steps.");
      if (result.ready && !result.can_launch) {
        el("status").textContent = "Start manually. Open a terminal in this project folder and run claude. Expand setup below for the handoff instructions.";
      }
    } catch (error) {
      if (current === version) el("status").textContent = error.message + " Refresh to try again.";
    } finally {
      if (current === version) { busy = false; controls(); }
    }
  }

  function reject(id, token) {
    if (token) api("studio/reject", { id, token }).catch(() => {});
  }

  function cancelReview() {
    ++version;
    if (pending) reject(pending.id, pending.token);
    pending = undefined;
    busy = false;
    el("dialog").close();
    el("confirm").disabled = true;
    controls();
  }

  async function prepare(action) {
    const install = action === "install";
    if (busy || !project?.available || !(install ? status?.can_install : status?.ready && status.can_launch)) return;
    const current = ++version, id = project.id;
    busy = true;
    controls();
    el("result").textContent = "";
    el("dialog-title").textContent = install ? "Install the OpenAI plugin?" : "Open the pair terminal?";
    el("confirm").textContent = install ? "Install plugin" : "Open terminal";
    el("confirm").disabled = true;
    const projectLine = node("div", "pair-target");
    projectLine.append(node("strong", "", project.name), node("code", "", project.path));
    const body = el("dialog-body");
    body.replaceChildren(projectLine);
    if (install) {
      body.append(node("p", "", "Claude Code downloads the official plugin from openai/codex-plugin-cc on GitHub and installs it persistently for your user account. Installation leaves project files untouched. Open the session separately when you are ready."));
    } else {
      body.append(node("strong", "", workflows[action].name), node("p", "", workflows[action].description),
        node("p", "", "Enter your task in the new Claude Code terminal. Role instructions guide the session. The CLIs handle permissions."));
    }
    body.append(node("p", "", "During a session, Claude Code can share project code with Anthropic. Invoking Codex can share code with OpenAI. This external terminal operates outside Gateway Local only."),
      node("p", "", "Subscription limits apply. To avoid extra costs, disable optional extra usage and credit purchases in both accounts. LLMR provides no API fallback."));
    el("dialog").showModal();
    try {
      const reply = await request("pair-review", { id, action });
      if (current !== version || !el("dialog").open) { reject(id, reply.token); return; }
      if (!reply.token) throw new Error("Could not prepare confirmation.");
      pending = { id, action, token:reply.token };
      el("confirm").disabled = false;
    } catch (error) {
      if (current === version) { cancelReview(); el("result").textContent = error.message; }
    }
  }

  async function confirm() {
    if (!pending || !el("dialog").open) return;
    const body = pending, current = version;
    pending = undefined;
    el("confirm").disabled = true;
    el("dialog").close();
    const install = body.action === "install";
    el("result").textContent = install ? "Installing the plugin…" : "Opening Claude Code…";
    let installed = false;
    try {
      const reply = await request("pair-start", body);
      if (current !== version) return;
      if (!reply.ok) throw new Error("The action could not be completed.");
      installed = install;
      el("result").textContent = install ? "Plugin installed. Checking readiness…" :
        "Terminal opened. Run /codex:setup to verify the plugin, then enter your task. Claude will guide the handoff. You can also copy the workflow command above.";
    } catch (error) {
      if (current === version) {
        reject(body.id, body.token);
        status = undefined;
        renderChecks();
        el("result").textContent = error.message;
        el("status").textContent = "Refresh readiness before reviewing the action again.";
      }
    } finally {
      if (current === version) { busy = false; controls(); }
    }
    if (installed && current === version) {
      await refresh("OpenAI plugin installed.");
    }
  }

  function sync(next) {
    if (project?.id === next?.id && project?.path === next?.path && project?.available === next?.available) return;
    project = next;
    status = undefined;
    cancelReview();
    el("panel").hidden = !project;
    el("result").textContent = "";
    el("status").textContent = project && !project.available ? "Open an available project folder to check readiness." : "";
    el("help").open = false;
    workflow = "review";
    showWorkflow();
    renderChecks();
    if (project?.available) refresh();
  }

  function bind() {
    showWorkflow();
    for (const key of Object.keys(workflows)) el("workflow-" + key).onchange = () => {
      workflow = key;
      el("result").textContent = "";
      showWorkflow();
    };
    el("setup-commands").replaceChildren(...setupCommands.map(command => {
      const item = node("li");
      item.append(commandControl(command));
      return item;
    }));
    el("refresh").onclick = () => refresh();
    el("install").onclick = () => prepare("install");
    el("launch").onclick = () => prepare(workflow);
    el("confirm").onclick = confirm;
    el("cancel").onclick = cancelReview;
    el("dialog").oncancel = event => { event.preventDefault(); cancelReview(); };
  }
  return { bind, sync };
}
