using System.Diagnostics;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Net.Http.Json;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace LLMR.Desktop;

internal sealed class Notice(string message) : Exception(message);
internal sealed record Health(string State);
internal sealed record Model(string Id, string Revision, [property: JsonPropertyName("model")] string ModelName, string? Label, string Provider,
    string Status, bool Local, string Destination, Health? Health, string? Detail)
{
    public string Title => string.IsNullOrWhiteSpace(Label) ? ModelName : Label;
    public string Display => $"{Title}   ·   {(Local ? "Local" : "API")}   ·   {Destination}";
}
internal sealed record Account(string Provider);
internal sealed record Catalog(Account[] Accounts, Model[] Models, bool LocalOnly);
internal sealed record Member(string Id, string Revision, string Role);
internal sealed record Pair(string Question, string Answer);
internal sealed record Attachment(string Path, string Text);
internal sealed record Step(string Stage, string Role, string Model, string Destination, bool Local, string Id, int Pixels);
internal sealed record Plan(string Token, string Reason, Step[] Steps, int Calls, decimal? CostUsd);
internal sealed record Update(int Index, string? State, string? Text, string? Error, bool Done);
internal sealed record Control(int Port, string Token);

// The local control token is read in memory, never passed on a command line,
// placed in the WebView URL, sent to a provider or written to a diagnostic.
internal sealed partial class Gateway : IAsyncDisposable
{
    static Gateway() { } // Resolve LLMR_HOME only after the desktop profile is selected.
    internal static readonly string Home = Path.GetFullPath(
        Environment.GetEnvironmentVariable("LLMR_HOME") is { Length: > 0 } path ? path :
        Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "LLMR"));
    static readonly string SharedBinary = Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "llmr.exe"));
    static readonly string Binary = Path.Combine(AppContext.BaseDirectory, "llmr.exe");
    static readonly JsonSerializerOptions Json = new() { PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower };
    readonly CookieContainer cookies = new();
    readonly HttpClient http;
    Process? owned;
    Process? listener;
    internal bool OwnsServer => owned != null;
    internal bool Legacy { get; private set; }
    internal bool TeamFilesEnabled { get; private set; }
    internal bool MixedTeams { get; private set; }
    public Uri Origin => http.BaseAddress!;
    public Cookie Session => cookies.GetCookies(new Uri(Origin, "admin/workspace"))["llmr_session_" + Origin.Port]
        ?? throw new Notice("Your session ended. Close and reopen LLMR Desktop.");
    public Gateway()
    {
        http = new(new HttpClientHandler { UseProxy = false, AllowAutoRedirect = false, CookieContainer = cookies })
        { Timeout = TimeSpan.FromSeconds(30) };
    }

    [DllImport("iphlpapi.dll")]
    static extern uint GetExtendedTcpTable(IntPtr table, ref int size, bool ordered, int family, int kind, uint reserved);
    // Only accept the IPv4 loopback listener owned by the packaged gateway.
    static int ListeningProcess(int port)
    {
        int size = 0;
        for (int attempt = 0; attempt < 3; attempt++)
        {
            IntPtr table = size == 0 ? IntPtr.Zero : Marshal.AllocHGlobal(size);
            try
            {
                uint status = GetExtendedTcpTable(table, ref size, false, 2, 3, 0);
                if (status == 122) continue;
                if (status != 0) break;
                for (int i = 0; i < Marshal.ReadInt32(table); i++)
                {
                    IntPtr row = table + 4 + 24 * i;
                    if (Marshal.ReadInt32(row, 4) == 0x0100007f &&
                        Marshal.ReadByte(row, 8) * 256 + Marshal.ReadByte(row, 9) == port)
                        return Marshal.ReadInt32(row, 20);
                }
                return 0;
            }
            finally { if (table != IntPtr.Zero) Marshal.FreeHGlobal(table); }
        }
        throw new Notice("Windows could not identify the local LLMR service. Reopen the app.");
    }

    async Task<Control?> FindAsync()
    {
        string path = Path.Combine(Home, "control.json");
        if (!File.Exists(path)) return null;
        var ctl = JsonSerializer.Deserialize<Control>(await File.ReadAllTextAsync(path), Json);
        if (ctl is not { Port: > 0 and <= 65535, Token.Length: > 0 }) throw new Notice("Invalid LLMR control file.");
        var pid = ListeningProcess(ctl.Port);
        if (pid == 0) return null;
        var process = Process.GetProcessById(pid);
        string? actual = process.MainModule?.FileName;
        if ((!string.Equals(actual, Binary, StringComparison.OrdinalIgnoreCase)
            && !string.Equals(actual, SharedBinary, StringComparison.OrdinalIgnoreCase))
            || (owned != null && owned.Id != pid))
        {
            process.Dispose();
            throw new Notice("A different process owns the saved LLMR port. Close it and try again.");
        }
        listener = process;
        return ctl;
    }

    public async Task ConnectAsync()
    {
        var ctl = await FindAsync();
        if (ctl == null)
        {
            if (!File.Exists(Binary)) throw new Notice("Keep the bundled llmr.exe beside LLMR Desktop.exe.");
            var start = new ProcessStartInfo(Binary, "start -port 0 -desktop")
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardInput = true,
                RedirectStandardError = true,
                RedirectStandardOutput = true,
                WorkingDirectory = Path.GetDirectoryName(Binary)!
            };
            start.Environment["LLMR_HOME"] = Home;
            owned = Process.Start(start) ?? throw new Notice("Windows could not launch LLMR.");
            owned.BeginOutputReadLine();
            owned.BeginErrorReadLine();
            for (int i = 0; i < 150 && ctl == null && !owned.HasExited; i++)
            {
                await Task.Delay(100);
                ctl = await FindAsync();
            }
            if (ctl == null) throw new Notice("LLMR could not start. Check your profile and close any older gateway first.");
        }
        http.BaseAddress = new Uri($"http://127.0.0.1:{ctl.Port}/");
        http.DefaultRequestHeaders.Add("Origin", Origin.GetLeftPart(UriPartial.Authority));
        await Request<JsonElement>("login", new { ctl.Token });
        var features = await Request<JsonElement>("projects/support");
        Legacy = !features.TryGetProperty("team_chat", out var ready) || !ready.GetBoolean();
        TeamFilesEnabled = features.TryGetProperty("team_files",out var files)&&files.GetBoolean();
        MixedTeams = features.TryGetProperty("mixed_teams", out var teams) && teams.GetBoolean();
        if (Legacy && !features.TryGetProperty("agents", out _))
            throw new Notice("Save your work and stop the earlier gateway, then reopen LLMR Desktop.");
    }

    async Task<HttpResponseMessage> Send(string endpoint, object? body, CancellationToken token)
    {
        if (listener == null || listener.HasExited || Origin.Port <= 0)
            throw new Notice("The gateway stopped. Save your conversation and reopen LLMR Desktop.");
        using var request = new HttpRequestMessage(body == null ? HttpMethod.Get : HttpMethod.Post, "admin/" + endpoint);
        if (body != null) request.Content = JsonContent.Create(body, options: Json);
        var result = await http.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, token);
        if (result.IsSuccessStatusCode) return result;
        using (result)
        {
            if (result.StatusCode == HttpStatusCode.Unauthorized)
                throw new Notice("Session ended. Close and reopen LLMR Desktop to sign in.");
            var data = await result.Content.ReadFromJsonAsync<JsonElement>(token);
            throw new Notice(data.GetProperty("error").GetProperty("message").GetString() ?? "Request declined.");
        }
    }

    public async Task<T> Request<T>(string path, object? data = null, CancellationToken token = default)
    {
        using var response = await Send(path, data, token);
        return await response.Content.ReadFromJsonAsync<T>(Json, token) ?? throw new InvalidDataException();
    }

    public async Task<string> Run(Plan plan, string id, Action<Update> display, CancellationToken token)
    {
        using var response = await Send(Legacy ? "studio/collaborate" : "studio/team-send", new { id, plan.Token }, token);
        if (response.Content.Headers.ContentType?.MediaType != "application/x-ndjson") throw new InvalidDataException();
        using var reader = new StreamReader(await response.Content.ReadAsStreamAsync(token), new UTF8Encoding(false, true));
        string?[] states = new string?[plan.Calls];
        bool done = false;
        string answer = "";
        int last = states.Length - 1;
        while (await reader.ReadLineAsync(token) is { } line)
        {
            if (done || line.Length > 512 * 1024) throw new InvalidDataException();
            var ev = JsonSerializer.Deserialize<Update>(line, Json) ?? throw new InvalidDataException();
            if (ev.Done)
            {
                if (!string.IsNullOrEmpty(ev.Error)) throw new Notice(ev.Error);
                if (states.Any(s => s != "completed") || string.IsNullOrWhiteSpace(answer)) throw new InvalidDataException();
                done = true;
                continue;
            }
            int i = ev.Index;
            if (i < 0 || i > last) throw new InvalidDataException();
            if (ev.State == "running")
            {
                if (states[i] != null || (i > 0 && states[0] != "completed") ||
                    (i == last && states.Take(last).Any(s => s != "completed"))) throw new InvalidDataException();
            }
            else
            {
                if (states[i] != "running" || ev.State is not ("completed" or "failed") ||
                    ev.State == "completed" && string.IsNullOrWhiteSpace(ev.Text)) throw new InvalidDataException();
                if (i == last && ev.State == "completed") answer = ev.Text!;
            }
            states[i] = ev.State;
            display(ev);
        }
        return done ? answer : throw new InvalidDataException();
    }

    public async ValueTask DisposeAsync()
    {
        if (listener != null && !listener.HasExited && http.BaseAddress != null)
        {
            using var timeout = new CancellationTokenSource(1200);
            try { await Request<JsonElement>("logout", new { }, timeout.Token); } catch { }
        }
        http.Dispose();
        listener?.Dispose();
        if (owned != null)
        {
            try { owned.StandardInput.Close(); await owned.WaitForExitAsync().WaitAsync(TimeSpan.FromSeconds(5)); }
            catch (Exception e) when (e is IOException or TimeoutException or InvalidOperationException) { }
            owned.Dispose();
        }
    }
}
