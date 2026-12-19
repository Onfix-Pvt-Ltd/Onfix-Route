const {chromium} = require("playwright-core");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function run(browser) {
  const ctl = JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
  const origin = "http://127.0.0.1:" + ctl.port;
  const parent = process.env.LLMR_TEST_FOLDER;
  const root = path.join(parent, "SmartServe");
  const context = await browser.newContext({ viewport: {width: 1366, height: 960}, reducedMotion:"reduce" });
  const page = await context.newPage();
  page.setDefaultTimeout(8500);
  const el = sel => page.locator(sel);
  const click = sel => el(sel).click();
  const seen = [], sends = [], errors = [];
  let signedIn = false, activeID;
  page.on("pageerror", e => errors.push(e.message));
  await context.route("**/*", async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== origin) { errors.push("unexpected external request"); return route.abort(); }
    if (url.pathname === "/admin/workspace/send") {
      sends.push(req.postDataJSON());
      if (sends.at(-1).id !== "demo") return route.abort();
    }
    if (!url.pathname.startsWith("/admin/projects")) return route.continue();
    const op = url.pathname.split("/")[3];
    if (op === "tools") return route.fulfill({json:{tools:[
      {name:"claude",installed:true,state:signedIn?"signed_in":"signed_out",billing:signedIn?"Claude Pro":"Check in CLI",can_launch:true},
      {name:"codex",installed:true,state:"signed_in",billing:"ChatGPT",can_launch:true}
    ]}});
    if (op === "browse") return route.fulfill({json:{path:root}});
    if (["login","launch","clone"].includes(op)) {
      seen.push([op,req.postDataJSON()]);
      if (op === "login") signedIn = true;
      if (op === "clone") return route.fulfill({status:409,json:{error:{message:"Offline clone fixture"}}});
      return route.fulfill({json:{ok:true}});
    }
    const res = await route.fetch(), json = await res.json();
    if (op === "open") activeID = json.project.id;
    if (!op) {json.browse = true; json.github_sign_in = true;}
    // Use stable example labels in screenshots, never publish a user or temporary directory.
    for (const pr of json.projects || (json.project ? [json.project] : [])) pr.path="D:\\Projects\\"+pr.name;
    await route.fulfill({response:res,json});
  });
  const shot = async name => {
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),name+" overflow");
    if (!process.env.LLMR_SCREENSHOTS) return;
    await el("#toast").waitFor({state:"hidden"});
    await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,name+".png"),animations:"disabled",fullPage:true});
  };
  try {
    await page.goto(origin+"/#token="+ctl.token+"&page=projects");
    await el("#project-login-claude").waitFor();
    assert.equal(page.url(),origin+"/#projects");
    await shot("projects-empty");
    await click("#project-login-claude");
    await el("#project-login-claude:enabled").waitFor();
    await click("#project-refresh-tools");
    await el("#project-accounts").getByText("Claude Pro").waitFor();
    assert.deepEqual(seen,[["login",{tool:"claude"}]]);
    await click("#project-clone");
    await el("#project-repo").fill("https://github.com/example/SmartServe");
    await el("#project-path").fill(parent);
    assert(!await el("#project-github-sign-in").isChecked());
    await el("#project-github-sign-in").check();
    await click("#project-submit");
    await el("#project-form-error").waitFor();
    assert.deepEqual(seen.pop(),["clone",{parent,repo:"https://github.com/example/SmartServe",signed_in:true}]);
    await page.keyboard.press("Escape");
    await click("#project-open");
    await click("#project-browse");
    await el("#project-submit:enabled").waitFor();
    assert.equal(await el("#project-path").inputValue(),root);
    await click("#project-submit");
    await el("#project-entries").getByText("README.md").waitFor();
    assert(!/\.env|unshared project contents/.test(await el("#project-entries").innerText()));
    assert((await el("#project-location").innerText()).includes("main"));
    await click("#project-mode-claude");
    await shot("projects");
    await click("#project-start");
    await el("#project-review").waitFor();
    assert.equal(seen.length,1);
    await shot("projects-launch");
    await page.keyboard.press("Escape");
    assert.equal(seen.length,1);
    await click("#project-start");
    await click("#project-confirm");
    await el("#project-review").waitFor({state:"hidden"});
    assert.deepEqual(seen.pop(),["launch",{tool:"claude",id:activeID}]);
    await page.setViewportSize({width:390,height:844});
    await shot("projects-mobile");
    await page.setViewportSize({width:375,height:812});
    assert.equal(await el("#project-location code").textContent(), "D:\\Projects\\SmartServe");
    await shot("projects-small");
    await page.setViewportSize({width:1366,height:960});
    await click("#project-mode-chat");
    await click("#project-start");
    await el("#chat-choose:enabled").waitFor();
    assert.equal((await el("#chat-project-chip").innerText()).trim(),"SmartServe");
    const addFile = (name,text) => el("#chat-file-input").setInputFiles({name,mimeType:"text/plain",buffer:Buffer.from(text)});
    await addFile(".env","test");
    await el("#chat-error").waitFor();
    assert.equal(await el("#chat-input").inputValue(),"");
    await addFile("control.json",'{"token":"example"}');
    await addFile("binary.dat","first\x00second");
    await addFile("big.txt","a".repeat(24577));
    assert.equal(await el("#chat-input").inputValue(),"");
    await addFile("app.js","export const title = 'Dashboard';");
    await page.waitForFunction(()=>document.querySelector("#chat-input").value.includes("Dashboard"));
    await el("#chat-file-review").waitFor();
    assert.equal(sends.length,0);
    await click("#chat-send");
    await el("#chat-log .chat-assistant").waitFor();
    assert.equal(sends.length,1);
    assert(sends[0].messages[0].content.includes("Dashboard"));
    assert(!JSON.stringify(sends).includes("SmartServe"));
    await el("#chat-input").fill("Draft for this project only");
    await shot("projects-chat");
    await page.setViewportSize({width:390,height:844});
    await shot("projects-chat-mobile");
    await click("#chat-exit-project");
    assert.equal(await el("#chat-log .chat-turn").count(),0);
    assert.equal(await el("#chat-input").inputValue(),"");
    await click('[data-page="projects"]');
    await click("#project-mode-chat");
    await click("#project-start");
    assert.equal(await el("#chat-input").inputValue(),"Draft for this project only");
    await page.setViewportSize({width:1366,height:960});
    await click("#chat-choose");
    await click("#chat-tool-codex");
    await el('#project-mode-codex[aria-pressed="true"]').waitFor();
    await click("#project-create");
    await el("#project-name").fill("Second project");
    await el("#project-path").fill(parent);
    await click("#project-submit");
    await el("#project-title").getByText("Second project").waitFor();
    await click("#project-mode-chat");
    await click("#project-start");
    await el("#chat-choose:enabled").waitFor();
    assert.equal(await el("#chat-input").inputValue(),"");
    assert.equal(await el("#chat-log .chat-turn").count(),0);
    await click("#chat-project-chip");
    await el("#project-recent").getByText("SmartServe",{exact:true}).click();
    await click("#project-start");
    await el("#chat-choose:enabled").waitFor();
    assert.equal(await el("#chat-input").inputValue(),"Draft for this project only");
    await click("#chat-project-chip");
    await click("#project-forget");
    await click("#project-confirm");
    await el("#project-review").waitFor({state:"hidden"});
    assert.equal(await el("#project-recent").getByText("SmartServe",{exact:true}).count(),0);
    await page.reload();
    await el("#project-title").getByText("Second project").waitFor();
    await click("#logout");
    await el("#login").waitFor();
    assert(!(await el("#projects").textContent()).includes("Second project"));
    assert(await page.evaluate(()=>!localStorage.length && !sessionStorage.length));
    assert.equal(sends.length,1);
    assert.equal(seen.length,1);
    assert.deepEqual(errors,[]);
    console.log("Projects, launch confirmations, account login, clone opt-in, chat isolation, explicit file, mobile, forget and logout passed.");
  } catch (e) {
    if (process.env.LLMR_SCREENSHOTS) await page.screenshot({path:path.join(process.env.LLMR_SCREENSHOTS,"projects-debug.png")});
    console.error("Browser errors",errors);
    throw e;
  } finally {await context.close();}
}
(async()=>{
  const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
  try {await run(browser);} finally {await browser.close();}
})().catch(e=>{console.error(e.stack.replace(/#token=\S+|(?:admin_|llmr_)[A-Za-z0-9_-]{20,}/g,"[redacted]"));process.exitCode=1;});
