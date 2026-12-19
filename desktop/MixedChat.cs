using System.IO;
using System.Runtime.CompilerServices;
using System.Text;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;

namespace LLMR.Desktop;

internal sealed record TeamStep(string Tool, string Phase, string Role, string Label, string Destination, bool Conditional, bool Local, int Pixels)
{
    public string Specialty => Role == "ui" ? "UI" : char.ToUpperInvariant(Role[0]) + Role[1..];
    public string Title => Label + "   ·   " + (Phase switch
    {
        "plan" => "Plan",
        "specialist" => "Local feedback",
        "implement" => "Edit",
        "review" => "Review",
        "challenge" => "Challenge",
        "decide" => "Decision",
        _ => "Investigate"
    });
}
internal sealed record TeamPlan(string Token, TeamStep[] Steps, Login[] Accounts, string Path, string Project, string Branch, string Reason);
internal sealed record TeamEvent(string? Session, int Turn, string? Tool, string? Phase, int Ready, int Picked,
    string? Output, string? Activity, int Report, string? Summary, bool Waiting, bool Alive, string? Result, string? Message, string? Diagnostic);

internal sealed partial class Gateway
{
    internal async IAsyncEnumerable<TeamEvent> TeamStream(string id, string review, [EnumeratorCancellation] CancellationToken token)
    {
        using var response = await Send("studio/mixed-start", new { id, token = review, cols = 90, rows = 24 }, token);
        if (response.Content.Headers.ContentType?.MediaType != "application/x-ndjson") throw new InvalidDataException();
        using var reader = new StreamReader(await response.Content.ReadAsStreamAsync(token), new UTF8Encoding(false, true));
        while (await reader.ReadLineAsync(token) is { } line)
        {
            if (line.Length > 128 * 1024) throw new InvalidDataException();
            yield return JsonSerializer.Deserialize<TeamEvent>(line, Json) ?? throw new InvalidDataException();
        }
    }
}

public partial class Shell
{
    TaskCompletionSource? handoff;
    void ResumeTeam(object sender, RoutedEventArgs e)
    {
        ContinueTurn.IsEnabled = false;
        handoff?.TrySetResult();
    }
    static void CheckTeam(TeamPlan plan, TeamOptions options, Member[] members, Chat active, bool team)
    {
        if (string.IsNullOrEmpty(plan.Token) || plan.Accounts.Length != 2 ||
            !plan.Accounts.Any(a => a.Name == "codex" && a.State == "signed_in" && a.Billing == "ChatGPT") ||
            !plan.Accounts.Any(a => a.Name == "claude" && a.State == "signed_in" && a.Billing is "Claude Pro" or "Claude Max" or "Claude Ultra" or "Claude Enterprise" or "Claude Team") ||
            (options.ProjectId == "") != (plan.Path == "") || options.ProjectId != "" && options.ProjectName != plan.Project) throw new InvalidDataException();
        foreach (var s in plan.Steps)
        {
            if (s.Local)
            {
                if (!active.Members.Any(m => m.Item.Local && m.Item.Id == s.Tool && m.Item.Destination == s.Destination && m.Item.ModelName == s.Label && m.Role.ToLowerInvariant() == s.Role)) throw new InvalidDataException();
            }
            else if (s.Tool is not ("codex" or "claude") || s.Label != AgentName(s.Tool) || s.Destination != (s.Tool == "codex" ? "ChatGPT subscription" : "Claude subscription") ||
                s.Role != (s.Tool == "codex" ? options.CodexRole : options.ClaudeRole).ToLowerInvariant()) throw new InvalidDataException();
        }
        if (!team)
        {
            if (options.Build || plan.Steps.Length != 1 || plan.Steps[0].Phase != "investigate" || plan.Steps[0].Conditional) throw new InvalidDataException();
            return;
        }
        var expected = new List<(string, string, bool, bool)> { (options.Lead, options.Build ? "plan" : "investigate", false, false) };
        expected.AddRange(members.Select(m => (m.Id, "specialist", false, true)));
        for (int i = 0; i < options.Rounds; i++)
        {
            expected.Add((Partner(options.Lead), options.Build ? "implement" : "challenge", i > 0, false));
            expected.Add((options.Lead, options.Build ? "review" : "decide", i > 0, false));
        }
        if (!expected.SequenceEqual(plan.Steps.Select(s => (s.Tool, s.Phase, s.Conditional, s.Local)))) throw new InvalidDataException();
    }
    bool ConfirmTeam(TeamPlan plan, TeamOptions options, string prompt, Pair[] history, Sharing sharing)
    {
        var dialog = Dialog("Review team task", 735, 785);
        var root = new DockPanel { Margin = new(24, 16, 15, 16) };
        dialog.Content = root;
        DockAt(root, Note("Review the handoffs", 24, "#1C2338", true), Dock.Top);
        var footer = new DockPanel { Margin = new(0, 10, 0, 0) };
        DockAt(root, footer, Dock.Bottom);
        var back = Btn("Back", (_, _) => dialog.DialogResult = false); back.IsCancel = true;
        var start = Btn("Start team", (_, _) => dialog.DialogResult = true, true);
        DockAt(footer, start, Dock.Right); DockAt(footer, back, Dock.Right);
        var consent = Toggle("I checked paid usage and trust these tools", false);
        footer.Children.Add(consent); start.IsEnabled = false;
        consent.Checked += (_, _) => start.IsEnabled = true;
        consent.Unchecked += (_, _) => start.IsEnabled = false;
        var body = new StackPanel { Margin = new(0, 3, 10, 0) };
        root.Children.Add(new ScrollViewer { Content = body, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });
        string turns = (options.Rounds == 2 ? "Up to " : "") + plan.Steps.Length + (plan.Steps.Length == 1 ? " turn" : " turns");
        body.Children.Add(Note($"{options.Title}   ·   {turns}   ·   {options.Access}   ·   30 min max", 15, "#4737B5", true));
        if (plan.Reason != "") body.Children.Add(Note(plan.Reason));
        if (plan.Path != "") body.Children.Add(Note(plan.Path + "   " + plan.Branch, 13, "#232B41", true));
        if (options.Connected) body.Children.Add(Note("Interactive sessions use native permissions and connected tools. These can modify files or contact external services. Approve only actions you trust.", 14, "#924312"));
        else if (options.ProjectId != "") body.Children.Add(Note(options.Build ? "Save your work first. The editor may change files on disk. Stopping keeps saved changes." : "Project-only access to saved files. No edits requested."));
        var steps = new StackPanel();
        int number = 0;
        foreach (var s in plan.Steps)
        {
            var row = new DockPanel();
            DockAt(row, Note(s.Destination + sharing.Route(s.Tool), 12), Dock.Right);
            row.Children.Add(Note($"{++number:00}    {s.Title}   ·   {s.Specialty}" + (s.Conditional ? "   ·   If revisions requested" : ""), 14, "#262947", true));
            steps.Children.Add(row);
        }
        body.Children.Add(Card(steps));
        if (options.LocalTools && plan.Steps.Any(s => s.Local)) body.Children.Add(Note("Local specialists can each request two file or directory reads. Each read adds a local inference. Reports may include file content.", 13));
        if (plan.Steps.Length > 1) body.Children.Add(Note((options.Pause ? "You decide whether to share each report." : "Reports pass automatically to the next participant.") + " Each receives the task, attached context and earlier reports, shortened when needed. Terminal transcripts stay out of handoffs.", 13));
        body.Children.Add(Card(Note("API routes blocked   ·   " + string.Join(" + ", plan.Accounts.Select(a => a.Billing)) + "\nYour plans may use paid credits after their limits. LLMR cannot see those settings or verify local forwarding and third-party fees. Disable overages and check credits first.", 13, "#794015"), "#FFF5E9"));
        body.Children.Add(Note("Shared task", 14, "#232B41", true));
        body.Children.Add(Readable(prompt));
        foreach (var prior in history) body.Children.Add(new Expander { Header = "Previous question and answer", Content = Readable(prior.Question + "\n\n" + prior.Answer) });
        AppendSharedFiles(body, sharing.Files);
        return dialog.ShowDialog() == true;
    }

    async Task ReviewMixed(Chat active, TeamOptions opt, string prompt, Sharing sharing, CancellationTokenSource cancel)
    {
        var token = cancel.Token;
        var id = opt.ProjectId;
        bool team = IsTeam;
        var history = History.IsChecked == true ? active.History.TakeLast(3).ToArray() : [];
        var members = active.Members.Select(m => new Member(m.Item.Id, m.Item.Revision, m.Role.ToLowerInvariant())).ToArray();
        var plan = await gateway.Request<TeamPlan>("studio/mixed-plan", sharing.Request(new
        {
            id,
            opt.Workflow,
            opt.Lead,
            codexrole = opt.CodexRole.ToLowerInvariant(),
            clauderole = opt.ClaudeRole.ToLowerInvariant(),
            strategy = team ? "team" : "auto",
            opt.Pause,
            opt.Connected,
            localtools = opt.LocalTools,
            opt.Rounds,
            members,
            context = sharing.Context("discuss", prompt, history)
        }), token);
        if (plan.Steps.Any(s => s.Pixels != sharing.PixelsFor(s.Tool))) throw new InvalidDataException();
        CheckTeam(plan, opt, members, active, team);
        if (closing || token.IsCancellationRequested || chat != active || !ConfirmTeam(plan, opt, prompt, history, sharing))
        {
            await gateway.Request<JsonElement>("studio/reject", new { id, plan.Token });
            ProgressText.Text = "Canceled. No task was sent."; return;
        }
        token.ThrowIfCancellationRequested();
        if (active.Log.Children.Count == 0)
        {
            var text = string.Join(" ", prompt.Split((char[]?)null, StringSplitOptions.RemoveEmptyEntries));
            active.Name = Heading.Text = $"Chat {chats.IndexOf(active) + 1}   ·   " + (text.Length > 36 ? text[..35] + "…" : text);
        }
        Welcome.Visibility = Visibility.Collapsed;
        var question = new StackPanel();
        question.Children.Add(Note("You   ·   " + opt.Title + (id == "" ? "" : "   ·   " + plan.Project) + sharing.Names, 13, "#493BC4", true));
        question.Children.Add(Readable(prompt));
        active.Log.Children.Add(Card(question, "#F0EFFF"));
        var watch = System.Diagnostics.Stopwatch.StartNew();
        string session = "", answer = "";
        int completed = 0;
        bool finished = false, ready = false, picked = false;
        TeamStep? step = null;
        TextBlock? status = null;
        ProgressText.Text = "Starting the first turn…";
        Transcript.ScrollToEnd();
        try
        {
            await foreach (var ev in gateway.TeamStream(id, plan.Token, token))
            {
                if (finished) throw new InvalidDataException();
                if (ev.Alive) continue;
                if (session == "")
                {
                    if (ev.Session?.StartsWith("live_", StringComparison.Ordinal) != true) throw new InvalidDataException();
                    session = ev.Session; continue;
                }
                if (ev.Result != null)
                {
                    if (ev.Result != "complete")
                    {
                        if (ev.Diagnostic != null) active.Log.Children.Add(new Expander { Header = "Turn details", Content = Readable(ev.Diagnostic) });
                        throw new Notice(ev.Message ?? "The team stopped before completion.");
                    }
                    if (step != null || completed == 0 || plan.Steps.Skip(completed).Any(s => !s.Conditional) || (opt.Build && plan.Steps[completed - 1].Phase != "review")) throw new InvalidDataException();
                    finished = true; continue;
                }
                int turn = completed + 1;
                if (ev.Turn != 0)
                {
                    if (step != null || turn != ev.Turn || turn > plan.Steps.Length) throw new InvalidDataException();
                    step = plan.Steps[completed];
                    if (ev.Tool != step.Tool || ev.Phase != step.Phase) throw new InvalidDataException();
                    status = Note($"{turn:00}    {step.Title}   ·   Checking sign-ins…", 15, "#4232BF", true);
                    active.Log.Children.Add(status);
                    ProgressText.Text = step.Label + " is getting ready…";
                    Transcript.ScrollToEnd();
                    ready = picked = false; continue;
                }
                if (step == null || status == null) throw new InvalidDataException();
                if (ev.Ready == turn && !ready)
                {
                    ready = true;
                    if (opt.Connected && !step.Local) await BeginTerminal(id, session, turn, step.Label, cancel);
                }
                else if (ev.Picked == turn && ready && !picked)
                {
                    picked = true;
                    status.Text = $"{turn:00}    {step.Title}   ·   Working…";
                    ProgressText.Text = step.Label + " is working   ·   " + opt.Access;
                }
                else if (ev.Output != null && ready && opt.Connected && !step.Local) await WriteTerminal(ev.Output, token);
                else if (ev.Activity != null && step.Local && picked && opt.LocalTools)
                {
                    active.Log.Children.Add(Note("Read only   ·   " + ev.Activity, 13)); Transcript.ScrollToEnd();
                }
                else if (ev.Report == turn && picked && !string.IsNullOrWhiteSpace(ev.Summary))
                {
                    EndTerminal();
                    answer = ev.Summary;
                    status.Text = $"{turn:00}    {step.Title}   ·   {step.Specialty}";
                    var summary = Readable(answer);
                    if (!ev.Waiting && completed + 1 < plan.Steps.Length && !plan.Steps[completed + 1].Conditional)
                        active.Log.Children.Add(new Expander { Header = "Show report", Content = summary, Margin = new(0, 0, 0, 8) });
                    else active.Log.Children.Add(summary);
                    status = null; step = null; completed++;
                    Transcript.ScrollToEnd();
                    if (ev.Waiting)
                    {
                        if (!opt.Pause || completed >= plan.Steps.Length) throw new InvalidDataException();
                        RunNote.Text = "Next   →   " + plan.Steps[completed].Title;
                        ProgressText.Text = "Paused. Read the report above before sharing it, or stop here.";
                        handoff = new(TaskCreationOptions.RunContinuationsAsynchronously);
                        RunBar.Visibility = ContinueTurn.Visibility = Visibility.Visible;
                        ContinueTurn.IsEnabled = true;
                        await handoff.Task.WaitAsync(token);
                        handoff = null;
                        RunBar.Visibility = ContinueTurn.Visibility = Visibility.Collapsed;
                        await gateway.Request<JsonElement>("studio/agents-control", new { id, session, turn, type = "continue" }, token);
                        ProgressText.Text = "Sharing the report…";
                    }
                }
                else throw new InvalidDataException();
            }
            if (!finished) throw new InvalidDataException();
            active.History.Add(new Pair(prompt, answer));
            active.Files.Clear(); Prompt.Clear(); Draw();
            ProgressText.Text = $"{(opt.Build ? "Review approved" : "Complete")}   ·   {completed} {(completed == 1 ? "turn" : "turns")}   ·   {watch.Elapsed.TotalSeconds:0.0}s   ·   API routes blocked";
        }
        finally
        {
            handoff = null;
            EndTerminal();
            ContinueTurn.Visibility = RunBar.Visibility = Visibility.Collapsed;
            if (!finished)
            {
                if (status != null) status.Text = step!.Title + "   ·   Interrupted";
                active.Log.Children.Add(Note($"Stopped after {completed} reports. No automatic retry.", 13, "#914218", true));
                if (session != "")
                {
                    try
                    {
                        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(2));
                        await gateway.Request<JsonElement>("studio/agents-control", new { id, session, turn = 0, type = "stop" }, timeout.Token);
                    }
                    catch { /* Disconnect also cancels the run. */ }
                }
            }
            var actions = new WrapPanel();
            if (answer != "") actions.Children.Add(Btn(finished ? "Copy answer" : "Copy last report", (_, _) =>
            {
                try { Clipboard.SetText(answer); ProgressText.Text = "Copied."; } catch { Warn(new Notice("Select the report and copy it manually.")); }
            }));
            if (id != "") actions.Children.Add(Btn("View changes", (_, _) => OpenWorkspace("projects", new { type = "mixed-changes", id }), true));
            if (!finished && members.Length > 0) actions.Children.Add(Btn("New local-only draft", (_, _) =>
            {
                if (pending != null || chat != active) return;
                CreateChat(); chat.Pair = null; Strategy.SelectedIndex = chat.Members.Count > 1 ? 0 : 1;
                Prompt.Text = prompt; ChangedMembers(); Prompt.Focus(); ProgressText.Text = "Local models only. Review before sending. No reports or files included.";
            }));
            active.Log.Children.Add(actions);
            Transcript.ScrollToEnd();
        }
    }
}
