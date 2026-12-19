const {chromium} = require("playwright-core");
const assert = require("node:assert/strict");

async function main() {
  const origin = process.env.LLMR_TEST_ORIGIN;
  const browser = await chromium.launch({executablePath:process.env.LLMR_CHROME, headless:true, args:["--disable-background-networking"]});
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    await page.route("**/*", route => {
      const url = new URL(route.request().url());
      if (url.origin !== origin || url.pathname === "/admin/workspace/send") {
        errors.push("unexpected request");
        return route.abort();
      }
      return route.continue();
    });
    await page.goto(origin + "/#token=" + process.env.LLMR_TEST_LOGIN + "&page=chat");
    const el = selector => page.locator(selector);
    await el("#chat-input").fill("a private draft");
    await el("#chat-choose").click();
    const row = el("#chat-options .chat-list-row").filter({hasText:"offline-test:1"});
    await row.locator('[data-state="untested"]').waitFor();
    await row.locator(".chat-check-reply").click();
    await el("#chat-check-confirm").click();
    await row.locator('[data-state="ready"]').waitFor();
    await page.keyboard.press("Escape");
    assert.equal(await el("#chat-input").inputValue(),"a private draft");
    assert.equal(await el("#chat-log .chat-turn").count(),0);
    assert.deepEqual(errors,[]);
  } finally {
    await browser.close();
  }
}
main().catch(err => {
  console.error(err.message.replace(/#token=\S+|admin_[A-Za-z0-9_-]+/g, "[redacted]"));
  process.exitCode=1;
});
