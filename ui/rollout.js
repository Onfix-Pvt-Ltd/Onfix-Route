const milestones = [0, 1, 5, 25, 100];
const reviewPageSize = 8;
const stageLabel = value => value ? value + "%" : "Shadow";

export function createRollout({ $, node, icon, button, tag, api, number, duration, cost, asDate, openConfirm, toast }) {
  let visible = false, scenario = "", data = null, timer, controller, writeController;
  let session = 0, busy = false, unavailable = true, reviewPage = 0, reviewSignature = "";
  let lastProfile = "", pendingFocus = "";

  const setText = (id, text) => {
    if ($(id).textContent !== String(text)) $(id).textContent = text;
  };
  const finite = value => value !== null && value !== undefined && Number.isFinite(Number(value));
  const timeValue = value => value ? asDate(value) : "Not yet";
  const profileMode = () => data?.profile?.mode;
  const live = () => visible && data && !data.simulation && !scenario;
  const writable = () => live() && !busy && !unavailable;
  const canAdvance = () => writable() && profileMode() === "pilot" && Boolean(data.gate?.ready) && [5, 25, 100].includes(data.gate.next);
  const canReview = () => writable() && profileMode() === "pilot";
  const candidate = p => p.candidate_label || p.candidate;
  const reference = p => p.reference_label || p.reference;

  function facts(entries) {
    const list = node("dl", "rollout-facts");
    for (const [name, value] of entries) {
      const item = node("div");
      item.append(node("dt", "", name), node("dd", "", value));
      list.append(item);
    }
    return list;
  }

  function setError(message = "") {
    setText("rollout-error", message);
    $("rollout-error").hidden = !message;
  }

  function currentStage(profile, stages) {
    if (profile?.mode === "pilot") return stages.find(s => s.percent === profile.percent);
    if (profile?.mode === "paused") return stages.reduce((last, stage) => !last || stage.percent > last.percent ? stage : last, null);
    return null;
  }

  function renderStages(profile, stages, gate, activeStage) {
    const list = $("rollout-stages"), active = activeStage?.percent ?? profile?.percent ?? 0;
    list.replaceChildren();
    for (const percent of milestones) {
      let style = "future", detail = "Upcoming";
      if (profile?.mode === "shadow" && !percent) { style = "current"; detail = "Forecasting"; }
      else if (profile?.mode === "paused" && percent === active) { style = "paused"; detail = "Paused"; }
      else if (profile?.mode === "pilot" && percent === active) { style = "current"; detail = "Active now"; }
      else if (profile && active > percent) { style = "complete"; detail = "Completed"; }
      else if (profile?.mode === "pilot" && gate?.next === percent && gate?.ready) { style = "next"; detail = "Ready"; }
      else if (!profile && percent === 0) detail = "Start here";
      const item = node("li", "rollout-stage " + style);
      if (style === "current" || style === "paused") item.setAttribute("aria-current", "step");
      const dot = node("span", "rollout-stage-dot");
      dot.setAttribute("aria-hidden", "true");
      if (style === "complete") dot.append(icon("check"));
      else if (style === "paused") dot.append(icon("stop"));
      item.append(dot, node("strong", "", stageLabel(percent)), node("small", "", detail));
      list.append(item);
    }
  }

  function renderAllocation(profile) {
    const share = profile.mode === "pilot" ? profile.percent : 0;
    const root = $("rollout-allocation");
    const title = node("div", "rollout-allocation-header");
    title.append(node("h3", "", "Eligible invoice allocation"), node("span", "helper", "Stable task hash"));
    const labels = node("div", "rollout-allocation-labels");
    const pin = node("div"), alternate = node("div");
    pin.append(node("span", "field-caption", profile.mode === "paused" ? "PIN" : "REFERENCE · PIN"), node("strong", "", profile.mode === "paused" ? "Current pinned route" : reference(profile)), node("b", "", (100 - share) + "%"));
    alternate.append(node("span", "field-caption", "CHALLENGER"), node("strong", "", candidate(profile)), node("b", "", share + "%"));
    labels.append(pin, alternate);
    const bar = node("div", "rollout-share");
    bar.setAttribute("role", "img");
    bar.setAttribute("aria-label", `${100 - share}% reference, ${share}% challenger of eligible invoice tasks`);
    const challenger = node("span");
    challenger.style.width = share + "%";
    bar.append(challenger);
    root.replaceChildren(title, labels, bar, node("p", "", "Only qualifying stateless, tagged invoice requests enter this allocation. Other workloads use the pin, and existing sessions retain their binding."));
    $("rollout-profile-facts").replaceChildren(facts([
      ["Evidence expires", timeValue(profile.expires_at)],
      ["Completed shadow jobs", number(profile.shadow_count)],
      ["Challenger origin", profile.candidate_origin || "Unknown"],
    ]));
    $("rollout-limits").replaceChildren(...facts([
      ["Profile version", profile.version], ["Holdout reference", reference(profile)], ["Holdout run", profile.run_id],
      ["Output limit", number(profile.max_tokens) + " tokens"],
      ["First output", duration(profile.first_ms)], ["Completion", duration(profile.total_ms)],
      ["Reference cost per success", cost(profile.reference_cost_per_success_usd)],
    ]).children);
  }

  function check(label, value, detail, tone, progress) {
    const row = node("div", "rollout-check");
    const glyph = node("span", "rollout-check-mark " + tone);
    glyph.append(icon(tone === "pass" ? "check" : tone === "wait" ? "clock" : "info"));
    const body = node("div");
    const header = node("div", "rollout-check-heading");
    header.append(node("strong", "", label), node("b", "", value));
    body.append(header, node("p", "", detail));
    if (progress !== undefined) {
      const meter = node("progress", "rollout-meter");
      meter.max = 1;
      meter.value = Math.max(0, Math.min(1, progress));
      meter.setAttribute("aria-label", label);
      body.append(meter);
    }
    row.append(glyph, body);
    return row;
  }

  function renderEvidence(profile, stage, gate, now) {
    const shadow = profile.mode === "shadow", paused = profile.mode === "paused", full = profile.percent === 100;
    const next = gate?.next, needed = gate?.needed || 60;
    const completed = stage?.completed || 0, reviewed = stage?.reviewed || 0;
    const mean = completed && finite(stage?.spend_usd) ? stage.spend_usd / completed : null;
    const savings = gate?.savings ?? (mean !== null && profile.reference_cost_per_success_usd > 0 ? 1 - mean / profile.reference_cost_per_success_usd : null);
    const sampleTime = stage?.last_sample_at && Date.parse(stage.last_sample_at);
    const readyAt = gate?.ready_at || (paused && completed >= needed && sampleTime ? new Date(sampleTime + 86400000).toISOString() : null);
    const withinEvidence = Date.parse(profile.expires_at) > Date.parse(now);
    const timed = Boolean(readyAt && Date.parse(readyAt) <= Date.parse(now));
    const checks = $("rollout-gate-checks");
    setText("rollout-evidence-title", shadow ? "Shadow evidence" : stage ? stageLabel(stage.percent) + " stage evidence" : "Stage evidence");
    setText("rollout-evidence-subtitle", paused ? "Historical evidence from the suspended stage. A fresh holdout is required to start another rollout." : shadow ? "Shadow forecasts challenger eligibility while the reference serves every answer." : full ? "Monitor the final-stage sample and ongoing safeguards." : "Each stage must independently satisfy these safeguards before expansion.");
    const badge = $("rollout-gate-badge");
    badge.className = "tag " + (paused ? "pending" : gate?.ready || full ? "completed" : "pending");
    badge.textContent = paused ? "Suspended" : full ? "Final stage" : gate?.ready ? "Ready for approval" : "Evidence in progress";
    if (shadow) {
      checks.replaceChildren(check("Matching shadow jobs", number(profile.shadow_count), "Complete one matching invoice job before approving the 1% pilot in Compare.", profile.shadow_count >= 1 ? "pass" : "wait"));
    } else if (stage) {
      const timeDetail = readyAt ? (timed ? "Observation window elapsed on " : "Observation window ends ") + timeValue(readyAt) + "." : paused ? "The observation window had not begun when the stage was suspended." : "The 24-hour clock starts with the 60th challenger completion.";
      const saved = finite(savings) && savings > 0;
      const reviewDetail = paused ? "Recorded reviews at suspension. Reviews are closed." : (reviewed >= needed ? "Required review sample complete." : number(needed - reviewed) + " more correct reviews required.") + " An incorrect review stops the rollout.";
      const tone = passed => paused ? "historical" : passed ? "pass" : "wait";
      checks.replaceChildren(
        check("Challenger completions", number(completed) + " completed", paused ? "Recorded technical completions for the previous stage." : "First " + needed + " technical completions form the review sample.", tone(completed >= needed), completed / needed),
        check("Independently reviewed correct", number(reviewed) + " / " + needed, reviewDetail, tone(reviewed >= needed), reviewed / needed),
        check("Observation window", paused ? "Suspended" : timed ? "24h elapsed" : readyAt ? "Waiting" : "Not started", timeDetail, tone(timed)),
        check("Estimated mean spend / completion", mean === null ? "Collecting" : cost(mean), "Holdout reference " + cost(profile.reference_cost_per_success_usd) + (finite(savings) ? " · " + Math.abs(savings * 100).toFixed(1) + "% estimated spend " + (savings >= 0 ? "reduction." : "increase.") : ". Cost estimate updates with stage evidence."), tone(saved)),
        check("In-flight jobs", number(data.in_flight), paused || full ? "Monitored requests still in progress." : "Wait until all monitored requests finish.", tone(data.in_flight === 0))
      );
    } else {
      checks.replaceChildren(node("p", "rollout-empty", "No live stage evidence has been collected."));
    }
    checks.append(check("Evidence validity", paused ? "Suspended" : withinEvidence ? "Valid" : "Expired", (paused ? "Original holdout expiry " : "Seven-day qualification expires ") + timeValue(profile.expires_at) + ".", paused ? "historical" : withinEvidence ? "pass" : "wait"));
    const nextTitle = paused ? "Return to fresh evidence" : shadow ? "Approve the 1% pilot" : full ? "Maintain safeguards" : next ? (gate?.ready ? "Ready for " : "Work toward ") + stageLabel(next) : "Review status";
    setText("rollout-next-title", nextTitle);
    setText("rollout-next-reason", paused ? profile.reason || gate?.reason || "The rollout is paused." : gate?.reason || (shadow ? "Start the 1% pilot in Compare after one matching shadow job." : full ? "The final allocation is in effect." : "Collect stage evidence before proceeding."));
    $("rollout-shadow-compare").hidden = (!shadow && !paused) || Boolean(data.simulation);
    $("rollout-advance").hidden = shadow || paused || full || !next || data.simulation;
    setText("rollout-advance", "Approve " + stageLabel(next) + " rollout");
    setText("rollout-next-note", data.simulation ? "Example only. Traffic and review controls are unavailable." : paused ? "Start again with a qualified independent holdout." : full ? "Keep reviewing the stage. Return to pin remains available." : "Each stage requires your explicit approval. LLMR never advances automatically.");
  }

  function renderReviews(profile, stage) {
    const reviews = data.reviews || [];
    const showActions = !data.simulation && profile.mode === "pilot";
    const maxPage = Math.max(0, Math.ceil(reviews.length / reviewPageSize) - 1);
    reviewPage = Math.min(reviewPage, maxPage);
    const signature = JSON.stringify([reviews, showActions, reviewPage, profile.mode, stage?.reviewed]);
    if (signature !== reviewSignature) {
      const root = $("rollout-review-rows");
      const active = document.activeElement;
      const focusedID = root.contains(active) ? active.id : "";
      root.replaceChildren();
      if (!reviews.length) {
        const empty = profile.mode === "paused" ? "Reviewing is suspended while the rollout is paused." : stage?.reviewed >= (data.gate?.needed || 60) ? "The required review sample is complete." : profile.mode === "shadow" ? "Review receipts will appear after the 1% pilot begins." : "No challenger receipts await review. New completions in the stage's review sample will appear here.";
        root.append(node("p", "rollout-empty", empty));
      } else {
        const headers = node("div", "rollout-review-head");
        for (const label of ["Receipt / completed", "First / total", "Cost · USD", showActions ? "Review outcome" : "Review"]) headers.append(node("span", "", label));
        root.append(headers);
        for (const receipt of reviews.slice(reviewPage * reviewPageSize, (reviewPage + 1) * reviewPageSize)) {
          const row = node("article", "rollout-review-row");
          const id = node("div"), receiptID = node("code", "", receipt.id);
          id.append(receiptID, node("small", "", timeValue(receipt.at) + " · " + stageLabel(receipt.percent)));
          const latency = node("div", "rollout-review-latency");
          latency.append(node("strong", "", duration(receipt.first_ms)), node("small", "", duration(receipt.total_ms)));
          const price = node("span", "rollout-review-cost", cost(receipt.cost_usd));
          const controls = node("div", "rollout-review-actions");
          if (showActions) {
            for (const correct of [true, false]) {
              const control = button(correct ? "Correct" : "Incorrect", correct ? "subtle small" : "danger-outline small", null, () => confirmReview(receipt, correct));
              control.id = "rollout-review-" + receipt.id + (correct ? "-correct" : "-incorrect");
              control.setAttribute("aria-label", (correct ? "Mark correct " : "Mark incorrect ") + receipt.id);
              control.dataset.reviewWrite = "true";
              controls.append(control);
            }
          } else controls.append(tag("Awaiting review", "pending"));
          row.append(id, latency, price, controls);
          root.append(row);
        }
      }
      if (focusedID) {
        const focus = $(focusedID) || $("rollout-refresh");
        focus.focus({ preventScroll: true });
      }
      reviewSignature = signature;
    }
    $("rollout-review-warning").hidden = profile.mode === "paused";
    setText("rollout-review-count", profile.mode === "paused" ? "Suspended" : number(reviews.length) + " outstanding");
    $("rollout-review-footer").hidden = reviews.length <= reviewPageSize;
    setText("rollout-review-page", `${reviewPage * reviewPageSize + 1}–${Math.min(reviews.length, (reviewPage + 1) * reviewPageSize)} of ${reviews.length}`);
    $("rollout-review-prev").disabled = reviewPage === 0;
    $("rollout-review-next").disabled = reviewPage === maxPage;
  }

  function renderRecord(stages) {
    const host = $("rollout-stage-record");
    const table = node("table", "rollout-record-table");
    const head = node("thead"), header = node("tr");
    for (const label of ["Stage", "Started", "Completed", "Reviewed correct", "Stage spend"]) {
      const cell = node("th", "", label);
      cell.scope = "col";
      header.append(cell);
    }
    head.append(header);
    table.append(head);
    const body = node("tbody");
    for (const stage of stages) {
      const row = node("tr"), heading = node("th", "", stageLabel(stage.percent));
      heading.scope = "row";
      row.append(heading);
      for (const [label, value] of [["Started", timeValue(stage.started_at)], ["Completed", number(stage.completed)], ["Reviewed correct", number(stage.reviewed)], ["Stage spend", cost(stage.spend_usd)]]) {
        const cell = node("td", "", value);
        cell.dataset.label = label;
        row.append(cell);
      }
      body.append(row);
    }
    table.append(body);
    host.replaceChildren(table);
  }

  function renderHistory(events) {
    const host = $("rollout-history");
    if (!events.length) {
      host.replaceChildren(node("p", "rollout-empty", "Transitions will appear here when you start or change a rollout."));
      return;
    }
    const list = node("ol", "rollout-events");
    for (const event of events) {
      const item = node("li");
      const headline = node("div", "rollout-event-transition");
      headline.append(node("strong", "", event.from), icon("arrow"), node("strong", "", event.to));
      const detail = node("div");
      detail.append(headline, node("p", "", event.reason || "Operator action"), node("small", "", event.version || ""));
      const time = node("time", "", timeValue(event.at));
      if (event.at) time.dateTime = event.at;
      item.append(detail, time);
      list.append(item);
    }
    host.replaceChildren(list);
  }

  function updateControls() {
    $("rollout-advance").disabled = !canAdvance();
    $("rollout-stop").disabled = !writable();
    $("rollout-demo").disabled = !writable() || Boolean(data?.profile);
    for (const control of $("rollout-review-rows").querySelectorAll("[data-review-write]")) control.disabled = !canReview();
  }

  function render() {
    const profile = data.profile, stages = data.stages || [], gate = data.gate || {}, events = data.events || [];
    const stage = currentStage(profile, stages);
    const signature = JSON.stringify([profile?.version, profile?.mode, profile?.percent, data.simulation]);
    if (signature !== lastProfile) { lastProfile = signature; reviewPage = 0; }
    $("rollout-content").hidden = false;
    $("rollout-loading").hidden = true;
    $("rollout-intro").hidden = Boolean(profile);
    $("rollout-live-info").hidden = !profile;
    $("rollout-evidence").hidden = !profile;
    $("rollout-review-panel").hidden = !profile;
    $("rollout-open-outcomes").hidden = profile?.mode !== "pilot" || Boolean(data.simulation);
    $("rollout-stage-panel").hidden = !stages.length;
    $("rollout-history-panel").hidden = !profile && !events.length;
    $("rollout-stop").hidden = !profile || data.simulation;
    const mode = $("rollout-mode");
    mode.className = "tag " + (profile?.mode === "pilot" ? "local" : profile?.mode === "paused" ? "pending" : "pinned");
    mode.textContent = profile?.mode === "pilot" ? profile.percent + "% active" : profile?.mode === "paused" ? "Paused" : profile?.mode === "shadow" ? "Shadow forecast" : "Off";
    setText("rollout-status-title", profile?.mode === "pilot" ? `${profile.percent}% of eligible invoices use the challenger` : profile?.mode === "paused" ? "New jobs use the pin" : profile?.mode === "shadow" ? "Reference answers every job" : "No active invoice rollout");
    setText("rollout-status-detail", profile?.mode === "pilot" ? "Qualifying new jobs are routed by a stable task hash." : profile?.mode === "paused" ? profile.reason || "The challenger is paused. Return to pin or qualify a fresh holdout." : profile?.mode === "shadow" ? "The gateway forecasts challenger selection with no live challenger traffic." : "Your pinned route serves all new traffic. A qualified comparison is the first step.");
    const outstanding = data.reviews?.length || 0;
    const remaining = Math.max(0, (gate.needed || 60) - (stage?.completed || 0));
    const reviewSummary = outstanding ? outstanding + " receipts to review" + (remaining ? " · " + remaining + " more completions needed" : "") : gate.reason;
    let immediate = "";
    if (profile?.mode === "paused") immediate = "Qualify a fresh independent holdout in Compare.";
    else if (profile?.mode === "shadow") immediate = profile.shadow_count > 0 ? "Review the shadow results in Compare and approve the 1% pilot." : "Complete a matching shadow request in Compare.";
    else if (profile?.mode === "pilot") {
      if (profile.percent === 100) immediate = outstanding ? outstanding + " receipts to review · Monitor final-stage safeguards." : "Monitor final-stage safeguards.";
      else if (gate.ready && gate.next) immediate = "Evidence is ready for your approval of " + stageLabel(gate.next) + ".";
      else immediate = reviewSummary || "Review the current stage evidence.";
    }
    $("rollout-status-next").hidden = !immediate;
    $("rollout-jump-reviews").hidden = !outstanding || profile?.mode !== "pilot";
    setText("rollout-status-next-detail", immediate);
    renderStages(profile, stages, gate, stage);
    if (profile) {
      renderAllocation(profile);
      renderEvidence(profile, stage, gate, data.now);
      renderReviews(profile, stage);
    }
    if (stages.length) renderRecord(stages);
    renderHistory(events);
    setText("rollout-updated", (data.simulation ? "Example generated " : "Status refreshed ") + timeValue(data.now));
    updateControls();
  }

  async function refresh() {
    if (!visible) return;
    clearTimeout(timer);
    controller?.abort();
    const request = new AbortController(), requestedScenario = scenario, generation = session;
    controller = request;
    try {
      const next = await api("rollout" + (requestedScenario ? "?demo=" + requestedScenario : ""), undefined, { signal: request.signal });
      if (!visible || controller !== request || generation !== session || request.signal.aborted) return;
      if (Boolean(next.simulation) !== Boolean(requestedScenario)) throw new Error("The gateway returned an unexpected rollout mode.");
      data = next;
      unavailable = false;
      setError();
      render();
    } catch (error) {
      if (!visible || controller !== request || generation !== session || request.signal.aborted) return;
      unavailable = true;
      $("rollout-loading").hidden = true;
      setError("Unable to refresh rollout status. " + error.message + " Refresh to try again.");
      updateControls();
    } finally {
      if (visible && !scenario && controller === request && generation === session && !request.signal.aborted) {
        timer = setTimeout(() => {
          if (busy || document.querySelector("dialog[open]")) {
            timer = setTimeout(refresh, 4000);
            return;
          }
          refresh();
        }, 4500);
      }
    }
  }

  function selectScenario(value, focus) {
    scenario = value;
    data = null;
    unavailable = true;
    reviewPage = 0;
    reviewSignature = "";
    $("rollout-content").hidden = true;
    $("rollout-loading").hidden = false;
    $("rollout-preview-bar").hidden = !scenario;
    if (scenario) $("rollout-scenario").value = scenario;
    setError();
    updateControls();
    if (focus) $(focus).focus({ preventScroll: true });
    refresh();
  }

  function confirmWrite(title, paragraphs, label, path, body, stillValid, success, danger = false) {
    const generation = session;
    let attempted = false;
    openConfirm(title, paragraphs, label, async () => {
      if (attempted) throw new Error("Close this dialog and review the refreshed status before trying again.");
      if (generation !== session || !stillValid()) throw new Error("The rollout status has changed. Close this dialog and review the updated evidence.");
      attempted = true;
      pendingFocus = document.activeElement?.id;
      busy = true;
      controller?.abort();
      updateControls();
      const request = new AbortController();
      writeController = request;
      let failure;
      try {
        await api(path, body, { signal: request.signal });
      } catch (error) { failure = error; }
      if (generation !== session || request.signal.aborted) return;
      busy = false;
      await refresh();
      if (generation !== session) return;
      if (failure) {
        setError("The change could not be confirmed. " + failure.message + " Review the refreshed status before submitting another change.");
        throw failure;
      }
      toast(success);
    }, danger);
  }

  function confirmReview(receipt, correct) {
    if (!canReview()) return;
    const version = data.profile.version;
    confirmWrite(correct ? "Confirm this answer was correct?" : "Mark this answer incorrect and freeze rollout?",
      [`Receipt ${receipt.id} · ${stageLabel(receipt.percent)} stage. Match this ID to the original invoice task in your application and independently assess its answer.`, correct ? "This records one correct review for the current stage." : "This records one incorrect review and immediately returns new traffic to the pin."],
      correct ? "Record correct review" : "Freeze rollout", "tests/feedback", { id: receipt.id, correct },
      () => canReview() && data.profile.version === version && data.reviews?.some(item => item.id === receipt.id),
      correct ? "Review recorded" : "Rollout frozen", !correct);
  }

  $("rollout-advance").onclick = () => {
    if (!canAdvance()) return;
    const profile = data.profile, to = data.gate.next;
    confirmWrite(`Approve the ${to}% invoice rollout?`, [
      `${candidate(profile)} at ${profile.candidate_origin || "an unknown origin"} will serve a stable ${to}% share of eligible new invoice tasks, up from ${profile.percent}%.`,
      "Other workloads use the pin and existing sessions retain their binding. The new stage starts an independent review sample and observation window.",
    ], `Approve ${to}% rollout`, "rollout/advance", { version: profile.version, from: profile.percent, to },
    () => canAdvance() && data.profile.version === profile.version && data.profile.percent === profile.percent && data.gate.next === to, `Invoice rollout advanced to ${to}%`);
  };
  $("rollout-stop").onclick = () => {
    if (!writable() || !data.profile) return;
    const profile = data.profile;
    confirmWrite("Return invoice traffic to the pin?", [
      "Future jobs use the pinned model. The rollout ends and its outstanding stage review queue is cleared.",
      "Jobs already in flight retain their original route. The transition remains in the decision history.",
    ], "Return to pin", "rollout/stop", { version: profile.version },
    () => writable() && data.profile?.version === profile.version, "Returned to pin", true);
  };
  $("rollout-refresh").onclick = refresh;
  $("rollout-demo").onclick = () => { if (writable() && !data.profile) selectScenario("ready", "rollout-scenario"); };
  $("rollout-exit").onclick = () => selectScenario("", "rollout-refresh");
  $("rollout-scenario").onchange = e => selectScenario(e.target.value);
  $("rollout-jump-reviews").onclick = () => {
    $("rollout-review-panel").scrollIntoView({ block: "start", behavior: "auto" });
    $("rollout-reviews-title").focus({ preventScroll: true });
  };
  $("rollout-review-prev").onclick = () => { reviewPage--; renderReviews(data.profile); updateControls(); };
  $("rollout-review-next").onclick = () => { reviewPage++; renderReviews(data.profile); updateControls(); };
  $("action-dialog").addEventListener("close", () => {
    if (pendingFocus && visible && !document.activeElement?.closest("#rollout")) $("rollout-refresh").focus({ preventScroll: true });
    pendingFocus = "";
  });

  function setVisible(on) {
    if (visible === on) return;
    visible = on;
    if (on) selectScenario("");
    else {
      clearTimeout(timer);
      controller?.abort();
    }
  }
  function reset() {
    session++;
    writeController?.abort();
    busy = false;
    setVisible(false);
    controller?.abort();
    data = null;
    scenario = "";
    unavailable = true;
    pendingFocus = "";
    reviewPage = 0;
    reviewSignature = lastProfile = "";
    for (const id of ["rollout-allocation", "rollout-profile-facts", "rollout-limits", "rollout-review-rows", "rollout-gate-checks", "rollout-stage-record", "rollout-history"]) $(id).replaceChildren();
    $("rollout-content").hidden = true;
    $("rollout-preview-bar").hidden = true;
    setError();
  }
  return { setVisible, reset };
}
