const {chromium}=require("playwright-core");
const assert=require("node:assert/strict");
const path=require("node:path"),fs=require("node:fs");
const ctl=JSON.parse(fs.readFileSync(process.env.LLMR_CONTROL));
const base="http://127.0.0.1:"+ctl.port;
const root=process.env.LLMR_SOURCE_FIXTURE, shots=process.env.LLMR_SCREENSHOTS;
const code=[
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
const app="src/availability.js";
const write=(p,body)=>fs.writeFileSync(path.join(root,p),body);
const changed=code.replace("= 8;","= 12;").replace("  return table.seats > guests;",[
  '  if (table.status !== "open") return false;',
  '  if (guests < 1 || guests > MAX_PARTY_SIZE) return false;',
  '',
  '  return table.seats >= guests;',
].join("\n"));
fs.mkdirSync(path.join(root,"src"));
write(app,code);

async function run(browser){
 const page=await browser.newPage({viewport:{width:1440,height:900},reducedMotion:"reduce"});
 // Use a test clipboard only. Never replace content on the developer's desktop.
 await page.addInitScript(()=>Object.defineProperty(navigator,"clipboard",{value:{writeText:async str=>{window.copiedTask=str;}}}));
 page.setDefaultTimeout(18000);
 const el=s=>page.locator(s), click=s=>el(s).click(), fill=(s,v)=>el(s).fill(v);
 const waitText=(s,text)=>el(s).filter({hasText:text}).first().waitFor();
 const idle=()=>el('#git-pane[aria-busy="false"]').waitFor();
 const shot=async name=>{
   assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1 && document.documentElement.scrollHeight<=innerHeight+3),name+" overflow");
   if(shots)await page.screenshot({path:path.join(shots,name+".png"),animations:"disabled"});
 };
 const errors=[],writes=[];
 let op="",account=false;
 const issue={kind:"jira",id:"SST-42",title:"Allow exact-fit table reservations",status:"In Progress",url:"https://demo.atlassian.net/browse/SST-42",description:"Accept a party of four at an open table with four seats.\n\nKeep closed tables unavailable. Add a regression test for both cases."};
 const doc={kind:"confluence",id:"128",title:"Seating rules",status:"current",url:"https://demo.atlassian.net/wiki/pages/128",description:"Seat the smallest matching table. <b>Read only</b>"};
 page.on("pageerror",e=>errors.push(e.message));
 await page.route("**/*",async route=>{
   const req=route.request(),u=new URL(req.url()),p=u.pathname;
   if(u.origin!==base||/\/workspace\/send|\/studio\/(loop-start|native-start|plan|apply|run|collaborate)|^\/v1/.test(p)){
     errors.push("unexpected network");return route.abort();
   }
   if(p==="/admin/projects/tools")return route.fulfill({json:{tools:[]}});
   if(["/admin/projects","/admin/projects/open","/admin/projects/entries"].includes(p)){
     const res=await route.fetch(),data=await res.json();
     if(data.project)data.project.path="D:\\Projects\\SmartServe";
     for(const project of data.projects||[])project.path="D:\\Projects\\SmartServe";
     return route.fulfill({response:res,json:data});
   }
   if(p==="/admin/studio/git-preview")op=req.postDataJSON().action;
   if(p==="/admin/studio/git-apply"){
     writes.push(op);
     if(op==="push")return route.abort();
     if(op==="pr"){
       const input=req.postDataJSON();
       assert.deepEqual(Object.keys(input).sort(),["github_token","id","token"]);
       assert.equal(input.github_token,"test-only");
       return route.fulfill({json:{message:"Pull request created.",url:"https://github.com/example/SmartServe/pull/42"}});
     }
     if(!["branch","switch","init","commit","origin"].includes(op))return route.abort();
   }
   if(p.startsWith("/admin/studio/atlassian-")){
     const input=req.postDataJSON();
     if(p.endsWith("connect"))account=!p.endsWith("disconnect");
     if(p.endsWith("search"))return route.fulfill({json:{items:[input.kind==="jira"?issue:doc]}});
     if(p.endsWith("read"))return route.fulfill({json:input.kind==="jira"?issue:doc});
     return route.fulfill({json:account?{connected:true,site:"https://demo.atlassian.net",name:"Sam Rivera"}:{connected:false}});
   }
   if(p.endsWith("/projects/pair-check")||p.endsWith("/studio/loop-check"))return route.fulfill({json:{ready:false,tools:[]}});
   return route.continue();
 });
 const apply=async text=>{
   await click("#git-preview");await el("#git-apply:visible").waitFor();await click("#git-apply");
   await el("#git-form").waitFor({state:"hidden"});await waitText("#git-status",text);await idle();
 };
 const row=(file,staged)=>'#git-files button[data-path="'+file+'"][data-staged="'+staged+'"]';
 const stage=file=>click('[data-stage="'+file+'"]');
 try{
   await page.goto(base+"/#token="+ctl.token+"&page=projects");
   await click("#project-open");await fill("#project-path",root);await click("#project-submit");
   await click("#project-editor");await click("#studio-git");
   await el("#git-init").waitFor();await shot("git-empty");
   await click("#git-init");await apply("initialized");
   await stage(app);await el(row(app,true)).waitFor();
   await click('[data-unstage="'+app+'"]');await el(row(app,false)).waitFor();
   await stage(app);await el(row(app,true)).waitFor();
   await fill("#git-message","Add table availability rules");await click("#git-commit");
   await fill("#git-field-author","Demo Author");await fill("#git-field-email","demo@example.invalid");
   await apply("committed");await waitText("#git-history","Add table availability");
   write(app,changed);
   await click("#git-refresh");await el(row(app,false)).waitFor();
   await click("#git-branch");await click("#git-new-branch");
   await fill("#git-field-branch","feature/exact-fit");await apply("checked out");
   await el(row(app,false)).waitFor();
   assert.equal(fs.readFileSync(path.join(root,app),"utf8"),changed);
   await click("#git-branch");assert(await el("#git-switch").isDisabled());await click("#git-cancel");
   write(app,code);
   await click("#git-refresh");await waitText("#git-pane","Working tree clean");await idle();
   await click("#git-branch");await el("#git-switch").selectOption("main");await apply("switched");
   await click("#git-branch");await el("#git-switch").selectOption("feature/exact-fit");await apply("switched");
   await click("#git-origin");await fill("#git-field-origin","https://github.com/example/SmartServe");await apply("origin connected");
   write(app,changed);
   write("README.md","Use the availability rules for open tables only.\n");
   write("src/availability.test.js","test('exact-fit seats', () => assert.equal(canSeat(openTable, 4), true));\n");
   await click("#git-refresh");await el(row(app,false)).waitFor();
   await stage(app);await el(row(app,true)).waitFor();
   await click(row(app,true));await waitText("#git-diff .add","MAX_PARTY_SIZE = 12");
   await waitText("#git-diff .remove","table.seats > guests");
   await fill("#git-message","Allow exact-fit table reservations");
   await shot("git-desktop");await click("#git-split");await shot("git-split");
   await page.setViewportSize({width:390,height:844});
   if(await el("#git-back").isVisible())await click("#git-back");
   await shot("git-mobile");await click(row(app,true));
   await el("#git-diff .add").first().waitFor();await shot("git-mobile-diff");
   await page.setViewportSize({width:1440,height:900});
   await click("#git-commit");await click("#git-preview");await el("#git-apply").waitFor();
   assert(!(await el("#git-items").innerText()).includes("README"));
   await shot("git-commit");await click("#git-apply");await waitText("#git-status","committed");
   await el(row("README.md",false)).waitFor();assert.equal(await el(row(app,true)).count(),0);
   await click("#git-push");await el("#git-apply").waitFor();await waitText("#git-items","example/SmartServe");await shot("git-push");await click("#git-cancel");
   await click("#git-pr");await fill("#git-field-body","Closes SST-42. Allow an exact fit on an open table.");await el("#git-field-draft").check();
   await click("#git-preview");await el("#git-apply").waitFor();await shot("git-pr");
   await click("#git-auth summary");await fill("#git-token","test-only");await click("#git-apply");
   await waitText("#git-status","Pull request created");assert.equal(await el("#git-token").inputValue(),"");
   assert.equal(await el("#git-status a").getAttribute("href"),"https://github.com/example/SmartServe/pull/42");
   await click("#studio-changes");await el("#studio-changes-pane").waitFor();
   await click("#studio-changes-close");
   assert.deepEqual(writes,["init","commit","branch","switch","switch","origin","commit","pr"]);
   // Atlassian import
   await click("#studio-atlassian");
   await el("#atlas-site").waitFor();await shot("atlassian-connect");
   await fill("#atlas-site","demo.atlassian.net");await fill("#atlas-email","local@example.invalid");
   await fill("#atlas-token","browser-fixture");await click("#atlas-connect");
   await el("#atlas-query").waitFor();
   assert.equal(await el("#atlas-token").inputValue(),"");
   await click("#atlas-search");
   await click('#atlas-results [data-key="SST-42"]');
   await el("#atlas-draft").waitFor();
   const prompt=await el("#atlas-draft").inputValue();
   assert(prompt.includes("SST-42") && prompt.includes("regression test"));
   await shot("atlassian-jira");
   await el("#atlas-kind").selectOption("confluence");
   await fill("#atlas-query","128");await click("#atlas-search");
   await waitText("#atlas-title","Seating rules");
   assert((await el("#atlas-draft").inputValue()).includes("<b>Read only</b>"));
   await fill("#atlas-draft",(await el("#atlas-draft").inputValue()).replace("<b>Read only</b>","When several tables fit, favor the one with the fewest spare seats."));
   await page.setViewportSize({width:390,height:844});await shot("atlassian-mobile");
   await page.setViewportSize({width:1440,height:900});
   page.once("dialog",d=>d.accept());
   await el("#atlas-kind").selectOption("jira");
   await fill("#atlas-query","SST-42");await click("#atlas-search");await waitText("#atlas-title","Allow exact-fit");
   await el("#atlas-routing").selectOption("team");
   await click("#atlas-import");
   await el("#native-task").waitFor();
   assert.equal(await el("#native-task").inputValue(),prompt);
   assert.equal(await el("#native-mode").inputValue(),"team");
   await click("#native-close");await click("#studio-atlassian");
   await fill("#atlas-query","SST-42");await click("#atlas-search");await waitText("#atlas-title","Allow exact-fit");
   await el("#atlas-routing").selectOption("manual");
   await click("#atlas-import");
   await el("#studio-prompt").waitFor();
   assert.equal(await el("#studio-prompt").inputValue(),prompt);
   assert.equal(await el("#studio-routing").inputValue(),"manual");
   assert(!(await el("#studio-attach").isChecked()));
   await click("#studio-atlassian");await click("#atlas-disconnect");
   await el("#atlas-site").waitFor();await click("#atlas-close");
   assert.equal(account,false);
   console.log("Read-only Jira and Confluence UI, editable draft handoff, disconnect and no automatic agent launch passed.");
   await click("#studio-handoff");
   assert.equal(await el("#handoff-task").inputValue(),prompt);
   assert.equal(await el("#handoff-open").getAttribute("href"),"https://chatgpt.com/");
   assert.match(await el("#handoff-open").getAttribute("rel"),/noreferrer/);
   await fill("#handoff-task","password=fixture-example");
   assert(await el("#handoff-copy").isDisabled());
   await fill("#handoff-task",prompt);await click("#handoff-copy");
   assert.equal(await page.evaluate(()=>window.copiedTask),prompt);
   await fill("#handoff-reply","Check table status before capacity.");
   await click("#handoff-add");
   const first=await el("#studio-prompt").inputValue();
   assert(first.startsWith(prompt)&&first.includes("ChatGPT")&&first.includes("> Check table status"));
   await click("#studio-handoff");await click("#handoff-claude");
   assert.equal(await el("#handoff-task").inputValue(),first);
   assert.equal(await el("#handoff-task").evaluate(e=>e.scrollTop),0);
   assert.equal(await el("#handoff-open").getAttribute("href"),"https://claude.ai/new");
   await fill("#handoff-reply","Keep the existing party size limit and test an exact fit.");
   await shot("app-handoff");
   await page.setViewportSize({width:390,height:844});await shot("app-handoff-mobile");
   await click("#handoff-add");
   await page.setViewportSize({width:1440,height:900});
   await click("#studio-handoff");await click("#handoff-other");
   assert.equal(await el("#handoff-open").getAttribute("href"),null);
   await fill("#handoff-name","Local model");
   await fill("#handoff-reply","password=fixture-example");assert(await el("#handoff-add").isDisabled());
   await fill("#handoff-reply","Verify the closed-table case too.");await click("#handoff-add");
   const combined=await el("#studio-prompt").inputValue();
   assert(combined.startsWith(first)&&combined.includes("Claude")&&combined.includes("Local model")&&combined.includes("closed-table"));
   console.log("ChatGPT, Claude and custom app manual handoffs, draft and clipboard isolation passed.");
   await click("#studio-back");
   await click("#project-providers");await waitText("#chat-provider-list","Gemini");
   await waitText("#chat-provider-list","Ollama");
   await click('[data-close="chat-accounts"]');await click('a[data-page="projects"]');
   await click("#project-add-model");await el("#model-dialog").waitFor();
   assert.equal(await el("#kind").inputValue(),"custom");
   assert.equal(await el("#model-protocol").inputValue(),"chat");
   console.log("Projects model shortcuts for Gemini, local runtimes and a compatible endpoint passed.");
   assert.deepEqual(errors,[]);
   console.log("Local Git, branch creation and switches, stage/unstage, commit, origin, push cancellation, simulated PR and responsive diff passed.");
 }catch(e){
   if(shots)await page.screenshot({path:path.join(shots,"git-debug.png")});
   console.error(errors,await el("#git-status").textContent().catch(()=>""),await el("#git-error").textContent().catch(()=>""));
   throw e;
 }
}
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true,args:["--disable-background-networking"]});
 try{await run(browser);}finally{await browser.close();}
})().catch(e=>{console.error(e.stack.replace(/#token=\S+/g,"[redacted]"));process.exitCode=1;});
