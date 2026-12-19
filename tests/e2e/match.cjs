const assert = require("node:assert/strict");
const path = require("node:path");
const fs = require("node:fs");
const {chromium} = require("playwright-core");

async function exercise(browser) {
  const ctl=JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin="http://127.0.0.1:"+ctl.port;
  const context=await browser.newContext({viewport:{width:1440,height:1190},reducedMotion:"reduce"});
  const page=await context.newPage(),errors=[],posts=[];
  page.setDefaultTimeout(9000);
  page.on("pageerror",err=>errors.push(err.message));
  await context.route("**/*",route=>{
    const req=route.request(),url=new URL(req.url());
    if(url.origin!==origin){errors.push("unexpected egress");return route.abort();}
    if(req.method()==="POST") posts.push(url.pathname);
    return route.continue();
  });
  const el=s=>page.locator(s);
  const fit=async()=>assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"page overflow");
  const waitMatch=async()=>{
    await el("#match-results").waitFor();
    assert(await el("#lab-results").isHidden());
    assert(await el("#match-export").isEnabled());
    assert(await el("#lab-export").isHidden());
    assert.equal(await el("#match-outcomes button").count(),4);
    await fit();
  };
  const shot=async name=>{
    if(!process.env.LLMR_SCREENSHOTS)return;
    await el("#toast").waitFor({state:"hidden"});
    if(name.endsWith("-mobile")) await el("#match-result-title").evaluate(t=>{
      const y=document.querySelector(".sidebar").getBoundingClientRect().height;
      window.scrollBy(0,t.getBoundingClientRect().top-y-22);
    }); else await page.evaluate(()=>window.scrollTo(0,0));
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),animations:"disabled"});
  };
  const download=async selector=>{
    const waiting=page.waitForEvent("download");
    await el(selector).click();
    const file=await waiting;
    return JSON.parse(fs.readFileSync(await file.path(),"utf8"));
  };
  await page.goto(origin+"/#token="+ctl.token);
  await el('[data-page="lab"]').click();
  await el("#lab-results").waitFor();
  assert.equal(posts.filter(p=>p==="/admin/lab/match").length,0);
  await el("#lab-match-open").focus();
  await page.keyboard.press("Enter");
  await waitMatch();
  assert.match(await el("#match-kind").innerText(),/simulated/i);
  assert.match(await el("#match-report-meta").innerText(),/300 paired/);
  await shot("match");
  await page.setViewportSize({width:768,height:1024});
  await fit();
  await page.setViewportSize({width:390,height:926});
  await fit();
  await shot("match-mobile");
  await el("#match-outcomes button.candidate_only").click();
  assert.equal(await el("#match-filter").inputValue(),"candidate_only");
  assert.equal(await el("#match-task-rows tr").count(),4);
  const reason=el("#match-task-rows details").first();
  await reason.locator("summary").focus();
  await page.keyboard.press("Enter");
  assert(await reason.evaluate(el=>el.open));
  await page.keyboard.press("Enter");
  assert(!await reason.evaluate(el=>el.open));
  await el("#match-filter").selectOption("all");
  await el("#match-next").click();
  assert.match(await el("#match-page-info").innerText(),/21/);
  await el("#match-prev").click();
  await el("#match-budget").fill("0.5");
  assert(await el("#match-results").isHidden() && await el("#match-export").isDisabled());
  await el("#match-candidate").selectOption("learned");
  await el("#match-baseline").selectOption("fixed");
  await el("#match-run").click();
  await waitMatch();
  await el("#match-budget-results").waitFor();
  const report=await download("#match-export");
  assert.equal(report.budget.limit_usd,0.5);
  assert.equal(report.candidate_key,"learned");
  assert.equal(report.baseline_key,"fixed");
  assert.equal(report.rows.length,300);
  assert(!("group" in report.rows[0]));
  await el("#match-worksheet-open").click();
  const sheet=await download("#match-template");
  assert.equal(sheet.matrix_id,report.matrix_id);
  assert.equal(sheet.decisions.length,300);
  assert(!("correct" in sheet.decisions[0]));
  const upload=async text=>{
    await el("#match-file").setInputFiles({name:"private-file-name.json",mimeType:"application/json",buffer:Buffer.from(text)});
    await el("#match-run").click();
  };
  sheet.router="Review control";
  sheet.version="v1";
  sheet.decisions.forEach((d,i)=>Object.assign(d,{status:i===0?"unsupported":i===1?"failed":"routed",model:i<2?"":sheet.models[1],decision_ms:i?1:0,decision_usd:0,extra_calls:0}));
  await upload(JSON.stringify(sheet).replace('"task":','"task":"sensitive-input","task":'));
  await el("#match-error").waitFor();
  assert(!/sensitive-input|private-file-name/.test(await el("#lab-match").innerText()));
  assert(await el("#match-results").isHidden());
  await upload(JSON.stringify(sheet));
  await waitMatch();
  assert.match(await el("#match-report-meta").innerText(),/299 paired/);
  assert.match(await el("#match-coverage").innerText(),/1 unsupported/);
  const imported=await download("#match-export");
  assert.equal(imported.failed,1);
  assert.equal(imported.overall.baseline.model_calls,298);
  assert(!("file_json" in imported));
  await el("#lab-family").selectOption("invoice");
  assert(await el("#match-results").isHidden());
  assert(await el("#match-run").isDisabled());
  assert.equal(await el("#match-file").inputValue(),"");
  await el("#lab-run").click();
  await el("#match-run").click();
  await waitMatch();
  assert.match(await el("#match-report-meta").innerText(),/180 paired/);
  await el("#lab-overview-open").click();
  await el("#lab-results").waitFor();
  assert(await el("#match-export").isHidden());
  await fit();
  assert(posts.every(p=>["/admin/login","/admin/lab/replay","/admin/lab/template","/admin/lab/match"].includes(p)));
  assert.deepEqual(errors,[]);
  console.log("Passed paired replay, keyboard, task filters, budget, worksheet, exports, malformed import, scenario invalidation and mobile checks.");
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try { await exercise(browser); } finally { await browser.close(); }
})().catch(err=>{console.error(err.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
