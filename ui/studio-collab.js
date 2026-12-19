import { proposal } from "./studio-actions.js";

// Previews never send an inference request. Do not forward the editor revision,
// project path, personal drafts, file handles or command results to a model.
export async function previewTask(api, {id,strategy,members,seconds,budget,mode,prompt,document,history,signal}) {
  const context = {mode,prompt,history,document:document ? {path:document.path,text:document.text} : null};
  return api("studio/plan",{id,strategy,members,seconds,budget,context},{signal});
}

// Treat any disconnect, missing step or unexpected ordering as incomplete.
// Only the reviewed final step is allowed to expose editor or shell controls.
export async function runTask(api, {id,token,plan,mode,document,signal,onEvent}) {
  const invalid = () => new Error("The task did not finish cleanly. Check completed calls before starting another task.");
  const steps = plan.steps;
  const last = steps.length - 1;
  if (steps.length !== plan.calls || plan.token !== token ||
      !(last === 0 && steps[0].stage === "solo" ||
        last >= 2 && last <= 4 && steps[0].stage === "draft" &&
        steps.slice(1,last).every(s => s.stage === "review") && steps[last].stage === "final" &&
        steps[0].id === steps[last].id)) throw invalid();

  const response = await api("studio/collaborate",{id,token},{signal,raw:true});
  const reader = response.body.pipeThrough(new TextDecoderStream("utf-8",{fatal:true})).getReader();
  const states = steps.map(() => "queued");
  let pending = "", complete = false, answer = "";
  function receive(event) {
    if (complete) throw invalid();
    if (event.done === true) {
      if (event.error) throw new Error(event.error);
      if (!answer.trim() || states.some(s => s !== "completed")) throw invalid();
      complete = true;
      return;
    }
    const {index,state,text,error,ms} = event;
    if (!Number.isInteger(index) || index < 0 || index > last) throw invalid();
    if (state === "running") {
      if (states[index] !== "queued" || index && states[0] !== "completed" ||
          index === last && states.slice(0,last).some(s => s !== "completed")) throw invalid();
    } else if (state === "completed" || state === "failed") {
      if (states[index] !== "running") throw invalid();
      if (state === "completed") {
        if (typeof text !== "string" || !text.trim()) throw invalid();
        if (index === last) answer = text;
      }
    } else throw invalid();
    states[index] = state;
    onEvent({index,state,text,error,ms});
  }
  try {
    for (;;) {
      const {value,done} = await reader.read();
      signal?.throwIfAborted();
      if (done) break;
      pending += value;
      let end;
      while ((end = pending.indexOf("\n")) >= 0) {
        receive(JSON.parse(pending.slice(0,end)));
        pending = pending.slice(end+1);
      }
      if (pending.length > 512 * 1024) throw invalid();
    }
    if (pending || !complete) throw invalid();
    return mode === "agent" ? proposal(answer,document) : {text:answer};
  } finally {
    await reader.cancel().catch(()=>{});
  }
}
