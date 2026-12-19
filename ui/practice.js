// Practice state is owned by the gateway and is shared with the CLI. Nothing is
// saved in the browser. Navigation fetches the current run without mutating it.
export function createPractice({ $, node, icon, api, confirm, isSignedIn }) {
  const stepInfo = [
    { key: "connect", name: "Connect & test", short: "Connect", action: "Connect & test" },
    { key: "explain", name: "Explain the route", short: "Explain", action: "Check answer" },
    { key: "add", name: "Add a backup", short: "Backup", action: "Verify & test outage" },
    { key: "recover", name: "Recover the app", short: "Recover", action: "Recover & test" },
    { key: "undo", name: "Restore the setup", short: "Restore", action: "Restore & verify" },
  ];
  const terminals = new Set(["complete", "stopped", "expired", "failed"]);
  const statusLabels = { idle: "Ready to practice", running: "In progress", complete: "Completed", stopped: "Stopped", expired: "Expired", failed: "Needs attention" };
  let current = null;
  let selected = "";
  let visible = false;
  let busy = false;
  let needsRefresh = false;
  let generation = 0;
  let error = null;

  function text(id, value) { $(id).textContent = value || ""; }
  function show(id, yes) { $(id).hidden = !yes; }
  function stepDuration(ms) {
    const seconds = Math.max(0, Math.round((Number(ms) || 0) / 1000));
    if (seconds >= 60) return Math.floor(seconds / 60) + "m " + (seconds % 60) + "s";
    if (ms > 0 && ms < 1000) return "<1s";
    return seconds + "s";
  }

  function updateControls() {
    const running = current?.status === "running";
    const options = current?.options || [];
    for (const id of ["practice-start", "practice-next", "practice-hint", "practice-stop", "practice-clear", "practice-export", "practice-refresh"]) {
      $(id).disabled = busy || (id !== "practice-refresh" && needsRefresh);
    }
    $("practice-choices").disabled = busy || needsRefresh;
    if (running && options.length && !selected) $("practice-next").disabled = true;
    $("practice-action").setAttribute("aria-busy", String(busy));
    show("practice-working", busy && Boolean(current));
  }

  function renderSteps(steps, active, completeCount) {
    text("practice-progress-count", `${completeCount} of 5 complete`);
    const row = stepInfo.map((info, index) => {
      const step = steps.find((item) => item.key === info.key);
      const done = Boolean(step?.complete);
      const isActive = active === info.key && !done;
      const item = node("li", done ? "is-done" : isActive ? "is-current" : "");
      if (isActive) item.setAttribute("aria-current", "step");
      const marker = node("span", "practice-step-marker", done ? undefined : index + 1);
      marker.setAttribute("aria-hidden", "true");
      if (done) marker.append(icon("check"));
      const copy = node("div", "practice-step-copy");
      copy.append(node("strong", "practice-step-name", step?.name || info.name), node("strong", "practice-step-short", info.short));
      copy.append(node("small", "", done ? "Complete · " + stepDuration(step.elapsed_ms) : isActive ? "Current step" : "Upcoming"));
      item.append(marker, copy);
      return item;
    });
    $("practice-steps").replaceChildren(...row);
  }

  function renderOptions(options) {
    const fieldset = $("practice-options");
    if (!options.some((option) => option.value === selected)) selected = "";
    fieldset.replaceChildren();
    for (const option of options) {
      const radio = node("input");
      radio.type = "radio";
      radio.name = "practice-choice";
      radio.value = option.value;
      radio.checked = option.value === selected;
      const label = node("label", "practice-option");
      const description = node("span", "practice-option-copy");
      description.append(node("strong", "", option.label));
      if (option.detail) description.append(node("span", "", option.detail));
      label.append(radio, description);
      fieldset.append(label);
    }
    show("practice-choices", options.length > 0);
  }

  function renderReceipt(report, steps) {
    const metrics = [
      ["Total time", stepDuration(report.elapsed_ms)],
      ["Restored", report.restored ? "Verified" : "Not verified"],
      ["Corrections", report.wrong_choices ?? 0],
      ["Hints used", report.hints ?? 0],
    ];
    $("practice-summary").replaceChildren(...metrics.map(([label, value]) => {
      const entry = node("div");
      entry.append(node("dt", "", label), node("dd", "", value));
      return entry;
    }));
    $("practice-evidence").replaceChildren(...steps.map((step) => {
      const item = node("li", step.complete ? "is-done" : "");
      const marker = node("span", "practice-receipt-marker");
      marker.append(icon(step.complete ? "check" : "clock"));
      const copy = node("div");
      const heading = node("div", "practice-evidence-heading");
      heading.append(node("strong", "", step.name || step.key), node("small", "", step.complete ? stepDuration(step.elapsed_ms) : "Incomplete"));
      copy.append(heading);
      if (step.evidence) copy.append(node("p", "", step.evidence));
      const notes = [];
      if (step.wrong_choices) notes.push(`${step.wrong_choices} correction${step.wrong_choices === 1 ? "" : "s"}`);
      if (step.hint_used) notes.push("Hint used");
      if (notes.length) copy.append(node("small", "practice-evidence-notes", notes.join(" · ")));
      item.append(marker, copy);
      return item;
    }));
  }

  function renderRoute(steps) {
    const { status, destination, connected, backup_ready: backup, outage, report } = current;
    const finished = terminals.has(status);
    const restored = finished && report?.restored;
    const down = outage && !finished && destination !== "Willow";
    const route = $("practice-route-title").closest(".practice-route");
    route.dataset.outage = String(Boolean(down));
    route.dataset.connected = String(Boolean(connected && !finished));
    route.dataset.finished = String(finished);
    text("practice-app-state", restored ? "Restored" : finished ? "Run ended" : connected ? "Connected" : "Original config");
    text("practice-destination", destination || "Cedar");
    text("practice-dest-state", finished ? "Run ended" : down ? "Unavailable" : destination === "Willow" ? "Verified backup" : "Local model");
    let note = "The sample app begins with its original configuration.";
    if (connected) note = "The sample app uses the auto alias. LLMR selects the pinned practice model.";
    if (backup && down) note = "Cedar is unavailable. Willow is a verified local backup, ready to select.";
    if (destination === "Willow" && !finished) note = "Willow serves the app while Cedar is unavailable.";
    if (finished) note = restored ? "Original sample app and Cedar pin restored. The practice run has ended." : "The practice run has ended. See the receipt for the checks completed.";
    text("practice-route-note", note);
    const previous = !finished && [...steps].reverse().find((step) => step.complete && step.evidence);
    text("practice-prior-evidence", previous?.evidence);
    show("practice-prior", Boolean(previous));
  }

  function render() {
    const page = $("practice");
    page.dataset.status = current?.status || (error ? "error" : "loading");
    page.dataset.step = current?.step || "";
    show("practice-error", Boolean(error));
    if (error) {
      text("practice-error-title", error.status === 409 ? "The practice has changed" : "Unable to continue practice");
      text("practice-error-text", error.status === 409 ? "Refresh to resume the current step. Your run may have changed in another tab or the CLI." : (error.message || "The gateway could not complete this request.") + " Refresh to check the current run before retrying.");
    }
    show("practice-loading", !current && !error);
    show("practice-workspace", Boolean(current));
    if (!current) { updateControls(); return; }
    const { status, step, options, title, detail, preview, message, hint, report } = current;
    const running = status === "running";
    const finished = terminals.has(status);
    const index = stepInfo.findIndex((info) => info.key === step);
    const steps = report?.steps || [];
    renderSteps(steps, running ? step : "", steps.filter((s) => s.complete).length);
    text("practice-step-meta", running ? `Step ${Math.max(0, index) + 1} of 5` : finished ? "Run summary" : "5 guided steps");
    text("practice-step-title", title || (finished ? statusLabels[status] : "Practice a safe connection"));
    text("practice-detail", detail || (status === "idle" ? "Practice with Cedar and Willow, two simulated local models. The real gateway stays separate." : ""));
    text("practice-status", statusLabels[status] || status);
    $("practice-status").className = "tag " + (status === "complete" ? "completed" : finished ? "pending" : "simulated");
    // Keep a diff marker next to its setting in narrow viewports. This affects
    // only the redacted display preview, never the sample configuration.
    text("practice-preview", preview?.replace(/^([+-]) /gm, "$1\u00a0"));
    show("practice-config", running && Boolean(preview));
    show("practice-form", running);
    renderOptions(running ? options || [] : []);
    show("practice-feedback", Boolean(message));
    text("practice-feedback", message);
    $("practice-feedback").classList.toggle("is-correction", Boolean(message && running && steps.find((s) => s.key === step)?.wrong_choices));
    show("practice-hint-panel", running && Boolean(hint));
    text("practice-hint-text", hint);
    show("practice-start", !running);
    $("practice-start").querySelector("span").textContent = finished ? "Try again" : "Start practice";
    show("practice-next", running);
    $("practice-next").querySelector("span").textContent = stepInfo[index]?.action || "Continue";
    show("practice-hint", running && !hint);
    show("practice-stop", running);
    show("practice-clear", finished);
    show("practice-export", finished);
    show("practice-receipt", finished);
    show("practice-real-next", finished);
    if (finished && report) renderReceipt(report, steps);
    else { $("practice-summary").replaceChildren(); $("practice-evidence").replaceChildren(); }
    renderRoute(steps);
    updateControls();
  }

  function focusResult(id) {
    const el = $(id);
    if (!el || el.hidden || !visible) return;
    el.focus({ preventScroll: true });
    // The mobile sidebar stays pinned above the content. Keep the focused
    // result below it without moving a result that is already readable.
    const mobileNav = window.matchMedia("(max-width: 620px)").matches
      ? document.querySelector(".sidebar") : null;
    const top = Math.max(12, (mobileNav?.getBoundingClientRect().bottom || 0) + 12);
    const bottom = window.innerHeight - 12;
    const rect = el.getBoundingClientRect();
    if (rect.top < top || (rect.bottom > bottom && rect.height > bottom - top)) {
      window.scrollBy(0, rect.top - top);
    } else if (rect.bottom > bottom) {
      window.scrollBy(0, rect.bottom - bottom);
    }
  }

  async function request(payload, focusAfterRefresh = false) {
    if (busy || !isSignedIn()) return;
    if (payload && needsRefresh) return;
    const beforeStep = current?.step;
    const beforeStatus = current?.status;
    const requestGeneration = generation;
    busy = true;
    error = null;
    if (!payload) needsRefresh = false;
    render();
    try {
      const result = await api("practice", payload);
      if (generation !== requestGeneration || !isSignedIn()) return;
      if (result.step !== beforeStep || result.status !== beforeStatus || payload?.action === beforeStep || !payload) selected = "";
      current = result;
    } catch (err) {
      if (generation !== requestGeneration || !isSignedIn()) return;
      error = err;
      needsRefresh = true;
    } finally {
      if (generation === requestGeneration) {
        busy = false;
        render();
        if (visible) {
          if (error) focusResult("practice-error");
          else if (focusAfterRefresh || (payload && (current?.step !== beforeStep || current?.status !== beforeStatus))) focusResult("practice-step-title");
          else if (payload?.action === "hint" && current?.hint) focusResult("practice-hint-panel");
          else if (payload && payload.action === beforeStep && current?.message) focusResult("practice-feedback");
        }
      }
    }
  }

  function act(action, choice = "") {
    if (busy || needsRefresh || !current) return;
    const payload = action === "start" && current.status === "idle" ? { action } : { id: current.id, revision: current.revision, action };
    if (choice) payload.choice = choice;
    return request(payload);
  }

  function bind() {
    $("practice-start").addEventListener("click", () => act("start"));
    $("practice-form").addEventListener("submit", (event) => {
      event.preventDefault();
      if (current?.status === "running" && (!current.options?.length || selected)) act(current.step, selected);
    });
    $("practice-options").addEventListener("change", (event) => {
      if (event.target.name !== "practice-choice") return;
      selected = event.target.value;
      updateControls();
    });
    $("practice-hint").addEventListener("click", () => act("hint"));
    $("practice-stop").addEventListener("click", () => {
      if (confirm("Stop practice? The disposable environment will be removed. You can keep the receipt and try again.")) act("stop");
    });
    $("practice-clear").addEventListener("click", () => {
      if (confirm("Forget this practice receipt? The summary and evidence will be removed.")) act("clear");
    });
    $("practice-refresh").addEventListener("click", () => request(undefined, true));
    $("practice-export").addEventListener("click", () => {
      if (!current?.report || !terminals.has(current.status) || busy || needsRefresh) return;
      const blob = new Blob([JSON.stringify(current.report, null, 2) + "\n"], { type: "application/json" });
      const url = URL.createObjectURL(blob);
      const download = node("a");
      download.href = url;
      download.download = "llmr-practice-receipt.json";
      document.body.append(download);
      download.click();
      download.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    });
    for (const id of ["practice-hint-panel", "practice-feedback", "practice-error"]) $(id).tabIndex = -1;
  }

  function setVisible(next) {
    if (next && !visible) request();
    visible = next;
  }

  function reset() {
    generation++;
    visible = false;
    busy = false;
    needsRefresh = false;
    error = null;
    selected = "";
    current = null;
    render();
  }

  return { bind, setVisible, reset };
}
