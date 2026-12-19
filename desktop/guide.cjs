const fs=require('fs');
const {chromium}=require('playwright-core');
const img=(file,cls='wide')=>'<img class="'+cls+'" src="data:image/png;base64,'+fs.readFileSync('docs/screenshots/desktop-'+file+'.png').toString('base64')+'">';
const pages=[
['Getting started','Pick a workspace for the task','Open <b>LLMR Desktop</b> from the Windows Start menu or the desktop shortcut. Start with a question in Team chat. Add your subscription tools and local models in the same chat.',
img('start')+`<small>Windows desktop app · The Team chat tab opens without a browser.</small>
<h2>If you see “Earlier gateway running”</h2>
<p>Select <b>Open separate profile</b> for the new features while keeping the earlier gateway running. That window has its own provider and project list. You can reopen it from Guide. To use the new features on your usual profile, save your work and stop the old service before opening Desktop.</p>
<div class="tiles"><div><strong>Team chat</strong>Talk to a mixed team or choose local and API models.</div><div><strong>Workspace</strong>Open a folder, review an edit or use the Codex and Claude Code logins.</div><div><strong>Guide</strong>Press F1 for in-app steps. Ctrl+1 opens Team chat. Ctrl+2 opens Workspace.</div></div>`],
['Subscription team','Bring three tools into one chat','In <b>Team chat</b>, choose <b>+ Codex + Claude Code</b>. The example uses simulated accounts and a local model. Your sign-ins and available models will differ.',
`<div class="split">${img('mixed-setup','narrow')}<div>
<h2>1 &nbsp; Check both logins</h2>
<p>Use ChatGPT in Codex and your Claude plan in Claude Code. Sign in through <b>Workspace → Projects → Coding tools</b> if needed.</p>
<h2>2 &nbsp; Pick a workflow</h2>
<p>Try <b>Discuss</b> for a screenshot, <b>Investigate</b> for project evidence or <b>Build &amp; review</b> to make edits. Keep tools off for your first discussion.</p>
<h2>3 &nbsp; Add a local specialist</h2>
<p>Choose <b>Use team → Add local models</b>. Discover a trusted local server and select one to four models. Choose a specialty for each.</p></div></div>
<h2>Check sharing and spending</h2>
<p>Turning off <b>Local only</b> affects the whole gateway. In a subscription team LLMR excludes API-key routes. Verify that your local runtime runs on this device. A proxy can forward requests to another provider.</p>
<div class="note">Check allowance and disable paid extra usage in both accounts before starting. LLMR cannot see your remaining plan credits or prevent charges from connected services.</div>`],
['Attachments','Paste a screenshot or drop files','In <b>Team chat</b>, press <b>Ctrl+V</b> to paste an image or use <b>Attach</b> to browse. Drop a folder and check just the files you want to share.',
img('files-composer')+`<small>Five attachments in a simulated team. Select a chip to preview the file or × to remove it.</small>
<h2>Reference your project</h2><p>Type <b>@</b> and part of a filename. Choose a project if prompted. Click a result or press Enter. The selected file is a snapshot of saved text. After editing, remove the old attachment and select it again.</p>
<h2>Paste a local path</h2><p>Paste an absolute path into the message. Choose <b>Attach files</b> to read the content or <b>Paste as text</b> to keep the full path in your message. Check the path for private information before sharing it.</p>
<div class="note">Up to 8 items, including 4 images. Combined text and descriptions must fit 32 KiB. PDF and DOCX files share extracted text. Paste a screenshot for charts, scans or formatting.</div>`],
['Image sharing','Choose who receives the image','Select an image chip, write a description for text-only participants and choose <b>Save description</b>. Select <b>Review task</b> to check image sharing.',
img('files-sharing')+`<small>The installed CLI or model still needs vision support. Confirm uncertain models before sending.</small>
<h2>Review each destination</h2><p>LLMR checks local image capabilities where available. Unchecked participants receive descriptions. Reports may mention visible details. Use <b>Review sharing</b> to check the task and the actual handoffs, then start when ready.</p>
<div class="note">Remove sensitive details first. Images are shared as PNG files, up to 2,048 pixels on the long edge and 6 MiB combined. No scan or screenshot is automatically redacted.</div>`],
['Working together','Follow one task across the team','Open a trusted folder through <b>Workspace → Projects</b>. Save drafts. In Team chat select <b>Edit subscription team</b>, choose the workflow and folder, then choose <b>Review task</b>.',
img('mixed')+`<small>Offline test · The local specialist read a file, Claude Code edited, and Codex reviewed the saved result.</small>
<h2>Read the handoffs</h2><p>In Team, the lead starts and finishes. Local specialists advise before the partner acts. Choose <b>Continue handoff</b> to share the next report. Turn off pauses for automatic sharing. Auto selects just one specialist. Each task has a 30-minute limit.</p>
<h2>Control access and check the result</h2><p>Local models get text and up to two optional reads each. Interactive native tools can reach external services. Review permission prompts in the chat. To request one more edit after a critical review, enable the correction round before starting.</p>
<div class="note"><b>Stop</b> ends remaining turns. Saved edits stay on disk. Use <b>View changes</b>, check the diff and run tests before committing.</div>`],
['Local setup','Set up local inference','Start a local runtime with a text model loaded. For LM Studio, start its server. In Team chat choose <b>Add models</b> and then the matching <b>Discover</b> button.',
`<div class="split">${img('choose','narrow')}<div><h2>Default local ports</h2>
<p>Ollama <b>11434</b><br>LM Studio <b>1234</b><br>llama.cpp <b>8080</b></p>
<p>For other ports or compatible models, use <b>Workspace → Models → Add model</b> and verify the endpoint.</p>
<p>Discovery lists available models. It does not install them.</p></div></div>
<small>These three model names are simulated examples. Choose distinct models from your own list.</small>
<h2>Choose models and assign specialties</h2>
<p>Check two to four models, select <b>Use models</b> and set a role below each name. For SmartServe, try Performance for the booking query, Tests for race conditions and Review for assumptions. With just one model, choose <b>Auto</b>.</p>
<h2>Control where your data goes</h2>
<p>Keep <b>Local only</b> on for local work. Check that your runtime runs inference on this device. To include an API model, connect it through <b>Manage providers</b>. API usage may be billed even if you already pay for a subscription.</p>
<div class="note">A subscription login in Group chat does not put that account in the API model list. The next pages explain how to use both kinds of teams.</div>`],
['Local or API team','Review the route before sending','Choose <b>Team</b> for a draft, independent critiques and a revision. Choose <b>Auto</b> to select one specialist per turn. Try this task with your models.',
`<blockquote>“How can SmartServe prevent two guests from booking the last table at the same time? Recommend the smallest safe fix and one test that could prove it wrong.”</blockquote>
<div class="split"><div><h2>1 &nbsp; Inspect the plan</h2><p>Use <b>Review task</b> or Ctrl+Enter. Check the order, model names, endpoints and estimate. Back sends nothing.</p>
<h2>2 &nbsp; Check the context</h2><p>Check the attachment previews. Share recent turns includes up to three questions and final answers. Review for private data.</p>
<h2>3 &nbsp; Start the task</h2><p>Three models make four calls. Each reviewer gets the draft. The lead receives the critiques. Expand the steps to compare their work.</p></div>${img('review','narrow')}</div>
<h2>Continue the conversation</h2><p>Use <b>+ New</b> to start a separate conversation with the same roster. Set an optional spending limit under Task limits. Unknown prices are blocked when a limit is set. For slow local models, allow up to 300 seconds.</p>
<div class="note">Copy useful answers before closing. Chat history is session-only. Stopping a task cannot undo requests already sent.</div>`],
['From chat to action','Keep the right tools for each job','A local or API team without the subscription pair can discuss files and images. Choose how to act on the final answer.',
img('answer')+`<small>A simulated team completed one draft, two reviews and one final answer. Both handoff buttons prepare drafts.</small>
<h2>Keep the local or API team</h2><p>Choose <b>Continue in editor</b>, select a trusted project, then <b>Open team draft</b>. The same roles, limits and final answer move to the editor. Check the proposed task before sending. Earlier files and history stay behind.</p>
<h2>Use subscription tools</h2><p>Choose <b>Draft for Native agents</b> to give Codex and Claude Code the answer as an editable task. Verify the project, shorten the draft to 2,000 characters if needed and start with <b>Decide</b>. Leave connected tools off for project-only work. Review each handoff.</p>`],
['Working on code','Review changes before applying','In the editor, select a file in Explorer and check <b>Attach</b>. Ask explains code. Plan proposes an approach. <b>Agent</b> can suggest edits and commands.',
img('handoff')+`<small>Example project with the team in Plan mode. No new inference or file edit happened during this transfer.</small>
<h2>Try one small change</h2><p>Replace the draft with a precise instruction such as “Prevent duplicate reservations in this file. Propose one change and a focused test.” Choose <b>Agent → Review task → Start task</b>. Use <b>Review edit</b> for the diff and <b>Review command</b> for the test. Commands run with your Windows permissions. Inspect Changes before committing.</p>
<div class="note"><b>For Claude Code and Codex</b> &nbsp; Sign in under Projects → Coding tools. Use Group chat for text discussions or Native agents for saved project files and CLI tools. For mixed tasks, add the pair in Team chat. Subscription limits and paid extras can apply.</div>`]
];
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.LLMR_CHROME,headless:true});
 try {
 const page=await browser.newPage({viewport:{width:816,height:1056}});
 await page.setContent(`<!doctype html><meta charset="utf-8"><title>LLMR Desktop · A practical guide</title><style>
 @page{size:letter;margin:0}*{box-sizing:border-box}body{margin:0;color:#202c45;font:16px/1.48 "Segoe UI";-webkit-print-color-adjust:exact}article{position:relative;padding:45px 52px;width:816px;height:1056px;break-after:page}article:last-child{break-after:auto}header,footer{display:flex;justify-content:space-between;align-items:center;color:#5246d6;font-weight:600;letter-spacing:.035em;font-size:14px}
 header{padding-bottom:13px;border-bottom:1px solid #dddfe9}header b{font-size:17px}footer{position:absolute;bottom:26px;left:52px;right:52px;color:#68758c;font-size:12px;border-top:1px solid #dddfe9;padding-top:9px}h1{font-size:34px;letter-spacing:-1px;margin:20px 0 6px;line-height:1.23}h2{font-size:19px;margin:18px 0 4px;letter-spacing:-.25px}p{margin:4px 0 12px}img{display:block;width:100%;border:1px solid #d7ddef;border-radius:8px}.wide{margin:17px auto 0;width:94%}.split{display:flex;gap:24px;align-items:center;margin:20px 0 8px}.narrow{width:54%}small{display:block;text-align:center;color:#536178;margin:9px 0 14px;font-size:12.5px}.tiles{display:grid;grid-template-columns:repeat(3,1fr);gap:12px;margin-top:18px}.tiles>div,.note,blockquote{background:#f2f2ff;padding:13px 16px;border-radius:8px;font-size:15px}.tiles strong{display:block;color:#493bcc;margin-bottom:3px}.note{margin-top:14px}blockquote{padding:15px 20px;font-size:17px;margin:18px 0;color:#382e99;border-left:4px solid #5145d9}
 </style>`+pages.map(([section,title,desc,content],i)=>`<article><header><b>LLMR Desktop</b><span>${section}</span></header><h1>${title}</h1><p>${desc}</p>${content}<footer><span>WINDOWS &nbsp; / &nbsp; MULTI-MODEL GUIDE</span><span>${i+1} &nbsp; / &nbsp; ${pages.length}</span></footer></article>`).join(""));
 await page.evaluate(()=>document.fonts.ready);
 const gaps=await page.evaluate(()=>[...document.querySelectorAll('footer')].map(f=>f.getBoundingClientRect().top-f.previousElementSibling.getBoundingClientRect().bottom));
 console.log('Space before footers',gaps);
 if(Math.min(...gaps)<3)throw Error('page overflow');
 await page.pdf({path:'docs/LLMR-Desktop-Guide.pdf',printBackground:true,preferCSSPageSize:true});
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
