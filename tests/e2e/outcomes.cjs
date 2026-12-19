// Isolated gateway, synthetic evidence and no inference.
const assert = require("node:assert/strict");
const path = require("node:path");
const { chromium } = require("playwright-core");
const origin = process.env.LLMR_TEST_ORIGIN;

async function exercise(browser) {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 1130 }, reducedMotion: "reduce" });
  const page = await ctx.newPage(), errors = [], writes = [];
  page.setDefaultTimeout(8000);
  page.on("pageerror", e => errors.push(e.message));
  await ctx.route("**/*", route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== origin) { errors.push("unexpected egress"); return route.abort(); }
    if (req.method() === "POST" && url.pathname !== "/admin/login") writes.push(url.pathname);
    return route.continue();
  });
  const el = s => page.locator(s);
  const visible = s => el(s).waitFor();
  const match = (s, text) => el(s).filter({ hasText: text }).waitFor();
  const fit = async () => assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "page overflow");
  async function shot(name) {
    if (!process.env.LLMR_SCREENSHOTS) return;
    await el("#toast").waitFor({state:"hidden"});
    await page.evaluate(() => scrollTo(0,0));
    await page.screenshot({ path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"), animations:"disabled" });
  }
  const confirm = async () => {
    await el("#action-confirm").click();
    await el("#action-dialog").waitFor({state:"hidden"});
  };
  async function issue() {
    await el("#outcomes-issue").click();
    await match("#action-body","invoice-v1");
    await confirm();
    await visible("#outcomes-key-dialog");
    assert(await el("#outcomes-key-copy").isDisabled());
    assert(!(await page.content()).includes("grade_"));
    await el("#outcomes-key-reveal").click();
    const key = await el("#outcomes-key-text").innerText();
    assert(key.startsWith("grade_") && key.length>30);
    await fit();
    await page.keyboard.press("Escape");
    await el("#outcomes-key-dialog").waitFor({state:"hidden"});
    assert(!(await page.content()).includes(key));
    assert(!await page.evaluate(k=>JSON.stringify([localStorage, sessionStorage]).includes(k),key));
    return key;
  }
  async function grade(key,result,status) {
    const res = await ctx.request.post(origin+"/llmr/v1/outcomes",{
      headers:{ Authorization:"Bearer "+key },
      data:{ decision_id:"dec_browser_0", task_id:"task-zero", evaluator_version:"invoice-v1",result }
    });
    assert.equal(res.status(),status);
    return res.json();
  }
  await page.goto(origin+"/#token="+process.env.LLMR_TEST_LOGIN);
  await el('[data-page="rollout"]').click();
  await el("#rollout-open-outcomes").click();
  await match("#outcomes-reviewed","1");
  await match("#outcomes-unhelpful","1");
  await match("#outcomes-operator","1");
  await match("#outcomes-pending","1");
  await el("#outcomes-demo").click();
  await match("#outcomes-reviewed","45");
  await match("#outcomes-graded","35");
  assert(await el("#outcomes-issue").isHidden() && await el("#outcomes-revoke").isHidden());
  await fit();
  await shot("outcomes");
  await el("#outcomes-source-filter").selectOption("rating");
  await el("#outcomes-result-filter").selectOption("unhelpful");
  assert.equal(await el("#outcomes-rows tbody tr").count(),2);
  await el("#outcomes-source-filter").selectOption("all");
  await el("#outcomes-result-filter").selectOption("all");
  await el("#outcomes-next").click();
  await match("#outcomes-log-page","13");
  await page.setViewportSize({width:768,height:1024});
  await fit();
  await page.setViewportSize({width:390,height:940});
  await fit();
  await shot("outcomes-mobile");
  const oldURL=page.url();
  await el("#outcomes-jump-examples").click();
  assert.equal(page.url(),oldURL);
  assert(await el("#outcomes-integration-title").evaluate(h=>document.activeElement===h && h.getBoundingClientRect().top >= 0 && h.getBoundingClientRect().bottom < innerHeight));
  await el("#outcomes-exit").click();
  await match("#outcomes-reviewed","1");
  await el("#outcomes-issue").focus();
  await page.keyboard.press("Enter");
  await visible("#action-dialog");
  await page.keyboard.press("Escape");
  await el("#action-dialog").waitFor({state:"hidden"});
  assert.deepEqual(writes,[]);
  const first=await issue();
  await match("#outcomes-issue","Rotate");
  assert((await grade(first,"correct",200)).counted);
  await el("#outcomes-refresh").click();
  await match("#outcomes-reviewed","2");
  await match("#outcomes-graded","1");
  assert(await el("#outcomes-evaluator-version").evaluate(el=>el.readOnly));
  const second=await issue();
  assert(first!==second);
  await grade(first,"incorrect",401);
  assert((await grade(second,"incorrect",200)).paused);
  await el("#outcomes-refresh").click();
  await match("#outcomes-mode",/paused/i);
  await match("#outcomes-reviewed","1");
  assert(await el("#outcomes-issue").isHidden());
  await el("#outcomes-revoke").click();
  await confirm();
  await el("#outcomes-revoke").waitFor({state:"hidden"});
  await grade(second,"incorrect",401);
  await page.reload();
  await match("#outcomes-mode",/paused/i);
  await fit();
  assert.deepEqual(writes,["/admin/outcomes/issue","/admin/outcomes/issue","/admin/outcomes/revoke"]);
  assert.deepEqual(errors,[]);
  console.log("Passed simulation, filters, keyboard cancellation, one-time reveal, rotation, grade, correction and revocation.");
}

(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await exercise(browser);} finally {await browser.close();}
})().catch(err=>{console.error(err.message.replace(/#token=\S+|(?:llmr_|admin_|grade_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
