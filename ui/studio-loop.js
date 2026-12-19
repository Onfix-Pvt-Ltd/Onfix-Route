// One approved task, streamed directly from the editor. No terminal input,
// model endpoints, reconnect, or replay of a potentially consumed approval.
const outcomes = {
  complete:"Checks passed and review approved",
  reviewed:"Review approved",
  limit:"Round limit reached",
  blocked:"Your input is needed",
  failed:"Couldn’t finish",
  timeout:"Time limit reached",
  stalled:"No further progress",
  stopped:"Task stopped",
};
const phases = { account:"Checking sign-ins", implement:"Editing", check:"Running check", review:"Reviewing" };
const badges = { running:"In progress", done:"Done", failed:"Failed", changes:"Changes requested", blocked:"Blocked" };
const labels = { claude:"Claude Code", codex:"Codex", local:"PowerShell" };
const invalid = "Unexpected progress update. Check saved files before starting again.";

export async function streamLoop({ api, id, token, signal, onProgress }) {
  let session, finished = false;
  const stop = () => {
    if (session && !finished) api("studio/native-control", { id, session, type:"stop" }).catch(() => {});
  };
  signal.addEventListener("abort", stop, { once:true });
  try {
    const response = await api("studio/loop-start", { id, token }, { signal, raw:true });
    if (!response.body) throw new Error("No progress stream. Check saved files and try again.");
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let pending = "";
    while (true) {
      const { done, value } = await reader.read();
      signal.throwIfAborted();
      if (done) throw new Error("Connection lost. Check saved files before starting again.");
      pending += value;
      let end;
      while ((end = pending.indexOf("\n")) >= 0) {
        let row;
        try { row = JSON.parse(pending.slice(0, end)); }
        catch { throw new Error(invalid); }
        pending = pending.slice(end + 1);
        if (typeof row?.error === "string") throw new Error(row.error);
        if (!session) {
          if (!/^live_[\w-]{43}$/.test(row?.session)) throw new Error(invalid);
          session = row.session;
        } else if (row?.progress) {
          const { phase, state, tool, round, message } = row.progress;
          if (!Object.hasOwn(phases, phase) || !Object.hasOwn(badges, state) || !Object.hasOwn(labels, tool) ||
            !Number.isInteger(round) || typeof message !== "string") throw new Error(invalid);
          onProgress(row.progress);
        } else if (row?.result) {
          if (!Object.hasOwn(outcomes, row.result.state) || typeof row.result.message !== "string" ||
            !Number.isInteger(row.result.round) || row.result.round < 1 || row.result.round > 4) throw new Error(invalid);
          finished = true;
          return row.result;
        } else if (!row?.alive) throw new Error(invalid);
      }
      if (pending.length > 65536) throw new Error(invalid);
    }
  } finally {
    signal.removeEventListener("abort", stop);
    if (!signal.aborted) stop();
  }
}

export function createTimeline({el, icon, node}) {
  const result = el("result"), history = el("history"), log = el("progress");
  let round, limit, active, list;

  function clear() {
    round = 0;
    active = list = null;
    log.replaceChildren();
    el("goal").open = false;
    for (const key of ["goal-line", "goal-text", "goal-check", "summary", "outcome", "round"]) el(key).textContent = "";
  }
  function status(title, message, state, number = round || 1) {
    result.dataset.state = state;
    el("indicator").replaceChildren(icon(state === "running" ? "refresh" :
      ["complete", "reviewed"].includes(state) ? "check" : "info"));
    el("outcome").textContent = title;
    el("summary").textContent = message;
    el("round").textContent = "Round " + number + " of " + limit;
  }
  function begin(task, plan) {
    clear();
    limit = plan.rounds;
    el("goal-line").textContent = task;
    el("goal-text").textContent = task;
    el("goal-check").hidden = !plan.check;
    el("goal-check").textContent = plan.check;
    el("revise").hidden = el("dismiss").hidden = el("view-changes").hidden = true;
    el("session-note").textContent = "Keep this panel open. Stopping leaves saved edits in place.";
    status("Starting collaboration", labels[plan.target] + " edits and " + labels[plan.reviewer] + " reviews.", "running");
    history.scrollTop = 0;
  }
  function progress({ round:next, phase, tool, state, message, output }) {
    if (next < 1 || next < round || next > limit) throw new Error(invalid);
    const following = history.scrollHeight - history.scrollTop - history.clientHeight < 45;
    if (phase === "account") {
      status(phases[phase], message, "running", next);
      return;
    }
    if (!list || next !== round) {
      round = next;
      const item = node("li");
      list = node("ol", "loop-steps");
      item.append(node("h4", "", "Round " + round), list);
      log.append(item);
    }
    const who = labels[tool];
    const label = phase === "check" ? "Local check" : phase === "review" ? "Read-only review" : "Implementation";
    if (state === "running") status(who + " · " + phases[phase], message, "running");
    if (!active || active.parentNode !== list || active.dataset.phase !== phase) {
      active = node("li", "loop-step");
      active.dataset.tool = tool;
      active.dataset.phase = phase;
      const marker = node("span", "loop-marker");
      marker.append(icon(tool === "local" ? "terminal" : tool));
      const head = node("header");
      head.append(node("strong", "", who), node("span", "", label), node("small"));
      active.append(marker, head, node("p"));
      list.append(active);
    }
    active.dataset.state = state;
    active.querySelector("small").textContent = state === "done" && phase === "review" ? "Approved" : badges[state];
    active.querySelector("p").textContent = message;
    if (phase === "check" && tool === "local" && state === "failed" && typeof output === "string" && output) {
      const details = node("details", "loop-output");
      const text = node("pre", "", output.slice(0,4096));
      text.tabIndex = 0;
      text.setAttribute("aria-label", "Local check output");
      details.append(node("summary", "", "View check output"), text);
      active.append(details);
    }
    if (state !== "running") active = null;
    if (following) history.scrollTop = history.scrollHeight;
  }
  function finish({state, message, round:finalRound}) {
    if (finalRound) round = finalRound;
    if (active) {
      active.dataset.state = "blocked";
      active.querySelector("small").textContent = "Interrupted";
      active.querySelector("p").textContent = "No result returned for this step.";
    }
    status(outcomes[state], message, state);
    el("revise").hidden = el("dismiss").hidden = el("view-changes").hidden = false;
    el("session-note").textContent = "Compare saved files from this task.";
  }
  return { begin, progress, finish, clear };
}
