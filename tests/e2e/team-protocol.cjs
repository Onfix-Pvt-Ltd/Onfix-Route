const fs=require("node:fs");
const path=require("node:path");
const assert=require("node:assert/strict");

async function checkTeam(){
  const src=name=>fs.readFileSync(path.join(__dirname,"../../ui",name),"utf8");
  const uri=text=>"data:text/javascript;base64,"+Buffer.from(text).toString("base64");
  const {runTask}=await import(uri(src("studio-collab.js").replace("./studio-actions.js",uri(src("studio-actions.js")))));
  const plan={token:"once",calls:4,steps:["draft","review","review","final"].map((stage,i)=>({stage,id:["lead","a","b","lead"][i]}))};
  const events=[];
  const send=async (frames,mode="agent")=>runTask(async(route,body,config)=>{
    assert.equal(route,"studio/collaborate");
    assert.deepEqual(body,{id:"project",token:"once"});
    assert(config.raw);
    return new Response(new ReadableStream({start(c){
      for(const b of Buffer.from(frames.map(frame=>JSON.stringify(frame)+"\n").join(""))) c.enqueue(Uint8Array.of(b));
      c.close();
    }}));
  },{id:"project",token:"once",plan,mode,onEvent:e=>events.push(e)});
  const start=index=>({index,state:"running"});
  const finish=(index,text)=>({index,state:"completed",text});
  const draft=JSON.stringify({message:"Unapproved draft",command:"echo draft"});
  const final=JSON.stringify({message:"Use café",command:"echo final"});
  const all=[start(0),finish(0,draft),start(1),start(2),finish(2,"Review B"),finish(1,"Review A"),start(3),finish(3,final),{done:true}];
  assert.deepEqual(await send(all),{text:"Use café",command:"echo final"});
  assert.equal(events.length,8);
  for (const mode of ["ask","plan"]) assert.deepEqual(await send(all,mode),{text:final});
  for(const bad of [
    all.slice(0,-1),[...all,{done:true}],[{done:true}],[start(1)],
    [...all.slice(0,4),start(3)], [start(0),finish(0,draft),{done:true}],
    [start(0),{index:0,state:"failed",error:"upstream"},{done:true,error:"interrupted"}],
    [start(0),finish(0,draft),finish(0,draft)], [start(-1)]
  ]) await assert.rejects(send(bad));
}
module.exports=checkTeam;
if(require.main===module) checkTeam().then(()=>console.log("Team stream checks passed."));
