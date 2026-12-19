import { createMatch } from "./match.js";
import { createTasks } from "./tasks.js";
import { createScorecard } from "./scorecard.js";

const families = { invoice: "Invoices", code: "Code", challenge: "Challenges", question: "Questions" };
const suites = { sample: "Built-in sample", demo: "Simulated comparison", screen: "Screen", pilot: "Development pilot", study: "Private development", holdout: "Private holdout" };
const policies = {
  reference: ["Reference", "R", "#616670", "Every task uses the reference connection."],
  fixed: ["Cheapest fixed", "F", "#a15a19", "A single model is chosen using the observed training floors in each fold."],
  rules: ["Workload rules", "W", "#187a69", "Rules trained on measured outcomes choose by workload, then replay on held-out groups."],
  learned: ["Learned selection", "L", "#5146cd", "A calibrated model estimates outcomes and may abstain when evidence is insufficient."],
  shuffle: ["Matched shuffle", "S", "#8b4565", "Learned selections are shuffled within workloads to test whether task-level choice adds value."],
  escalation: ["Verified escalation", "E", "#2778a0", "Buffered invoice replies are checked before acceptance. Rejected answers escalate to the reference. Other workloads use the reference."]
};
const fields = {
  first_ms: "first", total_ms: "total", volume: "volume", router_usd: "router-usd", router_ms: "router-ms",
  check_usd: "check-usd", check_ms: "check-ms", extra_usd: "extra-usd"
};
const fallback = value => value === null || value === undefined || !Number.isFinite(value);
const percent = value => fallback(value) ? "Unknown" : (value * 100).toFixed(1) + "%";
const usd = value => fallback(value) ? "Unknown" : "$" + (value === 0 ? "0.00" : value < 0.01 ? value.toPrecision(3) : value.toLocaleString("en-US", {minimumFractionDigits: 2, maximumFractionDigits: 4}));
const rate = p => p.tasks ? p.successful / p.tasks : null;
const pick = (value, keys) => Object.fromEntries(keys.filter(key => value[key] !== undefined).map(key => [key, value[key]]));

export function createLab({ $, node, api, number, duration, asDate }) {
  const form = $("lab-form"), source = $("lab-source"), results = $("lab-results"), policySelect = $("lab-policy");
  let visible = false, revision = 0, pendingRun = "", sources = [], configured = "", report = null;
  let retry = null, selectedPolicy = "learned", taskPage = 0, loadingSources = false, dirty = false;
  let mode = "overview", applied = null, operation = null, queuedReplay = false, firstMatch = true, queuedMatch = false, deferredSources = false;
  const pageSize = 20;
  const info = key => policies[key] || [key, "?", "#616670", ""];
  const selectedSource = () => sources.find(s => s.id === source.value && !s.blocked);
  const option = (value, label) => {
    const el = node("option", "", label);
    el.value = value;
    return el;
  };
  const stage = message => { $("lab-status").textContent = message; };
  function error(message = "", action = null) {
    $("lab-error-text").textContent = message;
    $("lab-error").hidden = mode === "tasks" || mode === "scorecard" || !message;
    $("lab-retry").hidden = !action;
    retry = action;
  }
  function clearReport() {
    report = null;
    results.hidden = true;
    $("lab-export").disabled = true;
  }
  function statusButtons(busy = false) {
    const ready = selectedSource();
    $("lab-run").disabled = !ready || busy || Boolean(operation) || !$("lab-models").querySelector("input:not(:disabled):checked");
    $("lab-reset").disabled = !ready || loadingSources;
    match.update();
  }
  const match = createMatch({ $, node, api, number, duration,
    context: () => ({
      busy: Boolean(operation) || loadingSources,
      ready: visible && !dirty && Boolean(applied),
      source: selectedSource(), scenario: applied
    }),
    acquire() {
      if (operation || loadingSources || !visible || mode !== "match") return null;
      operation = new AbortController();
      statusButtons();
      return operation;
    },
    release: releaseOperation
  });
  const tasks = createTasks({ $, node, api, number });
  const scorecard = createScorecard({ $, node, api, number, asDate });
  function releaseOperation(controller) {
    if (operation !== controller) return;
    operation = null;
    statusButtons();
    if (queuedReplay && visible && mode === "overview") {
      queuedReplay = false;
      replay();
    } else if (queuedMatch && visible && mode === "match") {
      queuedMatch = false;
      if (applied && !dirty) match.setActive(true,true);
    }
  }
  function invalidateScenario() {
    applied = null;
    revision++;
    operation?.abort();
    queuedReplay = false;
    queuedMatch = false;
    clearReport();
    match.invalidate();
    match.setScenario(selectedSource(),null);
  }
  function switchMode(next) {
    if (mode === next) return;
    const wasTasks = mode === "tasks", wasScorecard = mode === "scorecard";
    mode = next;
    const isMatch = mode === "match", isTasks = mode === "tasks", isOverview = mode === "overview", isScorecard = mode === "scorecard";
    const independent = isTasks || isScorecard;
    $("lab-overview-open").setAttribute("aria-pressed",String(isOverview));
    $("lab-match-open").setAttribute("aria-pressed",String(isMatch));
    $("lab-tasks-open").setAttribute("aria-pressed",String(isTasks));
    $("lab-scorecard-open").setAttribute("aria-pressed",String(isScorecard));
    $("lab-match").hidden = !isMatch;
    $("lab-whole-tasks").hidden = !isTasks;
    $("lab-scorecard").hidden = !isScorecard;
    $("lab-export").hidden = !isOverview;
    $("match-export").hidden = !isMatch;
    $("scorecard-export").hidden = !isScorecard;
    $("lab-boundary").hidden = independent;
    $("lab-guide").hidden = independent;
    form.hidden = independent;
    $("lab-description").textContent = isScorecard ? "Assess evidence and identify the next experiment." : isTasks ? "Compare complete workflows across two independent paths." : "Explore smarter routing using saved comparison evidence.";
    $("lab-error").hidden = independent || !$("lab-error-text").textContent;
    results.hidden = !isOverview || !report;
    $("lab-export").disabled = !report;
    if (wasTasks) tasks.setActive(false);
    if (wasScorecard) scorecard.setActive(false);
    if (independent) {
      queuedReplay = false;
      queuedMatch = false;
      match.setActive(false);
      if (isTasks) tasks.setActive(visible);
      else scorecard.setActive(visible);
      return;
    }
    if (deferredSources && visible) {
      deferredSources = false;
      if (isMatch) match.setActive(true);
      refreshSources();
      return;
    }
    if (isMatch) {
      const automatic = firstMatch && Boolean(applied) && !dirty && !operation;
      queuedMatch = firstMatch && Boolean(operation) && !dirty;
      queuedReplay = false;
      firstMatch = false;
      match.setActive(true,automatic);
      if (!applied && !operation) stage("Apply the selected scenario to prepare the comparison.");
    } else {
      queuedMatch = false;
      match.setActive(false);
    }
    if (isOverview && report) renderChart();
    if (visible && !report && !loadingSources && isOverview && !dirty) replay();
  }
  function defaults(s) {
    $("lab-family").replaceChildren(option("", "All workloads"));
    for (const family of s.families || []) $("lab-family").append(option(family, families[family] || family));
    for (const [key, field] of Object.entries(fields)) $("lab-" + field).value = s[key] ?? 0;
    $("lab-models").replaceChildren();
    for (const [i, model] of (s.models || []).entries()) {
      const label = node("label", "compare-check"), checkbox = node("input");
      checkbox.type = "checkbox";
      checkbox.value = model.id;
      checkbox.checked = true;
      checkbox.disabled = i === 0;
      label.append(checkbox, node("span", "", model.label + (i === 0 ? " · Reference" : "")));
      $("lab-models").append(label);
    }
    configured = s.id;
    dirty = false;
    $("lab-total").setCustomValidity("");
    describeScenario();
  }
  function describeScenario() {
    const count = $("lab-models").querySelectorAll("input:checked").length;
    const first = $("lab-first").value, total = $("lab-total").value;
    $("lab-scenario-summary").textContent = first + " / " + total + " ms · " + count + " models";
  }
  function readScenario() {
    const s = selectedSource();
    const scenario = {id: s.id, family: $("lab-family").value};
    for (const [key, field] of Object.entries(fields)) scenario[key] = $("lab-" + field).valueAsNumber;
    scenario.omit = [...$("lab-models").querySelectorAll("input:not(:checked)")].map(el => el.value);
    return scenario;
  }
  function sourceNote(s) {
    if (!s) return;
    const note = s.illustrative || s.suite === "demo" || s.suite === "sample" ? "Simulated evidence. " : "Saved development evidence. ";
    const blocked = sources.filter(item => item.blocked).length;
    $("lab-source-note").textContent = note + number(s.tasks) + " tasks · " + (s.models || []).length + " models" +
      (blocked ? " · " + blocked + " unavailable source" + (blocked > 1 ? "s" : "") : "");
  }
  function choose(id, fresh = true) {
    source.value = id;
    const s = selectedSource();
    if (!s) return;
    sourceNote(s);
    if (fresh || configured !== s.id) defaults(s);
    if (mode === "tasks" || mode === "scorecard") {
      statusButtons();
    } else if (mode === "match") {
      dirty = true;
      statusButtons();
      stage("Scenario selected. Apply to prepare the comparison.");
    } else if (dirty) {
      statusButtons();
      stage("Scenario edited. Apply to see updated results.");
    } else replay();
  }
  async function refreshSources() {
    const token = ++revision;
    loadingSources = true;
    applied = null;
    match.invalidate();
    clearReport();
    error();
    source.disabled = true;
    statusButtons(true);
    stage("Loading comparison evidence…");
    try {
      const data = await api("lab");
      if (!visible || revision !== token) return;
      loadingSources = false;
      const previous = source.value;
      sources = data.sources || [];
      const eligible = sources.filter(s => !s.blocked);
      source.replaceChildren();
      for (const s of sources) {
        const label = suites[s.suite] || s.suite;
        const text = label + (s.created_at ? " · " + asDate(s.created_at) : "") + " · " + number(s.tasks) + " tasks";
        const item = option(s.id, text + (s.blocked ? " · Unavailable (" + s.blocked + ")" : ""));
        item.disabled = Boolean(s.blocked);
        source.append(item);
      }
      source.disabled = false;
      if (!eligible.length) {
        source.replaceChildren(option("", "No eligible comparison evidence"));
        statusButtons();
        stage("No usable comparison evidence. Run a development comparison in Compare.");
        return;
      }
      const saved = eligible.filter(s => s.id !== "sample").sort((a,b) => String(b.created_at || "").localeCompare(String(a.created_at || "")));
      const requested = pendingRun;
      pendingRun = "";
      const next = eligible.find(s => s.id === requested) || eligible.find(s => s.id === previous) || saved[0] || eligible[0];
      choose(next.id, Boolean(requested) || configured !== next.id);
      if (requested && next.id !== requested) error("That comparison is no longer available in the Lab. Showing another source.");
    } catch (err) {
      if (!visible || revision !== token) return;
      loadingSources = false;
      source.disabled = false;
      statusButtons();
      stage("Evidence could not be loaded.");
      error("Could not load comparison sources. " + err.message, refreshSources);
    }
  }
  async function replay() {
    const s = selectedSource();
    if (!visible || !s || loadingSources || mode === "tasks" || mode === "scorecard") return;
    if (!form.checkValidity()) {
      $("lab-assumptions").open = true;
      form.reportValidity();
      return;
    }
    if (!$("lab-models").querySelector("input:not(:disabled):checked")) {
      stage("Keep at least one challenger in the model pool.");
      return;
    }
    const request = readScenario();
    if (request.first_ms > request.total_ms) {
      $("lab-assumptions").open = true;
      $("lab-total").setCustomValidity("Completion must be at least as long as the first-output deadline.");
      $("lab-total").reportValidity();
      return;
    }
    if (operation) {
      if (mode === "overview") queuedReplay = true;
      return;
    }
    const token = ++revision;
    clearReport();
    error();
    dirty = false;
    if (mode === "match") {
      applied = request;
      match.setScenario(s,applied);
      statusButtons();
      stage("Scenario applied · Ready to compare");
      return;
    }
    applied = null;
    const controller = new AbortController();
    operation = controller;
    statusButtons(true);
    stage("Replaying saved outcomes…");
    try {
      const reply = await api("lab/replay", request, {signal:controller.signal});
      if (!visible || revision !== token) return;
      report = reply;
      applied = request;
      match.setScenario(s,applied);
      renderReport();
      stage("Scenario applied · " + number(report.tasks) + " tasks");
    } catch (err) {
      if (!visible || revision !== token) return;
      clearReport();
      stage("Replay could not be completed.");
      error("Replay failed. " + err.message, replay);
    } finally {
      releaseOperation(controller);
    }
  }
  function badge(key) {
    const [,letter,color] = info(key);
    const el = node("span", "lab-marker", letter);
    el.style.setProperty("--marker", color);
    el.setAttribute("aria-hidden", "true");
    return el;
  }
  function describePolicy(p) {
    const [, , , description] = info(p.key);
    const ref = report.policies.find(policy => policy.key === "reference");
    const comparison = ref && p.key !== "reference" ? p.successful - ref.successful : 0;
    let message = p.key === "reference" ? "This is the baseline for savings." :
      comparison === 0 ? "Matches the reference in number of successful tasks." :
      (comparison > 0 ? number(comparison) + " more" : number(-comparison) + " fewer") + " successful tasks than the reference.";
    if (p.key !== "reference" && !fallback(p.savings)) {
      message += p.savings === 0 ? " Cost per success is unchanged." : " Cost per success is " + percent(Math.abs(p.savings)) + (p.savings > 0 ? " lower." : " higher.");
    }
    return [description, message];
  }
  function modelName(id) {
    return report?.source?.models?.find(m => m.id === id)?.label || id || "No model";
  }
  function term(dl, label, value) {
    const wrap = node("div");
    wrap.append(node("dt", "", label), node("dd", "", value));
    dl.append(wrap);
  }
  function renderReport() {
    const s = report.source;
    $("lab-kind").textContent = s.illustrative || s.suite === "sample" || s.suite === "demo" ? "Simulated" : "Development";
    $("lab-report-meta").textContent = number(report.tasks) + " tasks · " + number(report.groups) + " groups · " + number(report.folds) + " held-out folds";
    $("lab-advice").textContent = report.advice || "Compare changes in cost and successful tasks against the reference.";
    policySelect.replaceChildren();
    for (const p of report.policies || []) policySelect.append(option(p.key, info(p.key)[0]));
    if (![...policySelect.options].some(o => o.value === selectedPolicy)) selectedPolicy = policySelect.options[0]?.value;
    policySelect.value = selectedPolicy;
    results.hidden = mode !== "overview";
    $("lab-export").disabled = false;
    renderPolicyTable();
    renderMethod();
    selectPolicy(selectedPolicy);
  }
  function renderPolicyTable() {
    const body = $("lab-policies").tBodies[0];
    body.replaceChildren();
    for (const p of report.policies || []) {
      const row = node("tr");
      row.dataset.policy = p.key;
      const name = node("th");
      name.scope = "row";
      const select = node("button", "lab-policy-link");
      select.type = "button";
      select.append(badge(p.key), node("span", "", info(p.key)[0]));
      select.addEventListener("click", () => selectPolicy(p.key));
      name.append(select);
      const successes = node("td");
      successes.append(node("strong", "", percent(rate(p))), node("small", "", number(p.successful) + " / " + number(p.tasks)));
      row.append(name, successes, node("td", "", usd(p.per_success_usd)), node("td", "", p.key === "reference" ? "Baseline" : p.savings === 0 ? "Unchanged" : percent(p.savings)), node("td", "", (p.p95_first_ms > 0 ? duration(p.p95_first_ms) : "–") + " / " + duration(p.p95_total_ms)));
      body.append(row);
    }
  }
  function selectPolicy(key) {
    if (!report) return;
    const p = report.policies.find(p => p.key === key);
    if (!p) return;
    selectedPolicy = key;
    policySelect.value = key;
    for (const row of $("lab-policies").tBodies[0].rows) {
      row.classList.toggle("selected", row.dataset.policy === key);
      row.querySelector("button").setAttribute("aria-pressed", String(row.dataset.policy === key));
    }
    const selected = $("lab-selected");
    const title = node("h3", "", info(key)[0]);
    title.id = "lab-selected-title";
    const [description, verdict] = describePolicy(p);
    const headline = node("div", "lab-headline");
    headline.append(node("strong", "", percent(rate(p))), node("span", "", "successful"));
    selected.replaceChildren(title, headline, node("p", "lab-verdict", verdict), node("p", "", description));
    const facts = node("dl", "lab-facts");
    term(facts, "Total estimated cost", usd(p.total_usd));
    term(facts, "Correct / on time", number(p.correct) + " / " + number(p.on_time));
    term(facts, "95% savings interval", fallback(p.low) || fallback(p.high) ? "Unavailable" : percent(p.low) + " to " + percent(p.high));
    term(facts, "Changed / abstained", number(p.changed) + " / " + number(p.abstentions));
    if (key === "escalation") {
      term(facts, "Checks / escalations", number(p.checks) + " / " + number(p.escalations));
      term(facts, "False accepts", number(p.false_accepts));
      term(facts, "Attempts", number(p.attempts));
    }
    selected.append(facts);
    if (key === "learned" && Object.keys(report.by_family || {}).length) {
      const details = node("details", "lab-inline-calibration");
      details.append(node("summary", "", "Calibration by workload"));
      for (const [family, cal] of Object.entries(report.by_family)) {
        const workload = node("div");
        workload.append(node("strong", "", families[family] || family), node("p", "", number(cal.predictions) + " predictions · Brier " + (fallback(cal.brier) ? "Unknown" : cal.brier.toFixed(4)) + " · " + number(cal.confident_errors) + " confident errors"));
        details.append(workload);
      }
      selected.append(details);
    }
    renderChart();
    taskPage = 0;
    renderTaskRows();
  }
  function svgElement(name, attrs = {}, content) {
    const el = document.createElementNS("http://www.w3.org/2000/svg", name);
    for (const [key,value] of Object.entries(attrs)) el.setAttribute(key, value);
    if (content !== undefined) el.textContent = content;
    return el;
  }
  function renderChart() {
    if (!report || results.hidden) return;
    const host = $("lab-chart");
    const W = Math.max(270, Math.floor(host.clientWidth)), H = 278;
    const left = 53, right = W - 28, top = 28, bottom = H - 54;
    const valid = report.policies.filter(p => !fallback(p.per_success_usd) && !fallback(rate(p)));
    const maxCost = Math.max(...valid.map(p => p.per_success_usd), 0.0001);
    const raw = maxCost / 4;
    const magnitude = 10 ** Math.floor(Math.log10(raw));
    const step = Math.ceil(raw / magnitude) * magnitude;
    const xMax = 4 * step;
    const minRate = Math.min(1, ...valid.map(rate));
    const yMin = Math.max(0, Math.min(.9, Math.floor((minRate - .018) * 40) / 40));
    const x = value => left + value / xMax * (right - left);
    const y = value => bottom - (value - yMin) / (1 - yMin) * (bottom - top);
    const svg = svgElement("svg", { viewBox: "0 0 " + W + " " + H, role: "img", "aria-label": "Scatter plot of cost per success and successful task rate. Exact values and policy controls are in the comparison table." });
    svg.append(svgElement("rect", {x:left, y:top, width:right-left, height:bottom-top, class:"lab-chart-bg"}));
    for (let i = 0; i <= 4; i++) {
      const tick = yMin + (1 - yMin) * i / 4, yy = y(tick);
      svg.append(svgElement("line", {x1:left,x2:right,y1:yy,y2:yy,class:"lab-gridline"}), svgElement("text", {x:left-9,y:yy+4,"text-anchor":"end",class:"lab-tick"}, Number((tick * 100).toFixed(1)) + "%"));
    }
    for (let i = 0; i <= 4; i++) {
      const xx = x(i * step);
      svg.append(svgElement("line", {x1:xx,x2:xx,y1:top,y2:bottom,class:"lab-gridline"}), svgElement("text", {x:xx,y:bottom+17,"text-anchor":"middle",class:"lab-tick"}, i === 0 ? "$0" : usd(i * step)));
    }
    svg.append(svgElement("text", {x:left,y:11,class:"lab-axis"}, "Successful tasks ↑"), svgElement("text", {x:(left+right)/2,y:H-8,"text-anchor":"middle",class:"lab-axis"}, "← Cost per success (USD)"));
    const ref = valid.find(p => p.key === "reference");
    if (ref) svg.append(svgElement("line", {x1:left,x2:right,y1:y(rate(ref)),y2:y(rate(ref)),class:"lab-ref-line"}));
    const pairs = new Map();
    for (const p of valid) {
      const xx = Math.round(x(p.per_success_usd)), yy = Math.round(y(rate(p)));
      const key = xx + "," + yy;
      const point = pairs.get(key) || {xx, yy, items: []};
      point.items.push(p);
      pairs.set(key, point);
    }
    const leaders = svgElement("g"), markers = svgElement("g"), labels = svgElement("g");
    svg.append(leaders, markers, labels);
    // Reserve every marker and selection ring before laying out any labels.
    const occupied = [...pairs.values()].map(({xx,yy}) => [xx-11, yy-11, xx+11, yy+11]);
    const intersects = ([l,t,r,b], [a,c,d,e]) => l < d && r > a && t < e && b > c;
    for (const {xx,yy,items} of pairs.values()) {
      const active = items.find(p => p.key === selectedPolicy), p = active || items[0];
      const [,,color] = info(p.key);
      const label = items.map(p => info(p.key)[1]).join("/");
      const width = label.length * 8 + 4, height = 15;
      const candidates = [];
      for (const gap of [13, 21, 30, 44, 60, 82]) {
        candidates.push([xx+gap, yy-height/2], [xx-gap-width, yy-height/2],
          [xx-width/2, yy+gap], [xx-width/2, yy-gap-height],
          [xx+gap, yy+gap], [xx-gap-width, yy+gap],
          [xx+gap, yy-gap-height], [xx-gap-width, yy-gap-height]);
      }
      const available = ([lx,ly]) => lx >= left && lx+width <= right && ly >= top && ly+height <= bottom &&
        occupied.every(rect => !intersects([lx-2,ly-2,lx+width+2,ly+height+2], rect));
      // At most six labels can occupy the plot; a grid fallback covers unusually dense points.
      for (let ly = top; ly+height <= bottom; ly += height+5) {
        for (let lx = left; lx+width <= right; lx += width+6) candidates.push([lx,ly]);
      }
      const pos = candidates.find(available);
      const g = svgElement("g", {class:"lab-point", "data-policy":p.key});
      const title = items.map(p => info(p.key)[0] + " · " + percent(rate(p)) + " · " + usd(p.per_success_usd)).join("\n");
      g.append(svgElement("title", {}, title));
      if (active) g.append(svgElement("circle", {cx:xx,cy:yy,r:9,fill:"none",stroke:color,"stroke-width":2}));
      g.append(svgElement("circle", {cx:xx,cy:yy,r:5,fill:color,stroke:"#fff","stroke-width":1.5}));
      const select = () => {
        const index = items.findIndex(p => p.key === selectedPolicy);
        selectPolicy(items[(index + 1) % items.length].key);
      };
      g.addEventListener("click", select);
      markers.append(g);
      if (pos) {
        const [lx,ly] = pos;
        occupied.push([lx,ly,lx+width,ly+height]);
        leaders.append(svgElement("line", {x1:xx,y1:yy,x2:Math.max(lx,Math.min(lx+width,xx)),y2:Math.max(ly,Math.min(ly+height,yy)),stroke:color,"stroke-width":.9,opacity:.6}));
        const text = svgElement("text", {x:lx+2,y:ly+11,class:"lab-plot-label",fill:color}, label);
        text.addEventListener("click", select);
        labels.append(text);
      }
    }
    if (!valid.length) svg.append(svgElement("text", {x:(left+right)/2,y:(top+bottom)/2,"text-anchor":"middle",class:"lab-axis"}, "No known cost per success"));
    host.replaceChildren(svg);
    $("lab-chart-caption").textContent = "Aim for the top-left. A dashed line marks reference success. Select a point or policy to inspect outcomes." + (valid.length < report.policies.length ? " Policies with unknown costs or undefined rates appear only in the table." : "");
  }
  function renderTaskRows() {
    const p = report.policies.find(p => p.key === selectedPolicy);
    if (!p) return;
    const filter = $("lab-filter").value;
    const rows = (p.rows || []).filter(row => filter === "all" || (filter === "failed" ? !row.success : row.changed));
    taskPage = Math.min(taskPage, Math.max(0, Math.ceil(rows.length / pageSize) - 1));
    const start = taskPage * pageSize, body = $("lab-task-rows");
    body.replaceChildren();
    $("lab-task-policy").textContent = info(p.key)[0] + " · " + number(p.rows?.length || 0) + " held-out decisions";
    for (const row of rows.slice(start,start+pageSize)) {
      const tr = node("tr"), task = node("th"), decision = node("td"), outcome = node("td");
      task.scope = "row";
      task.append(node("strong", "", row.task), node("small", "", (families[row.family] || row.family) + " · Fold " + row.fold));
      const model = modelName(row.model);
      decision.append(node("strong", "", model + (row.escalated ? " · escalated" : "")), node("small", "", row.reason || "No additional reason supplied."));
      if (!fallback(row.probability)) decision.append(node("small", "", "Estimated probability " + percent(row.probability)));
      outcome.append(node("span", "lab-result " + (row.success ? "passed" : "failed"), row.success ? "Success" : !row.correct ? "Incorrect" : "Late"));
      if (row.changed) outcome.append(node("small", "", "Changed route"));
      if (row.abstained) outcome.append(node("small", "", "Abstained"));
      if (row.checked) outcome.append(node("small", "", row.false_accept ? "False accept" : "Checked"));
      tr.append(task,decision,outcome,node("td","",usd(row.cost_usd)),node("td","",(row.first_ms > 0 ? duration(row.first_ms) : "–") + " / " + duration(row.total_ms)));
      body.append(tr);
    }
    if (!rows.length) {
      const tr = node("tr"), td = node("td", "lab-empty", "No task decisions match this filter.");
      td.colSpan = 5;
      tr.append(td);
      body.append(tr);
    }
    $("lab-page-info").textContent = rows.length ? number(start+1) + "–" + number(Math.min(start+pageSize,rows.length)) + " of " + number(rows.length) : "0 matching tasks";
    $("lab-prev").disabled = start === 0;
    $("lab-next").disabled = start + pageSize >= rows.length;
  }
  function renderMethod() {
    const root = $("lab-method"), cal = report.calibration || {};
    const stats = node("dl", "lab-method-stats");
    term(stats, "Historical evaluation cost", usd(report.evaluation_usd));
    term(stats, "Hindsight success ceiling", number(report.possible_successes) + " / " + number(report.tasks));
    term(stats, "Optimistic avoidable cost", usd(report.avoidable_usd));
    term(stats, "Calibration predictions", number(cal.predictions));
    term(stats, "Brier score", fallback(cal.brier) ? "Unknown" : cal.brier.toFixed(4));
    term(stats, "Confident errors", number(cal.confident_errors));
    root.replaceChildren(node("p", "", "Groups stay together in held-out folds, so related documents cannot train and test the same rule. Cheapest fixed selection, rules and learning use training folds. Savings intervals resample held-out groups. Development replay is exploratory and requires fresh independent qualification evidence."), stats,
      node("p", "", "Training floors require at least 95% correct and 95% on time. At most 1% of paired tasks can be correct for the reference and incorrect for the challenger. Learned challengers must reach 95% predicted success. Confident errors count failed outcomes with predicted success of at least 95%. A follow-up signal requires at least 20% savings per success, a positive grouped interval and all workload checks."),
      node("p", "", "The ceiling and avoidable cost use hindsight across measured alternatives. This is optimistic headroom on the saved task mix. Unknown prices propagate to cost metrics. Abstentions indicate a policy declined to choose a challenger."),
      node("p", "", "Verified escalation simulates an independent invoice check. False accepts are incorrect answers the check would have allowed. Routing fees and delays apply to workload rules, learned selection, matched shuffle and escalation. Evaluation fees apply to every policy except the reference and are spread over future tasks when volume is positive. Check fees and compute overhead are user estimates."));
    if (cal.bins?.length) {
      const scroller = node("div","lab-scroll"), table = node("table","lab-table");
      const caption = node("caption","lab-cal-caption","Prediction calibration");
      const header = node("thead"), row = node("tr");
      for (const label of ["Probability range","Count","Predicted","Observed"]) { const th=node("th","",label); th.scope="col"; row.append(th); }
      header.append(row);
      const tbody = node("tbody");
      for (const bin of cal.bins) {
        const tr=node("tr");
        tr.append(node("td","",percent(bin.lower)+"–"+percent(bin.upper)),node("td","",number(bin.count)),node("td","",bin.count ? percent(bin.predicted) : "–"),node("td","",bin.count ? percent(bin.observed) : "–"));
        tbody.append(tr);
      }
      table.append(caption,header,tbody);
      scroller.append(table);
      root.append(scroller);
    }
  }
  function exportReport() {
    if (mode !== "overview" || !report) return;
    const cleanSource = pick(report.source, ["id","suite","created_at","tasks","families","first_ms","total_ms","illustrative","blocked"]);
    cleanSource.models = (report.source.models || []).map(m => pick(m, ["id","label"]));
    const clean = pick(report, ["tasks","groups","folds","advice","evaluation_usd","possible_successes","avoidable_usd"]);
    clean.source = cleanSource;
    clean.scenario = pick(report.scenario, ["id","family","first_ms","total_ms","volume","router_usd","router_ms","check_usd","check_ms","extra_usd","omit"]);
    clean.policies = (report.policies || []).map(p => ({
      ...pick(p, ["key","label","tasks","correct","on_time","successful","total_usd","per_success_usd","savings","low","high","p95_first_ms","p95_total_ms","abstentions","attempts","checks","escalations","false_accepts","changed","chosen"]),
      rows: (p.rows || []).map(row => pick(row, ["task","family","fold","model","reason","correct","on_time","success","cost_usd","first_ms","total_ms","changed","probability","escalated","checked","abstained","false_accept"]))
    }));
    function calibration(value) {
      return {...pick(value || {}, ["predictions","brier","confident_errors"]), bins:(value?.bins || []).map(bin => pick(bin, ["lower","upper","count","predicted","observed"]))};
    }
    clean.calibration = calibration(report.calibration);
    clean.by_family = Object.fromEntries(Object.entries(report.by_family || {}).map(([family,value]) => [family,calibration(value)]));
    const url = URL.createObjectURL(new Blob([JSON.stringify(clean,null,2)], {type:"application/json"}));
    const link = node("a");
    link.href = url;
    link.download = "llmr-routing-lab.json";
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  source.addEventListener("change", () => { invalidateScenario(); choose(source.value); });
  form.addEventListener("input", event => {
    if (event.target === source) return;
    $("lab-total").setCustomValidity("");
    dirty = true;
    describeScenario();
    if (loadingSources) return;
    invalidateScenario();
    error();
    statusButtons();
    stage($("lab-run").disabled ? "Keep at least one challenger." : "Scenario edited. Apply to see updated results.");
  });
  form.addEventListener("submit", event => { event.preventDefault(); replay(); });
  form.addEventListener("invalid", () => { $("lab-assumptions").open = true; }, true);
  $("lab-reset").addEventListener("click", () => { const s = selectedSource(); if (s) { invalidateScenario(); defaults(s); if (mode === "overview") replay(); else { dirty = true; statusButtons(); stage("Defaults restored. Apply to prepare the comparison."); } } });
  $("lab-overview-open").addEventListener("click", () => switchMode("overview"));
  $("lab-match-open").addEventListener("click", () => switchMode("match"));
  $("lab-tasks-open").addEventListener("click", () => switchMode("tasks"));
  $("lab-scorecard-open").addEventListener("click", () => switchMode("scorecard"));
  $("lab-retry").addEventListener("click", () => retry?.());
  $("lab-export").addEventListener("click", exportReport);
  policySelect.addEventListener("change", () => selectPolicy(policySelect.value));
  $("lab-filter").addEventListener("change", () => {taskPage=0;renderTaskRows();});
  $("lab-prev").addEventListener("click", () => {taskPage--;renderTaskRows();});
  $("lab-next").addEventListener("click", () => {taskPage++;renderTaskRows();});
  new ResizeObserver(() => { if (visible && mode === "overview" && report) renderChart(); }).observe($("lab-chart"));
  return {
    selectRun(id) { pendingRun=id; deferredSources = false; switchMode("overview"); if (visible) refreshSources(); },
    setVisible(on) {
      if (on === visible) return;
      visible = on;
      revision++;
      if (on) {
        if (mode === "tasks") tasks.setActive(true);
        else if (mode === "scorecard") scorecard.setActive(true);
        else { deferredSources = false; refreshSources(); }
      }
      else {
        applied = null;
        queuedReplay = false;
        queuedMatch = false;
        operation?.abort();
        clearReport();
        match.reset();
        loadingSources = false;
        if (mode === "tasks" || mode === "scorecard") {
          deferredSources = true;
          if (mode === "tasks") tasks.setActive(false);
          else scorecard.setActive(false);
        } else switchMode("overview");
        firstMatch = true;
      }
    },
    reset() {
      visible = false;
      revision++;
      pendingRun = configured = "";
      sources = [];
      loadingSources = false;
      deferredSources = false;
      dirty = false;
      applied = null;
      queuedReplay = false;
      queuedMatch = false;
      operation?.abort();
      match.reset();
      tasks.reset();
      scorecard.reset();
      switchMode("overview");
      firstMatch = true;
      selectedPolicy = "learned";
      clearReport();
      form.reset();
      $("lab-family").replaceChildren(option("", "All workloads"));
      source.replaceChildren(option("", "Loading sources…"));
      $("lab-models").replaceChildren();
      for (const id of ["lab-selected","lab-method","lab-task-rows","lab-chart","lab-policy"]) $(id).replaceChildren();
      $("lab-policies").tBodies[0].replaceChildren();
      $("lab-source-note").textContent = "";
      error();
      statusButtons();
      stage("Loading comparison evidence…");
    }
  };
}
