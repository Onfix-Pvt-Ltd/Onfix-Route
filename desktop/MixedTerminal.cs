using System.IO;
using System.Text.Json;
using System.Windows;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.Wpf;

namespace LLMR.Desktop;

public partial class Shell
{
    WebView2? consoleView;
    TaskCompletionSource? rendered;
    void HideConsole(object sender, RoutedEventArgs e)
    {
        ConsolePanel.Visibility = Visibility.Collapsed;
        RunBar.Visibility = Visibility.Visible;
        RevealConsole.Visibility = Visibility.Visible;
        RunNote.Text = "Check native tools for permission requests.";
    }
    void ShowConsole(object sender, RoutedEventArgs e)
    {
        if (consoleView == null) return;
        RunBar.Visibility = RevealConsole.Visibility = Visibility.Collapsed;
        ConsolePanel.Visibility = Visibility.Visible;
        consoleView.Focus();
        consoleView.CoreWebView2?.PostWebMessageAsJson("{\"focus\":true}");
    }
    void EndTerminal()
    {
        rendered?.TrySetCanceled();
        rendered = null;
        ConsolePanel.Visibility = RunBar.Visibility = RevealConsole.Visibility = Visibility.Collapsed;
        var old = consoleView; consoleView = null;
        ConsoleHost.Children.Clear();
        old?.Dispose();
    }
    async Task WriteTerminal(string data, CancellationToken token)
    {
        if (consoleView == null || data.Length > 32768) throw new InvalidDataException();
        rendered = new(TaskCreationOptions.RunContinuationsAsynchronously);
        consoleView.CoreWebView2.PostWebMessageAsJson(JsonSerializer.Serialize(new { output = data }));
        await rendered.Task.WaitAsync(TimeSpan.FromSeconds(12), token);
        rendered = null;
    }
    async Task BeginTerminal(string id, string session, int turn, string label, CancellationTokenSource cancel)
    {
        var token = cancel.Token;
        var address = new Uri(gateway.Origin, "team-terminal.html").AbsoluteUri;
        var folder = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LLMR", "Desktop", App.ProfileId + "-terminal");
        ConsoleTitle.Text = label + "   ·   Native session   ·   Review permission requests here";
        ConsolePanel.Visibility = Visibility.Visible;
        var env = await CoreWebView2Environment.CreateAsync(null, folder).WaitAsync(token);
        var web = consoleView = new WebView2 { AllowExternalDrop = false };
        ConsoleHost.Children.Add(web);
        await web.EnsureCoreWebView2Async(env).WaitAsync(token);
        var core = web.CoreWebView2;
        var loaded = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        core.Settings.AreDevToolsEnabled = false;
        core.Settings.AreHostObjectsAllowed = false;
        core.Settings.AreBrowserAcceleratorKeysEnabled = false;
        core.Settings.AreDefaultContextMenusEnabled = false;
        core.Settings.IsStatusBarEnabled = false;
        core.Settings.IsGeneralAutofillEnabled = false;
        core.Settings.IsPasswordAutosaveEnabled = false;
        core.Settings.IsSwipeNavigationEnabled = false;
        bool first = true;
        core.NavigationStarting += (_, e) => { e.Cancel = !first || e.Uri != address; first = false; };
        core.FrameNavigationStarting += (_, e) => e.Cancel = true;
        core.NewWindowRequested += (_, e) => e.Handled = true;
        core.DownloadStarting += (_, e) => e.Cancel = true;
        core.PermissionRequested += (_, e) => e.State = CoreWebView2PermissionState.Deny;
        void Failed()
        {
            if (consoleView != web || token.IsCancellationRequested) return;
            if (!loaded.TrySetException(new Notice("Native tools could not open. Check WebView2 or use project tools."))) cancel.Cancel();
        }
        core.ProcessFailed += (_, _) => Failed();
        core.WebMessageReceived += async (_, e) =>
        {
            if (e.Source != address || web != consoleView || token.IsCancellationRequested) return;
            try
            {
                var msg = JsonSerializer.Deserialize<JsonElement>(e.WebMessageAsJson);
                object command;
                switch (msg.GetProperty("type").GetString())
                {
                    case "ready": loaded.TrySetResult(); return;
                    case "rendered": rendered?.TrySetResult(); return;
                    case "resize": command = new { id, session, turn, type = "resize", cols = msg.GetProperty("cols").GetInt32(), rows = msg.GetProperty("rows").GetInt32() }; break;
                    case "input": command = new { id, session, turn, type = "input", data = msg.GetProperty("data").GetString() }; break;
                    default: Failed(); return;
                }
                await gateway.Request<JsonElement>("studio/agents-control", command, token);
                if (consoleView == web) core.PostWebMessageAsJson("{\"received\":true}");
            }
            catch (Notice)
            {
                // The CLI can exit while a resize or key is in transit. The
                // stream determines the result. Never replay into a new turn.
                if (consoleView == web) RunNote.Text = "Input closed. Waiting for the agent’s report.";
            }
            catch { Failed(); }
        };
        core.Navigate(address);
        await loaded.Task.WaitAsync(TimeSpan.FromSeconds(15), token);
        ShowConsole(this, new RoutedEventArgs());
    }
}
