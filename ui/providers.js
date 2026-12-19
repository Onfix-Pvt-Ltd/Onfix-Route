const providers = {
  chatgpt: { name: "ChatGPT", host: "auth.openai.com", note: "Sign in with ChatGPT", icon: "chat" },
  openai: { name: "OpenAI API", host: "api.openai.com", note: "API key" },
  anthropic: { name: "Claude API", host: "api.anthropic.com", note: "Anthropic API key" },
  gemini: { name: "Gemini API", host: "generativelanguage.googleapis.com", note: "Google AI Studio key" },
  ollama: { name: "Ollama", host: "127.0.0.1:11434", local: true },
  lmstudio: { name: "LM Studio", host: "127.0.0.1:1234", local: true },
  llamacpp: { name: "llama.cpp", host: "127.0.0.1:8080", local: true },
};

export function providerName(id) {
  return providers[id]?.name || (id === "saved" ? "Saved connections" : "Demo");
}
export function providerIsLocal(id) { return Boolean(providers[id]?.local); }

function countModels(account) {
  return account.count + (account.count === 1 ? " model" : " models");
}

export function createProviders(ui, { getCatalog, isVisible, load, showPicker, update }) {
  const { $, node, icon, tag, button, openConfirm, confirmPolicy, asDate, toast, navigate, refresh } = ui;
  const dialog = $("chat-accounts");
  const welcome = $("chat-plan-welcome");
  const usageLink = () => welcome.querySelector(".chat-usage").cloneNode(true);
  let selected;
  let editing = false;
  let operation;
  let loginPending = false;
  let policy;
  let cycle = 0;
  const catalog = getCatalog;
  const accountFor = id => catalog()?.accounts.find(a => a.provider === id);

  function showMessage(id, message) {
    $(id).hidden = !message;
    $(id).textContent = message || "";
  }

  function error(message = "") {
    showMessage("chat-accounts-error", message);
  }

  function busy(message = "") {
    showMessage("chat-accounts-status", message);
    dialog.setAttribute("aria-busy", String(Boolean(message)));
    for (const el of dialog.querySelectorAll("button, input, select")) el.disabled = Boolean(message);
  }

  function clearForm() {
    $("chat-link-form").reset();
    $("chat-key").value = "";
    $("chat-plan-profile").replaceChildren();
  }

  function leave() {
    selected = null;
    editing = false;
    clearForm();
    error();
    $("chat-accounts-status").hidden = true;
  }

  function reset() {
    leave();
    cycle++;
    loginPending = false;
    policy = undefined;
    operation?.abort();
    operation = null;
    busy();
    $("chat-signin-url").removeAttribute("href");
    $("chat-provider-list").replaceChildren();
    $("chat-provider-detail").replaceChildren();
    showMessage("chat-plan-error", "");
    $("chat-plan-dismiss").disabled = $("chat-plan-continue").disabled = false;
  }

  function show(id = null) {
    if (!catalog()) return;
    leave();
    select(id);
    if (!dialog.open) dialog.showModal();
  }

  function select(id, edit = false) {
    const item = providers[id];
    const c = catalog();
    const account = accountFor(id);
    const locked = item && !item.local && c.local_only;
    selected = id;
    editing = edit;
    policy = c.local_only;
    error();
    clearForm();
    const pending = id === "chatgpt" && c.login?.pending;
    const canConnect = item && !pending && !locked && (!account || edit);
    $("chat-link-form").hidden = !canConnect;
    $("chat-accounts-title").textContent = item ? item.name : "Providers";
    $("chat-back").hidden = !item;
    $("chat-provider-list").hidden = Boolean(item);
    $("chat-provider-detail").hidden = !item || pending;
    $("chat-signing").hidden = !pending;
    if (!item) {
      listProviders(c);
    } else if (!pending) {
      const detail = $("chat-provider-detail");
      detail.replaceChildren();
      if (id === "chatgpt") {
        const active = c.login?.profiles?.find(profile => profile.id === c.login?.active);
        const plan = node("div", "chat-plan-summary");
        plan.append(node("strong", "", active?.label || "ChatGPT plan"), usageLink());
        if (account && active) plan.append(node("p", "quiet", "Disconnect first to switch accounts. Your sign-in registration stays on this device."));
        detail.append(plan);
      }
      if (account && !edit) {
        const heading = node("div", "chat-account-summary");
        heading.append(node("strong", "", countModels(account)), node("span", "", "Catalog updated " + asDate(account.updated)));
        detail.append(heading);
        const prefs = [account.auto ? "Refresh every 6 hours while Chat is open" : "Manual refresh"];
        if (!item.local) prefs.unshift(account.remember ? "Protected by Windows" : "Access ends when LLMR stops");
        detail.append(node("p", "quiet", prefs.join(" · ")));
        if (account.error) detail.append(node("p", "message error", "Catalog refresh failed. Showing the previous list. " + account.error));
        detail.append(node("p", "quiet chat-catalog-info", "LLMR checks the catalog locally for text compatibility. Refreshing the list sends no test prompt."));
        const controls = node("div", "row chat-account-actions");
        const pick = button("View models", "primary", "models", () => viewModels(id));
        controls.append(pick);
        if (!locked) {
          const refresh = button("Refresh", "subtle", "refresh", () => perform("refresh", {provider:id}, "Refreshing models…"));
          refresh.id = "chat-refresh";
          controls.append(refresh);
        }
        detail.append(controls);
      }
      if (locked) {
        const notice = node("div", "chat-lock");
        notice.append(icon("shield"), node("p", "", "Local only is on. Allow hosted routes to connect to " + item.name + ". This changes the policy for the whole gateway."));
        detail.append(notice, button("Review data policy", "subtle full", "shield", confirmPolicy));
      }
      if (account && !edit) {
        const actions = node("div", "row chat-account-manage");
        if (!locked) {
          const editButton = button("Reconnect", "bare", "edit", () => select(id, true));
          editButton.id = "chat-edit";
          actions.append(editButton);
        }
        const remove = button("Disconnect", "danger-outline", "log-out", () => disconnect(id));
        remove.id = "chat-disconnect";
        actions.append(remove);
        detail.append(actions);
      }
      if (canConnect) {
        if (account) detail.append(node("p", "message", id === "chatgpt"
          ? "Reconnecting clears the favorites for this account."
          : "Reconnecting replaces this account and clears its favorites. Gateway models linked to it may need to be added again."));
        setupForm(id, item, account, c.vault);
      }
    }
    if (dialog.open) {
      dialog.scrollTop = 0;
      if (canConnect && !$("chat-key-field").hidden) $("chat-key").focus();
      else (item ? $("chat-back") : $("chat-provider-list").querySelector("button"))?.focus();
    }
  }

  function listProviders(c) {
    const list = $("chat-provider-list");
    list.replaceChildren();
    const subtitle = node("p", "quiet", "Connect once to see available models. Listing them sends no prompt.");
    list.append(subtitle);
    for (const local of [false, true]) {
      const group = node("h3", "chat-section", local ? "On this device" : "Hosted");
      if (c.local_only && !local) group.append(tag("Local only is on", "pending"));
      list.append(group);
      for (const [id, item] of Object.entries(providers)) {
        if (Boolean(item.local) !== local) continue;
        const account = accountFor(id);
        const row = button("", "chat-provider", "", () => select(id));
        row.dataset.provider = id;
        const mark = node("span", "chat-provider-icon");
        mark.append(icon(item.icon || (local ? "cpu" : "globe")));
        const label = node("span", "chat-provider-label");
        label.append(node("strong", "", item.name));
        if (account) label.append(node("small", account.error ? "chat-catalog-error" : "", account.error ? "Catalog refresh failed" : countModels(account)));
        const pending = id === "chatgpt" && c.login?.pending;
        const hint = pending ? "Finish sign-in" : account ? "Manage" : local ? "Discover" : item.note;
        row.append(mark, label, node("span", "chat-provider-note", hint), icon("chevron"));
        list.append(row);
      }
    }
    list.append(button("Custom endpoint or advanced settings", "bare small full", "tool", () => {
      dialog.close();
      navigate("models");
    }));
  }

  function setupForm(id, item, account, vault) {
    const plan = id === "chatgpt";
    const key = !plan && !item.local;
    const remember = !item.local && vault;
    const login = catalog().login;
    const choices = login?.profiles || [];
    $("chat-plan-profiles").hidden = !plan || Boolean(login?.active) || !choices.length;
    if (!$("chat-plan-profiles").hidden) {
      for (const profile of choices) $("chat-plan-profile").add(new Option(profile.label, profile.id));
      $("chat-plan-profile").add(new Option("Use a new account", ""));
    }
    $("chat-key-field").hidden = !key;
    $("chat-key").required = key;
    $("chat-key-label").textContent = item.name + " key";
    $("chat-remember-label").hidden = !remember;
    $("chat-remember").checked = Boolean(remember && account?.remember);
    $("chat-auto").checked = Boolean(account?.auto);
    $("chat-link-description").textContent = plan
      ? "Authorize LLMR to use your eligible ChatGPT plan in this workspace only. Messages use your allowance or approved credits. LLMR won’t fall back to paid API calls."
      : key ? "LLMR will use your key to list models from " + item.host + ". Messages use your API account and may incur charges."
      : "Start " + item.name + " on this device. LLMR will look for installed models at " + item.host + ".";
    $("chat-link-privacy").textContent = item.local
      ? "The runtime controls its own network access."
      : plan ? "By default, access ends when LLMR stops. Your account label, registration and model list stay on this device."
      : "By default, access ends when LLMR stops. The model list stays on this device.";
    $("chat-link").textContent = plan ? "Continue with ChatGPT" : key ? "Connect and find models" : "Discover models";
  }

  function viewModels(id) {
    dialog.close();
    showPicker(providerName(id));
  }

  function disconnect(provider) {
    const lines = ["This removes the connection and its saved access from LLMR. Linked models may stop working. Your chats stay in this tab."];
    if (provider === "chatgpt") lines.push("Your sign-in registration stays available for reconnecting. If hosted access is allowed, LLMR will also ask OpenAI to revoke this connection.");
    const version = cycle;
    openConfirm("Disconnect " + providerName(provider) + "?", lines, "Disconnect", async () => {
      const result = await update("disconnect", { provider });
      if (version !== cycle) return;
      await load();
      if (version !== cycle) return;
      select(null);
      if (result.warning) error(result.warning);
      await refresh();
    }, true);
  }

  function startLogin(raw, popup) {
    const url = new URL(raw);
    if (url.origin !== "https://auth.openai.com" || url.username || url.password || url.pathname !== "/api/accounts/authorize") {
      throw new Error("Invalid sign-in destination. Restart LLMR and try again.");
    }
    $("chat-signin-url").href = url.href;
    $("chat-signin-url").hidden = false;
    if (window.chrome?.webview?.postMessage) window.chrome.webview.postMessage(url.href);
    else if (popup && !popup.closed) popup.location.replace(url.href);
  }

  async function perform(path, payload, message, popup = null) {
    if (operation) return;
    const task = operation = new AbortController();
    const id = selected;
    error();
    busy(message);
    try {
      const result = await update(path, payload, task.signal);
      if (task.signal.aborted) return;
      if (path === "signin") startLogin(result.url, popup);
      await load();
      if (task.signal.aborted || !dialog.open) return;
      if (path === "connect" && accountFor(id)) {
        viewModels(id);
      } else {
        select(id);
        if (path === "signin" && catalog().login?.error) error(catalog().login.error);
      }
    } catch (e) {
      popup?.close();
      if (task.signal.aborted) return;
      error(e.message);
      if (path === "refresh") await load();
    } finally {
      if (operation === task) {
        operation = null;
        busy();
        if (path === "refresh" && $("chat-accounts-error").hidden) showMessage("chat-accounts-status", "Model list updated.");
        dialog.querySelector("#chat-accounts-error:not([hidden])")?.scrollIntoView({block: "nearest"});
      }
    }
  }

  function connect(event) {
    event.preventDefault();
    if (operation || !selected) return;
    const plan = selected === "chatgpt";
    const local = providerIsLocal(selected);
    const payload = { remember: !local && $("chat-remember").checked, auto: $("chat-auto").checked };
    if (plan) {
      payload.profile = catalog().login?.active || $("chat-plan-profile").value;
      // Reserve a tab during the click so browsers don't block the asynchronous redirect.
      const popup = window.chrome?.webview?.postMessage ? null : window.open("about:blank", "_blank");
      if (popup) popup.opener = null;
      perform("signin", payload, "Preparing sign-in…", popup);
      return;
    }
    payload.provider = selected;
    if (!local) {
      payload.secret = $("chat-key").value.trim();
      $("chat-key").value = "";
    }
    perform("connect", payload, "Looking for available models…");
  }

  async function acknowledge(showModels) {
    if ($("chat-plan-continue").disabled) return;
    const version = cycle;
    $("chat-plan-dismiss").disabled = $("chat-plan-continue").disabled = true;
    try {
      await update("welcome", {});
      if (version !== cycle) return;
      if (catalog()?.login) catalog().login.welcome = false;
      welcome.close();
      if (isVisible() && showModels && accountFor("chatgpt")) showPicker(providerName("chatgpt"));
    } catch (e) {
      if (version === cycle) {
        if (!showModels) welcome.close();
        else showMessage("chat-plan-error", e.message);
      }
    } finally {
      if (version === cycle) $("chat-plan-dismiss").disabled = $("chat-plan-continue").disabled = false;
    }
  }

  function sync() {
    const c = catalog();
    const pending = Boolean(c.login?.pending);
    const completed = loginPending && !pending;
    loginPending = pending;
    if (!pending) {
      $("chat-signin-url").hidden = true;
      $("chat-signin-url").removeAttribute("href");
    }
    if (c.login?.welcome && accountFor("chatgpt") && !pending && !c.login?.error && isVisible()) {
      if (dialog.open && selected === "chatgpt") dialog.close();
      if (!document.querySelector("dialog[open]")) {
        showMessage("chat-plan-error", "");
        welcome.showModal();
      }
      return;
    }
    if (welcome.open && !c.login?.welcome) welcome.close();
    if (!dialog.open) {
      if (completed) toast(c.login?.error || (accountFor("chatgpt") ? "ChatGPT connected" : "Sign-in ended"));
      return;
    }
    if (operation) return;
    if ((completed || pending) && selected === "chatgpt") {
      if (completed && !c.login?.error && accountFor("chatgpt")) return viewModels("chatgpt");
      if (pending && !$("chat-signing").hidden) return;
      select("chatgpt");
      error(c.login?.error);
    } else if (policy !== c.local_only) select(selected, editing);
    else if (!selected && completed) listProviders(c);
  }

  function bind() {
    dialog.addEventListener("close", leave);
    dialog.addEventListener("cancel", event => { if (operation) event.preventDefault(); });
    $("chat-link-form").onsubmit = connect;
    $("chat-cancel-login").onclick = () => perform("cancel", {}, "Canceling sign-in…");
    $("chat-back").onclick = () => select(editing ? selected : null);
    welcome.oncancel = event => { event.preventDefault(); acknowledge(false); };
    $("chat-plan-dismiss").onclick = () => acknowledge(false);
    $("chat-plan-continue").onclick = () => acknowledge(true);
  }

  function offline() {
    if (dialog.open) error("Gateway unavailable. Check that LLMR is running, then try again.");
  }

  return { bind, reset, show, sync, offline, usageLink };
}
