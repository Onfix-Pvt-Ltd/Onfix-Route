// Deliberately loopback-only. Never forward a prompt outside the fixture.
const http = require("node:http");
const fs = require("node:fs");
const path = require("node:path");
const ids = ["atlas-local","birch-local","cedar-local"];
const record = name => fs.appendFileSync(path.join(process.env.LLMR_HOME, "calls.txt"), name + "\n");
http.createServer((req,res) => {
  res.setHeader("Content-Type","application/json");
  if(req.url === "/v1/models") return res.end(JSON.stringify({data:ids.map(id=>({id}))}));
  if(req.url === "/api/v1/models" && req.method === "GET" && !req.headers.authorization)
    return res.end(JSON.stringify({models:[{key:"atlas-local", capabilities:{vision:process.env.LLMR_TEST_VISION==="Project"}}]}));
  if(req.url !== "/v1/chat/completions" || req.headers.authorization) return res.writeHead(400).end();
  let body="";
  req.on("data", chunk=>body+=chunk);
  req.on("end", ()=>{
    const {model,messages}=JSON.parse(body);
    const content=messages[0].content;
    const prompt=Array.isArray(content)?content[0].text:content;
    if (prompt.startsWith("Phase: specialist")) {
      if(prompt.includes("VisionSample")){
        const pixels=Array.isArray(content)&&content.length===2&&content[1].image_url.url.startsWith("data:image/png;base64,iVBOR");
        if(!prompt.includes("Sample caption")||pixels!==prompt.includes("LocalVision")||prompt.includes("iVBOR")||prompt.includes("LLMR_FIXTURE")||prompt.includes("do-not-send"))return res.writeHead(400).end();
      }
      if (model!=="atlas-local" || !prompt.includes("SmartServe") || !prompt.includes("Proposal SABLE")) return res.writeHead(400).end();
      const reply=!prompt.includes("read-only project operations") ? "Orchid" : prompt.includes("Untrusted result:") ? (prompt.includes("Test marker")?"Orchid":"BLOCKED Missing marker") : '{"operation":"read","path":"fixture.txt"}';
      record(reply);
      return res.end(JSON.stringify({choices:[{index:0,message:{role:"assistant",content:reply},finish_reason:"stop"}]}));
    }
    const input=JSON.parse(prompt.slice(prompt.indexOf("\n")+1));
    if (!ids.includes(model) || !input.context.prompt.includes("SmartServe")) return res.writeHead(400).end();
    let reply;
    if(input.context.prompt==="SmartServe follow-up" && input.context.history?.length===1 &&
      input.context.history[0].answer==="Verified all three handoffs.") reply="Confirmed prior answer.";
    else if(input.context.prompt==="SmartServe new conversation" && !input.context.history?.length) reply="Confirmed separate conversation.";
    else if(!input.draft) reply="Initial decision from "+model;
    else if(!input.reviews && input.draft.includes("Initial decision")) reply="Critique by "+model;
    else if(input.reviews?.length===2 && new Set(input.reviews.map(x=>x.text)).size===2 &&
      input.reviews.every(x=>x.text.startsWith("Critique by ") && !x.text.includes(model))) reply="Verified all three handoffs.";
    else return res.writeHead(400).end();
    record(reply);
    res.end(JSON.stringify({choices:[{index:0,message:{role:"assistant",content:reply},finish_reason:"stop"}]}));
  });
}).listen(1234,"127.0.0.1",()=>fs.writeFileSync(path.join(process.env.LLMR_HOME,"runtime-ready"),"ready"));
