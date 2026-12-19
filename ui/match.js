const policyOptions = [
  ["rules", "Workload rules"], ["reference", "Reference"], ["fixed", "Cheapest fixed"],
  ["learned", "Learned selection"], ["shuffle", "Matched shuffle"]
];
const workloads = { invoice: "Invoices", code: "Code", challenge: "Challenges", question: "Questions" };
const outcomes = [
  ["both", "Both succeeded"], ["candidate_only", "Candidate only"],
  ["baseline_only", "Baseline only"], ["neither", "Neither succeeded"]
];
const unknown = value => !Number.isFinite(value);
const percent = value => unknown(value) ? "Unknown" : (100 * value).toFixed(1) + "%";
const signed = (value, unit) => unknown(value) ? "Unknown" : (value > 0 ? "+" : value < 0 ? "−" : "") + (100 * Math.abs(value)).toFixed(1) + unit;
const usd = value => unknown(value) ? "Unknown" : "$" + (value === 0 ? "0.00" : value < .01 ? value.toPrecision(3) : value.toLocaleString("en-US", {minimumFractionDigits:2, maximumFractionDigits:4}));
const rate = (count, total) => total ? count / total : null;
const difference = (a, b, total) => total ? (a - b) / total : null;
const maxFileBytes = 1024 * 1024;

export function createMatch({ $, node, api, number, duration, context, acquire, release }) {
  const form = $("match-form"), candidate = $("match-candidate"), baseline = $("match-baseline");
  const fileInput = $("match-file"), budgetInput = $("match-budget"), results = $("match-results");
  let active = false, revision = 0, report = null, fileJSON = "", fileReading = false, fileRevision = 0;
  let page = 0, operation = null;
  const pageSize = 20;

  const stage = message => { $("match-status").textContent = message; };
  const error = (message = "") => {
    $("match-error").textContent = message;
    $("match-error").hidden = !message;
  };
  function clearReport() {
    report = null;
    results.hidden = true;
    $("match-export").disabled = true;
    for (const id of ["match-finding","match-outcomes","match-metrics","match-coverage","match-budget-content","match-families","match-task-rows","match-method"]) $(id).replaceChildren();
    for (const id of ["match-kind","match-report-meta","match-budget-caption","match-page-info"]) $(id).textContent = "";
  }
  function clearImport() {
    fileRevision++;
    fileJSON = "";
    fileReading = false;
    fileInput.value = "";
    $("match-file-status").textContent = "No file selected.";
    $("match-clear-import").hidden = true;
    if (baseline.value === "import") baseline.value = candidate.value === "reference" ? "rules" : "reference";
  }
  function invalidate(dropImport = false) {
    revision++;
    operation?.abort();
    clearReport();
    error();
    if (dropImport) clearImport();
    update();
  }
  function fillOptions(source, scenario) {
    const choices = [...policyOptions];
    for (const model of (source?.models || []).slice(1)) {
      if (!scenario?.omit?.includes(model.id)) choices.push(["model:" + model.id, "Direct · " + model.label]);
    }
    function fill(select, options, fallback) {
      const old = select.value;
      select.replaceChildren(...options.map(([value, label]) => {
        const option = node("option", "", label);
        option.value = value;
        return option;
      }));
      select.value = options.some(([value]) => value === old) ? old : fallback;
    }
    fill(candidate, choices, "rules");
    fill(baseline, [...choices, ["import", "Imported router"]], "reference");
    if (candidate.value === baseline.value) baseline.value = candidate.value === "reference" ? "rules" : "reference";
  }
  function update() {
    const { busy, ready, source } = context();
    const enabled = active && ready && !busy;
    candidate.disabled = baseline.disabled = budgetInput.disabled = !enabled;
    // Keep opposite choices unavailable and allow recovery from any former selection.
    for (const opt of candidate.options) opt.disabled = opt.value === baseline.value;
    for (const opt of baseline.options) opt.disabled = opt.value === candidate.value;
    $("match-template").disabled = $("match-file-open").disabled = fileInput.disabled = !enabled || fileReading;
    $("match-run").disabled = !enabled || fileReading || (baseline.value === "import" && !fileJSON);
    $("match-clear-import").hidden = !fileJSON && !fileReading && baseline.value !== "import";
    const simulated = source && (source.illustrative || ["sample","demo"].includes(source.suite));
    const kind = $("match-scenario-kind");
    kind.hidden = !source;
    kind.className = "tag " + (simulated ? "simulated" : "local");
    kind.textContent = simulated ? "Simulated evidence" : "Saved development";
    if (!ready) stage("Apply the scenario above to unlock comparisons.");
    else if (busy) stage(operation ? "Processing offline benchmark…" : "Waiting for the active replay…");
    else if (fileReading) stage("Reading worksheet…");
    else if (baseline.value === "import" && !fileJSON) stage("Choose a completed worksheet or use a built-in baseline.");
    else if (report) stage("Comparison complete · " + number(report.overall.tasks) + " paired tasks");
    else stage("Ready to compare on the applied scenario.");
  }
  function download(value, name) {
    const url = URL.createObjectURL(new Blob([JSON.stringify(value, null, 2)], {type:"application/json"}));
    const link = node("a");
    link.href = url;
    link.download = name;
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  function apiMessage(err, worksheet) {
    if (err.status === 429) return "The Lab is busy. Try again shortly.";
    if (err.status === 409) return "The evidence or scenario changed. Apply the current scenario and download a new worksheet.";
    if (err.status === 404) return "This comparison evidence is no longer available. Choose another source.";
    if (err.status === 400 && !worksheet && baseline.value === "import") {
      return err.code === "invalid_replay" ? err.message : "The completed worksheet could not be validated. Check its scenario, required fields, allowed values and measured overhead, then choose it again.";
    }
    return worksheet ? "The worksheet could not be created. Check the scenario and try again." : "The comparison could not be completed. Check the selections and try again.";
  }
  async function request(path, body, onSuccess) {
    const token = revision, controller = acquire();
    if (!controller) return;
    operation = controller;
    error();
    update();
    try {
      const result = await api(path, body, {signal:controller.signal});
      if (active && revision === token && !controller.signal.aborted) onSuccess(result);
    } catch (err) {
      if (active && revision === token && !controller.signal.aborted) error(apiMessage(err, path === "lab/template"));
    } finally {
      if (operation === controller) operation = null;
      release(controller);
    }
  }
  async function run() {
    if ($("match-run").disabled || !form.reportValidity()) return;
    const { scenario } = context();
    if (!scenario || candidate.value === baseline.value) return;
    const budget = budgetInput.value === "" ? null : budgetInput.valueAsNumber;
    const body = {scenario, candidate:candidate.value, baseline:baseline.value, budget_usd:budget};
    if (baseline.value === "import") body.file_json = fileJSON;
    invalidate();
    await request("lab/match", body, value => {
      report = value;
      page = 0;
      $("match-filter").value = "all";
      render();
    });
  }
  async function template() {
    if ($("match-template").disabled) return;
    await request("lab/template", context().scenario, value => download(value, "llmr-match-worksheet.json"));
  }
  async function readFile() {
    const file = fileInput.files?.[0];
    if (!file) return;
    clearImport();
    invalidate();
    baseline.value = "import";
    $("match-import").open = true;
    if (file.size > maxFileBytes || !file.size) {
      error("Choose a non-empty JSON file of up to 1 MiB.");
      update();
      return;
    }
    fileReading = true;
    const token = ++fileRevision;
    update();
    try {
      const raw = new TextDecoder("utf-8", {fatal:true}).decode(await file.arrayBuffer()).replace(/^\uFEFF/, "");
      if (!active || token !== fileRevision) return;
      fileJSON = raw;
      $("match-file-status").textContent = "Worksheet selected. Validation happens when you compare.";
    } catch {
      if (active && token === fileRevision) error("The worksheet must be readable UTF-8 JSON.");
    } finally {
      if (token === fileRevision) { fileReading = false; update(); }
    }
  }

  function summaryCount(count, total) { return number(count) + " / " + number(total); }
  function range(low, high, unit) {
    return unknown(low) || unknown(high) ? "Unavailable" : signed(low, unit) + " to " + signed(high, unit);
  }
  function successSide(side, total) { return percent(rate(side.successful, total)); }
  function metricTable(metrics, full = true) {
    const {candidate:a, baseline:b, tasks:n} = metrics;
    const table = node("table", "match-table match-metric-table");
    const thead = node("thead"), header = node("tr");
    for (const [label, role] of [["Measure", ""],["Candidate", "candidate"],["Baseline", "baseline"]]) {
      const th = node("th", role, label);
      th.scope = "col";
      header.append(th);
    }
    thead.append(header);
    const tbody = node("tbody");
    function row(label, av, bv, detail, aNote, bNote, primary = false) {
      const tr = node("tr", primary ? "match-metric-primary" : "");
      const th = node("th", "", label);
      th.scope = "row";
      if (detail) th.append(node("small", "match-difference", detail));
      const ac = node("td", "candidate"), bc = node("td", "baseline");
      ac.append(node("strong", "", av));
      bc.append(node("strong", "", bv));
      if (aNote) ac.append(node("small", "", aNote));
      if (bNote) bc.append(node("small", "", bNote));
      tr.append(th,ac,bc);
      tbody.append(tr);
    }
    row("Correct and on time", successSide(a,n), successSide(b,n), signed(difference(a.successful,b.successful,n), " pp"), summaryCount(a.successful,n), summaryCount(b.successful,n), true);
    row("Cost per success", usd(a.per_success_usd), usd(b.per_success_usd), unknown(metrics.savings) ? "Savings unknown" : signed(metrics.savings, "%") + " savings", "", "", true);
    row("Accuracy", percent(rate(a.correct,n)), percent(rate(b.correct,n)), signed(n ? metrics.accuracy_delta : null, " pp"), summaryCount(a.correct,n), summaryCount(b.correct,n));
    row("Within deadlines", percent(rate(a.on_time,n)), percent(rate(b.on_time,n)), signed(difference(a.on_time,b.on_time,n), " pp"));
    row("Total estimated cost", usd(a.total_usd), usd(b.total_usd));
    if (full) {
      row("P95 first output", duration(a.p95_first_ms), duration(b.p95_first_ms));
      row("P95 completion", duration(a.p95_total_ms), duration(b.p95_total_ms));
      row("Model calls", number(a.model_calls), number(b.model_calls));
      row("Extra classifier calls", number(a.extra_calls), number(b.extra_calls));
      row("Decision overhead in total", usd(a.decision_usd), usd(b.decision_usd), "Cost / summed time", duration(a.decision_ms), duration(b.decision_ms));
    }
    table.append(thead,tbody);
    return table;
  }
  function renderRanges(metrics) {
    const el = node("div", "match-ranges");
    for (const [label, value] of [["Accuracy difference · grouped 95% range", range(metrics.accuracy_low,metrics.accuracy_high," pp")],["Cost savings · grouped 95% range",range(metrics.savings_low,metrics.savings_high,"%")]]) {
      const item = node("div");
      item.append(node("span", "", label), node("strong", "", value));
      el.append(item);
    }
    return el;
  }
  function inspect(value) {
    $("match-filter").value = value;
    page = 0;
    renderRows();
    $("match-tasks-title").focus();
  }
  function renderOutcomes() {
    const host = $("match-outcomes"), m = report.overall;
    const title = node("div", "match-outcome-head");
    title.append(node("h3", "", "On the same tasks"), node("span", "", number(m.tasks) + " paired · correct and on time"));
    const bar = node("div", "match-outcome-bar");
    bar.setAttribute("aria-hidden", "true");
    const legend = node("div", "match-outcome-legend");
    for (const [key,label] of outcomes) {
      const count = m[key] || 0;
      if (count) {
        const segment = node("div", "match-segment " + key);
        segment.style.flexGrow = String(count);
        if (count / m.tasks >= .09) segment.textContent = number(count);
        bar.append(segment);
      }
      const button = node("button", "match-outcome-option " + key);
      button.type = "button";
      button.setAttribute("aria-label", label + ", " + number(count) + " tasks. Inspect tasks.");
      const descriptor = node("span", "match-outcome-label");
      descriptor.append(node("span", "match-swatch " + key),node("span", "", label));
      button.append(descriptor,node("strong", "", number(count)),node("small", "", percent(rate(count,m.tasks))));
      button.addEventListener("click", () => inspect(key));
      legend.append(button);
    }
    host.replaceChildren(title,bar,legend);
  }
  function renderBudget() {
    const panel = $("match-budget-results"), host = $("match-budget-content");
    panel.hidden = report.budget_usd == null;
    if (panel.hidden) return;
    $("match-budget-caption").textContent = usd(report.budget_usd) + " per strategy · same shuffled task order";
    if (!report.budget) {
      host.replaceChildren(node("p", "match-note", "Spending replay is unavailable because prices are missing."));
      return;
    }
    const grid = node("div", "match-budget-grid");
    for (const role of ["candidate", "baseline"]) {
      const side = report.budget[role], card = node("div", "match-budget-side " + role);
      card.append(node("h3", "", role === "candidate" ? "Candidate" : "Baseline"),node("strong", "", number(side.successful)),node("span", "", " successful tasks"));
      const meter = node("div", "match-budget-meter"), fill = node("div");
      meter.setAttribute("aria-hidden", "true");
      fill.style.width = 100 * (report.budget.limit_usd ? Math.min(1, side.spent_usd / report.budget.limit_usd) : 0) + "%";
      meter.append(fill);
      card.append(meter,node("p", "", number(side.attempted) + " attempted · " + usd(side.spent_usd) + " spent"));
      grid.append(card);
    }
    host.replaceChildren(grid,node("p", "match-note", "Replay stops when the next task is unaffordable. Unattempted tasks count as failures. The cap applies only to this section."));
  }
  function renderFamilies() {
    const host = $("match-families");
    host.replaceChildren();
    for (const m of report.families || []) {
      const details = node("details", "match-family");
      const summary = node("summary"), title = node("span", "match-family-title"), figures = node("span", "match-family-figures");
      title.append(node("strong", "", workloads[m.family] || m.family),node("small", "", number(m.tasks) + " paired tasks · " + number(m.groups) + " groups"));
      for (const role of ["candidate", "baseline"]) {
        const label = role === "candidate" ? "Candidate" : "Baseline";
        const figure = node("span", role, label + " " + successSide(m[role],m.tasks));
        figures.append(figure);
      }
      summary.append(title,figures);
      details.append(summary,metricTable(m,false),renderRanges(m));
      host.append(details);
    }
    if (!host.childElementCount) host.append(node("p", "match-note", "No supported workloads in this comparison."));
  }
  function renderRows() {
    if (!report) return;
    const filter = $("match-filter").value;
    const rows = (report.rows || []).filter(row => {
      const a = row.candidate, b = row.baseline;
      if (filter === "changed") return a.model !== b.model;
      const outcome = a.success ? (b.success ? "both" : "candidate_only") : (b.success ? "baseline_only" : "neither");
      return filter === "all" || filter === outcome;
    });
    page = Math.max(0, Math.min(page, Math.ceil(rows.length / pageSize) - 1));
    const start = page * pageSize, body = $("match-task-rows");
    body.replaceChildren();
    function reasonDetails(reason, label = "Routing reason") {
      const details = node("details", "match-reason");
      details.append(node("summary", "", label), node("p", "", reason));
      return details;
    }
    function armCell(arm, role, sharedReason) {
      const cell = node("td", "match-arm " + role);
      const model = report.source.models?.find(m => m.id === arm.model)?.label || arm.model || "No model call";
      cell.append(node("span", "match-arm-label", role === "candidate" ? "Candidate" : "Baseline"),node("strong", "", model));
      const outcome = arm.success ? "Success" : !arm.model ? "Router failed" : !arm.correct ? "Incorrect" : "Late";
      cell.append(node("span", "lab-result " + (arm.success ? "passed" : "failed"), outcome));
      cell.append(node("small", "", usd(arm.cost_usd) + " · " + (arm.first_ms > 0 ? duration(arm.first_ms) : "No first output") + " / " + duration(arm.total_ms)));
      if (arm.decision_ms || arm.decision_usd || arm.extra_calls) cell.append(node("small", "", "Decision " + duration(arm.decision_ms) + " · " + usd(arm.decision_usd) + " · " + number(arm.extra_calls) + " extra calls"));
      if (arm.reason && !sharedReason) cell.append(reasonDetails(arm.reason));
      return cell;
    }
    for (const pair of rows.slice(start,start+pageSize)) {
      const row = node("tr"), th = node("th");
      th.scope = "row";
      th.append(node("strong", "", pair.task),node("small", "", workloads[pair.family] || pair.family));
      if (pair.candidate.model !== pair.baseline.model) th.append(node("span", "match-route-change", "Changed route"));
      const sharedReason = pair.candidate.reason && pair.candidate.reason === pair.baseline.reason;
      if (sharedReason) th.append(reasonDetails(pair.candidate.reason, "Shared routing reason"));
      row.append(th,armCell(pair.candidate,"candidate",sharedReason),armCell(pair.baseline,"baseline",sharedReason));
      body.append(row);
    }
    if (!rows.length) {
      const row = node("tr"), td = node("td", "lab-empty", "No paired tasks match this filter.");
      td.colSpan = 3;
      row.append(td);
      body.append(row);
    }
    $("match-page-info").textContent = rows.length ? number(start+1) + "–" + number(Math.min(start+pageSize,rows.length)) + " of " + number(rows.length) : "0 matching tasks";
    $("match-prev").disabled = page === 0;
    $("match-next").disabled = start+pageSize >= rows.length;
  }
  function render() {
    const m = report.overall, s = report.source;
    const simulated = s.illustrative || ["sample","demo"].includes(s.suite);
    $("match-kind").className = "tag " + (simulated ? "simulated" : "local");
    $("match-kind").textContent = simulated ? "Simulated evidence" : "Saved development";
    $("match-report-meta").textContent = number(m.tasks) + " paired of " + number(report.assigned) + " assigned tasks · " + number(m.groups) + " groups · Development only";
    $("match-finding").replaceChildren(node("p", "", report.finding || "Inspect paired accuracy, deadlines and estimated cost before further qualification."));
    renderOutcomes();
    const names = node("div", "match-paired-names");
    for (const [role,label] of [["candidate",report.candidate_label],["baseline",report.baseline_label]]) {
      const item = node("div", role);
      item.append(node("span", "", role === "candidate" ? "Candidate" : "Baseline"),node("strong", "", label));
      names.append(item);
    }
    $("match-metrics").replaceChildren(names,metricTable(m),renderRanges(m));
    const coverage = $("match-coverage"), unsupported = report.unsupported || [];
    coverage.replaceChildren(node("h3", "", "Evidence and coverage"),node("p", "", number(m.tasks) + " supported of " + number(report.assigned) + " assigned · " + number(unsupported.length) + " unsupported · " + number(report.failed) + " router failures · " + number(m.changed) + " changed routes"));
    if (unsupported.length) {
      const details = node("details");
      details.append(node("summary", "", "View unsupported task IDs"),node("p", "match-unsupported", unsupported.join(", ")));
      coverage.append(details);
    }
    coverage.append(node("p", "", "Unsupported tasks are excluded from both strategies. Router failures remain in the paired denominator, with measured overhead."));
    if (report.shuffle) {
      const shuffle = node("div", "match-shuffle");
      shuffle.append(node("h3", "", "Matched shuffle control"),node("strong", "", percent(rate(report.shuffle.successful,m.tasks)) + " success · " + usd(report.shuffle.per_success_usd) + " per success"),node("p", "", "The baseline model shares are held constant within workload and fold, with their decision overhead retained. This tests whether the routing choices add task-specific value."));
      coverage.append(shuffle);
    } else coverage.append(node("p", "", "Matched shuffle control unavailable for this sample."));
    renderBudget();
    renderFamilies();
    renderRows();
    $("match-method").replaceChildren(node("p", "", "Success requires a correct answer within both deadlines. Every task has a paired decision from each strategy. Signed differences are candidate minus baseline in percentage points (pp). Positive cost savings mean lower candidate cost per success."),node("p", "", "Grouped 95% ranges describe the spread across 1,000 resamples of the saved groups. A range is unavailable without sufficient groups or known costs. Unknown costs or zero successes can make cost per success unavailable."),node("p", "", "Decision fees, delays and extra calls are included in the route's estimated totals. Direct reference choices have no routing decision overhead. Imported overhead comes from the worksheet. Costs also reflect the applied scenario assumptions."),node("p", "", "Development evidence is exploratory. Simulated samples illustrate the method. Use fresh independent qualification evidence before making any traffic changes."));
    results.hidden = false;
    $("match-export").disabled = false;
    update();
  }

  candidate.addEventListener("change", () => invalidate());
  baseline.addEventListener("change", () => {
    if (baseline.value === "import") $("match-import").open = true;
    else clearImport();
    invalidate();
  });
  budgetInput.addEventListener("input", () => invalidate());
  form.addEventListener("submit", event => { event.preventDefault(); run(); });
  $("match-template").addEventListener("click", template);
  $("match-file-open").addEventListener("click", () => fileInput.click());
  fileInput.addEventListener("change", readFile);
  $("match-clear-import").addEventListener("click", () => { clearImport(); invalidate(); baseline.focus(); });
  $("match-export").addEventListener("click", () => { if (active && report) download(report, "llmr-routing-match.json"); });
  $("match-filter").addEventListener("change", () => { page = 0; renderRows(); });
  $("match-prev").addEventListener("click", () => { page--; renderRows(); });
  $("match-next").addEventListener("click", () => { page++; renderRows(); });
  fillOptions();
  return {
    update,
    invalidate() { invalidate(true); },
    setScenario(source, scenario) { fillOptions(source,scenario); update(); },
    setActive(on, automatic = false) {
      active = on;
      if (!on) invalidate(true);
      update();
      if (on && automatic) run();
    },
    reset() {
      active = false;
      invalidate(true);
      candidate.value = "rules";
      baseline.value = "reference";
      budgetInput.value = "";
      $("match-import").open = false;
      fillOptions();
      update();
    }
  };
}
