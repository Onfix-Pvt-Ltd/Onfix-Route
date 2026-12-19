import { openDisplay } from "./native-bridge.js";

// Review freezes the steps. Each connected turn owns a separate display,
// input queue and abort signal, even when the same agent returns.
export function startAgents({api, plan, host, event}) {
  const controller = new AbortController(), { signal } = controller;
  const id = plan.project.id;
  let session, turn = 0, reports = 0, ready, picked, waiting, continuing, stopping;
  let terminal, display, startSize = { cols:90, rows:24 }, failure, watchdog;
  const invalid = () => new Error("The agent stream was interrupted. Check saved changes before starting again.");

  function control(turn, request, signal) {
    return api("studio/agents-control", { id, session, turn, ...request }, { signal });
  }

  function closeTerminal() {
    terminal?.abort();
    terminal = display = undefined;
    ready = picked = false;
  }

  function stop() {
    if (signal.aborted || stopping) return;
    stopping = true;
    closeTerminal();
    if (session) control(0, { type:"stop" }).catch(() => {});
    controller.abort();
  }

  function fail(error) {
    if (stopping || signal.aborted) return;
    failure = error;
    stop();
  }

  async function prepare(index) {
    terminal = new AbortController();
    const { signal } = terminal;
    display = await openDisplay({host, signal, fail, send: request => control(index, request, signal)});
    signal.throwIfAborted();
  }

  async function resume() {
    if (!waiting || continuing || stopping) return;
    const index = turn;
    continuing = true;
    try {
      const reply = await control(index, { type:"continue" }, signal);
      if (!reply?.ok) throw invalid();
    } catch (error) {
      if (turn === index) fail(error);
    }
  }

  async function receive(row) {
    if (!session) {
      if (!/^live_[\w-]{43}$/.test(row.session)) throw invalid();
      session = row.session;
    } else if (row.result) {
      if (!["complete", "stopped", "failed", "timeout"].includes(row.result)) throw invalid();
      if (row.result === "complete" && reports !== plan.steps.length) throw invalid();
      return row;
    } else if (row.turn) {
      const next = plan.steps[reports];
      if (turn !== reports || row.turn !== reports + 1 || !next ||
          row.tool !== next.tool || row.phase !== next.phase || (waiting && !continuing)) throw invalid();
      waiting = continuing = false;
      turn = row.turn;
      event(row);
      if (plan.connected && !display) await prepare(turn);
    } else if (row.alive !== true) {
      if (!turn || turn === reports) throw invalid();
      if (row.ready === turn && !ready) {
        ready = true;
        display?.activate(startSize);
      } else if (row.picked === turn && ready && !picked) {
        picked = true;
      } else if (row.output && display && ready) {
        await display.write(row.output);
        return;
      } else if (row.report === turn && picked && typeof row.summary === "string" && row.summary.trim()) {
        waiting = plan.pause && turn < plan.steps.length;
        if (row.waiting !== waiting || Array.from(row.summary).length > 2000) throw invalid();
        closeTerminal();
        reports++;
      } else throw invalid();
      event(row);
    }
  }

  async function stream() {
    if (plan.connected) {
      await prepare(1);
      startSize = { cols:display.cols, rows:display.rows };
    }
    signal.throwIfAborted();
    const response = await api("studio/agents-start", { id, token:plan.token, ...startSize }, {signal, raw:true});
    if (!response.body) throw invalid();
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    const cancel = () => reader.cancel().catch(() => {});
    signal.addEventListener("abort", cancel, { once:true });
    let pending = "";
    try {
      while (!signal.aborted) {
        // Heartbeats keep a paused run alive. Never reconnect to a lost run.
        watchdog = setTimeout(() => fail(invalid()), 30000);
        const { value, done } = await reader.read();
        clearTimeout(watchdog);
        signal.throwIfAborted();
        if (done) throw invalid();
        const lines = (pending + value).split("\n");
        pending = lines.pop();
        if (pending.length > 65536) throw invalid();
        for (const line of lines) {
          signal.throwIfAborted();
          if (!line.trim()) continue;
          const result = await receive(JSON.parse(line));
          if (result) return result;
        }
      }
      throw invalid();
    } finally {
      clearTimeout(watchdog);
      signal.removeEventListener("abort", cancel);
      cancel();
    }
  }

  const done = stream().catch(error => {
    if (stopping && !failure) return {result:"stopped", message:"Stopped. Any saved changes stay on disk."};
    if (!stopping) stop();
    const reason = failure || error;
    return { result:"failed", message:reason instanceof SyntaxError || reason instanceof TypeError ? invalid().message : reason.message };
  }).finally(() => { closeTerminal(); controller.abort(); });

  return { done, stop, resume, focus: () => display?.focus(), key: data => display?.key(data) };
}
