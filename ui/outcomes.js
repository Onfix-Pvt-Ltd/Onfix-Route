const sources = { grader: "Grader", operator: "Operator", rating: "App rating" };
const results = { correct: "Correct", incorrect: "Incorrect", helpful: "Helpful", unhelpful: "Unhelpful" };
const pageSize = 12;

export function createOutcomes({ $, node, icon, button, tag, api, number, asDate, openConfirm, toast, copy }) {
  let visible = false, demo = false, data = null, unavailable = true;
  let generation = 0, timer, controller, writer, busy = false, confirming = false;
  let key = "", revealed = false, pendingKey = false, returnFocus = "";
  let listPage = 0, listSignature = "", versionContext = "";

  const setText = (id, value) => {
    const el = $(id), text = String(value);
    if (el.textContent !== text) el.textContent = text;
  };
  const show = (id, condition) => { $(id).hidden = !condition; };
  const count = value => Math.max(0, Number(value) || 0);
  const live = () => visible && !demo && data && !data.simulation && !busy && !unavailable;
  const canIssue = () => live() && data.mode === "pilot" && Boolean(data.profile_version);
  const canRevoke = () => live() && Boolean(data.profile_version && data.grant_id);
  const locked = () => Boolean(data?.locked);

  function setError(message = "") {
    setText("outcomes-error", message);
    show("outcomes-error", Boolean(message));
  }

  function updateControls() {
    const issuing = data?.mode === "pilot" && !demo;
    show("outcomes-version-field", issuing);
    show("outcomes-issue", issuing);
    show("outcomes-revoke", !demo && Boolean(data?.grant_id));
    $("outcomes-evaluator-version").readOnly = locked();
    $("outcomes-evaluator-version").disabled = !canIssue();
    $("outcomes-issue").disabled = !canIssue();
    $("outcomes-revoke").disabled = !canRevoke();
    $("outcomes-refresh").disabled = busy;
    $("outcomes-demo").disabled = busy;
  }

  function renderSummary() {
    const pilot = data.mode === "pilot", paused = data.mode === "paused", shadow = data.mode === "shadow";
    const stage = (pilot || paused) && data.percent > 0;
    const mode = $("outcomes-mode");
    mode.className = "tag " + (pilot ? "local" : paused ? "pending" : "pinned");
    setText("outcomes-mode", pilot ? `${data.percent}% pilot` : paused ? "Paused" : shadow ? "Shadow forecast" : "Off");
    const full = pilot && data.percent === 100;
    setText("outcomes-status-title", full ? "Monitor final-stage correctness" : pilot ? "Build evidence for the current stage" : paused ? "Correctness reviews are suspended" : shadow ? "Waiting for a live pilot" : "No active invoice rollout");
    setText("outcomes-status-detail", full ? "Full allocation is active. Independent reviews and incorrect-grade safeguards remain in effect." : pilot ? "Independent correctness reviews contribute to your next rollout decision." : paused ? "New jobs use the pinned model. Review the recorded outcomes and qualify a fresh holdout in Compare." : shadow ? "Shadow mode forecasts traffic. Approve a qualified 1% pilot in Compare to begin collecting live evidence." : "Qualify your invoice challenger in Compare to start collecting independent reviews. App ratings can be submitted at any time.");
    show("outcomes-go-compare", !demo && !pilot);
    show("outcomes-go-rollout", !demo && (pilot || paused));
    show("outcomes-sample-active", stage);
    show("outcomes-sample-empty", !stage);
    setText("outcomes-stage", stage ? `${paused ? "LAST" : "CURRENT"} STAGE · ${data.percent}%` : "60 PER STAGE");
    const target = count(data.target) || 60;
    const reviewed = count(data.reviewed), graded = count(data.graded), operator = Math.max(0, reviewed - graded);
    const pending = count(data.pending), uncollected = Math.max(0, target - reviewed - pending);
    setText("outcomes-reviewed", number(reviewed));
    setText("outcomes-target", `/ ${number(target)} correct`);
    setText("outcomes-graded", number(graded));
    setText("outcomes-operator", number(operator));
    setText("outcomes-pending", number(pending));
    setText("outcomes-uncollected", number(uncollected));
    setText("outcomes-uncollected-label", paused ? "Not counted" : "Not yet collected");
    const segments = $("outcomes-sample-bar").children;
    [graded, operator, pending, uncollected].forEach((value, index) => { segments[index].style.flexBasis = `${Math.min(100, 100 * value / target)}%`; });
    let next = "The pilot requires independent review of the sample. Every advance requires approval in Rollout.";
    if (paused) next = "The last stage's counts are retained. A new qualification is required before restarting a rollout.";
    else if (full && reviewed >= target) next = "The final-stage review sample is complete. Continue monitoring safeguards in Rollout.";
    else if (full && pending) next = `${number(pending)} sampled decisions await review. Continue grading or complete manual reviews in Rollout.`;
    else if (full) next = "Waiting for more sampled challenger completions. Continue monitoring final-stage safeguards in Rollout.";
    else if (pilot && reviewed >= target) next = "The review sample is complete. Check the remaining stage safeguards in Rollout and approve the next stage when eligible.";
    else if (pilot && pending) next = `${number(pending)} sampled decisions await review. Submit grades or complete manual reviews in Rollout. Each stage advance requires your approval.`;
    else if (pilot) next = "Waiting for more sampled challenger completions. Each stage advance requires your approval in Rollout.";
    setText("outcomes-next-step", next);
    setText("outcomes-helpful", number(count(data.helpful)));
    setText("outcomes-unhelpful", number(count(data.unhelpful)));
  }

  function renderGrader() {
    const pilot = data.mode === "pilot", grant = Boolean(data.grant_id);
    const status = $("outcomes-grant-status");
    status.className = "tag " + (pilot && grant ? "local" : "");
    setText("outcomes-grant-status", grant && pilot ? "Key active" : !pilot ? "Unavailable" : "No key issued");
    setText("outcomes-current-version", data.evaluator_version || "—");
    setText("outcomes-key-expiry", data.expires_at ? asDate(data.expires_at) : "—");
    setText("outcomes-grant-note", demo ? "This example shows an active grader. Exit the example to manage live keys." : !pilot ? "A grader key can be issued during an active invoice pilot. Keys expire with the profile, and pausing or stopping the rollout invalidates them." : grant ? "One grader key is active for this activation. Rotation immediately invalidates the current key. The scoped key expires with the profile, and pausing or stopping the rollout invalidates it." : "Create a scoped key to submit independent correctness grades. One grader is supported per activation. Incorrect grades immediately pause the invoice rollout.");
    const context = JSON.stringify([data.profile_version, data.grant_id, data.evaluator_version, data.locked, data.simulation]);
    if (versionContext !== context) {
      $("outcomes-evaluator-version").value = data.evaluator_version || "invoice-v1";
      versionContext = context;
    }
    setText("outcomes-version-hint", locked() ? "Version is fixed for this activation after its first accepted grade." : "Use 1–64 ASCII letters, digits, dots, underscores or hyphens. Start with a letter or digit.");
    setText("outcomes-issue", grant ? "Rotate key" : "Create grader key");
    updateControls();
  }

  function sampleLabel(event) {
    if (event.source === "rating") return "—";
    if (event.sampled) {
      if (event.result === "incorrect") return "Sample · incorrect";
      return event.percent === data.percent ? "Current sample" : "Earlier sample";
    }
    return event.result === "incorrect" ? "Outside sample · paused" : "Outside sample · recorded";
  }

  function renderEvents() {
    const source = $("outcomes-source-filter").value, result = $("outcomes-result-filter").value;
    const allEvents = data?.events || [];
    const events = allEvents.filter(event => (source === "all" || source === event.source) && (result === "all" || result === event.result));
    const lastPage = Math.max(0, Math.ceil(events.length / pageSize) - 1);
    listPage = Math.min(listPage, lastPage);
    setText("outcomes-result-count", `${number(events.length)}${events.length !== allEvents.length ? " of " + number(allEvents.length) : ""}`);
    const signature = JSON.stringify([events, listPage, data?.percent]);
    if (listSignature !== signature) {
      const root = $("outcomes-rows");
      const focusedID = root.contains(document.activeElement) ? document.activeElement.id : "";
      if (!events.length) {
        const text = allEvents.length ? "No outcomes match these filters. Choose another source or result." : "No outcomes have been recorded yet. Send an app rating or connect an independent grader during the pilot.";
        const empty = node("div", "outcomes-log-empty");
        empty.append(icon("outcomes"), node("p", "", text));
        if (allEvents.length) empty.append(button("Clear filters", "subtle small", null, () => { $("outcomes-source-filter").value = $("outcomes-result-filter").value = "all"; listPage = 0; renderEvents(); $("outcomes-source-filter").focus(); }));
        root.replaceChildren(empty);
      } else {
        const table = node("table", "outcomes-table"), head = node("thead"), header = node("tr"), body = node("tbody");
        for (const label of ["Source / result", "Received", "Stage / sample", "Evaluator", "Decision ID"]) {
          const th = node("th", "", label); th.scope = "col"; header.append(th);
        }
        head.append(header);
        table.append(head, body);
        for (const event of events.slice(listPage * pageSize, (listPage + 1) * pageSize)) {
          const row = node("tr"), outcome = node("td"), timestamp = node("td"), sampling = node("td"), version = node("td"), decision = node("td");
          const tone = event.result === "incorrect" ? "failed" : event.result === "correct" ? "outcomes-verified-tag" : "outcomes-rating-tag";
          outcome.append(node("strong", "", sources[event.source] || "Unknown"), tag(results[event.result] || "Unknown", tone));
          const time = node("time", "", asDate(event.at));
          if (event.at) time.dateTime = event.at;
          timestamp.append(time);
          sampling.append(node("strong", "", event.percent > 0 ? `${event.percent}%` : "—"), node("small", "", sampleLabel(event)));
          version.append(node("code", "", event.evaluator_version || "—"));
          const identifier = node("code", "", event.decision_id || "—");
          const copyButton = button("Copy", "bare small", "copy", () => copy(event.decision_id));
          copyButton.id = `outcomes-copy-decision-${event.decision_id}-${event.source}`;
          copyButton.setAttribute("aria-label", `Copy decision ID ${event.decision_id}`);
          decision.append(identifier, copyButton);
          for (const [cell, label] of [[timestamp, "Received"], [sampling, "Stage / sample"], [version, "Evaluator"], [decision, "Decision ID"]]) cell.dataset.label = label;
          row.append(outcome, timestamp, sampling, version, decision);
          body.append(row);
        }
        root.replaceChildren(table);
      }
      if (focusedID) ($(focusedID) || $("outcomes-source-filter")).focus({ preventScroll: true });
      listSignature = signature;
    }
    show("outcomes-log-footer", events.length > pageSize);
    setText("outcomes-log-page", `${listPage * pageSize + 1}–${Math.min(events.length, (listPage + 1) * pageSize)} of ${events.length}`);
    $("outcomes-prev").disabled = listPage === 0;
    $("outcomes-next").disabled = listPage === lastPage;
  }

  function renderExamples() {
    setText("outcomes-endpoint", new URL(data.endpoint || "/llmr/v1/outcomes", location.origin).href);
    const example = (evaluator_version, result) => JSON.stringify({ decision_id: "<X-LLMR-Decision-ID>", task_id: "<original X-LLMR-Task>", evaluator_version, result }, null, 2);
    setText("outcomes-rating-example", example("app-v1", "helpful"));
    setText("outcomes-grade-example", example(data.evaluator_version || "invoice-v1", "correct"));
  }

  function render() {
    show("outcomes-content", true);
    show("outcomes-loading", false);
    renderSummary();
    renderGrader();
    renderEvents();
    renderExamples();
    setText("outcomes-updated", demo ? "Example · read-only" : `Refreshed ${asDate(new Date())}`);
  }

  async function refresh() {
    if (!visible) return false;
    clearTimeout(timer);
    controller?.abort();
    const request = new AbortController(), session = generation;
    controller = request;
    const current = () => visible && session === generation && controller === request && !request.signal.aborted;
    try {
      const next = await api("outcomes" + (demo ? "?demo=1" : ""), undefined, { signal: request.signal });
      if (!current()) return false;
      if (Boolean(next.simulation) !== demo) throw new Error("Unexpected outcomes mode.");
      data = next;
      unavailable = false;
      setError();
      render();
      return true;
    } catch {
      if (!current()) return false;
      unavailable = true;
      setError("Unable to refresh outcomes. The displayed status may be out of date. Refresh to try again.");
      show("outcomes-loading", false);
      updateControls();
      return false;
    } finally {
      if (current() && !demo) timer = setTimeout(poll, 4500);
    }
  }

  function poll() {
    if (busy || confirming || document.querySelector("dialog[open]")) {
      timer = setTimeout(poll, 4500);
      return;
    }
    refresh();
  }

  function selectMode(example) {
    generation++;
    dismissKey();
    demo = example;
    data = null;
    unavailable = true;
    listPage = 0;
    versionContext = listSignature = "";
    $("outcomes-source-filter").value = $("outcomes-result-filter").value = "all";
    show("outcomes-demo", !demo);
    show("outcomes-preview-bar", demo);
    show("outcomes-content", false);
    show("outcomes-loading", true);
    setError();
    updateControls();
    refresh();
  }

  function clearKey() {
    key = "";
    revealed = pendingKey = false;
    setText("outcomes-key-text", "••••••••••••••••");
    $("outcomes-key-copy").disabled = true;
    show("outcomes-key-reveal", true);
  }

  function dismissKey() {
    clearKey();
    if ($("outcomes-key-dialog").open) $("outcomes-key-dialog").close();
  }

  function confirmWrite(issue, version = "") {
    if (issue ? !canIssue() : !canRevoke()) return;
    const session = generation, profile_version = data.profile_version, grant_id = data.grant_id || "";
    const rotating = issue && Boolean(grant_id);
    const title = issue ? rotating ? "Rotate the grader key?" : "Create an independent grader key?" : "Revoke the grader key?";
    const label = issue ? rotating ? "Rotate key" : "Create grader key" : "Revoke key";
    const paragraphs = issue ? [
      `Evaluator ${version}. This key can submit correctness grades for challenger invoice decisions in this activation through ${data.expires_at ? asDate(data.expires_at) : "the profile expiry"}. An incorrect grade immediately pauses the rollout.`,
      rotating ? "Rotation immediately invalidates the current key. The new key is shown once. Update your grader's private environment variable before resuming submissions." : "The new key is shown once. Save it in your independent grader's private environment variable. The evaluator version becomes fixed after its first accepted grade.",
      "Keys are invalidated when the rollout pauses, stops or expires. Each rollout stage advance requires your approval."
    ] : ["The existing grader key is invalidated immediately. The rollout and already recorded outcomes are retained. Independent manual reviews remain available for an active pilot.", "A new key can be created during an active pilot. Any evaluator version already fixed by an accepted grade remains fixed."];
    let attempted = false;
    confirming = true;
    returnFocus = issue ? "outcomes-issue" : "outcomes-revoke";
    openConfirm(title, paragraphs, label, async () => {
      if (attempted) throw new Error("Close this dialog and review the refreshed status before trying again.");
      if (generation !== session || (issue ? !canIssue() : !canRevoke()) || data.profile_version !== profile_version || (data.grant_id || "") !== grant_id) throw new Error("The outcomes status has changed. Close this dialog and refresh before trying again.");
      attempted = true;
      busy = true;
      controller?.abort();
      clearTimeout(timer);
      updateControls();
      const request = new AbortController();
      writer = request;
      try {
        if (issue) {
          const issued = await api("outcomes/issue", { profile_version, grant_id, evaluator_version: version }, { signal: request.signal });
          if (!visible || session !== generation || request.signal.aborted) return;
          if (!issued.key || issued.profile_version !== profile_version) throw new Error("Unable to confirm the new key.");
          key = issued.key;
          pendingKey = true;
        } else {
          await api("outcomes/revoke", { profile_version, grant_id }, { signal: request.signal });
          if (!visible || session !== generation || request.signal.aborted) return;
          toast("Grader key revoked");
        }
        busy = false;
        refresh();
      } catch {
        if (!visible || session !== generation || request.signal.aborted) return;
        busy = false;
        await refresh();
        if (visible && session === generation) throw new Error("The change could not be confirmed. Close this dialog and review the refreshed status before trying again.");
      }
    }, !issue || rotating);
  }

  $("outcomes-refresh").onclick = async () => { if (await refresh()) toast("Outcomes refreshed"); };
  $("outcomes-demo").onclick = () => { if (!busy) { selectMode(true); $("outcomes-exit").focus(); } };
  $("outcomes-exit").onclick = () => { selectMode(false); $("outcomes-refresh").focus(); };
  for (const id of ["outcomes-source-filter", "outcomes-result-filter"]) $(id).onchange = () => { listPage = 0; renderEvents(); };
  $("outcomes-prev").onclick = () => { listPage--; renderEvents(); };
  $("outcomes-next").onclick = () => { listPage++; renderEvents(); };
  $("outcomes-grader-form").onsubmit = event => { event.preventDefault(); if (event.currentTarget.reportValidity()) confirmWrite(true, $("outcomes-evaluator-version").value); };
  $("outcomes-revoke").onclick = () => confirmWrite(false);
  $("outcomes-jump-examples").onclick = () => {
    const heading = $("outcomes-integration-title");
    heading.closest("section").scrollIntoView({ block: "start", behavior: "auto" });
    heading.focus({ preventScroll: true });
  };
  for (const [control, content] of [["outcomes-endpoint-copy", "outcomes-endpoint"], ["outcomes-rating-copy", "outcomes-rating-example"], ["outcomes-grade-copy", "outcomes-grade-example"]]) $(control).onclick = () => copy($(content).textContent);
  $("outcomes-key-reveal").onclick = () => {
    if (!key || !visible || !$("outcomes-key-dialog").open) return;
    revealed = true;
    setText("outcomes-key-text", key);
    $("outcomes-key-copy").disabled = false;
    show("outcomes-key-reveal", false);
    $("outcomes-key-copy").focus();
  };
  $("outcomes-key-copy").onclick = () => { if (key && revealed && visible && $("outcomes-key-dialog").open) copy(key); };
  $("outcomes-key-dismiss").onclick = dismissKey;
  $("outcomes-key-dialog").addEventListener("cancel", clearKey);
  $("outcomes-key-dialog").addEventListener("close", () => {
    clearKey();
    if (visible) { const focus = $(returnFocus); (focus && !focus.disabled && !focus.hidden ? focus : $("outcomes-refresh")).focus({ preventScroll: true }); }
  });
  $("action-dialog").addEventListener("close", () => {
    if (!confirming || $("action-dialog").open) return;
    confirming = false;
    if (visible && pendingKey && key) {
      pendingKey = false;
      $("outcomes-key-dialog").showModal();
      $("outcomes-key-reveal").focus();
    } else if (visible) {
      const focus = $(returnFocus);
      (focus && !focus.disabled && !focus.hidden ? focus : $("outcomes-refresh")).focus({ preventScroll: true });
    }
  });

  function setVisible(on) {
    if (visible === on) return;
    visible = on;
    if (on) selectMode(false);
    else {
      generation++;
      clearTimeout(timer);
      controller?.abort();
      writer?.abort();
      busy = false;
      dismissKey();
      if (confirming && $("action-dialog").open) $("action-dialog").close();
      confirming = false;
      returnFocus = "";
      data = null;
      unavailable = true;
      show("outcomes-content", false);
    }
  }

  function reset() {
    setVisible(false);
    dismissKey();
    $("outcomes-rows").replaceChildren();
    $("outcomes-evaluator-version").value = "invoice-v1";
    for (const id of ["outcomes-current-version", "outcomes-key-expiry", "outcomes-grade-example", "outcomes-rating-example", "outcomes-endpoint"]) setText(id, "");
    show("outcomes-preview-bar", false);
    setError();
  }
  return { setVisible, reset };
}
