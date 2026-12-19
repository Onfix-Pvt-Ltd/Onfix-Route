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
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),fullPage:true,animations:"disabled"});
  };
  const step = key => el('#practice[data-step="'+key+'"]').waitFor();
  const status = name => el('#practice[data-status="'+name+'"]').waitFor();
  const next = async (value) => {
    if(value) await el('label.practice-option:has(input[value="'+value+'"])').click();
    await el("#practice-next").click();
  };
  const confirm = async id => {
    page.once("dialog",dialog=>dialog.accept());
    await el(id).click();
  };
  await page.goto(origin+"/#token="+ctl.token);
  await el("#practice-open").waitFor();
  const previous=await el("#dest-label").innerText();
  await el("#practice-open").focus();
  await page.keyboard.press("Enter");
  await status("idle");
  assert(!posts.includes("/admin/practice"));
  const other=await context.newPage();
  await other.goto(origin+"/#practice");
  await other.locator('#practice[data-status="idle"]').waitFor();
  await el("#practice-start").click();
  await step("connect");
  assert.match(await el("#practice-preview").innerText(),/OPENAI_BASE_URL/);
  assert.doesNotMatch(await el("#practice-preview").innerText(),/llmr_[A-Za-z0-9_-]{20,}/);
  await other.locator("#practice-start").click();
  await other.locator("#practice-error").waitFor();
  assert(await other.locator("#practice-start").isDisabled());
  await other.locator("#practice-refresh").click();
  await other.locator('#practice[data-step="connect"]').waitFor();
  await other.close();
  await next();
  await step("explain");
  assert(await el("#practice-next").isDisabled());
  await next("gateway");
  await el("#practice-feedback.is-correction").waitFor();
  await el("#practice-hint").click();
  await el("#practice-hint-panel").waitFor();
  await el('input[value="cedar"]').focus();
  await page.keyboard.press("Space");
  await next();
  await step("add");
  await next("private");
  await step("recover");
  await page.reload();
  await step("recover");
  assert.equal(await el("#practice-destination").innerText(),"Cedar");
  assert.equal(await el("#practice-dest-state").innerText(),"Unavailable");
  await fit();
  await shot("practice");
  for(const width of [1024,768,375,390]){
    await page.setViewportSize({width,height:844});
    await fit();
  }
  await shot("practice-mobile");
  await next("willow");
  await step("undo");
  assert.equal(await el("#practice-destination").innerText(),"Willow");
  await next();
  await status("complete");
  await el("#practice-receipt").waitFor();
  await fit();
  const file = page.waitForEvent("download");
  await el("#practice-export").click();
  const data = fs.readFileSync(await (await file).path(),"utf8");
  assert(!/exercise_|127\.0\.0\.1|llmr_[A-Za-z0-9_-]{20,}/.test(data));
  const report=JSON.parse(data);
  assert.equal(report.schema,"llmr.practice.v1");
  assert.equal(report.restored,true);
  assert.equal(report.wrong_choices,1);
  assert.equal(report.hints,1);
  assert.equal(report.steps.length,5);
  assert(report.steps.every(s=>s.complete && s.evidence));
  await el("#practice-start").click();
  await step("connect");
  await confirm("#practice-stop");
  await status("stopped");
  await confirm("#practice-clear");
  await status("idle");
  await el("#practice-back").click();
  await el("#dest-label").waitFor();
  assert.equal(await el("#dest-label").innerText(),previous);
  assert.deepEqual(errors,[]);
  assert(posts.every(p=>p==="/admin/login" || p==="/admin/practice"),JSON.stringify(posts));
  await context.close();
  console.log("Practice passed including keyboard, stale tab, reload, outage, redacted receipt, stop and clear.");
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try { await exercise(browser); } finally { await browser.close(); }
})().catch(err=>{console.error(err.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
