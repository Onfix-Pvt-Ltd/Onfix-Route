// Exercise the actual embedded dashboard with isolated loopback providers.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {chromium} = require("playwright-core");

async function exercise(browser) {
  const ctl = JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin = "http://127.0.0.1:" + ctl.port;
  const context = await browser.newContext({viewport:{width:1440,height:960},reducedMotion:"reduce"});
  const page = await context.newPage();
  const errors = [];
  page.setDefaultTimeout(10000);
  page.on("pageerror",e=>errors.push(e.message));
  await context.route("**/*",route=>{
    if (new URL(route.request().url()).origin===origin) return route.continue();
    errors.push("unexpected browser egress");
    return route.abort();
  });
  const el = selector=>page.locator(selector);
  const shot = async name=>{
    if (!process.env.LLMR_SCREENSHOTS) return;
    await el("#toast").waitFor({state:"hidden"});
    await page.evaluate(()=>window.scrollTo(0,0));
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),fullPage:true,animations:"disabled"});
  };
  const results = el("#compare-results .compare-matrix");
  const open = async ()=>{
    await el('[data-page="compare"]').click();
    await el("#compare-title").waitFor();
  };
  await page.goto(origin+"/#token="+ctl.token);
  await el("#overview-title").waitFor();
  await open();
  await el("#compare-demo").click();
  await results.last().waitFor();
  assert.equal(await results.count(),3);
  assert.match(await el("#compare-results").innerText(),/Sample scorecard/);
  await shot("compare");
  await page.setViewportSize({width:375,height:812});
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await shot("compare-mobile");
  await el("#compare-new").click();
  await el("#compare-real").click();
  await el("#compare-challengers input:enabled").first().check();
  await el("#compare-cap").fill("0");
  await el("#compare-preview").click();
  await el("#compare-start").waitFor();
  assert(await el("#compare-start").isDisabled());
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await page.getByRole("button",{name:"Edit setup"}).click();
  await page.setViewportSize({width:1440,height:960});
  await el("#compare-cap").fill("2");
  await el("#compare-preview").click();
  await el("#compare-start").waitFor();
  assert(await el("#compare-start").isEnabled());
  const disclosure = name=>el("#compare summary").filter({hasText:name}).click();
  await disclosure("Could future savings cover this test?");
  await el("#compare-projected-jobs").fill("100");
  await el("#compare-projected-saving").fill("0.5");
  assert.match(await el("#compare-projected-result").innerText(),/covers/);
  await el("#compare-review summary").first().click();
  // The browser dispatches the lazy details toggle after the click.
  await el("#compare-review details details").first().waitFor();
  assert.equal(await el("#compare-review details details").count(),28);
  await el("#compare-start").click();
  await results.last().waitFor();
  assert.match(await el("#compare-results").innerText(),/Comparison scorecard/);
  await page.reload();
  await open();
  await results.last().waitFor();
  assert.match(await el("#compare-results").innerText(),/Small control/);
  await disclosure("Interpreting these estimates");
  await disclosure("Estimate cost per future success");
  await el("#compare-amortized-model").selectOption("0");
  await el("#compare-amortized-jobs").fill("100");
  await el("#compare-amortized-extra").fill("0.01");
  assert.match(await el("#compare-amortized-result").innerText(),/projected per future success/);
  await el("#compare-results summary").filter({hasText:"Inspect per-task outcomes"}).click();
  const filter = page.getByLabel("Filter task outcomes");
  await filter.selectOption("failed");
  assert.match(await filter.innerText(),/failed · 4/);
  await el("#compare-new").click();
  await el("#compare-real").click();
  await el("#compare-suite").selectOption("holdout");
  await el("#compare-challengers input:enabled").first().check();
  await el("#compare-cap").fill("20");
  await el("#compare-file").setInputFiles(process.env.LLMR_BROWSER_CASES);
  await el("#compare-independent").check();
  await el("#compare-preview").click();
  await el("#compare-start").click();
  const button = name=>page.getByRole("button",{name,exact:true});
  await button("Enable shadow forecast").click({timeout:90000});
  await el("#compare-shadow-sample").click();
  const dialog = el("#action-dialog");
  await dialog.waitFor();
  assert.match(await dialog.innerText(),/Extract the supplier invoice/);
  await page.keyboard.press("Escape");
  await dialog.waitFor({state:"hidden"});
  await el("#compare-shadow-sample").click();
  await el("#action-confirm").click();
  await button("Start 1% pilot").click();
  await el("#action-confirm").click();
  await page.getByText("Invoice pilot is active",{exact:true}).waitFor();
  await button("Return to pin").click();
  await page.getByText("New jobs use the pin",{exact:true}).waitFor();
  assert.deepEqual(errors,[]);
  console.log("Passed mobile preflight, cap, cost projection, grading, restore, holdout, shadow consent, limited pilot and rollback.");
}

(async()=>{
  const browser = await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await exercise(browser);} finally {await browser.close();}
})().catch(e=>{console.error(e.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
