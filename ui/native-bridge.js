// Only load the terminal renderer after explicit launch approval. There is
// one response stream, one in-memory control capability and no reconnect.
async function renderer() {
  const [core, addon] = await Promise.all([
    import("./xterm.js"), import("./xterm-fit.js"),
    new Promise((resolve, reject) => {
      let sheet = document.querySelector('link[href="/xterm.css"]');
      if (sheet?.sheet) return resolve();
      if (!sheet) {
        sheet = document.createElement("link");
        sheet.href = "/xterm.css";
        sheet.rel = "stylesheet";
        document.head.append(sheet);
      }
      sheet.addEventListener("load", resolve, {once:true});
      sheet.addEventListener("error", () => {
        sheet.remove();
        reject(new Error("Couldn’t load the session display. Reload the dashboard."));
      }, {once:true});
    }),
  ]);
  return [core.Terminal, addon.FitAddon];
}

function restoreBytes(encoded) {
  if (typeof encoded !== "string" || encoded.length > 32768) throw new Error("Invalid terminal output.");
  return Uint8Array.from(atob(encoded), char => char.charCodeAt(0));
}

// One isolated display and bounded input queue per native turn. Aborting
// the turn disposes the renderer and discards unsent input before reuse.
export async function openDisplay({ host, signal, send, fail }) {
  const [Terminal, FitAddon] = await renderer();
  signal.throwIfAborted();
  let term, fitter, observer, pendingFrame, writing, active = false;
  const queue = [];
  signal.addEventListener("abort", () => {
    observer?.disconnect();
    cancelAnimationFrame(pendingFrame);
    queue.length = 0;
    term?.dispose();
  }, { once:true });
  async function pump() {
    if (writing || signal.aborted) return;
    writing = true;
    try {
      while (!signal.aborted && queue.length) {
        const request = queue.shift();
        const reply = await send(request);
        if (!reply?.ok) throw new Error("The coding tool stopped accepting input.");
      }
    } catch (err) { if (!signal.aborted) fail(err); }
    finally { writing = false; }
  }
  function enqueue(event) {
    if (!active || signal.aborted) return;
    if (queue.length >= 128) return fail(new Error("Input exceeded the session buffer. Start a new session."));
    const tail = queue.at(-1);
    if (tail?.type === "resize" && event.type === "resize") queue.pop();
    else if (event.type === "input" && tail?.type === "input" && tail.data.length + event.data.length <= 1024) {
      tail.data += event.data;
      return;
    }
    queue.push(event);
    void pump();
  }
  function input(data) {
    // Bound JSON expansion and avoid splitting UTF-16 surrogate pairs.
    let part = "";
    for (const char of data) {
      part += char;
      if (part.length >= 1024) { enqueue({type:"input",data:part}); part = ""; }
    }
    if (part) enqueue({type:"input",data:part});
  }
  function fit() {
    if (signal.aborted || !fitter || !host.clientWidth || !host.clientHeight) return;
    const size = fitter.proposeDimensions();
    if (!size) return;
    term.resize(Math.min(360, Math.max(20, size.cols)), Math.min(150, Math.max(5, size.rows)));
  }
  function focus() { if (!signal.aborted) term?.focus(); }
  function insert(text) {
    if (signal.aborted || !active) return;
    // An explicit insert never sends Enter or a terminal control sequence.
    let draft = text.replace(/\r\n?/g, "\n").replace(/[\x00-\x09\x0b-\x1f\x7f-\x9f]/g, " ");
    if (!term.modes.bracketedPasteMode) draft = draft.replace(/\n/g, " ");
    term.paste(draft);
    focus();
  }
  function key(text) {
    if (!signal.aborted && active) { input(text); focus(); }
  }
  term = new Terminal({
    cols:90, rows:24, scrollback:3000, fontSize:14, lineHeight:1.16, cursorBlink:true,
    fontFamily:'Consolas, "Cascadia Mono", monospace',
    theme:{background:"#111827", foreground:"#e5eaf5", cursor:"#c6ceff", selectionBackground:"#394576"},
    linkHandler:{activate(){}}, allowProposedApi:false, allowTransparency:false,
    windowOptions:{}, windowsPty:{backend:"conpty",buildNumber:22621},
  });
  fitter = new FitAddon();
  term.loadAddon(fitter);
  term.open(host);
  term.textarea?.setAttribute("aria-label","Interactive coding session");
  // Escape codes cannot access the clipboard, change the page title,
  // launch a link or take over the workspace's focus shortcut.
  for (const n of [0,1,2,8,52]) term.parser.registerOscHandler(n, () => true);
  term.attachCustomKeyEventHandler(e => !(e.ctrlKey && e.shiftKey && e.code === "Space"));
  fit();
  term.onData(input);
  term.onResize(({cols,rows}) => enqueue({type:"resize",cols,rows}));
  observer = new ResizeObserver(() => {
    cancelAnimationFrame(pendingFrame);
    pendingFrame = requestAnimationFrame(fit);
  });
  observer.observe(host);
  function activate({cols,rows}) {
    if (signal.aborted) return;
    active = true;
    if (term.cols !== cols || term.rows !== rows) enqueue({type:"resize",cols:term.cols,rows:term.rows});
  }
  function write(encoded) {
    const bytes = restoreBytes(encoded);
    signal.throwIfAborted();
    // Apply backpressure before reading the next chunk.
    return new Promise(resolve => {
      const resume = () => { signal.removeEventListener("abort",resume); resolve(); };
      signal.addEventListener("abort",resume,{once:true});
      term.write(bytes,resume);
    });
  }
  return { cols:term.cols, rows:term.rows, activate, insert, key, focus, fit, write };
}

export function mountNative({api, host, id, token, signal, onReady}) {
  const controller = new AbortController();
  const options = { signal:controller.signal };
  let display, session, reader, error, closed = false;
  const complete = () => {
    if (closed) return;
    closed = true;
    signal.removeEventListener("abort", stop);
    controller.abort();
    reader?.cancel().catch(() => {});
  };
  function stop() {
    // Stream disconnect also terminates the server job, including during
    // startup, before a control capability has been returned.
    if (session && !closed) api("studio/native-control", {id, session, type:"stop"}).catch(() => {});
    complete();
  }
  function fail(reason) {
    if (closed) return;
    error = reason;
    stop();
  }
  async function connect() {
    display = await openDisplay({host, signal:options.signal, fail,
      send: request => api("studio/native-control", {id, session, ...request}, options),
    });
    if (closed) return;
    const { cols, rows } = display;
    const response = await api("studio/native-start", {id,token,cols,rows}, {...options,raw:true});
    if (!response.body) throw new Error("The coding tool didn’t open a display.");
    reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let pending = "";
    while (!closed) {
      const part = await reader.read();
      if (part.done) break;
      pending += part.value;
      let end;
      while (!closed && (end=pending.indexOf("\n")) >= 0) {
        const row = JSON.parse(pending.slice(0,end));
        pending = pending.slice(end+1);
        if (row.error) throw new Error(row.error);
        if (!session) {
          if (!/^live_[\w-]{43}$/.test(row.session)) throw new Error("Unexpected session response.");
          session = row.session;
          display.activate({cols,rows});
          onReady();
        } else if (row.output) {
          await display.write(row.output);
        } else if (row.ended) return;
        else if (!row.alive) throw new Error("Unexpected terminal event.");
      }
      if (pending.length > 65536) throw new Error("Unexpected session output.");
    }
    if (!closed) throw new Error("Connection lost. Check saved files before starting another session.");
  }
  if (signal.aborted) stop();
  else signal.addEventListener("abort",stop,{once:true});
  const done = (async () => {
    try { if (!closed) await connect(); }
    catch (err) { if (!closed) throw err; }
    finally { complete(); }
    if (error) throw error;
  })();
  return { done, stop, insert: text => display?.insert(text), key: text => display?.key(text),
    focus: () => display?.focus(), fit: () => display?.fit() };
}
