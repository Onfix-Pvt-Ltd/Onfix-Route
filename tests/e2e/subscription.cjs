const {chromium} = require("playwright-core");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const ctl = JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
const base = "http://127.0.0.1:" + ctl.port;
const shots = process.env.LLMR_SCREENSHOTS;

async function run(browser) {
  const context=await browser.newContext({viewport:{width:1440,height:900},reducedMotion:"reduce"});
  const page=await context.newPage();
  page.setDefaultTimeout(8000);
  const el=s=>page.locator(s);
  const click=s=>el(s).click();
  const errors=[], starts=[], reviews=[], rejected=[];
  const tools=["claude","codex"].map((name,i)=>({name,installed:true,can_launch:true,state:"signed_in",billing:i?"ChatGPT":"Claude Pro"}));
  let scenario="missing",id,checks=0,failNext=false;
  page.on("pageerror",e=>errors.push(e.message));
  const waitReady=()=>el("#pair-launch:enabled").waitFor();
  const shot=async name=>{
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),name+" viewport overflow");
    assert(await el("#pair-panel").evaluate(e=>e.scrollWidth<=e.clientWidth+2),name+" panel overflow");
    if(shots)await page.screenshot({path:path.join(shots,name+".png"),animations:"disabled"});
  };
  await context.route("**/*",async route=>{
    const req=route.request(),u=new URL(req.url()),p=u.pathname;
    if(u.origin!==base || /\/projects\/(login|launch|browse|clone)|\/workspace\/send|\/studio\/(plan|run|apply|collaborate)|^\/v1/.test(p)){
      errors.push("unexpected destination");return route.abort();
    }
    if(p==="/admin/projects/tools")return route.fulfill({json:{tools}});
    if(p==="/admin/studio/reject"){
      const data=req.postDataJSON();
      assert.equal(data.id,id);
      assert.match(data.token,/^review_/);
      rejected.push(data.token);
      return route.continue();
    }
    if(p.startsWith("/admin/projects/pair-")){
      const data=req.postDataJSON();
      assert.equal(data.id,id);
      if(p.endsWith("-check")){
        assert.deepEqual(data,{id});
        checks++;
        const ready=["ready","manual"].includes(scenario), missing=scenario==="missing";
        const list=structuredClone(tools);
        if(scenario==="api")list[1].billing="API key";
        return route.fulfill({json:{tools:list,node:"ready",plugin:missing?"missing":"ready",can_launch:scenario!=="manual",ready,can_install:missing,
          reason:ready?"":missing?"Install the official Codex plugin for Claude Code to connect your accounts.":"Codex is using an API key. Switch to ChatGPT in the CLI and check again."}});
      }
      if(p.endsWith("-review")){
        assert.deepEqual(Object.keys(data).sort(),["action","id"]);
        reviews.push(data);
        return route.continue(); // real, session-bound server confirmation
      }
      if(p.endsWith("-start")){
        assert.deepEqual(Object.keys(data).sort(),["action","id","token"]);
        assert.match(data.token,/^review_/);
        assert.equal(data.action,reviews.at(-1).action);
        starts.push(data.action);
        if(data.action==="install")scenario="ready";
        if(failNext){failNext=false;return route.fulfill({status:409,json:{error:{message:"Sign in to Codex again."}}});}
        return route.fulfill({json:{ok:true}});
      }
      errors.push("unknown pair operation");return route.abort();
    }
    if(["/admin/projects","/admin/projects/open","/admin/projects/entries"].includes(p)){
      const response=await route.fetch(),data=await response.json();
      for(const project of data.projects || (data.project?[data.project]:[])){
        project.path="D:\\Projects\\SmartServe";id=project.id;
      }
      return route.fulfill({response,json:data});
    }
    return route.continue();
  });
  try {
    await page.goto(base+"/#token="+ctl.token+"&page=projects");
    await click("#project-open");
    await el("#project-path").fill(process.env.LLMR_TEST_FOLDER);
    await click("#project-submit");
    await click("#project-mode-pair");
    await el("#pair-install:enabled").waitFor();
    assert.equal(await el("#pair-launch").isDisabled(),true);
    await shot("pair-setup");
    await click("#pair-install");
    await el("#pair-confirm:enabled").waitFor();
    assert.match(await el("#pair-dialog").innerText(),/openai\/codex-plugin-cc/);
    await page.keyboard.press("Escape");
    assert.deepEqual(starts,[]);
    await click("#pair-install");
    await click("#pair-confirm");
    await waitReady();
    assert.equal(rejected.length,1);
    assert.deepEqual(starts,["install"]);
    scenario="api";
    await click("#pair-refresh");
    await el("#pair-status").filter({hasText:"API key"}).waitFor();
    assert(await el("#pair-launch").isDisabled());
    scenario="manual";
    await click("#pair-refresh");
    await el("#pair-status").filter({hasText:"Start manually"}).waitFor();
    assert(await el("#pair-launch").isDisabled());
    scenario="ready";
    await click("#pair-refresh");
    await waitReady();
    await click("#project-mode-chat");
    await click("#project-mode-pair");
    await waitReady();
    assert.match(await el("#pair-command").innerText(),/\/codex:review/);
    await shot("pair");
    await click("#pair-launch");
    await el("#pair-confirm:enabled").waitFor();
    assert.match(await el("#pair-dialog").innerText(),/SmartServe/);
    assert.match(await el("#pair-dialog").innerText(),/extra costs/);
    await shot("pair-confirm");
    await click("#pair-cancel");
    assert.deepEqual(starts,["install"]);
    await click("#pair-launch");
    await click("#pair-confirm");
    await el("#pair-result").filter({hasText:"Terminal opened"}).waitFor();
    await click('label:has(#pair-workflow-challenge)');
    assert.match(await el("#pair-command").innerText(),/read-only/);
    failNext=true;
    await click("#pair-launch");
    await click("#pair-confirm");
    await el("#pair-result").filter({hasText:"Sign in to Codex"}).waitFor();
    assert(await el("#pair-launch").isDisabled());
    await click("#pair-refresh");await waitReady();
    await click('label:has(#pair-workflow-delegate)');
    assert.match(await el("#pair-description").innerText(),/permission/);
    await click("#pair-launch");
    await click("#pair-confirm");
    await el("#pair-result").filter({hasText:"Terminal opened"}).waitFor();
    assert.deepEqual(starts,["install","review","challenge","delegate"]);
    await click("#project-editor");
    await el("#studio-routing").selectOption("team");
    await click("#studio-group-cancel");
    await click("#studio-open-pair");
    await waitReady();
    await click("#project-editor");
    await click("#studio-group-add");
    await click("#studio-dialog-pair");
    await waitReady();
    await page.setViewportSize({width:390,height:844});
    await el("#project-mode-chat").evaluate(e=>{e.scrollIntoView({block:"start"});window.scrollBy(0,-100)});
    await shot("pair-mobile");
    await click('label:has(#pair-workflow-challenge)');
    await el("#pair-panel").evaluate(e=>e.scrollIntoView({block:"start"}));
    await shot("pair-challenge-mobile");
    await click("#pair-launch");await el("#pair-confirm:enabled").waitFor();
    await shot("pair-confirm-mobile");await click("#pair-cancel");
    await page.setViewportSize({width:375,height:812});
    await click('label:has(#pair-workflow-delegate)');
    assert(await el("#pair-panel").evaluate(e=>e.scrollWidth<=e.clientWidth+2));
    assert(checks>=5 && checks<=10);
    assert.deepEqual(errors,[]);
    console.log("Subscription setup, API blocking, approvals, handoffs, editor link and mobile passed.");
  }catch(e){
    if(shots)await page.screenshot({path:path.join(shots,"pair-debug.png")});
    console.error(errors,await el("#pair-result").innerText().catch(()=>""));
    throw e;
  }finally{await context.close();}
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try{await run(browser);}finally{await browser.close();}
})().catch(e=>{console.error(e.stack.replace(/#token=\S+|(?:admin_|llmr_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
