const assert = require("node:assert/strict");
const {chromium} = require("playwright-core");
const fs = require("node:fs");
const path = require("node:path");

async function run(browser) {
  const ctl = JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin = "http://127.0.0.1:" + ctl.port;
  const context = await browser.newContext({viewport:{width:1366,height:900},reducedMotion:"reduce"});
  const page = await context.newPage();
  page.setDefaultTimeout(9000);
  const errors = [], sends = [];
  page.on("pageerror", e => errors.push(e.message));
  await context.route("**/*",route=>{
    const req = route.request(), u = new URL(req.url());
    if (u.origin !== origin) {errors.push("unexpected network request");return route.abort();}
    if (u.pathname === "/admin/workspace/send") sends.push(req.postDataJSON());
    return route.continue();
  });
  const el = s => page.locator(s);
  const shot = async name => {
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    if(!process.env.LLMR_SCREENSHOTS) return;
    await el("#toast").waitFor({state:"hidden"});
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),animations:"disabled"});
  };
  await page.goto(origin+"/#token="+ctl.token+"&page=chat");
  await el("#chat-choose:enabled").waitFor();
  assert(page.url()===origin+"/#chat");
  await el("#chat-providers").click();
  await el("#chat-accounts [data-provider=gemini]").click();
  assert(await el("#chat-key").isHidden());
  assert((await el("#chat-provider-detail").innerText()).includes("Local only"));
  await page.keyboard.press("Escape");
  await el("#chat-input").fill("Hello from the demo");
  await el("#chat-input").press("Enter");
  await el("#chat-log .chat-assistant").waitFor();
  await el("#chat-choose").click();
  await el("#chat-search").fill("fixture");
  await el("#chat-options .chat-star").click();
  await el('#chat-options .chat-star[aria-pressed=true]').waitFor();
  await el("#chat-search").press("Enter");
  await el("#chat-transfer").waitFor();
  assert.equal(sends.length,1);
  await el("#chat-share").click();
  assert.equal(sends.length,1);
  await el("#chat-input").fill("What went to this device?");
  await el("#chat-send").click();
  await page.getByText("Received two messages and a demo reply.",{exact:true}).waitFor();
  assert.equal(sends[1].messages.length,3);
  await shot("chat");
  await el("#chat-choose").click();
  await el('#chat-options [data-model="demo"] .chat-pick').click();
  await el("#chat-fresh").click();
  assert.equal(await el("#chat-log .chat-turn").count(),0);
  await page.setViewportSize({width:390,height:844});
  await el("#chat-providers").click();
  await shot("chat-mobile");
  await page.keyboard.press("Escape");
  await el("#chat-history").click();
  await el("#chat-threads .chat-open").last().click();
  assert.equal(await el("#chat-log .chat-turn").count(),4);
  await el("#chat-choose").click();
  await shot("chat-switcher");
  await page.keyboard.press("Escape");
  await el("#logout").click();
  await el("#login").waitFor();
  assert.equal(await el("#chat-log .chat-turn").count(),0);
  assert(await page.evaluate(()=>!localStorage.length && !sessionStorage.length));
  assert.equal(sends.length,2);
  assert.deepEqual(errors,[]);
  await context.close();
  console.log("Chat deep link, policy, demo, search, favorite, explicit context transfer, isolated chat, mobile, logout passed.");
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await run(browser);} finally {await browser.close();}
})().catch(e=>{console.error(e.message.replace(/#token=\S+|(?:admin_|llmr_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
