const assert = require("node:assert/strict");
const path = require("node:path");
const fs = require("node:fs");
const {chromium} = require("playwright-core");

async function exercise(browser) {
  const ctl=JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin="http://127.0.0.1:"+ctl.port;
  const context=await browser.newContext({viewport:{width:1440,height:1170},reducedMotion:"reduce"});
  const page=await context.newPage(),errors=[],posts=[];
  page.setDefaultTimeout(25000);
  page.on("pageerror",err=>errors.push(err.message));
  await context.route("**/*",route=>{
    const req=route.request(),url=new URL(req.url());
    if(url.origin!==origin){errors.push("unexpected egress");return route.abort();}
    if(req.method()==="POST") posts.push(url.pathname);
    return route.continue();
  });
  const el=s=>page.locator(s);
  const fit=async()=>assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"page overflow");

  const shot=async(name)=>{
    if(!process.env.LLMR_SCREENSHOTS)return;
    await el("#toast").waitFor({state:"hidden"});
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),animations:"disabled"});
  };
  await page.goto(origin+"/#token="+ctl.token);
  await el('[data-page="lab"]').click();
  await el("#lab-results").waitFor();
  await el("#lab-tasks-open").focus();
  await page.keyboard.press("Enter");
  await el("#tasks-run").waitFor();
  assert(await el("#lab-results").isHidden());
  assert(await el("#tasks-results").isHidden());
  assert(!posts.includes("/admin/lab/tasks"));
  await el("#tasks-run").click();
  await el("#tasks-results").waitFor();
  assert.match(await el("#tasks-finding").innerText(),/22 of 24/);
  assert.match(await el("#tasks-detail").innerText(),/code-04/);
  assert.match(await el("#tasks-detail").innerText(),/Quota admission/);
  assert.match(await el("#tasks-controls-count").innerText(),/3 \/ 3/);
  assert.equal(await el("#tasks-list button").count(),24);
  await fit();
  await page.evaluate(()=>window.scrollTo(0,0));
  await shot("tasks");
  await page.setViewportSize({width:768,height:1024}); await fit();
  await page.setViewportSize({width:390,height:926}); await fit();
  const scrollTo=async s=>el(s).evaluate(t=>{
    const top=document.querySelector(".sidebar").getBoundingClientRect().height;
    window.scrollBy(0,t.getBoundingClientRect().top-top-20);
  });
  await scrollTo("#tasks-detail");
  await shot("tasks-mobile");
  await el("#tasks-filter").selectOption("problems");
  assert.equal(await el("#tasks-list button").count(),2);
  await el("#tasks-list button").last().focus();
  await page.keyboard.press("Enter");
  assert.match(await el("#tasks-detail").innerText(),/invoice-07/);
  await el("#tasks-filter").selectOption("code");
  assert.equal(await el("#tasks-list button").count(),12);
  assert.match(await el("#tasks-list-count").innerText(), /11\/12/);
  await el("#tasks-filter").selectOption("invoice");
  assert.equal(await el("#tasks-list button").count(),12);
  assert.match(await el("#tasks-list-count").innerText(), /11\/12/);
  await page.setViewportSize({width:375,height:812}); await fit();
  const waiting=page.waitForEvent("download");
  await el("#tasks-export").click();
  const file=await waiting;
  const report=JSON.parse(fs.readFileSync(await file.path(),"utf8"));
  assert.equal(report.schema,"llmr.tasks.v1");
  assert.equal(report.candidate.calls,48);
  assert.equal(report.checks.length,3);
  assert.equal(report.rows.length,24);
  const upload=async value=>el("#tasks-file").setInputFiles({name:"private-path.json",mimeType:"application/json",buffer:Buffer.from(JSON.stringify(value))});
  await upload({...report,key_env:"private-content"});
  await el("#tasks-error").waitFor();
  assert.equal(posts.filter(p=>p.endsWith("tasks/report")).length,0);
  assert(!/private-path|private-content/.test(await el("#lab-whole-tasks").innerText()));
  assert(await el("#tasks-results").isVisible());
  await upload({...report,finding:"forged message",candidate:{...report.candidate,successful:400}});
  await el("#tasks-import-note").waitFor();
  assert.match(await el("#tasks-kind").innerText(),/Imported/);
  assert.match(await el("#tasks-finding").innerText(),/22 of 24/);
  await upload({...report,rows:report.rows.map((p,i)=>i===1?report.rows[0]:p)});
  await el("#tasks-error").waitFor();
  assert.equal(posts.filter(p=>p.endsWith("tasks/report")).length,2);
  const custom={...report,simulated:false,checks:[],candidate:{...report.candidate,name:"First"},baseline:{...report.baseline,name:"Second"}};
  await upload(custom);
  await el("#tasks-controls").waitFor({state:"hidden"});
  assert.match(await el("#tasks-metrics").innerText(), /Candidate/);
  assert(!/Via LLMR|Direct connection/i.test(await el("#tasks-metrics").innerText()));
  const partial={...custom,stopped:"rate_limit",rows:custom.rows.map(({task,title,family})=>{
    const skipped={status:"skipped",first_ms:0,total_ms:0,cost_usd:0,turns:[],edits:0};
    return {task,title,family,candidate:skipped,baseline:skipped};
  })};
  partial.rows[0].candidate={...custom.rows[0].candidate,status:"failed",edits:0,turns:[{...custom.rows[0].candidate.turns[0],complete:false,cost_usd:null}]};
  await upload(partial);
  await el("#tasks-partial").waitFor();
  assert.match(await el("#tasks-partial").innerText(),/rate limit/i);
  assert.match(await el("#tasks-metrics").innerText(),/unknown/i);
  await el("#lab-match-open").click();
  await el("#match-results").waitFor();
  assert(await el("#lab-whole-tasks").isHidden());
  await el("#lab-tasks-open").click();
  await el("#tasks-results").waitFor();
  await el("#lab-overview-open").click();
  await el("#lab-results").waitFor();
  assert(await el("#tasks-export").isHidden());
  assert.equal(posts.filter(p=>p.endsWith("lab/tasks")).length,1);
  assert(posts.every(p=>["/admin/login","/admin/lab/replay","/admin/lab/tasks","/admin/lab/tasks/report","/admin/lab/match"].includes(p)));
  assert.deepEqual(errors,[]);
  console.log("Whole task comparison, recovery, filters, keyboard, view switching, export, report validation and mobile passed.");
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try { await exercise(browser); } finally { await browser.close(); }
})().catch(err=>{console.error(err.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
