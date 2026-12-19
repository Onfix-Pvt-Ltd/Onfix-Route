const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {chromium} = require("playwright-core");

async function run(browser) {
  const ctl = JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin = "http://127.0.0.1:" + ctl.port;
  const context = await browser.newContext({viewport:{width:1440,height:900}, reducedMotion:"reduce"});
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [], checks = [], sends = [];
  page.on("pageerror", e => errors.push(e.message));
  const ago = minutes => new Date(Date.now() - minutes * 60000).toISOString();
  const item = (id, provider, label, state, extra = {}) => ({
    id, provider, model:label, label, revision:"fixture", status:state === "ready" ? "ready" : "discovered",
    local:provider === "ollama", destination:provider === "ollama" ? "http://127.0.0.1:11434" : "https://api.example.test",
    health:{state, compatible:true, can_check:true, check_id:"once-" + id}, ...extra,
  });
  const plan = item("ws_plan", "chatgpt", "GPT-5.2", "ready", {favorite:true});
  Object.assign(plan.health, {checked_at:ago(5), last_success:ago(5), latency_ms:820.75});
  const local = item("ws_local", "ollama", "qwen3:8b", "untested", {favorite:true, fresh:true});
  const old = item("ws_old", "chatgpt", "GPT-5 mini", "stale", {detail:"A previous reply worked. Check again for current availability."});
  old.health.last_success = ago(3500);
  const api = item("ws_api", "anthropic", "Claude Sonnet 4.5", "issue", {model:"claude-sonnet-4-5", detail:"Check the credits on your Claude API account."});
  Object.assign(api.health, {checked_at:ago(20), action:"billing"});
  const missing = item("ws_missing", "gemini", "Model-" + "x".repeat(155), "unavailable", {
    status:"unavailable", detail:"No longer listed. Choose another model.",
    health:{state:"unavailable", can_check:false, compatible:false, action:"refresh"},
  });
  const demo = {id:"demo", provider:"demo", label:"Demo model", model:"demo", status:"ready", local:true};
  const models = [demo, plan, old, api, missing, local];
  const accounts = ["chatgpt","anthropic","gemini","ollama"].map(provider => ({
    provider, updated:ago(30), count:models.filter(m => m.provider === provider).length,
    error:provider === "gemini" ? "Could not update " + "y".repeat(260) : "",
  }));
  let snapshots = 0, offline = false, releaseCheck;
  const gate = new Promise(resolve => { releaseCheck = resolve; });
  await context.route("**/*", async route => {
    const req = route.request(), url = new URL(req.url()), p = url.pathname;
    if (url.origin !== origin) {
      errors.push("Unexpected external request");
      return route.abort();
    }
    if (p === "/admin/state") {
      const response = await route.fetch();
      return route.fulfill({response, json:{...await response.json(), local_only:false}});
    }
    if (p === "/admin/workspace") {
      snapshots++;
      if (offline) return route.fulfill({status:503, json:{error:{message:"Status unavailable"}}});
      return route.fulfill({json:{accounts, models, local_only:false}});
    }
    if (p === "/admin/workspace/check") {
      const body = req.postDataJSON();
      checks.push(body);
      if (body.id === local.id) {
        await gate;
        local.status = "ready";
        Object.assign(local.health, {state:"ready", last_success:ago(0), latency_ms:345, check_id:"new-local"});
        return route.fulfill({json:{ok:true, latency_ms:345}});
      }
      api.health.check_id = "new-api";
      return route.fulfill({status:502, json:{error:{message:api.detail, code:"billing_required"}}});
    }
    if (p === "/admin/workspace/send") {
      sends.push(req.postDataJSON());
      if (sends.length === 1) return route.fulfill({json:{text:"The draft outline is ready."}});
      if (sends.length === 2) {
        plan.status = "discovered";
        plan.detail = "You’ve reached your ChatGPT plan limit.";
        Object.assign(plan.health, {state:"issue", action:"usage", checked_at:ago(0)});
        return route.fulfill({status:502, json:{error:{message:plan.detail, code:"subscription_sharing_usage_limit_exceeded"}}});
      }
      plan.status = "blocked";
      plan.detail = "Wait for the next request window.";
      plan.health = {state:"limited", action:"wait", can_check:false, retry_at:ago(-10)};
      return route.fulfill({status:429, json:{error:{message:plan.detail, code:"rate_limit_exceeded"}}});
    }
    if (p.startsWith("/admin/workspace/") || p === "/admin/pin") {
      errors.push("Unexpected action " + p);
      return route.abort();
    }
    return route.continue();
  });
  const el = s => page.locator(s);
  const row = m => el('#chat-options [data-model="' + m.id + '"]');
  const check = m => row(m).locator(".chat-check-reply");
  const shot = async name => {
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth &&
      [...document.querySelectorAll("dialog[open], #chat-options, .chat-pane")].every(e => e.scrollWidth <= e.clientWidth)));
    if (process.env.LLMR_SCREENSHOTS) await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS, name + ".png"), animations:"disabled"});
  };
  await page.goto(origin + "/#token=" + ctl.token + "&page=chat");
  await el("#chat-choose").click();
  assert.match(await row(local).innerText(), /Reply untested/);
  assert.match(await row(old).innerText(), /Outdated/);
  assert.match(await row(plan).innerText(), /821 ms/);
  assert.equal(await check(demo).count() + await check(missing).count(), 0);
  assert(await row(missing).locator(".chat-pick").isDisabled());
  await row(plan).locator(".chat-pick").click();
  await el("#chat-input").fill("Prepare an outline.");
  await el("#chat-send").click();
  await el(".chat-assistant").waitFor();
  const draft = "Keep this draft in my chat.";
  await el("#chat-input").fill(draft);
  await el("#chat-choose").click();
  await el("#chat-options.has-more").waitFor();
  await shot("reliability");
  await page.setViewportSize({width:768,height:1024});
  await shot("reliability-tablet");
  await page.setViewportSize({width:375,height:812});
  await shot("reliability-mobile");
  await el("#chat-options").evaluate(list => { list.scrollTop = list.scrollHeight; });
  await el("#chat-options:not(.has-more)").waitFor();
  await el("#chat-options").evaluate(list => { list.scrollTop = 0; });
  await el("#chat-options.has-more").waitFor();
  await check(plan).press("Enter");
  assert.match(await el("#chat-check-body").innerText(), /ChatGPT plan allowance/);
  await page.keyboard.press("Escape");
  await check(local).click();
  const consent = await el("#chat-check-body").innerText();
  for (const phrase of [local.label, "Ollama", "Reply only OK", "chat history", "retry automatically"]) assert(consent.includes(phrase));
  assert(!consent.includes(draft));
  await shot("reliability-confirm");
  assert.equal(checks.length, 0);
  await el("#chat-check-confirm").evaluate(button => { button.click(); button.click(); });
  await el("#chat-check-status").getByText(/Checking/).waitFor();
  assert.equal(await check(plan).getAttribute("aria-disabled"), "true");
  releaseCheck();
  await row(local).getByText("Replied", {exact:true}).waitFor();
  assert.deepEqual(checks, [{id:local.id, revision:"fixture", confirm:true, check_id:"once-ws_local"}]);
  assert.equal(await el("#chat-choose span").innerText(), plan.label);
  assert.equal(await el("#chat-input").inputValue(), draft);
  assert.equal(await el(".chat-turn").count(), 2);
  await el("#chat-search").fill("claude");
  await el("#chat-options:not(.has-more)").waitFor();
  await check(api).click();
  assert.match(await el("#chat-check-cost").innerText(), /API charges/);
  await el("#chat-check-confirm").click();
  await el("#chat-check-status.failure").waitFor();
  assert.match(await el("#chat-check-status").innerText(), /credits/);
  assert.equal(await row(api).locator(".chat-recovery").getAttribute("href"), "https://platform.claude.com/settings/billing");
  await el("#chat-search").fill("gemini");
  await row(missing).locator(".chat-recovery").click();
  assert.match(await el("#chat-provider-detail").innerText(), /Catalog refresh failed/);
  await shot("reliability-provider");
  await page.keyboard.press("Escape");
  await el("#chat-send").click();
  await el("#chat-error .chat-usage").waitFor();
  assert.equal(await el("#chat-input").inputValue(), draft);
  assert.equal(await el(".chat-turn").count(), 2);
  await shot("reliability-recovery");
  await el("#chat-error button").last().click();
  await page.keyboard.press("Escape");
  assert.equal(sends.length, 2);
  await page.clock.install();
  await el("#chat-send").click();
  await el('#chat-destination [data-state="limited"]').waitFor();
  assert.match(await el("#chat-destination").innerText(), /Wait until/);
  assert(await el("#chat-send").isDisabled());
  plan.detail = "The rate window changed in another chat.";
  await el("#chat-choose").click();
  await row(plan).getByText(plan.detail).waitFor();
  assert.equal(await check(plan).count(), 0);
  const before = snapshots;
  plan.status = "discovered";
  plan.health = {state:"issue", action:"retry", can_check:true, check_id:"after-limit"};
  await page.clock.fastForward(601000);
  await check(plan).waitFor();
  assert.equal(snapshots, before + 1);
  assert.equal(await el("#chat-input").inputValue(), draft);
  offline = true;
  await check(api).click();
  await el("#chat-check-confirm").click();
  await el("#chat-picker-retry").waitFor();
  offline = false;
  await el("#chat-picker-retry").click();
  await el("#chat-picker-retry").waitFor({state:"detached"});
  await page.keyboard.press("Escape");
  await el("#logout").click();
  await el("#login").waitFor();
  assert.equal(await el("#chat-input").inputValue(), "");
  assert.equal(await el("#chat-check-status").textContent(), "");
  assert(await page.evaluate(() => !localStorage.length && !sessionStorage.length));
  assert.equal(checks.length, 3);
  assert.equal(sends.length, 3);
  // Logout may leave an in-flight status poll. Drain its route.fetch
  // before disposing the browser request context.
  await context.unrouteAll({behavior:"wait"});
  assert.deepEqual(errors, []);
  await context.close();
  console.log("Reply consent, isolated checks, draft recovery, rate window and offline recovery passed.");
}

(async () => {
  const browser = await chromium.launch({executablePath:process.env.LLMR_CHROME, headless:true, args:["--disable-background-networking"]});
  try { await run(browser); } finally { await browser.close(); }
})().catch(e => {
  console.error(e.stack.replace(/#token=\S+|(?:admin_|llmr_)[A-Za-z0-9_-]{20,}/g, "[redacted]"));
  process.exitCode = 1;
});
