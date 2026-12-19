using System.Diagnostics;
using System.IO;
using System.Windows;
using System.Windows.Controls;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.Wpf;

namespace LLMR.Desktop;

public partial class Shell
{
    WebView2? workspace;
    bool navigating;
    void Navigate(object sender, RoutedEventArgs e) => OpenWorkspace((string)((Button)sender).Tag);
    async void OpenWorkspace(string page, object? draft = null)
    {
        if (!online) { Warn(new Notice("Wait for the gateway to connect, then try again.")); return; }
        if (navigating) return;
        navigating = true;
        Select(Work, WorkTab);
        try
        {
            if (workspace == null) await LoadWorkspace();
            if (closing || page == "workspace") return;
            string route = page switch
            {
                "projects" or "models" or "groups" or "agents" or "chat" => page,
                "providers" => "chat",
                _ => throw new InvalidOperationException()
            };
            var core = workspace!.CoreWebView2;
            if (await core.ExecuteScriptAsync("!!document.querySelector('dialog[open]')") == "true")
                throw new Notice("Finish the open workspace dialog before switching sections.");
            if (draft != null)
            {
                core.PostWebMessageAsJson(System.Text.Json.JsonSerializer.Serialize(draft));
                return;
            }
            await core.ExecuteScriptAsync($"location.hash='#{route}'");
            if (page == "providers")
            {
                for (int i = 0; i < 30; i++)
                {
                    if (await core.ExecuteScriptAsync("document.querySelector('#chat-providers')?.offsetWidth>0") == "true")
                    {
                        await core.ExecuteScriptAsync("document.getElementById('chat-providers').click()");
                        return;
                    }
                    await Task.Delay(100);
                }
                throw new Notice("Choose Chat, then Providers in the workspace.");
            }
        }
        catch (Exception err) when (!closing)
        {
            Warn(err is Notice ? err : new Notice("Workspace could not open. Check the WebView2 Runtime and reopen Desktop. Team chat runs independently."));
            if (workspace?.CoreWebView2 == null) Select(Team, TeamTab);
        }
        catch (Exception) when (closing) { }
        finally { navigating = false; }
    }
    async Task LoadWorkspace()
    {
        var folder = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LLMR", "Desktop", App.ProfileId);
        var env = await CoreWebView2Environment.CreateAsync(null, folder);
        var web = new WebView2();
        Work.Children.Add(web);
        try
        {
            await web.EnsureCoreWebView2Async(env);
            var core = web.CoreWebView2;
            core.Settings.AreDevToolsEnabled = false;
            core.Settings.AreHostObjectsAllowed = false;
            core.Settings.AreBrowserAcceleratorKeysEnabled = false;
            core.Settings.AreDefaultContextMenusEnabled = false;
            core.Settings.IsStatusBarEnabled = false;
            core.Settings.IsGeneralAutofillEnabled = false;
            core.Settings.IsPasswordAutosaveEnabled = false;
            core.Settings.IsSwipeNavigationEnabled = false;
            web.AllowExternalDrop = false;
            bool Local(string address) => Uri.TryCreate(address, UriKind.Absolute, out var u)
                && u.GetLeftPart(UriPartial.Authority) == gateway.Origin.GetLeftPart(UriPartial.Authority) && u.UserInfo == "";
            core.NavigationStarting += (_, e) => e.Cancel = !Local(e.Uri);
            core.FrameNavigationStarting += (_, e) => e.Cancel = true;
            core.DownloadStarting += (_, e) => e.Cancel = true;
            core.WebResourceResponseReceived += (_, e) =>
            {
                if (!closing && Local(e.Request.Uri) && new Uri(e.Request.Uri).AbsolutePath == "/admin/logout" && e.Response.StatusCode == 200)
                    SignedOut();
            };
            core.PermissionRequested += (_, e) => e.State = CoreWebView2PermissionState.Deny;
            core.NewWindowRequested += (_, e) =>
            {
                e.Handled = true;
                if (e.IsUserInitiated && Local(core.Source)) External(e.Uri, false);
            };
            core.WebMessageReceived += (_, e) =>
            {
                if (!Local(e.Source)) return;
                try { External(e.TryGetWebMessageAsString(), true); } catch (ArgumentException) { }
            };
            core.ProcessFailed += (_, e) =>
            {
                if (!closing && e.ProcessFailedKind is CoreWebView2ProcessFailedKind.BrowserProcessExited or CoreWebView2ProcessFailedKind.RenderProcessExited)
                    Warn(new Notice("The editor stopped. Save any accessible drafts and reopen the app."));
            };
            var session = gateway.Session;
            var manager = core.CookieManager;
            var cookie = manager.CreateCookie(session.Name, session.Value, "127.0.0.1", "/admin/");
            cookie.IsHttpOnly = true;
            cookie.SameSite = CoreWebView2CookieSameSiteKind.Strict;
            manager.AddOrUpdateCookie(cookie);
            var ready = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
            core.NavigationCompleted += (_, e) => ready.TrySetResult(e.IsSuccess);
            core.Navigate(new Uri(gateway.Origin, "#chat").AbsoluteUri);
            if (!await ready.Task.WaitAsync(TimeSpan.FromSeconds(14))) throw new InvalidDataException();
            for (int i = 0; i < 100; i++)
            {
                if (await core.ExecuteScriptAsync("document.querySelector('#app')?.hidden === false") == "true")
                {
                    workspace = web;
                    return;
                }
                await Task.Delay(80);
            }
            throw new Notice("Workspace could not sign in. Reopen Desktop to reconnect to the running gateway.");
        }
        catch
        {
            Work.Children.Remove(web);
            web.Dispose();
            throw;
        }
    }
    void External(string value, bool login)
    {
        if (!Uri.TryCreate(value, UriKind.Absolute, out var u) || u.Scheme != "https" || !u.IsDefaultPort || u.UserInfo != "") return;
        bool signIn = u.Host == "auth.openai.com" && u.AbsolutePath == "/api/accounts/authorize";
        if (login && !signIn) return;
        if (!signIn && !(u.Host is "github.com" or "chatgpt.com" or "platform.claude.com" or "id.atlassian.com" ||
            u.Host.EndsWith(".atlassian.net", StringComparison.OrdinalIgnoreCase))) return;
        try { Process.Start(new ProcessStartInfo(u.AbsoluteUri) { UseShellExecute = true }); }
        catch { Warn(new Notice("Windows could not open the external link. Check your default browser.")); }
    }
}
