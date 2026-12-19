import {openDisplay} from "./native-bridge.js";

// This view receives terminal bytes only. The desktop owns the gateway
// session and attaches the live turn ID to each permitted control.
const bridge = window.chrome?.webview;
const lifetime = new AbortController();
const stop = () => lifetime.abort();
window.addEventListener("pagehide",stop,{once:true});
function fail() {
  if(!lifetime.signal.aborted) bridge?.postMessage({type:"error"});
  stop();
}
if(bridge) {
  try {
    let acknowledge;
    const display=await openDisplay({
      host:document.getElementById("screen"), signal:lifetime.signal, fail,
      send(request) {
        return new Promise(resolve => {
          acknowledge=resolve;
          bridge.postMessage(request);
        });
      }
    });
    bridge.addEventListener("message",async ({data})=>{
      try {
        if (data.output) {
          await display.write(data.output);
          bridge.postMessage({type:"rendered"});
        } else if (data.received) {
          acknowledge?.({ok:true});
          acknowledge=undefined;
        } else if (data.focus) display.focus();
      } catch { fail(); }
    });
    bridge.postMessage({type:"ready"});
    display.activate({cols:90,rows:24});
    display.focus();
  } catch { fail(); }
}
