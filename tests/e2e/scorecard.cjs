const assert = require("node:assert/strict");
const path = require("node:path");
const fs = require("node:fs");
const {chromium} = require("playwright-core");

async function exercise(browser) {
  const ctl=JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin="http://127.0.0.1:"+ctl.port;
  const context=await browser.newContext({viewport:{width:1440,height:1160},reducedMotion:"reduce"});
  const page=await context.newPage(),errors=[],posts=[],requests=[];
  page.setDefaultTimeout(25000);
  page.on("pageerror",err=>errors.push(err.message));
  await context.route("**/*",route=>{
    const req=route.request(),url=new URL(req.url());
    if(url.origin!==origin){errors.push("unexpected egress");return route.abort();}
    if(req.method()==="POST") posts.push(url.pathname);
    if(url.pathname==="/admin/lab/scorecard")requests.push(req.postDataJSON());
    return route.continue();
  });
  const el=s=>page.locator(s);
  const fit=async()=>assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"page overflow");

  const shot=async(name)=>{
    if(!process.env.LLMR_SCREENSHOTS)return;
    await el("#toast").waitFor({state:"hidden"});
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),fullPage:true,animations:"disabled"});
  };
  const ready=async()=>{await el("#scorecard-results").waitFor();await fit();};
  const download=async()=>{
    const action=page.waitForEvent("download");
    await el("#scorecard-export").click();
    const file=await action;
    const raw=fs.readFileSync(await file.path(),"utf8");
    assert(!raw.includes(ctl.token) && !raw.includes("127.0.0.1") && !raw.includes('"observation":') && !raw.includes("decisions\":"));
    return JSON.parse(raw);
  };
  await page.goto(origin+"/#token="+ctl.token);
  await el('[data-page="lab"]').click();
  await el("#lab-results").waitFor();
  await el("#lab-scorecard-open").focus();
  await page.keyboard.press("Enter");
  await ready();
  assert(await el("#lab-results").isHidden());
  assert.equal(requests.length,1);
  assert(!requests[0].preset);
  assert.equal(await el("#scorecard-checks details").count(),11);
  await el("#scorecard-checks summary").first().focus();
  await page.keyboard.press("Enter");
  await el("#scorecard-checks details[open]").waitFor();
  await el("#scorecard-checks summary").first().click();
  await el("#scorecard-comparisons summary").first().click();
  await el("#scorecard-comparisons .sc-family summary").first().click();
  await el("#scorecard-comparisons .sc-adjusted-bound").first().waitFor();
  await el("#scorecard-comparisons summary").first().click();
  await el("#scorecard-budget").fill("1");
  assert(await el("#scorecard-export").isDisabled());
  await el("#scorecard-measure").click();
  await el(".sc-chart").waitFor();
  await ready();
  assert.equal(requests.length,2);
  assert.equal(requests[1].preset,"quick");
  const report=await download();
  assert.equal(report.comparisons[0].budget.limit_usd,1);
  assert.equal(report.latency.valid,true);
  assert.equal(report.latency.gateway.attempts,100);
  assert.equal(report.schema,"llmr.scorecard.v1");
  await page.evaluate(()=>window.scrollTo(0,0));
  await shot("scorecard");
  for(const width of [1024,768,375,390]){
    await page.setViewportSize({width,height:844});
    await fit();
  }
  await shot("scorecard-mobile");
  await el("#scorecard-jump-results").click();
  assert(await el("#scorecard-verdict").evaluate(n=>n===document.activeElement));
  await el("#scorecard-jump-latency").click();
  assert(await el("#scorecard-latency-title").evaluate(n=>n===document.activeElement));
  assert(await el("#scorecard-checks .sc-check-status.inconclusive").count()>=2);
  await el("#scorecard-evidence summary").click();
  await el("#scorecard-whole-file").setInputFiles("../../bench/results/windows-whole-tasks.json");
  await el("#scorecard-study-file").setInputFiles("../../examples/usability.json");
  await el('#scorecard-incidents input[value="cap"]').check();
  await fit();
  await el("#scorecard-run").click();
  await ready();
  assert.equal(await el("#scorecard-verdict").innerText(),"Stop and investigate");
  const blocked=await download();
  assert.equal(blocked.whole.passed_checks,3);
  assert.equal(blocked.study.recorded_visits,0);
  assert.equal(blocked.latency,null);
  await el("#scorecard-study-file").setInputFiles({name:"wrong.json",mimeType:"application/json",buffer:Buffer.from('{"status":"private-test-value"}')});
  await el("#scorecard-run").click();
  await el("#scorecard-error").waitFor();
  assert(!(await el("#scorecard-error").innerText()).includes("private-test-value"));
  assert(await el("#scorecard-export").isDisabled());
  await el("#scorecard-study-remove").click();
  await el("#scorecard-reset").click();
  await el("#scorecard-candidate").selectOption("learned");
  await el("#scorecard-run").click();
  await ready();
  assert.equal(requests.at(-1).candidate,"learned");
  assert(!requests.at(-1).incidents && !requests.at(-1).study_json && !requests.at(-1).whole_json);
  assert.equal(requests.filter(r=>r.preset).length,1);
  await el("#lab-tasks-open").click();
  await el("#tasks-run").waitFor();
  assert(await el("#scorecard-results").isHidden());
  const refresh = page.waitForResponse(res=>res.url()===origin+"/admin/lab" && res.request().method()==="GET");
  const priorRuns=requests.length;
  await el("#lab-scorecard-open").click();
  await refresh;
  await ready();
  await el("#scorecard-export:enabled").waitFor();
  assert.equal(requests.length,priorRuns);
  assert.equal((await download()).candidate,"learned");
  assert.deepEqual(errors,[]);
  assert(posts.every(p=>["/admin/login","/admin/lab/replay","/admin/lab/scorecard"].includes(p)),JSON.stringify(posts));
  await context.close();
  console.log("Scorecard, keyboard, cost cap, controls, local latency, evidence, export, error recovery and compact layouts passed.");
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try { await exercise(browser); } finally { await browser.close(); }
})().catch(err=>{console.error(err.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
