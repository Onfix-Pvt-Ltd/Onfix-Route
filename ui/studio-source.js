const keywords = new Set((
  "abstract and as assert async await break case catch chan class const continue def default defer " +
  "del do else elif enum except export extends fallthrough finally for from func function global " +
  "go goto if implements import in instanceof interface is lambda let map match new nonlocal of or " +
  "package pass private public raise range return select static struct switch throw try type typeof " +
  "var while with yield"
).split(" "));
const literals = new Set(["true", "false", "null", "undefined", "nil", "True", "False", "None"]);

// Limit both scanner work and the number of styled nodes in an editable buffer.
const maxHighlightLength = 65536;
const maxTokens = 3500;
const languageByExt = {
  js:"js", jsx:"js", mjs:"js", cjs:"js", ts:"js", tsx:"js", mts:"js", cts:"js",
  py:"py", go:"go", json:"json", css:"css", html:"html", htm:"html", svg:"html", xml:"html",
};
const strings = /"(?:\\[\s\S]|[^"\\\n])*"?|'(?:\\[\s\S]|[^'\\\n])*'?/;
const blockComment = /\/\*[\s\S]*?(?:\*\/|$)/;
const langPatterns = {
  js:[/\/\/[^\n]*/, blockComment, /`(?:\\[\s\S]|[^`\\])*`?/],
  go:[/\/\/[^\n]*/, blockComment, /`[^`]*`?/],
  py:[/#[^\n]*/, /"""[\s\S]*?(?:"""|$)|'''[\s\S]*?(?:'''|$)/],
  css:[blockComment, /#[0-9a-fA-F]{3,8}\b/],
  html:[/<!--[\s\S]*?(?:-->|$)/, /<\/?[\w:-]+/],
  json:[],
};

function syntaxNodes(source, language) {
  const tokens = new RegExp([
    ...langPatterns[language], strings, /\b(?:0[xX][a-fA-F\d_]+|\d[\d_]*(?:\.\d+)?(?:[Ee][+-]?\d+)?)/,
    /[A-Za-z_$][\w$]*/
  ].map(pattern => pattern.source).join("|"), "g");
  const fragment = document.createDocumentFragment();
  let end = 0;
  let styled = 0;
  for (const match of source.matchAll(tokens)) {
    const token = match[0];
    let style;
    if (token.startsWith("//") || token.startsWith("/*") || token.startsWith("<!--") || (language === "py" && token[0] === "#")) style = "comment";
    else if ('"\'`'.includes(token[0])) style = "string";
    else if (token[0] === "<" || keywords.has(token)) style = "keyword";
    else if (/^[\d#]/.test(token) || literals.has(token)) style = "literal";
    else continue;
    if (++styled > maxTokens) return null;
    fragment.append(source.slice(end, match.index));
    const span = document.createElement("span");
    span.className = "studio-token-" + style;
    span.textContent = token;
    fragment.append(span);
    end = match.index + token.length;
  }
  fragment.append(source.slice(end));
  return fragment;
}

function findButton(id, label, caption) {
  const button = document.createElement("button");
  button.type = "button";
  button.id = "studio-find-" + id;
  button.className = "button bare small";
  button.setAttribute("aria-label", label);
  button.title = label;
  button.textContent = caption;
  return button;
}

export function createCodeSurface(input) {
  const source = input.closest(".studio-source");
  const editor = input.closest(".studio-editor");
  const stage = document.createElement("div");
  stage.className = "studio-source-stage";
  const layer = document.createElement("pre");
  layer.id = "studio-syntax";
  layer.setAttribute("aria-hidden", "true");
  input.before(stage);
  stage.append(layer, input);

  const open = findButton("open", "Find in file", "Find");
  const panel = document.createElement("div");
  panel.id = "studio-find-bar";
  panel.hidden = true;
  panel.setAttribute("role", "search");
  panel.setAttribute("aria-label", "Find in file");
  open.setAttribute("aria-controls", panel.id);
  open.setAttribute("aria-expanded", "false");
  editor.querySelector("#studio-undo").before(open);
  const query = document.createElement("input");
  query.type = "text";
  query.id = "studio-find";
  query.placeholder = "Find in file";
  query.setAttribute("aria-label", "Find in file, case sensitive");
  query.autocomplete = "off";
  query.spellcheck = false;
  const status = document.createElement("span");
  status.id = "studio-find-status";
  status.setAttribute("role", "status");
  const prev = findButton("prev", "Previous match", "↑");
  const next = findButton("next", "Next match", "↓");
  const close = findButton("close", "Close find", "×");
  panel.append(query, status, prev, next, close);
  source.before(panel);

  let path = "";
  let language;
  let rendered = null;
  let frame = 0;

  function highlightMatch(start, end) {
    if (!globalThis.CSS?.highlights) return;
    CSS.highlights.delete("studio-find-match");
    if (start === undefined || !stage.classList.contains("studio-colored")) return;
    const range = document.createRange();
    const walker = document.createTreeWalker(layer, NodeFilter.SHOW_TEXT);
    let offset = 0;
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const limit = offset + node.length;
      if (start >= offset && start < limit) range.setStart(node, start - offset);
      if (end > offset && end <= limit) {
        range.setEnd(node, end - offset);
        CSS.highlights.set("studio-find-match", new Highlight(range));
        break;
      }
      offset = limit;
    }
  }
  function align() {
    layer.style.transform = "translate(" + (-input.scrollLeft) + "px," + (-input.scrollTop) + "px)";
  }
  function render() {
    frame = 0;
    const value = input.value;
    if (value === rendered) return;
    highlightMatch();
    const nodes = language && value.length <= maxHighlightLength && syntaxNodes(value, language);
    layer.replaceChildren();
    if (nodes) layer.append(nodes);
    stage.classList.toggle("studio-colored", Boolean(nodes));
    align();
    rendered = value.length <= maxHighlightLength ? value : null;
  }
  function hideFind() {
    highlightMatch();
    panel.hidden = true;
    open.setAttribute("aria-expanded", "false");
    query.value = "";
    status.textContent = "";
  }
  function sync(nextPath = "") {
    if (path !== nextPath) {
      hideFind();
      rendered = null;
    }
    path = nextPath;
    const ext = path.split(".").pop().toLowerCase();
    language = Object.hasOwn(languageByExt, ext) ? languageByExt[ext] : undefined;
    if (frame) cancelAnimationFrame(frame);
    frame = 0;
    if (path) render();
    else {
      hideFind();
      rendered = null;
      layer.replaceChildren();
      stage.classList.remove("studio-colored");
    }
  }

  function find(direction, advance) {
    highlightMatch();
    const term = query.value;
    if (!term) {
      status.textContent = "";
      return;
    }
    const value = input.value;
    const start = input.selectionStart;
    let index;
    if (direction > 0) {
      index = value.indexOf(term, advance ? input.selectionEnd : start);
      if (index < 0) index = value.indexOf(term);
    } else {
      index = start > 0 ? value.lastIndexOf(term, start - 1) : -1;
      if (index < 0) index = value.lastIndexOf(term);
    }
    if (index < 0) {
      status.textContent = "No matches";
      return;
    }
    input.setSelectionRange(index, index + term.length);
    let line = 0;
    let lineStart = 0;
    for (let nl = value.indexOf("\n"); nl >= 0 && nl < index; nl = value.indexOf("\n", lineStart)) {
      line++;
      lineStart = nl + 1;
    }
    const top = line * 22 + 14;
    if (top < input.scrollTop || top + 22 > input.scrollTop + input.clientHeight) {
      input.scrollTop = Math.max(0, top - input.clientHeight / 2);
    }
    // Focus the native selection when the user navigates to a match.
    if (advance) {
      input.focus({preventScroll:true});
      input.setSelectionRange(index, index + term.length);
    }
    highlightMatch(index, index + term.length);
    status.textContent = "Line " + (line + 1);
    align();
  }
  function showFind() {
    if (!path) return;
    if (panel.hidden && input.selectionEnd > input.selectionStart && input.selectionEnd - input.selectionStart <= 256) {
      const selection = input.value.slice(input.selectionStart, input.selectionEnd);
      if (!selection.includes("\n")) query.value = selection;
    }
    panel.hidden = false;
    open.setAttribute("aria-expanded", "true");
    query.focus();
    query.select();
  }
  open.onclick = showFind;
  close.onclick = () => { hideFind(); input.focus(); };
  next.onclick = () => find(1, true);
  prev.onclick = () => find(-1, true);
  query.oninput = () => find(1, false);
  editor.addEventListener("keydown", event => {
    if (!path || event.isComposing) return;
    if ((event.ctrlKey || event.metaKey) && !event.shiftKey && event.key.toLowerCase() === "f") {
      event.preventDefault();
      showFind();
    } else if (!panel.hidden && event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      close.click();
    } else if (event.target === query && event.key === "Enter") {
      event.preventDefault();
      find(event.shiftKey ? -1 : 1, true);
      query.focus({preventScroll:true});
    }
  });
  input.addEventListener("input", () => {
    if (!path) return;
    status.textContent = "";
    if (!frame) frame = requestAnimationFrame(render);
  });
  input.addEventListener("scroll", align, {passive:true});
  return {sync};
}
