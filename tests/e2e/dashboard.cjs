// The Go test harness creates a fresh, temporary gateway and fixture provider.
// This browser can talk only to that gateway. No user profile or live keys.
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
  page.setDefaultTimeout(6000);
  page.on("pageerror",e=>errors.push(e.message));
  await context.route("**/*",route=>{
    if (new URL(route.request().url()).origin===origin) return route.continue();
    errors.push("unexpected browser egress");
    return route.abort();
  });
  const shot = async name=>{
    const dir = process.env.LLMR_SCREENSHOTS;
    if (!dir) return;
    await page.locator("#toast").waitFor({state:"hidden"});
    await page.screenshot({path:path.join(dir,name+".png"),fullPage:true,animations:"disabled"});
  };
  const go = async name=>{
    await page.locator('[data-page="'+name+'"]').click();
    await page.locator("#"+name).waitFor();
  };
  const button = name=>page.getByRole("button",{name,exact:true});
  const confirm = async ()=>{
    await page.locator("#action-confirm").click();
    await page.locator("#action-dialog").waitFor({state:"hidden"});
  };
  await page.goto(origin+"/#token="+ctl.token);
  await page.locator("#overview-title").waitFor();
  assert(!page.url().includes(ctl.token));
  assert.equal(await page.evaluate(()=>localStorage.length),0);
  await shot("overview");
  await page.setViewportSize({width:390,height:844});
  await shot("mobile");
  for (const name of ["connect","models","codex","claude","compare","rollout","lab","activity","outcomes","overview"]) {
    await go(name);
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth), name+" overflows");
  }
  await page.setViewportSize({width:1440,height:960});
  await page.locator("#preview").click();
  await page.locator("#test-result").getByText(/No requests sent/i).first().waitFor();
  await page.locator("#send-test").click();
  await page.locator("#test-result").getByText(/Simulated response complete/i).waitFor();
  await page.locator("#send-test").click();
  await page.locator("#stop-test").click();
  await page.locator("#send-test").waitFor();
  await page.locator('#setup-next[data-action="add"]').click();
  await page.locator("#model-dialog").waitFor();
  await page.locator("#kind").selectOption("custom");
  await page.locator("#model-label").fill("Workstation");
  await page.locator("#model-id").fill("test/model");
  await page.locator("#model-url").fill(process.env.LLMR_FIXTURE);
  await page.locator("#save-model").click();
  await button("Verify").waitFor();
  assert(await button("Use model").isDisabled());
  await go("overview");
  await page.locator('#setup-next[data-action="models"]').click();
  await page.locator("#models").waitFor();
  await button("Verify").click();
  await confirm();
  await button("Use model").click();
  await confirm();
  await go("overview");
  await page.locator('#setup-next[data-action="test"]').click();
  assert(await page.locator("#test-prompt").evaluate(el=>document.activeElement===el));
  await page.locator("#test-prompt").fill("do-not-store-this-text");
  await page.locator("#send-test").click();
  await page.locator("#test-result").getByText("Local reply",{exact:true}).waitFor();
  await page.locator("#test-result").getByText(/decision receipt/i).first().waitFor();
  await page.locator('#setup-next[data-action="connect"]').click();
  await page.locator("#connect").waitFor();
  await go("activity");
  assert(!(await page.locator("#activity").innerText()).includes("do-not-store-this-text"));
  await page.locator("#activity details summary").first().click();
  await go("connect");
  await page.locator("#tab-js").click();
  assert((await page.locator("#snippet").innerText()).includes(origin));
  await page.locator("#key-reveal").click();
  await page.waitForFunction(()=>document.querySelector("#key-text").innerText.includes("llmr_"));
  await page.locator("#key-reveal").click();
  await go("overview");
  await page.locator("#overview-undo").click();
  await confirm();
  await page.locator("#route-map").getByText("Demo model",{exact:true}).waitFor();
  await go("codex");
  await shot("codex");
  await page.setViewportSize({width:390,height:844});
  await shot("codex-mobile");
  await page.setViewportSize({width:1440,height:960});
  if (process.env.LLMR_INSTALLED === "true") {
    await button("Add Responses model").click();
    assert.equal(await page.locator("#model-protocol").inputValue(), "responses");
    await page.locator("#kind").selectOption("custom");
    await page.locator("#model-label").fill("Local editor");
    await page.locator("#model-id").fill("native/model");
    await page.locator("#model-url").fill(process.env.LLMR_NATIVE);
    await page.locator("#model-dialog .pricing summary").first().click();
    await page.locator("#input-rate").fill("1");
    await page.locator("#output-rate").fill("2");
    await page.locator("#limit-fields summary").click();
    await page.locator("#budget-usd").fill("1");
    await page.locator("#output-limit").fill("256");
    await page.locator("#deadline-seconds").fill("120");
    await page.locator("#gpu-group").fill("laptop");
    await page.locator("#save-model").click();
    await page.locator("#codex-options").getByRole("button",{name:"Verify"}).click();
    await confirm();
    await page.locator("#codex-options").getByRole("button",{name:"Use model"}).click();
    await confirm();
    await button("Connect Codex").click();
    await confirm();
    await button("Disconnect profile").waitFor();
    await page.getByText("Connected",{exact:true}).first().waitFor();
    await shot("codex-connected");
    await go("connect");
    assert((await page.locator("#snippet").innerText()).includes("responses"));
    await go("overview");
    await page.locator("#preview").click();
    await page.locator("#test-result").getByText(/No requests sent/i).first().waitFor();
    await page.locator("#send-test").click();
    await page.locator("#test-result").getByText("Native reply",{exact:true}).waitFor();
    const {key} = await (await context.request.get(origin+"/admin/key")).json();
    const sendTool = () => context.request.post(origin+"/v1/responses", {
      headers:{Authorization:"Bearer "+key,"X-LLMR-Session":"browser-fixture"},
      data:{model:"auto",input:"fixture",stream:true,store:false,tools:[{type:"function",name:"fixture_edit"}]}
    });
    const torn = await sendTool();
    assert.equal(torn.status(),200);
    assert((await torn.text()).includes("event: error"));
    await go("codex");
    await page.locator("#codex-attention button").click({timeout:12000});
    await page.locator(".session-warning").getByText(/Action status unknown/).waitFor();
    await page.locator("#codex-session-list").getByText("call_edit_01",{exact:true}).waitFor();
    await page.keyboard.press("Control+Home");
    await shot("codex-recovery");
    await button("Close session").click();
    await confirm();
    await page.locator("#codex-attention").waitFor({state:"hidden"});
    assert.equal((await sendTool()).status(),409);
    await button("Disconnect profile").click();
    await confirm();
    await button("Connect Codex").waitFor();
  }
  await go("activity");
  await page.locator("#clear-history").click();
  await confirm();
  await page.locator("#logout").click();
  await page.locator("#login").waitFor();
  assert.deepEqual(errors,[]);
  console.log("Passed all mobile views, preview, streaming, models, credentials, history and logout. Codex flow exercised:", process.env.LLMR_INSTALLED);
}

(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await exercise(browser);} finally {await browser.close();}
})().catch(e=>{console.error(e.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
