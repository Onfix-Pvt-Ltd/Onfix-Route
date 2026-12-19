const {chromium}=require("playwright-core");
const assert=require("node:assert/strict");
const fs=require("node:fs"), path=require("node:path");
const home=process.env.LLMR_CHANGE_FIXTURE;
const ctl=JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
const base="http://127.0.0.1:"+ctl.port;
const shots=process.env.LLMR_SCREENSHOTS;
const before=[
  'import { getTables } from "./tables.js";',
  '',
  'const MAX_PARTY_SIZE = 8;',
  '',
  'export function canSeat(table, guests) {',
  '  return table.seats > guests;',
  '}',
  '',
  'export function availableTables(guests) {',
  '  const tables = getTables();',
  '  return tables',
  '    .filter(table => canSeat(table, guests))',
  '    .sort((a, b) => a.seats - b.seats);',
  '}','',
].join("\n");
const after=before.replace("= 8;","= 12;").replace("  return table.seats > guests;",[
 '  if (table.status !== "open") return false;',
 '  if (guests < 1 || guests > MAX_PARTY_SIZE) return false;',
 '',
 '  return table.seats >= guests;',
].join("\n")).replace('  const tables = getTables();','  const tables = getTables() ?? [];');
async function test(browser){
 const root=path.join(home,"SmartServe"), backup=path.join(home,"Original");
 for(const dir of [root,backup]){
   fs.mkdirSync(dir);
   fs.mkdirSync(path.join(dir,"src"));
   fs.writeFileSync(path.join(dir,"src","availability.js"),before);
   fs.writeFileSync(path.join(dir,"old-rules.js"),"// Legacy seating rules\n");
   fs.writeFileSync(path.join(dir,"README.md"),"SmartServe\n");
 }
 const page=await browser.newPage({viewport:{width:1440,height:900},reducedMotion:"reduce"});
 page.setDefaultTimeout(8000);
 const errors=[], el=s=>page.locator(s), click=s=>el(s).click();
 page.on("pageerror",e=>errors.push(e.message));
 await page.route("**/*",async route=>{
   const u=new URL(route.request().url());
   if(u.origin!==base || /\/workspace\/send|\/studio\/(plan|apply|run|loop-start|native-start)|^\/v1/.test(u.pathname)){
     errors.push("unexpected request");return route.abort();
   }
   if(u.pathname==="/admin/projects/open"){
     const res=await route.fetch(), data=await res.json();
     if(data.project)data.project.path="D:\\Projects\\SmartServe";
     return route.fulfill({response:res,json:data});
   }
   return route.continue();
 });
 async function shot(name) {
   assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1 && document.documentElement.scrollHeight<=innerHeight+3),name+" overflow");
   if(shots)await page.screenshot({path:path.join(shots,"changes-"+name+".png"),animations:"disabled"});
 }
 try{
   await page.goto(base+"/#token="+ctl.token+"&page=projects");
   const saved=await page.request.post(base+"/admin/projects/open",{headers:{Origin:base},data:{path:backup}});
   const ref=(await saved.json()).project.id;
   await click("#project-open");
   await el("#project-path").fill(root);
   await click("#project-submit");await click("#project-editor");
   await el("#studio-changes-count:text-is('0')").waitFor();
   await click('#studio-files [data-path="README.md"]');
   await el("#studio-code").fill("Local unsaved notes");
   await click('#studio-files [data-path="src"]');
   await click('#studio-files [data-path="src/availability.js"]');
   await page.waitForFunction(v=>document.querySelector("#studio-code").value===v,before);
   fs.writeFileSync(path.join(root,"src","availability.js"),after);
   fs.writeFileSync(path.join(root,"src","availability.test.js"),'test("fills a table exactly", () => {\n  expect(canSeat(openTable, 4)).toBe(true);\n});\n');
   fs.unlinkSync(path.join(root,"old-rules.js"));
   fs.writeFileSync(path.join(root,".env"),"do not display");
   await click("#studio-refresh");
   await page.waitForFunction(v=>document.querySelector("#studio-code").value===v,after);
   const marker='#studio-gutter .change-marker[data-kind="modified"][data-line="3"]';
   await el(marker).waitFor();
   await el('#studio-gutter .change-marker[data-kind="added"]').first().waitFor();
   await shot("editor");
   await click(marker);
   const row=kind=>'#studio-changes-list button[data-kind="'+kind+'"]';
   await click(row("modified"));
   await el("#studio-change-diff .add").first().waitFor();
   assert.equal(await el("#studio-changes-list button").count(),3);
   assert.equal(await el("#studio-change-diff .remove").count(),3);
   assert.equal(await el("#studio-change-diff .add").count(),6);
   await shot("desktop");
   await click("#studio-change-next");
   assert.match(await el("#studio-change-position").innerText(),/2 of 3/);
   await click("#studio-change-prev");
   await click("#studio-change-split");
   await el("#studio-change-diff.split .add").first().waitFor();
   await shot("split");
   await click(row("deleted"));
   await el("#studio-change-diff .remove").filter({hasText:"Legacy"}).waitFor();
   assert(await el("#studio-change-open").isHidden());
   await click(row("added"));
   await el("#studio-change-diff .add").filter({hasText:"fills a table"}).waitFor();
   assert.equal(await el("#studio-change-diff .remove").count(),0);
   await el("#studio-changes-scope").selectOption("folder");
   await el("#studio-changes-reference").selectOption(ref);
   await click(row("modified"));
   await el("#studio-change-diff .add").filter({hasText:"MAX_PARTY_SIZE = 12"}).waitFor();
   await el("#studio-changes-scope").selectOption("editor");
   await el("#studio-change-diff .add").filter({hasText:"MAX_PARTY_SIZE = 12"}).waitFor();
   await page.setViewportSize({width:390,height:844});
   if(await el("#studio-change-files").isVisible())await click("#studio-change-files");
   await shot("mobile-list");
   await click(row("modified"));
   await el("#studio-change-diff .add").first().waitFor();
   await shot("mobile");
   await click("#studio-change-files");
   await page.setViewportSize({width:1440,height:900});
   await click("#studio-changes-close");
   await el("#studio-show-change").waitFor();
   fs.writeFileSync(path.join(root,"src","availability.js"),before.replace("  const tables = getTables();\n",""));
   await click("#studio-refresh");
   await el('#studio-gutter .change-marker[data-kind="deleted"]').waitFor();
   await el("#studio-code").fill(after + "// draft");
   assert(await el("#studio-show-change").isHidden());
   assert.equal(await el("#studio-gutter .change-marker").count(),0);
   await el('#studio-tabs button[aria-label^="README.md"]').click();
   assert.equal(await el("#studio-code").inputValue(),"Local unsaved notes");
   assert.equal(fs.readFileSync(path.join(root,"README.md"),"utf8"),"SmartServe\n");
   assert.deepEqual(errors,[]);
   console.log("A/M/D, line navigation, split, folder comparison, mobile, clean reload and unsaved draft preservation passed.");
 }catch(err){
   console.error(errors);
   if(shots)await page.screenshot({path:path.join(shots,"changes-debug.png")});
   throw err;
 }
}
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
 try{await test(browser);}finally{await browser.close();}
})().catch(e=>{console.error(e.stack.replace(/#token=\S+/g,"[redacted]"));process.exitCode=1;});
