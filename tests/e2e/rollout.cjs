// Exercise operator controls without real models, outbound requests or user state.
const assert = require("node:assert/strict");
const path = require("node:path");
const {chromium} = require("playwright-core");

async function exercise(browser) {
  const origin = process.env.LLMR_TEST_ORIGIN;
  const context = await browser.newContext({viewport:{width:1440,height:1080},reducedMotion:"reduce"});
  const page = await context.newPage();
  const errors = [], writes = [];
  page.setDefaultTimeout(10000);
  page.on("pageerror",e=>errors.push(e.message));
  await context.route("**/*",route=>{
    const url = new URL(route.request().url());
    if (url.origin !== origin) {
      errors.push("unexpected browser egress");
      return route.abort();
    }
    if (route.request().method()==="POST" && url.pathname!=="/admin/login") writes.push(url.pathname);
    return route.continue();
  });
  const el = s=>page.locator(s);
  const fit = async ()=>assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"horizontal page overflow");
  const shot = async name=>{
    if (!process.env.LLMR_SCREENSHOTS) return;
    await el("#toast").waitFor({state:"hidden"});
    await page.evaluate(()=>window.scrollTo(0,0));
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),animations:"disabled"});
  };
  const confirm=async()=>{
    await el("#action-confirm").click();
    await el("#action-dialog").waitFor({state:"hidden"});
  };
  const cancel=async()=>{
    await page.keyboard.press("Escape");
    await el("#action-dialog").waitFor({state:"hidden"});
  };
  await page.goto(origin+"/#token="+process.env.LLMR_TEST_LOGIN);
  await el("#overview-rollout").waitFor();
  await el('[data-page="rollout"]').click();
  await el("#rollout-content").waitFor();
  if(process.argv[2]==="advance"){
    const advance=el("#rollout-advance");
    assert(await advance.isEnabled());
    assert.match(await advance.innerText(),/5%/);
    await advance.focus();
    await page.keyboard.press("Enter");
    await el("#action-dialog").waitFor();
    assert.match(await el("#action-body").innerText(),/Challenger/);
    assert.match(await el("#action-body").innerText(),/127\.0\.0\.1/);
    await cancel();
    assert.deepEqual(writes,[]);
    await advance.click();
    await confirm();
    await el("#rollout-mode").filter({hasText:"5%"}).waitFor();
    assert(await advance.isDisabled());
    assert.match(await advance.innerText(),/25%/);
    assert.deepEqual(writes,["/admin/rollout/advance"]);
    await page.reload();
    await el("#rollout-mode").filter({hasText:"5%"}).waitFor();
    await page.setViewportSize({width:768,height:1024});
    await fit();
  } else {
    await page.setViewportSize({width:375,height:812});
    await fit();
    const positive=el("#rollout-review-dec_review_one-correct");
    await positive.click();
    await confirm();
    await positive.waitFor({state:"detached"});
    await el("#rollout-review-dec_review_two-incorrect").click();
    await confirm();
    await el("#rollout-mode").filter({hasText:/Paused/i}).waitFor();
    await el("#rollout-stop").click();
    await confirm();
    await el("#rollout-demo").waitFor();
    assert.deepEqual(writes,["/admin/tests/feedback","/admin/tests/feedback","/admin/rollout/stop"]);
    await page.setViewportSize({width:1440,height:1160});
    await el("#rollout-demo").click();
    await el("#rollout-content").waitFor();
    assert(await el("#rollout-preview-bar").isVisible());
    assert.match(await el("#rollout-next-title").innerText(),/25%/);
    await shot("rollout");
    for(const scenario of ["collecting","waiting","paused","full","ready"]){
      await el("#rollout-scenario").selectOption(scenario);
      await el("#rollout-content").waitFor();
      assert(await el("#rollout-advance").isHidden());
      assert(await el("#rollout-stop").isHidden());
      assert.equal(await el("#rollout [data-review-write]").count(),0);
      await page.setViewportSize({width:390,height:844});
      await fit();
      if(scenario==="collecting"){
        assert.equal(await el("#rollout-review-rows article").count(),8);
        await shot("rollout-mobile");
      }
      if(scenario==="full") assert.match(await el("#rollout-mode").innerText(),/100%/);
      if(scenario==="paused") assert.match(await el("#rollout-mode").innerText(),/Paused/i);
    }
    await el("#rollout-exit").click();
    await el("#rollout-demo").waitFor();
    assert.equal(writes.length,3);
  }
  assert.deepEqual(errors,[]);
  console.log("Passed invoice rollout "+process.argv[2]+" checks");
}
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
 try {await exercise(browser);} finally {await browser.close();}
})().catch(e=>{console.error(e.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
