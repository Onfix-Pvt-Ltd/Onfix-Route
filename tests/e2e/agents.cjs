// Both CLIs are disposable fixtures. The terminal, desktop server and
// per-turn MCP child are the actual Windows binaries under test.
const {chromium} = require("playwright-core");
const assert = require("node:assert/strict");
const fs = require("node:fs"), path = require("node:path");
const {port,token} = JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
const origin = "http://127.0.0.1:" + port;
const root = process.env.LLMR_TEST_PROJECT;
const shots = process.env.LLMR_SCREENSHOTS;
const marker = path.join(process.env.LLMR_TEST_TOOLS,"api-key");
const desktop = {width:1440,height:960}, mobile = {width:390,height:844};
async function run(browser) {
  const context = await browser.newContext({viewport:desktop,reducedMotion:"reduce"});
  const page = await context.newPage();
  page.setDefaultTimeout(17000);
  const el = id => page.locator("#agents-"+id);
  const click = id => el(id).click();
  const stage = value => page.locator('#agents[data-stage="'+value+'"]').waitFor();
  const account = text => el("tools").filter({hasText:text}).waitFor();
  const ready = () => page.locator("#agents-review:enabled").waitFor();
  const errors = [], starts = [], previews = [];
  await context.addInitScript(()=>Object.defineProperty(navigator,"clipboard",{value:{writeText:async text=>window.testDetails=text}}));
  page.on("pageerror",e=>errors.push(e.message));
  await context.route("**/*",async route=>{
    const request=route.request(), u=new URL(request.url()), p=u.pathname;
    if(u.origin!==origin||/^\/(llmr|v1)\//.test(p)||/^\/admin\/(preview|verify|messages|groups\/send|workspace\/send|studio\/(apply|plan|loop-start|run|collaborate|native-start))$/.test(p)){
      errors.push("unexpected request");return route.abort();
    }
    if(p==="/admin/studio/agents-start") starts.push(Object.keys(request.postDataJSON()).sort());
    if(p==="/admin/studio/agents-preview") previews.push(request.postDataJSON());
    return route.continue();
  });
  const shot=async name=>{
    await page.locator("#toast").waitFor({state:"hidden"});
    const overflow=await page.evaluate(()=>document.documentElement.scrollWidth-innerWidth);
    assert(overflow<=2,name+" overflow "+overflow);
    if(shots) await page.screenshot({path:path.join(shots,"agents-"+name+".png"),fullPage:true,animations:"disabled"});
  };
  const result=async()=>{
    await stage("result");
    assert.equal(await el("report").textContent(),"Decision SABLE AMBER",await el("error").textContent());
    assert((await el("path").textContent()).includes("Proposal SABLE"));
    assert((await el("path").textContent()).includes("Critique AMBER"));
  };
  try {
    await page.goto(origin+"/#token="+token+"&page=agents");
    await stage("setup");
    await account("ChatGPT");
    await account("Claude Pro");
    await click("policy"); await page.locator("#action-confirm").click();
    await el("policy").waitFor({state:"hidden"});
    await click("folders");
    await page.locator("#project-path").fill(root);
    await page.locator("#project-submit").click();
    await page.locator("#project-agents").click();
    await el("folder").filter({hasText:"SeatPlan"}).waitFor();
    await el("task").fill("x".repeat(2001)); assert(await el("review").isDisabled());
    await el("task").fill("Read fixture.txt and recommend how to prevent double bookings.");
    await ready();
    assert(!(await el("connected").isChecked()));
    await shot("desktop");
    await page.setViewportSize(mobile); await shot("mobile"); await page.setViewportSize(desktop);
    await click("review"); await stage("review");
    assert(!starts.length);
    await click("edit");
    await ready(); await click("review"); await click("start"); await result();
    assert.equal(starts.length,1);assert(!fs.existsSync(path.join(root,"demo.txt")));
    await shot("decision");
    await click("new"); await stage("setup");
    await el("task").fill("DiagnosticCase");
    await ready(); await click("review"); await click("start"); await stage("result");
    assert.equal(await el("status").textContent(),"Task failed");
    const issue=el("error").locator(".agents-diagnostic");
    await issue.locator("summary").click();
    const detail=await issue.locator("code").textContent();
    assert(detail.includes("Turn 1")&&detail.includes("Tool fixture_reader")&&detail.includes("Namespace unknown"));
    assert(!detail.includes("private-command")&&!detail.includes("never-include"));
    await issue.locator("button").click();
    assert.equal(await page.evaluate(()=>window.testDetails),detail);
    await shot("diagnostic");
    await page.setViewportSize(mobile); await shot("diagnostic-mobile"); await page.setViewportSize(desktop);
    await click("new"); await stage("setup");
    assert.equal(await issue.count(),0);
    await el("task").fill("Implement a guard for the last seat and review the saved change.");
    await el("lead-claude").locator("..").click();
    await el("workflow-build").locator("..").click();
    await click("connected"); await click("pause");
    await ready(); await click("review");await stage("review");
    assert.equal(previews.at(-1).lead,"claude");assert.equal(previews.at(-1).workflow,"build");
    assert(previews.at(-1).pause&&previews.at(-1).connected);
    await shot("review");
    await click("start");await stage("paused");
    assert.equal(await el("report").textContent(),"Proposal SABLE");
    assert(!fs.existsSync(path.join(root,"demo.txt")));
    await shot("paused");
    await click("continue"); await el("report").filter({hasText:"Critique AMBER"}).waitFor();
    assert.equal(fs.readFileSync(path.join(root,"demo.txt"),"utf8").trim(),"Critique AMBER");
    await click("continue"); await result();
    await click("changes");
    await page.locator("#studio").waitFor();
    await page.locator("#studio-changes-list").filter({hasText:"demo.txt"}).waitFor();
    await page.goto(origin+"/#agents"); await page.reload(); await stage("setup");
    await el("task").fill("WaitCase");
    if(!(await el("connected").isChecked()))await click("connected");
    await ready();await click("review");await click("start");
    await el("detail").filter({hasText:"Task picked up"}).waitFor();
    await el("terminal").locator(".xterm-helper-textarea").waitFor({state:"attached"});
    await page.setViewportSize(mobile);await shot("terminal-mobile");
    await click("stop"); await stage("result");
    assert((await el("status").textContent()).includes("stopped"));
    await page.setViewportSize(desktop);
    await click("new"); await stage("setup");
    fs.writeFileSync(marker,"blocked");
    await page.locator("#agents-refresh:enabled").click();
    await el("reason").filter({hasText:/API/i}).waitFor();
    await el("task").fill("Cannot use API");
    assert(await el("review").isDisabled());
    assert.equal(starts.length,4);
    for(const keys of starts)assert.deepEqual(keys,["cols","id","rows","token"]);
    const state=await (await context.request.get(origin+"/admin/state")).json();
    assert.equal(state.models.length,1);assert.equal(state.pinned,"demo");assert(!state.receipts?.length);
    assert.deepEqual(errors,[]);
    console.log("Native agents passed. Automatic project-only, interactive MCP, paused transfers, Changes, stop, billing guard and responsive views.");
  } catch(e) {
    if(shots)await page.screenshot({path:path.join(shots,"agents-failure.png"),fullPage:true});
    console.error("Status", await el("status").textContent({timeout:700}).catch(()=>"missing"), await el("error").textContent({timeout:700}).catch(()=>"missing"),"JS", errors);
    throw e;
  } finally {await context.close();}
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await run(browser);} finally {await browser.close();}
})().catch(e=>{console.error(e.stack.replace(/#token=\S+/g,"[redacted]"));process.exitCode=1;});
