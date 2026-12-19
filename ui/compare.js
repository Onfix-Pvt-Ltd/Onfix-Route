const suiteNames = { demo: "Simulated comparison", screen: "Screen", pilot: "Development pilot", study: "Private development", holdout: "Private invoice holdout" };
const familyNames = { invoice: "Invoice extraction", code: "Coding", challenge: "Challenges", question: "Questions" };
const percent = value => Number.isFinite(value) ? (100 * value).toLocaleString(undefined, { maximumFractionDigits: 2 }) + "%" : "Unknown";
const ratio = (count, total) => total > 0 && Number.isFinite(count) ? count / total : null;
const reportKey = "llmr.comparison.report";
const exactUSD = value => Number.isFinite(value) ? value.toLocaleString("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 9 }) : "Unknown";

export function createComparison({ $, node, icon, button, tag, api, number, duration, cost, asDate, openConfirm, getState, openLab, openRollout }) {
  let visible = false, timer, epoch = 0, pollSequence = 0, editing = 0;
  let data, quote, selected, view = "initial", busy = false;
  let reportSignature, profileSignature, historySignature, readinessSignature;
  const form = $("compare-form");

  function showError(message = "") {
    $("compare-error").textContent = message;
    $("compare-error").hidden = !message;
  }
  function remember(id) {
    selected = id;
    try {
      if (id) sessionStorage.setItem(reportKey, id);
      else sessionStorage.removeItem(reportKey);
    } catch { /* Storage is optional. */ }
  }
  function setView(next) {
    view = next;
    $("compare-welcome").hidden = $("compare-setup-entry").hidden = next !== "welcome";
    form.hidden = next !== "form";
    $("compare-review").hidden = next !== "review";
    $("compare-results").hidden = next !== "report";
    $("compare-guide").hidden = next === "report";
    $("compare-new").hidden = next === "welcome" || next === "initial";
    $("compare-workspace").classList.toggle("show-report", next === "report");
  }
  function facts(entries) {
    const dl = node("dl", "compare-facts");
    for (const [label, value] of entries) {
      const div = node("div");
      div.append(node("dt", "", label), node("dd", "", value ?? "Unknown"));
      dl.append(div);
    }
    return dl;
  }
  function disclosure(title) {
    const details = node("details", "compare-disclosure");
    details.append(node("summary", "", title));
    return details;
  }
  function actionButton(id, label, style, glyph, fn) {
    const el = button(label, style, glyph, fn);
    el.id = id;
    return el;
  }
  function projectionField(parent, id, caption, wholeJobs = false) {
    const label = node("label", "", caption);
    const input = node("input");
    input.type = "number";
    input.id = id;
    input.min = wholeJobs ? "1" : "0";
    input.step = wholeJobs ? "1" : "any";
    input.autocomplete = "off";
    label.append(input);
    parent.append(label);
    return input;
  }
  function projectionOutput(parent, id) {
    const output = node("output", "compare-projection-value");
    output.id = id;
    output.setAttribute("aria-live", "polite");
    parent.append(output);
    return output;
  }
  function preflightBreakEven(ceiling) {
    const details = disclosure("Could future savings cover this test?");
    details.append(node("p", "", "Try your own assumptions against the maximum test estimate of " + exactUSD(ceiling) + "."));
    const fields = node("div", "compare-projection-fields");
    details.append(fields);
    const jobs = projectionField(fields, "compare-projected-jobs", "Future successfully switched jobs", true);
    const savings = projectionField(fields, "compare-projected-saving", "Savings per success · USD");
    const out = projectionOutput(details, "compare-projected-result");
    function update() {
      const total = jobs.valueAsNumber * savings.valueAsNumber;
      if (!jobs.validity.valid || !savings.validity.valid) out.textContent = "Use a positive whole job count and nonnegative savings.";
      else if (!jobs.value || !savings.value) out.textContent = "Enter both values to check break-even.";
      else if (!Number.isSafeInteger(jobs.valueAsNumber) || !Number.isFinite(total)) out.textContent = "Use a smaller projection.";
      else {
        const covered = total >= ceiling || Math.abs(total - ceiling) <= Number.EPSILON * ceiling;
        out.textContent = exactUSD(total) + " projected savings " + (covered ? "covers" : "falls short of") + " the " + exactUSD(ceiling) + " test ceiling.";
      }
    }
    fields.addEventListener("input", update);
    update();
    return details;
  }
  function amortization(run, scores) {
    const details = disclosure("Estimate cost per future success");
    if (!Number.isFinite(run.total_usd) || run.held_usd > 0) {
      details.append(node("p", "", "This estimate needs a resolved total run cost."));
      return details;
    }
    const candidates = scores.filter(s => s.id !== run.models?.[0]?.id && Number.isFinite(s.per_success_usd));
    if (!candidates.length) {
      details.append(node("p", "", "No challenger has a known cost per successful task."));
      return details;
    }
    details.append(node("p", "", "Spread the full " + exactUSD(run.total_usd) + " test cost over future successes, then add the challenger’s cost per success and any extra cost."));
    const label = node("label", "", "Workload and challenger");
    const select = node("select");
    select.id = "compare-amortized-model";
    const placeholder = node("option", "", "Choose a workload and challenger");
    placeholder.value = "";
    select.append(placeholder);
    for (const [index, s] of candidates.entries()) {
      const model = run.models?.find(m => m.id === s.id);
      const option = node("option", "", (familyNames[s.family] || s.family) + " · " + (model?.label || s.id));
      option.value = String(index);
      select.append(option);
    }
    label.append(select);
    const fields = node("div", "compare-projection-fields");
    details.append(label, fields);
    const jobs = projectionField(fields, "compare-amortized-jobs", "Future successfully switched jobs", true);
    const extra = projectionField(fields, "compare-amortized-extra", "Extra USD per success · optional");
    const out = projectionOutput(details, "compare-amortized-result");
    function update() {
      if (!jobs.validity.valid || !extra.validity.valid) {
        out.textContent = "Use a positive whole job count and nonnegative extra cost.";
      } else if (!select.value || !jobs.value) {
        out.textContent = "Choose a challenger and enter the projected job count.";
      } else {
        const observed = candidates[Number(select.value)].per_success_usd;
        const value = run.total_usd / jobs.valueAsNumber + observed + (extra.value ? extra.valueAsNumber : 0);
        out.textContent = Number.isFinite(value) && Number.isSafeInteger(jobs.valueAsNumber)
          ? exactUSD(value) + " projected per future success, including " + exactUSD(observed) + " in token costs."
          : "Use a smaller projection.";
      }
    }
    select.addEventListener("change", update);
    fields.addEventListener("input", update);
    update();
    return details;
  }
  function runAction(fn) {
    if (busy) return;
    const session = epoch;
    busy = true;
    showError();
    updateButtons();
    return Promise.resolve().then(() => fn(() => session === epoch)).catch(err => {
      if (session === epoch) showError(err.message || "The gateway could not complete this request.");
    }).finally(() => {
      if (session === epoch) {
        busy = false;
        updateButtons();
      }
    });
  }
  function currentRun() {
    return data?.runs?.find(run => run.id === selected);
  }
  function options() {
    return getState()?.models || [];
  }
  function quotaFor(m) {
    return data?.quotas?.find(q => q.id === m.id);
  }
  function reason(m) {
    if (!m) return "Choose a connection.";
    if (m.kind === "demo") return "Use the simulated comparison for this connection.";
    if (m.protocol === "messages") return "Messages connections are used by Claude Code. Compare supports Chat Completions.";
    if (m.protocol === "responses") return "Responses and Codex keep their existing session and tool behavior.";
    if (!m.local && getState()?.local_only) return "Local only is active. Choose loopback or change the data policy.";
    if (m.needs_key) return "Restore the credential in Models.";
    if (!m.verified) return "Verify this connection in Models.";
    if (m.input_rate == null || m.output_rate == null) return "Set both token prices in Models.";
    if (quotaFor(m)?.blocked) return "Quota exhausted. Wait for the provider reset.";
    return "";
  }
  function quotaText(m) {
    const q = quotaFor(m);
    if (!q) return "Provider quota unknown";
    return "Remaining requests " + number(q.remaining_requests) + " · tokens " + number(q.remaining_tokens) +
      (q.reset_at ? " · reset " + asDate(q.reset_at) : "") + (q.observed_at ? " · observed " + asDate(q.observed_at) : "");
  }
  function renderReadiness() {
    const models = options();
    const sig = JSON.stringify(models.map(m => [m.id, m.label, reason(m), quotaText(m)]));
    if (sig === readinessSignature) return;
    readinessSignature = sig;
    const list = $("compare-readiness");
    list.replaceChildren();
    for (const m of models) {
      const row = node("div", "compare-readiness-row");
      row.append(node("strong", "", m.label), node("p", "", reason(m) || "Ready for comparison"));
      if (m.kind !== "demo" && m.protocol !== "responses" && m.protocol !== "messages") row.append(node("small", "", quotaText(m)));
      list.append(row);
    }
  }
  function checkedIds() {
    return [...$("compare-challengers").querySelectorAll("input:checked")].map(el => el.value);
  }
  function updateButtons() {
    const ongoing = data?.runs?.some(r => r.status === "running");
    $("compare-demo").disabled = busy || ongoing || !data;
    $("compare-real").disabled = busy || !data;
    $("compare-new").disabled = busy;
    $("compare-history").disabled = busy;
    const holdout = $("compare-suite").value === "holdout";
    const study = $("compare-suite").value === "study";
    const privateSuite = holdout || study;
    const file = $("compare-file");
    $("compare-private").hidden = !privateSuite;
    $("compare-independent-label").hidden = !holdout;
    $("compare-study-note").hidden = !study;
    file.required = privateSuite;
    $("compare-independent").required = holdout;
    if (!holdout) $("compare-independent").checked = false;
    const ids = checkedIds(), max = holdout ? 1 : 3;
    let hint = "";
    if (ongoing) hint = "Finish or cancel the running comparison first.";
    else if (options().filter(m => !reason(m)).length < 2) hint = "Add two verified, priced Chat connections in Models to continue.";
    else if (!$("compare-reference").value || ids.length < 1 || ids.length > max) hint = "Choose a reference and " + (holdout ? "one challenger." : "one to three challengers.");
    else if ([...ids, $("compare-reference").value].some(id => reason(options().find(m => m.id === id)))) hint = "A selected connection is unavailable. Review connection readiness.";
    $("compare-form-hint").textContent = hint;
    $("compare-form-models").hidden = options().filter(m => !reason(m)).length >= 2;
    for (const cb of $("compare-challengers").querySelectorAll("input")) {
      cb.disabled = Boolean(reason(options().find(m => m.id === cb.value))) || (!cb.checked && ids.length >= max);
    }
    $("compare-preview").disabled = busy || !!hint;
    const start = $("compare-start");
    if (start && quote) {
      const expired = Date.parse(quote.expires_at) <= Date.now();
      start.disabled = busy || expired || !quote.within_cap || ongoing;
      if (expired) $("compare-quote-status").textContent = "Quote expired. Return to setup and review again.";
    }
  }
  function selectModels(reference, challengers = []) {
    const models = options();
    const ref = $("compare-reference");
    ref.replaceChildren();
    for (const m of models) {
      const opt = node("option", "", m.label);
      opt.value = m.id;
      opt.disabled = !!reason(m);
      ref.append(opt);
    }
    ref.value = models.find(m => m.id === reference && !reason(m))?.id || models.find(m => !reason(m))?.id || "";
    $("compare-challengers").replaceChildren();
    for (const m of models.filter(m => m.id !== ref.value && m.kind !== "demo" && m.protocol !== "responses" && m.protocol !== "messages")) {
      const label = node("label", "compare-check");
      const cb = node("input");
      cb.type = "checkbox";
      cb.value = m.id;
      cb.checked = challengers.includes(m.id) && !reason(m);
      label.append(cb, node("span", "", m.label + (reason(m) ? " · " + reason(m) : "")));
      $("compare-challengers").append(label);
    }
    if (!$("compare-challengers").children.length) $("compare-challengers").append(node("p", "helper", "A second verified Chat connection will appear here."));
    renderReadiness();
    updateButtons();
  }
  function editForm() {
    editing++;
    quote = null;
    $("compare-review").replaceChildren();
    showError();
    selectModels($("compare-reference").value || getState()?.pinned, checkedIds());
    setView("form");
    $("compare-suite").focus();
  }
  async function preview(event) {
    event.preventDefault();
    const revision = editing;
    const holdout = $("compare-suite").value === "holdout";
    const privateSuite = holdout || $("compare-suite").value === "study";
    await runAction(async valid => {
      const body = { suite: $("compare-suite").value, ids: [$("compare-reference").value, ...checkedIds()],
        cap_usd: $("compare-cap").valueAsNumber, first_ms: $("compare-first").valueAsNumber,
        total_ms: $("compare-total").valueAsNumber, max_tokens: $("compare-tokens").valueAsNumber };
      if (privateSuite) {
        const file = $("compare-file").files[0];
        if (!file) throw new Error("Choose an invoice case file.");
        if (holdout && !$("compare-independent").checked) throw new Error("Choose an independent invoice holdout and confirm its source.");
        if (file.size > 6 * 1024 * 1024) throw new Error("Choose an invoice file smaller than 6 MiB.");
        try { body.cases = JSON.parse(await file.text()); } catch { throw new Error("This file must contain a JSON array. Check the case format and try again."); }
        if (!Array.isArray(body.cases) || !body.cases.length || body.cases.length > 1200) throw new Error("Provide 1–1,200 invoice cases.");
        if (holdout) body.independent = true;
      }
      if (!valid() || editing !== revision) return;
      const reply = await api("tests/preview", body);
      if (!valid() || editing !== revision) return;
      quote = reply;
      renderQuote();
      setView("review");
      $("compare-review-title").focus();
    });
  }
  function renderQuote() {
    const panel = $("compare-review");
    const title = node("h2", "", "Review before sending");
    title.id = "compare-review-title";
    title.tabIndex = -1;
    panel.replaceChildren(node("div", "field-caption", "PREFLIGHT"), title, node("p", "", "No model calls have been made. Starting sends the listed prompts to each destination."));
    panel.append(facts([["Suite", suiteNames[quote.suite]], ["Planned calls", number(quote.calls)], ["Spend cap", exactUSD(quote.cap_usd)], ["Maximum estimate", exactUSD(quote.ceiling_usd)], ["First output", number(quote.first_ms) + " ms"], ["Completion", number(quote.total_ms) + " ms"], ["Output limit", number(quote.max_tokens) + " tokens"], ["Data policy", getState()?.local_only ? "Local only" : "Hosted routes allowed"]]));
    if (quote.suite === "study") {
      if (Number.isInteger(quote.groups)) {
        panel.append(facts([["Distinct groups", number(quote.groups)]]));
        if (quote.groups < 2) panel.append(node("p", "message", "This study can produce a comparison scorecard. Routing Lab requires at least two distinct groups."));
      }
      panel.append(node("p", "message", "Starting this study uses its groups and documents for development, even if the run is cancelled. They become unavailable for future qualification."));
    }
    for (const [i,m] of (quote.models || []).entries()) {
      const row = node("div", "compare-target");
      row.append(tag(i ? "Challenger" : "Reference", i ? "" : "pinned"), node("strong", "", m.label), node("p", "", [m.model, m.origin, "Revision " + (m.revision || "unknown"), m.local ? "Loopback" : "Hosted", exactUSD(m.ceiling_usd) + " ceiling"].join(" · ")));
      panel.append(row);
    }
    const prompts = disclosure("Inspect exact prompts · " + number(quote.tasks?.length) + " cases");
    prompts.addEventListener("toggle", () => {
      if (!prompts.open || prompts.children.length > 1) return;
      for (const task of quote?.tasks || []) {
        const fixture = disclosure(task.id + " · " + (familyNames[task.family] || task.family));
        fixture.addEventListener("toggle", () => {
          if (fixture.open && fixture.children.length === 1)
            for (const msg of task.messages || []) fixture.append(node("strong", "", msg.role), node("pre", "", msg.content));
        });
        prompts.append(fixture);
      }
    });
    const status = node("p", "helper", quote.within_cap ? "Quote expires " + asDate(quote.expires_at) + "." : "The estimated ceiling exceeds your cap. Adjust the setup and review again.");
    status.id = "compare-quote-status";
    const actions = node("div", "form-actions");
    actions.append(button("Edit setup", "subtle", "edit", editForm), actionButton("compare-start", "Approve and run", "primary", "play", () => runAction(valid => startRun(quote, valid))));
    panel.append(prompts);
    if (quote.ceiling_usd > 0) panel.append(preflightBreakEven(quote.ceiling_usd));
    panel.append(status, actions);
  }
  async function startRun(q, valid) {
    const run = await api("tests/run", { token: q.token });
    if (!valid()) return;
    pollSequence++;
    data.runs = [run, ...(data.runs || []).filter(r => r.id !== run.id)];
    quote = null;
    $("compare-review").replaceChildren();
    $("compare-file").value = "";
    $("compare-independent").checked = false;
    selectReport(run.id);
    await poll();
  }
  function selectReport(id) {
    remember(id);
    showError();
    setView("report");
    reportSignature = null;
    renderData();
  }
  function renderHistory() {
    const list = $("compare-history"), runs = data.runs || [];
    const sig = JSON.stringify(runs.map(r => [r.id, r.status]));
    if (sig !== historySignature) {
      list.replaceChildren(node("option", "", "Recent reports"));
      list.firstChild.value = "";
      for (const r of runs.slice(0, 12)) {
        const opt = node("option", "", (suiteNames[r.suite] || r.suite) + " · " + asDate(r.created_at) + " · " + r.status);
        opt.value = r.id;
        list.append(opt);
      }
      historySignature = sig;
    }
    list.hidden = !runs.length;
    list.value = view === "report" ? selected : "";
  }
  function renderProfile() {
    const profile = data.profile, state = getState();
    const sig = JSON.stringify([profile, state?.pinned, options().find(m => m.id === state?.pinned)?.label]);
    if (sig === profileSignature) return;
    profileSignature = sig;
    const panel = $("compare-profile");
    const mode = profile?.mode;
    const title = node("div", "compare-route-title");
    title.append(icon("shield"), node("h2", "", "Workload routing"));
    panel.replaceChildren(title, tag(mode === "pilot" ? profile.percent + "% pilot" : mode === "shadow" ? "Shadow forecast" : mode === "paused" ? "Paused" : "Pinned", mode === "pilot" ? "local" : "pinned"));
    const pin = options().find(m => m.id === state?.pinned)?.label;
    panel.append(node("h3", "", mode === "pilot" ? "Invoice pilot is active" : mode === "shadow" ? "Reference answers every job" : "New jobs use the pin"),
      node("p", "", mode === "pilot" ? `A stable task hash assigns qualifying invoice jobs to a ${profile.percent}% challenger cohort. Other jobs use the pin.` : mode === "shadow" ? "The gateway forecasts candidate selection. The reference still serves each answer." : "A comparison leaves traffic on your current route."));
    if (profile) {
      panel.append(facts([["Reference", profile.reference_label || profile.reference], ["Challenger", profile.candidate_label || profile.candidate], ["Completed shadow jobs", number(profile.shadow_count)], ["Version", profile.version], ["Expires", asDate(profile.expires_at)]]));
      if (profile.reason) panel.append(node("p", "", profile.reason));
      const controls = node("div", "compare-profile-actions");
      if (mode === "shadow") {
        const sample = actionButton("compare-shadow-sample", "Try a shadow request", "primary small", "play", () => confirmSample(profile));
        sample.disabled = !profile.example || !profile.origin || !Number.isFinite(profile.estimate_usd) || profile.reference !== state?.pinned;
        controls.append(sample);
      }
      if (mode !== "off") controls.append(button("Return to pin", "subtle small", "undo", () => runAction(async valid => {
        try { await api("rollout/stop", { version: profile.version }); }
        finally { if (valid()) await poll(); }
      })));
      panel.append(controls);
    } else panel.append(facts([["Current pin", pin || "Unknown"]]));
    panel.append(actionButton("compare-open-rollout", "Open Rollout", "bare small", "rollout", openRollout));
    const scope = disclosure("Routing guardrails");
    scope.append(node("p", "", "Use the streaming, single-user invoice request in docs/comparison.md with a document of up to 2,048 bytes. Set X-LLMR-Workload to invoice and X-LLMR-Task to a unique, stable job ID. Coding and other traffic use the pin. Existing sessions keep their binding."));
    if (profile) scope.append(facts([["Output tokens", number(profile.max_tokens)], ["First output", duration(profile.first_ms)], ["Completion", duration(profile.total_ms)]]));
    panel.append(scope);
  }
  function confirmSample(profile) {
    const state = getState();
    const model = state?.models?.find(m => m.id === profile.reference);
    const boundary = model?.local ? "Trusted loopback" : "Hosted endpoint";
    const session = epoch;
    openConfirm("Send one shadow request?", ["The pinned reference receives one synthetic invoice request and may charge for it. Your usual client limits apply. The challenger receives no prompt."], "Send shadow request", async () => {
      await api("tests/sample", { version: profile.version });
      if (session === epoch) await poll();
    });
    const entries = [["Pinned reference", profile.reference_label || model?.label || profile.reference], ["Origin", profile.origin], ["Data boundary", boundary], ["Maximum estimated cost", exactUSD(profile.estimate_usd)], ["Output cap", number(profile.max_tokens) + " tokens"], ["Requests", "1"]];
    $("action-body").append(facts(entries), node("h3", "", "Exact user prompt"), node("pre", "compare-sample-text", profile.example));
  }
  async function changeProfile(id, mode, valid) {
    await api("tests/profile", { id, mode });
    if (!valid()) return;
    await poll();
  }
  function bar(value, max, text, tone) {
    const cell = node("div", "compare-measure " + tone);
    cell.append(node("strong", "", text));
    if (Number.isFinite(value)) {
      const meter = node("progress");
      meter.max = max || 1;
      meter.value = value;
      meter.setAttribute("aria-label", text);
      cell.append(meter);
    }
    return cell;
  }
  function familyReport(run, family, scores) {
    const panel = node("article", "panel compare-family");
    const header = node("div", "compare-family-head");
    header.append(node("h3", "", familyNames[family] || family), node("small", "", number(scores[0]?.tasks) + " cases per model"));
    panel.append(header);
    const modelById = new Map(run.models?.map(m => [m.id, m]) || []);
    const maxCost = Math.max(0, ...scores.map(s => s.per_success_usd ?? 0));
    const table = node("table", "compare-matrix");
    const caption = node("caption", "compare-sr", (familyNames[family] || family) + " outcomes by model");
    const heading = node("tr");
    for (const label of ["Model", "Correct", "On time", "Cost / success"]) heading.append(node("th", "", label));
    const thead = node("thead"), tbody = node("tbody");
    thead.append(heading);
    table.append(caption, thead, tbody);
    for (const s of scores) {
      const tr = node("tr");
      const ref = s.id === run.models?.[0]?.id;
      const name = node("th");
      name.scope = "row";
      name.append(node("span", "", modelById.get(s.id)?.label || s.id), node("small", "", ref ? "Reference" : "Challenger"));
      tr.append(name);
      for (const [val, max, label] of [[ratio(s.correct,s.tasks), 1, percent(ratio(s.correct,s.tasks))], [ratio(s.on_time,s.tasks), 1, percent(ratio(s.on_time,s.tasks))], [s.per_success_usd, maxCost, cost(s.per_success_usd)]]) {
        const td = node("td");
        td.append(bar(val, max, label, ref ? "reference" : "candidate"));
        tr.append(td);
      }
      tbody.append(tr);
    }
    panel.append(table);
    const disclosures = [];
    for (const s of scores) {
      const ref = s.id === run.models?.[0]?.id;
      const label = modelById.get(s.id)?.label || s.id;
      if (!ref) {
        const verdict = node("div", "compare-verdict");
        verdict.append(node("strong", "", label), node("p", "", s.reason || (s.eligible ? "Qualified" : "Insufficient evidence")));
        const measures = [];
        if (Number.isFinite(s.savings)) {
          const direction = s.savings < 0 ? "higher" : "lower";
          measures.push(s.savings === 0 ? "Same cost per success" : percent(Math.abs(s.savings)) + " " + direction + " cost per success");
        }
        if (Number.isFinite(s.break_even)) measures.push("Break-even after " + number(s.break_even) + " successes");
        if (measures.length) verdict.append(node("p", "compare-savings", measures.join(" · ")));
        panel.append(verdict);
      }
      const detail = disclosure(label + " · statistical evidence");
      const entries = [["Successful", number(s.successful) + " / " + number(s.tasks)], ["Unknown costs", number(s.unknown)], ["Total estimated cost", cost(s.total_usd)], ["Correct lower bound", percent(s.quality_lower)], ["On-time lower bound", percent(s.timely_lower)], ["First output p95", duration(s.p95_first_ms)], ["Completion p95", duration(s.p95_total_ms)]];
      if (!ref) entries.push(["Both successful", number(s.both)], ["Challenger only", number(s.only_candidate)], ["Reference only", number(s.only_reference)], ["Neither successful", number(s.neither)], ["Loss upper bound", percent(s.loss_upper)]);
      detail.append(facts(entries));
      disclosures.push(detail);
    }
    panel.append(...disclosures);
    return panel;
  }
  function taskDetails(run) {
    const details = disclosure("Inspect per-task outcomes");
    details.addEventListener("toggle", async () => {
      if (!details.open || details.children.length !== 1) return;
      const body = node("div", "compare-task-list", "Loading outcomes…");
      details.append(body);
      try {
        const report = await api("tests/report?id=" + encodeURIComponent(run.id));
        if (!details.isConnected) return;
        body.replaceChildren();
        const rows = report.rows || [];
        const failed = rows.filter(r => r.failure || !r.correct || !r.on_time);
        const filter = node("select");
        filter.setAttribute("aria-label", "Filter task outcomes");
        for (const [value,label] of [["all", "All outcomes · " + rows.length], ["failed", "Missed or failed · " + failed.length]]) {
          const opt = node("option", "", label);
          opt.value = value;
          filter.append(opt);
        }
        const list = node("div");
        let shown = 0;
        const more = button("Show more", "subtle small", "plus", appendRows);
        function appendRows() {
          const items = filter.value === "failed" ? failed : rows;
          for (const r of items.slice(shown, shown + 40)) {
            const row = node("div", "compare-readiness-row");
            row.append(node("strong", "", r.task + " · " + (run.models?.find(m => m.id === r.id)?.label || r.id)), node("p", "", [r.correct ? "Correct" : "Incorrect", r.on_time ? "On time" : "Missed deadline", duration(r.first_ms) + " first", duration(r.total_ms) + " total", cost(r.cost_usd)].join(" · ")));
            if (r.failure) row.append(node("small", "", r.failure));
            list.append(row);
          }
          shown += 40;
          if (!items.length) list.append(node("p", "", "No matching outcomes."));
          more.hidden = shown >= items.length;
        }
        filter.onchange = () => { shown = 0; list.replaceChildren(); appendRows(); };
        body.append(filter, list, more);
        appendRows();
      } catch (err) {
        body.textContent = err.message;
        body.append(button("Retry", "subtle small", "undo", () => { body.remove(); details.open = false; }));
      }
    });
    return details;
  }
  function renderRun() {
    const run = currentRun();
    if (!run) return;
    const sig = JSON.stringify([run, data.profile, getState()?.pinned]);
    if (sig === reportSignature) return;
    reportSignature = sig;
    const root = $("compare-results");
    const panel = node("section", "panel compare-report-head");
    const running = run.status === "running", demo = run.suite === "demo";
    const topline = node("div", "compare-family-head");
    topline.append(node("div", "field-caption", (suiteNames[run.suite] || run.suite).toUpperCase()), tag(run.status, run.status === "complete" ? "completed" : ""));
    panel.append(topline, node("h2", "", running ? "Comparison in progress" : demo ? "Sample scorecard" : "Comparison scorecard"));
    panel.append(node("p", "", running ? "The gateway is collecting paired answers and timing each model." : demo ? "Illustration only. Simulated runs cannot qualify a route." : run.reason || "Inspect the evidence for each workload before changing routing."));
    const totals = [["Calls completed", number(run.done) + " / " + number(run.calls)], ["Estimated spend", exactUSD(run.total_usd)], ["Spend cap", exactUSD(run.cap_usd)]];
    if (run.held_usd > 0) totals.push(["Reserved spend", exactUSD(run.held_usd)]);
    panel.append(facts(totals));
    if (run.detail && !(demo && run.status === "complete")) panel.append(node("p", "", run.detail));
    root.replaceChildren(panel);
    if (running) {
      const meter = node("progress", "compare-progress");
      meter.max = run.calls || 1; meter.value = run.done || 0; meter.setAttribute("aria-label", "Completed calls");
      panel.append(meter, actionButton("compare-cancel", "Cancel comparison", "danger-outline small", "stop", () => runAction(async valid => {
        await api("tests/cancel", { id: run.id });
        if (valid()) await poll();
      })));
      return;
    }
    if (run.eligible && run.suite === "holdout" && run.status === "complete") {
      const pinned = getState()?.pinned === run.models?.[0]?.id;
      const mode = data.profile?.run_id === run.id ? data.profile.mode : null;
      if (!pinned) panel.append(node("p", "", "Pin the tested reference in Models before enabling workload routing."));
      else if (!data.profile) panel.append(button("Enable shadow forecast", "subtle", "eye", () => runAction(valid => changeProfile(run.id, "shadow", valid))));
      else if (!mode) panel.append(node("p", "", "Return the active profile to the pin before enabling another shadow forecast."));
      else if (mode === "shadow" && !(data.profile.shadow_count >= 1)) panel.append(node("p", "", "Complete one matching invoice job under shadow routing to unlock the 1% pilot. See Routing guardrails for the request format."));
      else if (mode === "shadow") panel.append(button("Start 1% pilot", "subtle", "play", () => openConfirm("Start a 1% invoice pilot?", ["The challenger answers new qualifying invoice jobs assigned to its 1% hash cohort. Existing sessions retain their binding. Return to pin stops the pilot for new jobs."], "Start 1% pilot", async () => {
        const session = epoch;
        await changeProfile(run.id, "pilot", () => session === epoch);
      })));
    }
    if (run.status === "complete" && run.suite !== "holdout" && !(run.suite === "study" && run.groups === 1)) {
      panel.append(actionButton("compare-open-lab", "Explore in Routing Lab", "subtle", "lab", () => openLab(run.id)));
    } else if (run.status === "complete" && run.suite === "study" && run.groups === 1) {
      panel.append(node("p", "", "Routing Lab requires at least two distinct groups. This report is available as a comparison scorecard."));
    }
    const scores = run.scores || [];
    if (scores.length) {
      const header = node("header", "compare-evidence-heading");
      header.append(node("h2", "", "Workload evidence"), node("p", "", "Rates share a 0–100% scale. Cost bars compare models within each workload."));
      root.append(header);
      const families = new Set(scores.map(s => s.family));
      const ordered = [...families].sort((a, b) => Number(b === "invoice") - Number(a === "invoice"));
      for (const family of ordered) root.append(familyReport(run, family, scores.filter(s => s.family === family)));
      const interpretation = disclosure("Interpreting these estimates");
      interpretation.append(node("p", "", "Cost per success includes input and output token charges only. Savings and break-even use this run’s task mix. Your workload, local compute and other costs can change the outcome."));
      if (run.suite !== "holdout") interpretation.append(node("p", "", "Development cases share templates and task families. Their clustered results are indicative. Qualification requires a fresh independent invoice holdout."));
      interpretation.append(amortization(run, scores));
      root.append(interpretation);
    } else root.append(node("p", "compare-inset", "No graded workload evidence is available for this run."));
    root.append(taskDetails(run));
  }
  function renderData() {
    if (!data) return;
    if (view === "initial") {
      const runs = data.runs || [];
      try { selected = sessionStorage.getItem(reportKey); } catch { /* Optional. */ }
      const initial = runs.find(r => r.status === "running") || runs.find(r => r.id === selected) || runs[0];
      remember(initial?.id);
      setView(initial ? "report" : "welcome");
    }
    if (view === "report" && !currentRun()) { remember(null); setView("welcome"); }
    renderProfile();
    renderHistory();
    if (view === "report") renderRun();
    if (view === "form") renderReadiness();
    updateButtons();
  }
  async function poll() {
    if (!visible) return;
    clearTimeout(timer);
    const seq = ++pollSequence;
    try {
      const next = await api("tests");
      if (!visible || seq !== pollSequence) return;
      data = next;
      if ($("compare-error").dataset.poll) {
        delete $("compare-error").dataset.poll;
        showError();
      }
      renderData();
    } catch (err) {
      if (!visible || seq !== pollSequence) return;
      showError("Could not refresh comparisons. " + err.message);
      $("compare-error").dataset.poll = "true";
    } finally {
      if (visible && seq === pollSequence) timer = setTimeout(poll, data?.runs?.some(r => r.status === "running") ? 700 : 3500);
    }
  }
  function setVisible(on) {
    visible = on;
    clearTimeout(timer);
    if (on) {
      if (!data) {
        setView("initial");
        updateButtons();
        $("compare-profile").textContent = "Loading routing status…";
      }
      if (view === "form") selectModels($("compare-reference").value, checkedIds());
      poll();
    } else pollSequence++;
  }
  function reset() {
    setVisible(false);
    epoch++; editing++; busy = false;
    data = quote = null;
    reportSignature = profileSignature = historySignature = readinessSignature = null;
    remember(null);
    form.reset();
    for (const id of ["review","results","profile","history","readiness","challengers","reference"]) $("compare-" + id).replaceChildren();
    showError();
    setView("initial");
  }
  $("compare-new").onclick = () => {
    remember(null); quote = null; editing++;
    $("compare-review").replaceChildren();
    form.reset();
    showError(); setView("welcome"); renderHistory(); updateButtons();
    $("compare-demo").focus();
  };
  $("compare-history").onchange = e => {
    if (!e.target.value) return;
    editing++; quote = null; $("compare-review").replaceChildren(); form.reset();
    selectReport(e.target.value);
  };
  $("compare-demo").onclick = () => runAction(async valid => {
    const q = await api("tests/preview", { suite: "demo" });
    if (valid()) await startRun(q, valid);
  });
  $("compare-real").onclick = editForm;
  $("compare-reference").onchange = () => selectModels($("compare-reference").value, checkedIds());
  form.oninput = () => { editing++; showError(); updateButtons(); };
  form.onsubmit = preview;
  return { reset, setVisible };
}

