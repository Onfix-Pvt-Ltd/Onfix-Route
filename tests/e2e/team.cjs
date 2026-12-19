const {chromium}=require("playwright-core");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const root=process.env.LLMR_TEST_FOLDER;
const file=path.join(root,"src","availability.js");
const source=()=>fs.readFileSync(file,"utf8");
const before=source();
const ids=JSON.parse(process.env.LLMR_TEAM_IDS);
const ctl=JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
const base="http://127.0.0.1:"+ctl.port;
const shots=process.env.LLMR_SCREENSHOTS;

async function run(browser){
  const context=await browser.newContext({viewport:{width:1440,height:900},reducedMotion:"reduce"});
  const page=await context.newPage();
  const errors=[], plans=[], approvals=[];
  page.setDefaultTimeout(10000);
  page.on("pageerror",e=>errors.push(e.message));
  const el=s=>page.locator(s);
  const click=s=>el(s).click();
  const pick=value=>el("#studio-routing").selectOption(value);
  const prompt=el("#studio-prompt");
  const turn=el(".studio-group-turn").last();
  const preview=async text=>{
    await prompt.fill(text);
    await click("#studio-send");
    await el("#studio-task-dialog").waitFor();
  };
  const start=async()=>{
    await click("#studio-task-start");
    await turn.locator(".studio-final").waitFor();
    assert.equal(await turn.locator(".studio-team-error").count(),0);
  };
  const choose=async (key,role)=>{
    await el('[data-member-id="'+ids[key]+'"]').check();
    await el('[data-member-role="'+ids[key]+'"]').selectOption(role);
  };
  const shot=async name=>{
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth && document.documentElement.scrollHeight<=innerHeight+3),name+" overflow");
    if(shots) await page.screenshot({path:path.join(shots,name+".png"),animations:"disabled"});
  };
  await context.route("**/*",async route=>{
    const req=route.request(), u=new URL(req.url());
    if(u.origin!==base || /\/projects\/(login|launch|browse|clone)$|\/workspace\/send/.test(u.pathname)){
      errors.push("unexpected destination");return route.abort();
    }
    if(u.pathname==="/admin/projects/tools")return route.fulfill({json:{tools:[]}});
    if(u.pathname==="/admin/studio/plan")plans.push(req.postDataJSON());
    if(/\/studio\/(collaborate|apply|run)$/.test(u.pathname))approvals.push(u.pathname.split("/").pop());
    if(["/admin/projects","/admin/projects/open","/admin/projects/entries"].includes(u.pathname)){
      const response=await route.fetch(),data=await response.json();
      for(const p of data.projects || (data.project?[data.project]:[]))p.path="D:\\Projects\\SmartServe";
      return route.fulfill({response,json:data});
    }
    return route.continue();
  });
  try {
    await page.goto(base+"/#token="+ctl.token+"&page=projects");
    await click("#project-open");
    await el("#project-path").fill(root);
    await click("#project-submit");
    await click("#project-editor");
    await click('#studio-files [data-path="src"]');
    await click('#studio-files [data-path="src/availability.js"]');
    await page.waitForFunction(()=>document.querySelector("#studio-code").value.includes("canSeat"));
    await el("#studio-model").selectOption(ids.willow);
    await prompt.fill("private-manual");
    await pick("auto");
    await el("#studio-group-name").fill("Reservation desk");
    await choose("willow","ui");await choose("swift","performance");await choose("atlas","tests");
    await el("#studio-group-budget").fill("0");
    await shot("team-setup");
    await click("#studio-group-save");
    const first=await el("#studio-group").inputValue();
    assert.equal(await prompt.inputValue(),"");
    await preview("Improve the UI for table capacity.");
    assert.match(await el("#studio-task-body").innerText(),/Willow UI/);
    await click("#studio-task-cancel");
    assert.deepEqual(approvals,[]);
    assert.equal(await prompt.inputValue(),"Improve the UI for table capacity.");
    await preview(await prompt.inputValue());
    await start();
    assert.match(await turn.innerText(),/capacity visible/);
    await el("#studio-use-history").uncheck();
    await preview("Optimize the ranking of tables.");
    assert.deepEqual(plans.at(-1).context.history,[]);
    await click("#studio-task-cancel");
    assert(!await el("#studio-use-history").isChecked());
    await el("#studio-use-history").check();
    await preview("Optimize the ranking of tables.");
    assert.match(await el("#studio-task-body").innerText(),/Swift Core/);
    await start();
    assert.match(await turn.innerText(),/Filter unavailable/);
    await shot("team-auto");
    await pick("team");
    await click("[data-studio-mode=agent]");
    await el("#studio-attach").check();
    await preview("Optimize capacity checks and allow exact-fit bookings. Suggest a test.");
    assert.equal(plans.at(-1).context.history.length,2);
    assert.deepEqual(Object.keys(plans.at(-1).context.document).sort(),["path","text"]);
    await shot("team-review");
    await page.setViewportSize({width:390,height:844});
    await shot("team-review-mobile");
    await page.setViewportSize({width:1440,height:900});
    await click("#studio-shared-content summary");
    assert.equal(await el(".studio-shared-file").textContent(),before);
    assert.equal(await el(".studio-shared-question").count(),2);
    assert.equal(await el(".studio-shared-answer").last().textContent(),"Filter unavailable tables before sorting.");
    await click("#studio-shared-content summary");
    await start();
    assert.equal(await turn.locator('[data-state="completed"]').count(),4);
    assert.equal(await turn.getByRole("button",{name:"Review edit"}).count(),1);
    assert.equal(await turn.getByRole("button",{name:"Review command"}).count(),1);
    assert.deepEqual(approvals,["collaborate","collaborate","collaborate"]);
    assert.equal(source(),before);
    await shot("team");
    await turn.getByText("Read review",{exact:true}).first().click();
    await shot("team-detail");
    await page.setViewportSize({width:390,height:844});
    await click('[data-studio-pane="assistant"]');
    await el("#studio-messages").evaluate(e=>e.scrollTop=e.scrollHeight);
    await shot("team-mobile");
    await turn.getByRole("button",{name:"Review command"}).click();
    await el("#studio-review").waitFor();
    assert.equal(await el("#studio-diff").textContent(),"node --test tests/availability.test.cjs");
    await click("#studio-reject");
    await page.setViewportSize({width:1440,height:900});
    await turn.getByRole("button",{name:"Review edit"}).click();
    await click("#studio-apply");
    await page.waitForFunction(()=>document.querySelector("#studio-code").value.includes("table.seats >= guests"));
    assert.equal(source(),before.replace("seats > guests","seats >= guests"));
    await preview("Check the proposed edit status.");
    const receipt=plans.at(-1).context.history.at(-1).answer;
    assert.match(receipt,/Edit: applied/);
    assert.match(receipt,/Command: rejected/);
    assert(!receipt.includes("node --test") && !receipt.includes("seats >= guests"));
    await click("#studio-task-cancel");
    await prompt.fill("draft for the first group");
    await click("#studio-group-add");
    await el("#studio-group-name").fill("Independent test lab");
    await choose("atlas","tests");await choose("swift","performance");
    await click("#studio-group-save");
    assert.equal(await el(".studio-group-turn").count(),0);
    await preview("Stop this test task");
    await click("#studio-task-start");
    await turn.locator('[data-state="running"]').waitFor();
    await page.waitForTimeout(250);
    await click("#studio-stop");
    await turn.getByText(/Task stopped/).waitFor();
    assert.equal(await prompt.inputValue(),"Stop this test task");
    await el("#studio-group").selectOption(first);
    assert.equal(await prompt.inputValue(),"draft for the first group");
    assert.equal(await el(".studio-final").count(),3);
    await click("#studio-back");await click("#project-editor");
    await el("#studio-model option").first().waitFor({state:"attached"});
    assert.equal(await prompt.inputValue(),"draft for the first group");
    await pick("manual");
    assert.equal(await prompt.inputValue(),"private-manual");
    assert.equal(await el(".studio-group-turn").count(),0);
    await click("#studio-back");await click("#logout");
    await el("#login").waitFor();
    assert.equal(await el("#studio-group").textContent(),"");
    assert.equal(await el("#studio-messages").textContent(),"");
    assert(await page.evaluate(()=>!localStorage.length && !sessionStorage.length));
    assert.deepEqual(approvals,["collaborate","collaborate","collaborate","apply","collaborate"]);
    assert.deepEqual(errors,[]);
    console.log("Automatic role changes, shared handoff, three-model review, group isolation, stop, approval and mobile UI passed.");
  }catch(error){
    if(shots)await page.screenshot({path:path.join(shots,"team-debug.png")});
    console.error(errors,await el("#studio-messages").innerText().catch(()=>""));
    throw error;
  }finally{await context.close();}
}

(async()=>{
  await require("./team-protocol.cjs")();
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await run(browser);}finally{await browser.close();}
})().catch(e=>{console.error(e.stack.replace(/#token=\S+|(?:admin_|llmr_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
