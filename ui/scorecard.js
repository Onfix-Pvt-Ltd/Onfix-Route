const fields = {router: 1024 * 1024, whole: 512 * 1024, study: 1024 * 1024};
const suites = {sample: "Built-in sample", demo: "Simulated comparison", screen: "Screen", pilot: "Development pilot", study: "Private development", holdout: "Private holdout"};
const candidates = {rules: "Workload rules", learned: "Learned selection"};
const statuses = {observed: ["Observed", "✓"], missed: ["Missed", "!"], inconclusive: ["Inconclusive", "≈"], missing: ["Missing", "–"], blocked: ["Blocked", "×"]};
const families = {all: "All workloads", invoice: "Invoices", code: "Code", challenge: "Challenges", question: "Questions"};
const finite = Number.isFinite;
const fixed = (value, digits = 2) => finite(value) ? value.toLocaleString("en-US", {maximumFractionDigits:digits}) : "Unknown";
const time = value => finite(value) ? fixed(value, 3) + " ms" : "Unknown";
const cost = value => finite(value) ? "$" + (value > 0 && value < .01 ? value.toPrecision(3) : value.toLocaleString("en-US", {minimumFractionDigits:2, maximumFractionDigits:4})) : "Unknown";
const percent = value => finite(value) ? fixed(value * 100, 1) + "%" : "Unknown";
const points = value => finite(value) ? fixed(value * 100, 2) + " pp" : "Unknown";
const signed = (value, formatter) => finite(value) ? (value > 0 ? "+" : "") + formatter(value) : "Unknown";
const interval = (low, high, formatter = percent) => finite(low) && finite(high) ? formatter(low) + " to " + formatter(high) : "Unknown";
const items = value => Array.isArray(value) ? value : [];
const text = (value, fallback = "Unavailable") => typeof value === "string" && value.trim() ? value : fallback;

export function createScorecard({ $, node, api, number, asDate }) {
  const form = $("scorecard-form"), source = $("scorecard-source"), candidate = $("scorecard-candidate");
  const budget = $("scorecard-budget"), preset = $("scorecard-preset");
  const resultRoot = $("scorecard-results"), exportButton = $("scorecard-export"), runButton = $("scorecard-run");
  const measureButton = $("scorecard-measure"), empty = $("scorecard-empty");
  let active = false, operation = null, sourceLoad = null, loaded = false, automatic = true;
  let available = [], report = null, retry = null;
  const attachments = new Map();
  const incidents = () => [...$("scorecard-incidents").querySelectorAll("input:checked")].map(el => el.value);
  const stage = message => { $("scorecard-status").textContent = message; };
  const count = value => finite(value) ? number(value) : "Unknown";
  const error = (message = "", action = null) => {
    $("scorecard-error-text").textContent = message;
    $("scorecard-error").hidden = !message;
    $("scorecard-retry").hidden = !action;
    retry = action;
  };
  const selectedSource = () => available.find(item => item.id === source.value);
  function sourceNote() {
    const s = selectedSource();
    const label = s ? (s.illustrative || s.id === "sample" || s.suite === "demo" ? "Simulated" : "Development") + " · " + count(s.tasks) + " tasks. " : "";
    $("scorecard-source-note").textContent = label + "Uses source defaults.";
  }
  function sync() {
    const filePending = [...attachments.values()].some(file => file.pending || file.invalid);
    const disabled = !active || Boolean(operation) || Boolean(sourceLoad) || !source.value || Boolean(source.selectedOptions[0]?.disabled) || filePending || !budget.validity.valid;
    runButton.disabled = disabled;
    measureButton.disabled = disabled;
    exportButton.disabled = !active || Boolean(operation) || Boolean(sourceLoad) || !report;
    $("scorecard-jump-results").hidden = !active || !report;
    $("scorecard-jump-latency").hidden = !active || !report?.latency;
    resultRoot.hidden = !report;
    empty.hidden = Boolean(report) || Boolean(operation);
    form.setAttribute("aria-busy", String(Boolean(operation)));
    runButton.firstChild.textContent = operation?.kind === "replay" ? "Updating… " : "Update scorecard ";
    measureButton.lastChild.textContent = operation?.kind === "measure" ? " Measuring…" : " Measure latency";
    const fileCount = [...attachments.values()].filter(file => file.text !== undefined).length;
    const incidentCount = incidents().length;
    $("scorecard-evidence-count").textContent = fileCount || incidentCount ? fileCount + " attached · " + incidentCount + " incidents" : "3 report types · 5 incident flags";
  }
  function cancelOperation() {
    if (!operation) return;
    operation.controller.abort();
    operation = null;
  }
  function clearReport() {
    report = null;
    for (const id of ["scorecard-checks", "scorecard-counts", "scorecard-comparisons", "scorecard-latency"]) $(id).replaceChildren();
  }
  function invalidate(message = "Settings changed. Update the scorecard to apply them.") {
    automatic = false;
    cancelOperation();
    clearReport();
    error();
    stage(message);
    sync();
  }
  function option(value, label, disabled = false) {
    const el = node("option", "", label);
    el.value = value;
    el.disabled = disabled;
    return el;
  }
  async function refreshSources() {
    if (!active || sourceLoad) return;
    const controller = new AbortController();
    sourceLoad = controller;
    error();
    source.disabled = true;
    stage("Loading evidence sources…");
    sync();
    try {
      const response = await api("lab", undefined, {signal:controller.signal});
      if (!active || sourceLoad !== controller) return;
      available = items(response.sources);
      const previous = source.value;
      const options = available.map(s => {
        const label = suites[s.suite] || s.suite || s.id;
        const date = s.created_at ? " · " + asDate(s.created_at) : "";
        return option(s.id, label + date + (s.id === "sample" ? "" : " · " + count(s.tasks) + " tasks") + (s.blocked ? " · Unavailable (" + s.blocked + ")" : ""), Boolean(s.blocked));
      });
      source.replaceChildren(...options);
      source.value = [...source.options].find(o => o.value === previous && !o.disabled)?.value
        || [...source.options].find(o => o.value === "sample" && !o.disabled)?.value
        || [...source.options].find(o => !o.disabled)?.value || "";
      if (!source.value && !options.length) source.append(option("", "No eligible evidence sources", true));
      sourceNote();
      loaded = true;
      if (previous && source.value !== previous) {
        invalidate(source.value ? "The previous evidence source is no longer available. Select a source and update the scorecard." : "The previous source is unavailable. No eligible evidence sources.");
      } else if (report) {
        stage("Scorecard ready · " + number(report.checks.length) + " checks.");
      } else {
        stage(source.value ? "Ready to update the scorecard." : "No eligible evidence sources.");
      }
    } catch (err) {
      if (!active || sourceLoad !== controller) return;
      error("Could not load saved evidence sources. " + err.message, refreshSources);
      stage(loaded ? "Showing the previously loaded sources. Retry to refresh them." : "You can still try the built-in sample or retry loading sources.");
    } finally {
      if (sourceLoad === controller) {
        sourceLoad = null;
        source.disabled = false;
        sync();
        if (loaded && automatic && !runButton.disabled) {
          automatic = false;
          run("replay");
        }
      }
    }
  }
  async function readFile(key) {
    const input = $("scorecard-" + key + "-file"), status = $("scorecard-" + key + "-file-status");
    const file = input.files?.[0];
    if (!file) return;
    const entry = {pending:true};
    attachments.set(key, entry);
    $("scorecard-" + key + "-remove").disabled = false;
    status.classList.remove("invalid");
    status.textContent = "Reading " + file.name + "…";
    invalidate("Reading evidence file…");
    try {
      if (!file.size || file.size > fields[key]) throw Error("Choose a nonempty JSON file no larger than " + (key === "whole" ? "512 KiB." : "1 MiB."));
      const bytes = await file.arrayBuffer();
      const content = new TextDecoder("utf-8", {fatal:true}).decode(bytes);
      if (!content.trim()) throw Error("The selected file is empty.");
      if (attachments.get(key) !== entry) return;
      entry.text = content;
      status.textContent = "Ready · " + fixed(file.size / 1024, 1) + " KiB";
    } catch (err) {
      if (attachments.get(key) !== entry) return;
      entry.invalid = true;
      status.classList.add("invalid");
      status.textContent = err instanceof TypeError ? "Choose a valid UTF-8 file." : err.message;
    } finally {
      if (attachments.get(key) === entry) {
        entry.pending = false;
        if (active) stage(entry.invalid ? "Replace or remove the invalid evidence file." : "Evidence changed. Update to apply it.");
        sync();
      }
    }
  }
  function removeFile(key, update = true) {
    attachments.delete(key);
    $("scorecard-" + key + "-file").value = "";
    $("scorecard-" + key + "-remove").disabled = true;
    const status = $("scorecard-" + key + "-file-status");
    status.textContent = "";
    status.classList.remove("invalid");
    if (update) invalidate();
  }
  function resetForm() {
    cancelOperation();
    form.reset();
    source.value = [...source.options].find(o => o.value === "sample" && !o.disabled)?.value || [...source.options].find(o => !o.disabled)?.value || "";
    sourceNote();
    $("scorecard-evidence").open = false;
    for (const key of Object.keys(fields)) removeFile(key, false);
    invalidate("Defaults restored. Update to generate a scorecard.");
  }
  async function run(kind) {
    if (!active || operation || runButton.disabled) return;
    if (!form.reportValidity()) return;
    automatic = false;
    const body = {scenario:{id:source.value}, candidate:candidate.value};
    if (budget.value !== "") body.budget_usd = budget.valueAsNumber;
    if (kind === "measure") body.preset = preset.value;
    for (const [key, file] of attachments) if (file.text !== undefined) body[key + "_json"] = file.text;
    const flags = incidents();
    if (flags.length) body.incidents = flags;
    const current = {kind, controller:new AbortController()};
    operation = current;
    error();
    clearReport();
    stage(kind === "measure" ? "Measuring both local paths and updating the scorecard…" : "Replaying saved evidence and checking the thresholds…");
    sync();
    try {
      const reply = await api("lab/scorecard", body, {signal:current.controller.signal});
      if (!active || operation !== current) return;
      if (reply?.schema !== "llmr.scorecard.v1" || !Array.isArray(reply.checks)) throw Error("The gateway returned an unrecognized scorecard report.");
      report = reply;
      render();
      stage("Scorecard ready · " + number(reply.checks.length) + " checks.");
    } catch (err) {
      if (!active || operation !== current) return;
      clearReport();
      error("Could not generate the scorecard. " + err.message, () => run(kind));
      stage("Scorecard unavailable. Retry when ready.");
    } finally {
      if (operation === current) {
        operation = null;
        sync();
      }
    }
  }

  function statusBadge(value) {
    const key = Object.hasOwn(statuses, value) ? value : "missing";
    const [label, glyph] = statuses[key];
    const badge = node("span", "sc-check-status " + key);
    const mark = node("span", "sc-status-mark", glyph);
    mark.setAttribute("aria-hidden", "true");
    badge.append(mark, node("span", "", label));
    return badge;
  }
  function renderChecks() {
    const list = $("scorecard-checks"), counts = $("scorecard-counts");
    list.replaceChildren();
    counts.replaceChildren();
    for (const key of Object.keys(statuses)) {
      const value = items(report.checks).filter(check => check.status === key).length;
      if (value) {
        const item = statusBadge(key);
        item.lastChild.textContent = number(value) + " " + statuses[key][0].toLowerCase();
        counts.append(item);
      }
    }
    for (const check of report.checks) {
      const disclosure = node("details", "sc-check");
      const summary = node("summary", "sc-check-row");
      const title = node("span", "sc-check-title");
      title.append(node("span", "sc-check-chevron"), node("strong", "", text(check.title, "Evidence check")));
      const observed = node("span", "sc-check-value");
      observed.append(node("span", "sc-mobile-label", "Observed value"), node("span", "", text(check.value, "Unknown")));
      const target = node("span", "sc-check-target");
      target.append(node("span", "sc-mobile-label", "Threshold"), node("span", "", text(check.target)));
      summary.append(title, observed, target, statusBadge(check.status));
      const detail = node("div", "sc-check-detail");
      detail.append(node("p", "", text(check.detail, "No additional detail supplied.")));
      if (check.next) {
        const next = node("div", "sc-next");
        next.append(node("strong", "", "Next action"), node("p", "", check.next));
        detail.append(next);
      }
      disclosure.append(summary, detail);
      list.append(disclosure);
    }
    if (!report.checks.length) list.append(node("p", "sc-note", "No checks were reported."));
  }
  function factsTable(rows, left = "Candidate", right = "Baseline") {
    const table = node("table", "sc-metric-table");
    const head = node("thead"), labels = node("tr"), body = node("tbody");
    for (const label of ["Measure", left, right]) {
      const th = node("th", "", label);
      th.scope = "col";
      labels.append(th);
    }
    head.append(labels);
    for (const [label, a, b] of rows) {
      const row = node("tr"), th = node("th", "", label);
      th.scope = "row";
      row.append(th, node("td", "", a), node("td", "", b));
      body.append(row);
    }
    table.append(head, body);
    return table;
  }
  function metricFacts(metrics, baseline, bound) {
    const a = metrics.candidate || {}, b = metrics.baseline || {}, tasks = count(metrics.tasks);
    const paired = node("p", "sc-paired", tasks + " tasks · " + count(metrics.groups) + " groups · Both succeeded " + count(metrics.both) + " · Candidate only " + count(metrics.candidate_only) + " · Baseline only " + count(metrics.baseline_only) + " · Neither " + count(metrics.neither));
    const rows = [
      ["Successful", count(a.successful) + " / " + tasks, count(b.successful) + " / " + tasks],
      ["Correct", count(a.correct), count(b.correct)],
      ["On time", count(a.on_time), count(b.on_time)],
      ["Cost / success", cost(a.per_success_usd), cost(b.per_success_usd)],
      ["Total cost", cost(a.total_usd), cost(b.total_usd)],
      ["P95 first output", time(a.p95_first_ms), time(b.p95_first_ms)],
      ["P95 completion", time(a.p95_total_ms), time(b.p95_total_ms)],
      ["Model calls", count(a.model_calls), count(b.model_calls)],
      ["Extra calls", count(a.extra_calls), count(b.extra_calls)],
      ["Decision time", time(a.decision_ms), time(b.decision_ms)],
      ["Decision cost", cost(a.decision_usd), cost(b.decision_usd)]
    ];
    const delta = node("p", "sc-paired", "Accuracy difference " + signed(metrics.accuracy_delta, points) + " · Replay interval " + interval(metrics.accuracy_low,metrics.accuracy_high,points) + " · Savings " + percent(metrics.savings) + " · Replay interval " + interval(metrics.savings_low,metrics.savings_high) + " · " + count(metrics.changed) + " changed routes");
    if (finite(bound)) delta.append(node("strong", "sc-adjusted-bound", "Adjusted accuracy lower bound " + signed(bound,points)));
    return [paired, factsTable(rows, "Candidate", baseline), delta];
  }
  function renderComparisons() {
    const root = $("scorecard-comparisons");
    root.replaceChildren();
    for (const comparison of items(report.comparisons)) {
      const overall = comparison.overall || {}, label = text(comparison.label, "Baseline");
      const detail = node("details", "sc-comparison");
      const summary = node("summary");
      summary.append(node("strong", "", label), node("span", "", "Savings " + percent(overall.savings) + " · Accuracy " + signed(overall.accuracy_delta, points)));
      const body = node("div", "sc-comparison-detail");
      const bound = family => items(comparison.accuracy_screen).find(item => item.family === family)?.lower;
      body.append(node("p", "sc-paired", count(comparison.unsupported) + " unsupported tasks" + (finite(comparison.failed) ? " · " + count(comparison.failed) + " routing failures" : "")), ...metricFacts(overall, label, bound("all")));
      if (comparison.budget) {
        const b = comparison.budget, a = b.candidate || {}, base = b.baseline || {};
        const rows = [["Attempted",count(a.attempted),count(base.attempted)],["Successful",count(a.successful),count(base.successful)],["Spent",cost(a.spent_usd),cost(base.spent_usd)]];
        if (finite(a.correct) || finite(base.correct)) rows.splice(1,0,["Correct",count(a.correct),count(base.correct)]);
        body.append(node("h3", "", "At the " + cost(b.limit_usd) + " trial budget"), factsTable(rows, "Candidate", label));
      }
      for (const workload of items(comparison.families)) {
        const family = node("details", "sc-family");
        family.append(node("summary", "", (families[workload.family] || text(workload.family)) + " · " + count(workload.tasks) + " tasks"), ...metricFacts(workload,label,bound(workload.family)));
        body.append(family);
      }
      detail.append(summary, body);
      root.append(detail);
    }
    if (!root.childElementCount) root.append(node("p", "sc-note", "No paired comparisons were reported."));
  }
  function renderLatency() {
    const root = $("scorecard-latency"), latency = report.latency;
    root.replaceChildren();
    $("scorecard-latency-meta").textContent = latency ? [text(latency.preset), count(latency.count) + " requests per path", count(latency.bytes) + " bytes", count(latency.rate) + " target req/s"].join(" · ") : "Local scripted measurements.";
    if (!latency) {
      root.append(node("p", "sc-note", "Latency has not been measured for this report. Choose a preset and use Measure latency above to add it."));
      return;
    }
    const direct = latency.direct || {}, gateway = latency.gateway || {};
    const note = node("div", "sc-latency-finding" + (latency.valid ? "" : " invalid"));
    note.append(node("div", "", latency.valid && finite(latency.delta_p95_ms) ? "P95 gateway overhead " + signed(latency.delta_p95_ms, time) : "Measurement incomplete or invalid"),
      node("p", "", "Direct errors " + count(direct.errors) + " / " + count(direct.sent) + " · Gateway errors " + count(gateway.errors) + " / " + count(gateway.sent)));
    root.append(note);
    const value = (path, field, percentile) => {
      const hasSamples = (finite(path.sent) && finite(path.errors) && path.sent > path.errors) || path[field]?.[percentile] > 0;
      return hasSamples && finite(path[field]?.[percentile]) && path[field][percentile] >= 0 ? path[field][percentile] : null;
    };
    const points = ["first","total"].flatMap(field => [value(direct,field,"p95"),value(gateway,field,"p95")]);
    const maximum = Math.max(0, ...points.filter(finite));
    if (maximum > 0) {
      const scale = Math.pow(10, Math.floor(Math.log10(maximum)));
      const upper = Math.ceil(maximum / scale) * scale;
      const chart = node("figure", "sc-chart");
      chart.append(node("figcaption", "", "P95 latency (ms) · shared zero-based scale"));
      for (const [field, label] of [["first", "First output"], ["total", "Completion"]]) {
        const group = node("div", "sc-bar-group");
        group.append(node("strong", "", label));
        for (const [path, pathLabel, tone] of [[direct,"Direct","direct"],[gateway,"Via LLMR","gateway"]]) {
          const metric = value(path,field,"p95"), line = node("div", "sc-bar-line");
          const track = node("div", "sc-bar-track"), bar = node("span", "sc-bar " + tone);
          if (finite(metric)) {
            bar.style.width = (metric / upper * 100) + "%";
            track.append(bar);
          }
          line.append(node("span", "", pathLabel),track,node("strong", "", time(metric)));
          group.append(line);
        }
        chart.append(group);
      }
      const axis = node("div", "sc-bar-line sc-axis"), ticks = node("div", "sc-axis-ticks");
      ticks.append(node("span", "", "0"),node("span", "", fixed(upper / 2, 3)),node("span", "", fixed(upper, 3)));
      axis.append(node("span"),ticks,node("span"));
      chart.append(axis);
      root.append(chart);
    }
    const rows = [["Cold first request",time(direct.cold_ms),time(gateway.cold_ms)],["Sent",count(direct.sent),count(gateway.sent)],["Errors",count(direct.errors),count(gateway.errors)],["On time",count(direct.on_time),count(gateway.on_time)],["Attempts",count(direct.attempts),count(gateway.attempts)],["Requests / second",fixed(direct.rps),fixed(gateway.rps)]];
    for (const [field, label] of [["first","First output"],["total","Completion"],["lag","Scheduling lag"]]) {
      for (const p of ["p50","p95","p99"]) rows.push([label + " " + p.toUpperCase(), time(value(direct,field,p)), time(value(gateway,field,p))]);
    }
    rows.push(["CPU seconds",fixed(direct.cpu_seconds,3),fixed(gateway.cpu_seconds,3)],["Allocated bytes",count(direct.alloc_bytes),count(gateway.alloc_bytes)]);
    const details = node("details", "sc-latency-detail");
    details.append(node("summary", "", "All timing and resource measurements"), node("p", "sc-note", count(latency.deployments) + " deployments · " + text(latency.clock, "Clock unspecified")), factsTable(rows,"Direct","Via LLMR"));
    root.append(details);
  }
  function render() {
    const s = report.source || {};
    const simulation = s.illustrative || s.id === "sample" || s.suite === "demo";
    $("scorecard-kind").textContent = simulation ? "Simulated sample" : "Development replay";
    $("scorecard-report-meta").textContent = [text(report.candidate_label,candidates[report.candidate] || "Candidate"), count(report.assigned) + " assigned tasks"].join(" · ");
    $("scorecard-verdict").textContent = text(report.verdict, "Review the evidence");
    $("scorecard-summary").textContent = text(report.summary, "Review the checks below.");
    renderChecks();
    renderLatency();
    renderComparisons();
  }
  function exportReport() {
    if (!active || !report || exportButton.disabled) return;
    const url = URL.createObjectURL(new Blob([JSON.stringify(report, null, 2)], {type:"application/json"}));
    const link = node("a");
    link.href = url;
    link.download = "llmr-scorecard.json";
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  function jumpTo(id) {
    if (!active || !report) return;
    const heading = $(id);
    const header = heading.closest("header");
    const sidebar = document.querySelector(".sidebar");
    const stickyHeight = sidebar?.getBoundingClientRect().width > window.innerWidth / 2 ? sidebar.getBoundingClientRect().height : 0;
    heading.focus({preventScroll:true});
    window.scrollTo({top:Math.max(0, header.getBoundingClientRect().top + window.scrollY - stickyHeight - 12), behavior:"auto"});
  }

  form.addEventListener("submit", event => { event.preventDefault(); run("replay"); });
  source.addEventListener("change", () => { sourceNote(); invalidate(); });
  candidate.addEventListener("change", () => invalidate());
  budget.addEventListener("input", () => invalidate());
  preset.addEventListener("change", () => invalidate());
  $("scorecard-incidents").addEventListener("change", () => invalidate());
  for (const key of Object.keys(fields)) {
    $("scorecard-" + key + "-file").addEventListener("change", () => readFile(key));
    $("scorecard-" + key + "-remove").addEventListener("click", () => removeFile(key));
  }
  $("scorecard-reset").addEventListener("click", resetForm);
  $("scorecard-measure").addEventListener("click", () => run("measure"));
  $("scorecard-retry").addEventListener("click", () => retry?.());
  exportButton.addEventListener("click", exportReport);
  $("scorecard-jump-results").addEventListener("click", () => jumpTo("scorecard-verdict"));
  $("scorecard-jump-latency").addEventListener("click", () => jumpTo("scorecard-latency-title"));
  return {
    setActive(on) {
      if (active === on) return;
      active = on;
      if (on) {
        refreshSources();
      } else {
        if (sourceLoad) {
          sourceLoad.abort();
          sourceLoad = null;
          source.disabled = false;
        }
        if (operation) {
          cancelOperation();
          stage("Request canceled. Update the scorecard when you are ready.");
        }
        sync();
      }
    },
    reset() {
      active = false;
      if (sourceLoad) sourceLoad.abort();
      sourceLoad = null;
      loaded = false;
      available = [];
      source.disabled = false;
      source.replaceChildren(option("sample", "Built-in sample"));
      resetForm();
      automatic = true;
      stage("Choose evidence to generate a scorecard.");
    }
  };
}
