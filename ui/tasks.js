const schema = "llmr.tasks.v1";
const maxReportBytes = 512 * 1024;
const actionNames = {read: "Read file", edit: "Apply edit", finish: "Confirm result", invoice: "Extract invoice"};
const statusNames = {
  passed: "Passed", incorrect: "Incorrect", invalid: "Invalid response", duplicate: "Duplicate refused",
  interrupted: "Interrupted", failed: "Failed", deadline: "Time limit exceeded", skipped: "Skipped", usage: "Usage outside limits"
};
const checkNames = {
  "repeat-edit": ["Repeated edit", "The second edit must be refused with exactly one mutation.", 1, 3],
  "lost-confirmation": ["Lost confirmation", "After one mutation, the connection must stop without retrying the edit.", 1, 3],
  "invalid-edit": ["Unsafe edit", "The unsafe expression must be rejected before any edit is applied.", 0, 2]
};
const usageReason = "Token counts exceeded the declared limits or the endpoint returned conflicting usage.";
const stopReasons = {authorization:"Authorization was refused.", rate_limit:"The endpoint rate limit was reached.", bounds:"A run limit was reached.", usage:usageReason, canceled:"The run was canceled."};
const isNumber = Number.isFinite;
const time = value => isNumber(value) ? value.toLocaleString("en-US", {maximumFractionDigits: 1}) + " ms" : "Unknown";
const cost = value => isNumber(value) ? "$" + (value === 0 ? "0.00" : value < .01 ? value.toPrecision(3) : value.toLocaleString("en-US", {minimumFractionDigits: 2, maximumFractionDigits: 4})) : "Unknown";
const statusName = status => statusNames[status] || "Unknown status";
const isProblem = pair => !pair.candidate.success || !pair.baseline.success;

// Permit only report-shaped JSON. The server makes the authoritative validation and scoring.
function allowedObject(value, allowed) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  return Object.entries(value).every(([key, field]) => Object.hasOwn(allowed,key) && allowed[key](field));
}
const scalar = value => value === null || ["string", "number", "boolean"].includes(typeof value);
const fields = names => Object.fromEntries(names.split(" ").map(name => [name,scalar]));
const list = test => value => value === null || Array.isArray(value) && value.every(test);
const turnShape = value => allowedObject(value, fields("action first_ms total_ms input_tokens output_tokens cost_usd complete"));
const resultShape = value => allowedObject(value, {...fields("status correct on_time success edits first_ms total_ms cost_usd"), turns: list(turnShape)});
const scoreShape = value => allowedObject(value, fields("name tasks correct on_time successful calls edits total_usd per_success_usd p95_first_ms p95_total_ms"));
function isReport(value) {
  return value?.schema === schema && value.rows?.length === 24 && Array.isArray(value.rows) && allowedObject(value, {
    ...fields("schema simulated first_ms total_ms max_tokens cap_micro_usd ceiling_micro_usd finding stopped"),
    candidate:scoreShape, baseline:scoreShape,
    rows:list(pair => allowedObject(pair, {...fields("task family title"), candidate:resultShape, baseline:resultShape})),
    checks:list(check => allowedObject(check, {...fields("id passed expected"), result:resultShape}))
  });
}

export function createTasks({ $, node, api, number }) {
  let active = false, report = null, imported = false, selected = "", operation = null, revision = 0, retry = null;
  const resultRoot = $("tasks-results"), fileInput = $("tasks-file"), filter = $("tasks-filter");
  const stage = text => { $("tasks-status").textContent = text; };
  const defaultStatus = () => report ? "Report ready · 24 paired tasks" : "No paid requests or live changes. Includes 3 separate recovery checks.";

  function error(message = "", action = null) {
    $("tasks-error-text").textContent = message;
    $("tasks-error").hidden = !message;
    $("tasks-retry").hidden = !action;
    retry = action;
  }
  function syncButtons() {
    $("tasks-run").disabled = Boolean(operation);
    $("tasks-file-open").disabled = Boolean(operation);
    fileInput.disabled = Boolean(operation);
    $("tasks-export").disabled = Boolean(operation);
    $("tasks-export").hidden = !report;
    $("tasks-run").querySelector("span").textContent = operation?.kind === "run" ? "Running…" : report ? "Run again" : "Run local test";
    resultRoot.hidden = !report;
    $("tasks-intro").hidden = Boolean(report);
  }
  async function request(kind, load) {
    if (!active || operation) return;
    const token = ++revision;
    const controller = new AbortController();
    operation = {kind, controller};
    error();
    syncButtons();
    stage(kind === "run" ? "Running both local paths and recovery checks…" : "Reading and checking the report…");
    try {
      const body = await load();
      if (!active || revision !== token) return;
      const response = await api(kind === "run" ? "lab/tasks" : "lab/tasks/report", body, {signal:controller.signal});
      if (!active || revision !== token) return;
      report = response;
      imported = kind === "import";
      selected = (report.rows.find(pair => pair.family === "code" && isProblem(pair)) || report.rows.find(isProblem) || report.rows[0])?.task || "";
      filter.value = "all";
      render();
      stage(defaultStatus());
    } catch (err) {
      if (!active || revision !== token || controller.signal.aborted) return;
      error((kind === "run" ? "The local test could not finish. " : "Could not open this report. ") + err.message,
        kind === "run" ? run : () => fileInput.click());
      stage(report ? "Showing the previous report." : kind === "run" ? "Local test failed." : "Choose another report.");
    } finally {
      if (operation?.controller === controller) {
        operation = null;
        syncButtons();
      }
    }
  }
  function run() { return request("run", () => ({})); }
  function readFile() {
    const file = fileInput.files?.[0];
    fileInput.value = "";
    if (!file) return;
    return request("import", async () => {
      if (!file.size || file.size > maxReportBytes) throw Error("Choose a nonempty JSON report no larger than 512 KiB.");
      let value;
      try { value = JSON.parse(await file.text()); }
      catch { throw Error("The file is not valid JSON."); }
      if (!isReport(value)) throw Error("Choose a llmr.tasks.v1 report containing 24 task pairs. Configuration files are not accepted.");
      return value;
    });
  }
  const pathLabel = side => report.simulated ? (side === "candidate" ? "Via LLMR" : "Direct connection") : (side === "candidate" ? "Candidate" : "Baseline");
  const routeName = (side, name) => name || pathLabel(side);
  function statusBadge(result) {
    const label = result.status === "passed" && !result.on_time ? "Correct but late" : statusName(result.status);
    return node("span", "tasks-status-badge " + (result.success ? "good" : result.status === "skipped" ? "neutral" : "bad"), label);
  }
  function metricRows() {
    const table = node("table", "tasks-metrics-table");
    table.append(node("caption", "compare-sr", "Quality, cost and time for the two paths"));
    const header = node("thead"), headRow = node("tr");
    const measure = node("th", "", "Measure"); measure.scope = "col"; headRow.append(measure);
    for (const side of ["candidate", "baseline"]) {
      const th = node("th", "", routeName(side, report[side].name));
      th.scope = "col";
      th.append(node("small", "", pathLabel(side)));
      headRow.append(th);
    }
    header.append(headRow);
    const body = node("tbody");
    const rows = [
      ["Successful tasks", score => number(score.successful) + " / " + number(score.tasks), true],
      ["Correct", score => number(score.correct) + " / " + number(score.tasks)],
      ["Within both deadlines", score => number(score.on_time) + " / " + number(score.tasks)],
      ["Cost per success", score => cost(score.per_success_usd)],
      ["P95 first output", score => time(score.p95_first_ms)],
      ["P95 completion", score => time(score.p95_total_ms)],
      ["Total model calls", score => number(score.calls)],
      ["Total cost", score => cost(score.total_usd)]
    ];
    for (const [label, value, primary] of rows) {
      const tr = node("tr", primary ? "tasks-primary-metric" : ""), th = node("th", "", label);
      th.scope = "row"; tr.append(th);
      for (const side of ["candidate", "baseline"]) {
        const td = node("td", "tasks-metric-" + side);
        td.append(node("strong", "", value(report[side])));
        if (primary) {
          const meter = node("span", "tasks-success-meter");
          const fill = node("span"); fill.style.width = (report[side].tasks ? 100 * report[side].successful / report[side].tasks : 0) + "%";
          meter.setAttribute("aria-hidden", "true"); meter.append(fill); td.append(meter);
        }
        tr.append(td);
      }
      body.append(tr);
    }
    table.append(header, body);
    const note = node("p", "tasks-table-note", "Success requires a correct result within both time limits. P95 summarizes the slower end of observed task times. Missing measurements are shown as unknown.");
    $("tasks-metrics").replaceChildren(table, note);
  }
  function render() {
    $("tasks-kind").textContent = imported ? "Imported report" : "Simulated";
    $("tasks-report-meta").textContent = "24 paired tasks · " + time(report.first_ms) + " first output · " + time(report.total_ms) + " completion" + (imported && report.simulated ? " · Simulated source" : "");
    $("tasks-import-note").hidden = !imported;
    const partial = Boolean(report.stopped) || report.rows.some(pair => pair.candidate.status === "skipped" || pair.baseline.status === "skipped");
    $("tasks-partial").hidden = !partial;
    $("tasks-partial").textContent = partial ? "Partial report. Some tasks may not have run. " + (stopReasons[report.stopped] || "") : "";
    $("tasks-finding").textContent = report.finding || "Compare the graded results from the two paths.";
    metricRows();
    renderList();
    renderChecks();
  }
  function visibleRows() {
    return report.rows.filter(pair => filter.value === "all" || (filter.value === "problems" ? isProblem(pair) : pair.family === filter.value));
  }
  function renderList() {
    if (!report) return;
    const rows = visibleRows();
    if (!rows.some(pair => pair.task === selected)) selected = rows[0]?.task || "";
    const count = $("tasks-list-count");
    count.replaceChildren(node("span", "", number(rows.length) + " of 24 tasks"));
    if (filter.value === "code" || filter.value === "invoice") {
      const subset = node("small", "tasks-subset-score");
      for (const side of ["candidate", "baseline"]) {
        const successful = rows.filter(pair => pair[side].success).length;
        subset.append(node("span", "", routeName(side, report[side].name) + " " + number(successful) + "/" + number(rows.length)));
      }
      count.append(subset);
    }
    const buttons = rows.map(pair => {
      const item = node("button", "tasks-case-button"); item.type = "button";
      item.setAttribute("aria-pressed", String(pair.task === selected));
      const names = node("div", "tasks-case-name");
      names.append(node("strong", "", pair.task), node("small", "", pair.family === "code" ? "Repository edit" : "Invoice"));
      const badge = node("span", "tasks-case-outcome " + (isProblem(pair) ? "bad" : "good"), isProblem(pair) ? "Problem" : "Passed");
      item.append(names,badge);
      item.addEventListener("click", () => {
        selected = pair.task;
        for (const button of $("tasks-list").children) button.setAttribute("aria-pressed", String(button === item));
        renderDetail(pair);
      });
      return item;
    });
    $("tasks-list").replaceChildren(...buttons);
    if (!rows.length) $("tasks-list").append(node("p", "tasks-list-empty", "No tasks match this filter."));
    renderDetail(rows.find(pair => pair.task === selected));
  }
  function resultReason(value, family) {
    if (value.status === "incorrect") return family === "code" ? "The repository failed its hidden tests." : "Extracted values did not match the expected invoice.";
    if (value.status === "invalid") return "The tool request or model reply was malformed or invalid.";
    if (value.status === "duplicate") return "A repeated edit was refused.";
    if (value.status === "interrupted") return "The response was interrupted before completion.";
    if (value.status === "failed") return "A request or tool call failed.";
    if (value.status === "deadline") return "The task exceeded its time limit.";
    if (value.status === "skipped") return "The task was skipped before it could finish.";
    if (value.status === "usage") return usageReason;
    if (!value.on_time) return "The task exceeded its time limit.";
    if (value.correct) return "The result met the grading criteria.";
    return "The result did not meet the grading criteria.";
  }
  function resultHeader(value, side, family) {
    const root = node("div", "tasks-trace-header " + side);
    root.append(node("strong", "tasks-route-label", routeName(side, report[side].name)), statusBadge(value), node("p", "tasks-result-reason", resultReason(value,family)));
    const facts = node("dl", "tasks-trace-facts");
    for (const [label, data] of [["First", value.first_ms > 0 ? time(value.first_ms) : "Not observed"], ["Total", value.status === "skipped" ? "Not run" : time(value.total_ms)], ["Cost", cost(value.cost_usd)], ["Edits", number(value.edits)]]) {
      const wrap = node("div"); wrap.append(node("dt", "", label), node("dd", "", data)); facts.append(wrap);
    }
    root.append(facts);
    return root;
  }
  function traceStep(turn, index) {
    const wrap = node("div", "tasks-trace-step" + (turn ? "" : " absent"));
    if (!turn) { wrap.append(node("p", "", "No call")); return wrap; }
    const marker = node("span", "tasks-step-marker " + (turn.complete ? "complete" : "incomplete"), number(index+1));
    marker.setAttribute("aria-label", "Call " + number(index+1));
    const details = node("div", "tasks-step-body");
    details.append(node("strong", "", actionNames[turn.action] || "Model call"), node("span", "tasks-call-status " + (turn.complete ? "good" : "bad"), turn.complete ? "Stream complete" : "Stream incomplete"));
    const measurements = node("div", "tasks-step-metrics");
    measurements.append(node("span", "", time(turn.total_ms)),node("span", "", cost(turn.cost_usd)));
    const usage = node("small", "tasks-token-counts");
    usage.append(node("span", "", "First " + time(turn.first_ms)), " ", node("span", "", number(turn.input_tokens) + "\u00a0in"), " ", node("span", "", number(turn.output_tokens) + "\u00a0out"));
    details.append(measurements,usage);
    wrap.append(marker,details);
    return wrap;
  }
  function grade(value) {
    const root = node("div", "tasks-grade " + (value.success ? "good" : "bad"));
    const timing = value.status === "skipped" ? "Not run" : value.on_time ? "Time limits met" : "Time limits not met";
    root.append(node("strong", "", "Final grade · " + (value.success ? "Success" : "No success")), node("span", "", (value.status === "skipped" ? "Not graded" : value.correct ? "Correct" : "Not correct") + " · " + timing));
    return root;
  }
  function renderDetail(pair) {
    const root = $("tasks-detail"); root.replaceChildren();
    if (!pair) { root.append(node("p", "tasks-list-empty", "Choose another filter to inspect a task.")); return; }
    const title = node("header", "tasks-trace-title");
    title.append(node("h3", "", pair.task));
    if (pair.title) title.append(node("strong", "tasks-case-title", pair.title));
    title.append(node("p", "", pair.family === "code" ? "Repository edit · hidden test grade" : "Invoice · expected value grade"));
    root.append(title);
    const lanes = node("div", "tasks-trace-grid");
    lanes.append(resultHeader(pair.candidate,"candidate",pair.family), resultHeader(pair.baseline,"baseline",pair.family));
    const a = pair.candidate.turns || [], b = pair.baseline.turns || [];
    for (let i = 0; i < Math.max(a.length,b.length); i++) lanes.append(traceStep(a[i],i),traceStep(b[i],i));
    if (!a.length && !b.length) lanes.append(traceStep(null,0),traceStep(null,0));
    lanes.append(grade(pair.candidate),grade(pair.baseline));
    root.append(lanes);
  }
  function renderChecks() {
    const checks = report.checks || [];
    $("tasks-controls").hidden = !report.simulated || !checks.length;
    if (!report.simulated || !checks.length) { $("tasks-controls-list").replaceChildren(); return; }
    const passed = checks.filter(check => check.passed).length;
    $("tasks-controls-count").textContent = passed + " / " + checks.length + " passed";
    $("tasks-controls-count").className = "tag " + (passed === checks.length ? "local" : "simulated");
    $("tasks-controls-list").replaceChildren(...checks.map(check => {
      const [name, explanation, expectedEdits, expectedCalls] = checkNames[check.id] || [check.id,"Review the observed result.",null,null];
      const root = node("article", "tasks-check-row"), intro = node("div", "tasks-check-name"), expected = node("div"), observed = node("div");
      intro.append(node("h3", "", name),node("span", "tasks-status-badge " + (check.passed ? "good" : "bad"), check.passed ? "Check passed" : "Check failed"));
      expected.append(node("span", "tasks-check-label", "Expected"), node("strong", "", statusName(check.expected) + (expectedEdits === null ? "" : " · " + expectedEdits + " edit" + (expectedEdits === 1 ? "" : "s") + " · " + expectedCalls + " calls")),node("p", "", explanation));
      observed.append(node("span", "tasks-check-label", "Observed"),node("strong", "", statusName(check.result.status) + " · " + number(check.result.edits) + " edit" + (check.result.edits === 1 ? "" : "s") + " · " + number((check.result.turns || []).length) + " calls"));
      const details = node("details", "tasks-check-detail");
      details.append(node("summary", "", "Inspect calls"));
      for (const [index, turn] of (check.result.turns || []).entries()) details.append(traceStep(turn,index));
      observed.append(details); root.append(intro,expected,observed); return root;
    }));
  }
  function exportReport() {
    if (!active || !report || operation) return;
    const url = URL.createObjectURL(new Blob([JSON.stringify(report,null,2)], {type:"application/json"}));
    const link = node("a"); link.href = url; link.download = "llmr-whole-tasks.json";
    document.body.append(link); link.click(); link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  function cancel() {
    revision++;
    operation?.controller.abort();
    operation = null;
    fileInput.value = "";
    error();
    stage(defaultStatus());
    syncButtons();
  }
  $("tasks-run").addEventListener("click", run);
  $("tasks-file-open").addEventListener("click", () => fileInput.click());
  fileInput.addEventListener("change", readFile);
  $("tasks-retry").addEventListener("click", () => retry?.());
  $("tasks-export").addEventListener("click", exportReport);
  filter.addEventListener("change", renderList);
  syncButtons();
  return {
    setActive(on) { active = on; if (!on) cancel(); },
    reset() {
      active = false; report = null; imported = false; selected = ""; filter.value = "all";
      cancel();
      for (const id of ["tasks-metrics", "tasks-list", "tasks-detail", "tasks-controls-list"]) $(id).replaceChildren();
    }
  };
}
