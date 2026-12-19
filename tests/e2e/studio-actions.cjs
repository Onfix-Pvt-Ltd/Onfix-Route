// Offline checks for the browser protocol. Run directly with Node or as
// part of TestStudioBrowser. No filesystem, shell or provider tools on model turns.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

async function checkActions() {
  const source = fs.readFileSync(path.join(__dirname,"../../ui/studio-actions.js"));
  const {assist,runCommand} = await import("data:text/javascript;base64,"+source.toString("base64"));
  const model = {id:"local",revision:"selected",provider:"ollama"};
  const document = {path:"src/cart.ts",text:"return amount > 0;\n",revision:"local-file-revision"};
  const options = {mode:"agent",model,prompt:"Correct the boundary.",document,shell:"sh"};
  const command = "node --test";
  const valid = JSON.stringify({message:"Check zero.",command,edit:{path:document.path,find:" > ",replace:" >= "}});
  const calls = [];
  function run(text, other={}) {
    return assist(async (route,body)=>{
      assert.equal(route,"workspace/send");
      assert.equal(body.id,model.id);
      assert.equal(body.revision,model.revision);
      assert(!JSON.stringify(body).includes(document.revision));
      calls.push(body.messages);
      return {text};
    },{...options,...other});
  }
  for(const mode of ["ask","plan"]) assert.deepEqual(await run(valid,{mode}),{text:valid});
  assert.deepEqual(await run(valid,{model:{...model,provider:"demo"}}),{text:valid});
  const result = await run("~~~json\n"+valid+"\n~~~");
  assert.equal(result.command,command);
  assert.deepEqual(result.edit,{...document,text:"return amount >= 0;\n"});
  // Invalid actions invalidate the whole suggestion, including a valid command.
  for(const edit of [
    {path:"../other",text:"new"}, {path:"C:/file.js",text:"new"}, {path:".env",text:"new"},
    {path:document.path,find:" ",replace:""}, {path:document.path,find:"missing",replace:""},
    {path:document.path,text:" "}, {path:"new.txt",find:"other",replace:"x"}
  ]){
    const result = await run(JSON.stringify({message:"Edit",edit,command}));
    assert.deepEqual(Object.keys(result),["text"]);
  }
  for(const command of ["", "x\u202Ey", "x\r", "x\0"]) {
    const result = await run(JSON.stringify({message:"Test",command}));
    assert.deepEqual(Object.keys(result),["text"]);
  }
  assert.deepEqual(await run("invalid JSON"),{text:"invalid JSON"});
  const other = {path:"new.txt",text:"draft"};
  assert.deepEqual((await run(JSON.stringify({message:"New",edit:other}))).edit,{...other,revision:""});
  const history=[{role:"user",content:"question"},{role:"assistant",content:"answer"}];
  await run("answer",{history,document:null});
  assert.deepEqual(calls.at(-1).slice(0,-1),history);
  assert(!JSON.stringify(calls.at(-1)).includes("amount"));
  await run("answer",{history:[history[0],{role:"assistant",content:"a".repeat(65536)}]});
  assert.equal(calls.at(-1).length,1);
  const before=calls.length;
  for(const text of ["api_key = 'example-password'", "-----BEGIN PRIVATE KEY-----", "é".repeat(25*1024)]){
    await assert.rejects(run("ignored",{document:{...document,text}}),/credentials|48 KiB/);
  }
  assert.equal(calls.length,before);
  const frames = JSON.stringify({output:"café\n"})+"\n"+JSON.stringify({result:{exit_code:7}})+"\n";
  const consume = text => {
    let output="";
    return runCommand(async (route,body,config)=>{
      assert.equal(route,"studio/run");
      assert.deepEqual(body,{id:"project",token:"one-use"});
      assert(config.raw);
      return new Response(new ReadableStream({start(c){
        for (const b of Buffer.from(text)) c.enqueue(Uint8Array.of(b));
        c.close();
      }}));
    },{id:"project",token:"one-use",onOutput:part=>output+=part}).then(result=>({result,output}));
  };
  assert.deepEqual(await consume(frames),{result:{exit_code:7},output:"café\n"});
  await assert.rejects(consume(frames.slice(0,-1)),/disconnected/);
}
module.exports=checkActions;
if (require.main===module) checkActions().then(()=>console.log("Assistant and command protocol checks passed."));
