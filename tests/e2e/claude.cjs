// Only the disposable gateway and synthetic Messages adapter are involved.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {chromium} = require("playwright-core");

async function exercise(browser) {
  const control = JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin = "http://127.0.0.1:" + control.port;
  const context = await browser.newContext({viewport:{width:1440,height:960},reducedMotion:"reduce"});
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror",e=>errors.push(e.message));
  page.setDefaultTimeout(12000);
  await context.route("**/*",route=>{
    if (new URL(route.request().url()).origin===origin) return route.continue();
    errors.push("unexpected browser egress");
    return route.abort();
  });
  const el = sel=>page.locator(sel);
  const click = id=>el("#"+id).click();
  const confirm = async ()=>{
    await click("action-confirm");
    await el("#action-dialog").waitFor({state:"hidden"});
  };
  const shot = async name=>{
    await el("#toast").waitFor({state:"hidden"});
    await page.evaluate(()=>window.scrollTo(0,0));
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    if (process.env.LLMR_SCREENSHOTS) {
      await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),fullPage:true,animations:"disabled"});
    }
  };
  await page.goto(origin+"/#token="+control.token);
  await el("#overview-title").waitFor();
  await el('[data-page="claude"]').click();
  await click("claude-add");
  assert.equal(await el("#model-protocol").inputValue(),"messages");
  await el("#kind").selectOption("anthropic");
  assert.equal(await el("#model-url").inputValue(),"https://api.anthropic.com/v1");
  await el("#kind").selectOption("custom");
  await el("#model-label").fill("Local developer");
  await el("#model-id").fill("local-claude");
  await el("#model-url").fill(process.env.LLMR_MESSAGES);
  await el("#model-dialog .pricing summary").first().click();
  await el("#input-rate").fill("1");
  await el("#output-rate").fill("2");
  await click("save-model");
  await click("claude-verify");
  await el("#action-dialog").waitFor();
  assert.match(await el("#action-dialog").innerText(),/token count/i);
  await page.keyboard.press("Escape");
  await click("claude-verify");
  await confirm();
  await click("claude-connect");
  await confirm();
  await el("#claude-disconnect").waitFor();
  assert.equal(await el("#claude-health").innerText(),"Connected");
  assert.match(await el("#claude-launch-text").innerText(),/claude run/);
  assert(!((await el("#claude").innerText()).includes(control.token)));
  await shot("claude");
  await page.setViewportSize({width:375,height:812});
  await shot("claude-mobile");
  await click("claude-check");
  await confirm();
  await page.reload();
  await el('[data-page="claude"]').click();
  await el("#claude-disconnect").waitFor();
  await click("claude-disconnect");
  await confirm();
  await el("#claude-disconnect").waitFor({state:"hidden"});
  await el('[data-page="overview"]').click();
  assert.match(await el("#overview").innerText(),/Demo model/);
  assert.deepEqual(errors,[]);
  console.log("Claude setup, verification consent, independent connection, desktop and mobile, recheck, reload and disconnect passed.");
}

(async()=>{
  const browser = await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await exercise(browser);} finally {await browser.close();}
})().catch(e=>{console.error(e.message.replace(/#token=\S+|(?:llmr_|admin_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
