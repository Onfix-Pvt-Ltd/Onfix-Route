using System.Text.Json;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;

namespace LLMR.Desktop;

internal sealed record TeamOptions(string Workflow = "discuss", string ProjectId = "", string ProjectName = "", string Lead = "codex", string CodexRole = "UI", string ClaudeRole = "Performance", bool Pause = true, bool Connected = false, bool LocalTools = false, int Rounds = 1)
{
    public bool Build => Workflow == "build";
    public string Title => Workflow switch { "build" => "Build & review", "decide" => "Investigate", _ => "Discussion" };
    public string Access => Workflow == "discuss" ? "No project tools" : Connected ? "Native tools" : "Project tools";
}
internal sealed record Login(string Name, string State, string Billing);
internal sealed record Logins(bool Ready, bool CanLaunch, Login[] Tools, string Reason, bool LocalOnly);

public partial class Shell
{
    static string AgentName(string id) => id == "codex" ? "Codex" : "Claude Code";
    static string Partner(string id) => id == "codex" ? "claude" : "codex";
    static Visibility ShowIf(bool yes) => yes ? Visibility.Visible : Visibility.Collapsed;
    void DrawPair()
    {
        var pair = chat.Pair;
        TaskLimits.Visibility = JoinPair.Visibility = ShowIf(pair == null);
        Strategy.IsEnabled = pair?.Build != true;
        PairHint.Visibility = ShowIf(pair != null);
        PairSetup.Content = pair == null ? "＋ Codex + Claude Code" : "Edit subscription team";
        SetupHelp.Text = pair == null ? "Choose a team for this conversation." : "Subscription logins + local models";
        ScopeNote.Text = "No project tools  ·  Chats clear on exit";
        if (pair == null) return;
        int n = chat.Members.Count;
        Add.Content = n == 0 ? "+   Add local models" : "Change local models";
        MemberCount.Text = $"{n + 2} of 6";
        PairHint.Text = pair.Title + (pair.ProjectId == "" ? "" : "   ·   " + pair.ProjectName);
        StrategyHint.Text = IsTeam ? (pair.Pause ? "You approve each handoff." : "Automatic handoffs.") + " " + (pair.Build ? "One editor at a time." : "The lead gives the final answer.") : "One participant answers by specialty. Review the choice before sending.";
        foreach (var tool in new[] { Partner(pair.Lead), pair.Lead })
        {
            var box = new StackPanel();
            string role = tool == "codex" ? pair.CodexRole : pair.ClaudeRole;
            string job = tool == pair.Lead ? "Lead" : pair.Build ? "Editor" : "Reviewer";
            box.Children.Add(Note(AgentName(tool) + (IsTeam ? "   ·   " + job : ""), 14, "#292554", true));
            box.Children.Add(Note((tool == "codex" ? "ChatGPT" : "Claude plan") + "   ·   " + role, 12));
            var card = Card(box, "#F0EFFF"); card.Padding = new(11, 5, 11, 5);
            Roster.Children.Insert(0, card);
        }
        WelcomeTitle.Text = pair.ProjectId == "" ? "Your team is ready" : pair.Title + " in " + pair.ProjectName;
        WelcomeText.Text = IsTeam ? $"{AgentName(pair.Lead)} starts. " + (n == 0 ? "Add local specialists for a second perspective, or start with the pair. " : $"{n} local {(n == 1 ? "specialist contributes" : "specialists contribute")}. ") + AgentName(Partner(pair.Lead)) + (pair.Build ? " edits, then the lead reviews the saved work." : " challenges the proposal before the final answer.") : StrategyHint.Text;
        FirstAction.Content = "Try an example";
        ScopeNote.Text = pair.Access + "  ·  API routes blocked  ·  30 min max  ·  Session only";
    }

    static ComboBox Pick(string name, string[] options, int index)
    {
        var result = new ComboBox { ItemsSource = options, SelectedIndex = index, Margin = new(0, 0, 8, 5) };
        AutomationProperties.SetName(result, name);
        return result;
    }
    static CheckBox Toggle(string name, bool value) => new() { Content = name, IsChecked = value, Margin = new(0, 6, 0, 6) };
    void ConfigurePair(object sender, RoutedEventArgs e)
    {
        if (!online || pending != null) return;
        if (!gateway.MixedTeams)
        {
            if (!App.Separate) SeparateProfile(sender, e);
            else Warn(new Notice("Restart the gateway with the Phase 20 build to use mixed teams."));
            return;
        }
        var current = chat.Pair ?? new();
        var dialog = Dialog("Subscription team", 740, 795);
        var root = new DockPanel { Margin = new(24, 16, 16, 16) };
        dialog.Content = root;
        DockAt(root, Note("Build your team", 24, "#1C2338", true), Dock.Top);
        var foot = new DockPanel { Margin = new(0, 10, 0, 0), LastChildFill = false };
        DockAt(root, foot, Dock.Bottom);
        var body = new StackPanel { Margin = new(0, 4, 8, 0) };
        root.Children.Add(new ScrollViewer { Content = body, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });
        var account = Note("Checking subscription logins…", 14, "#14684D", true);
        var check = new DockPanel();
        bool verified = false, loading = true;
        var projects = new ComboBox { DisplayMemberPath = "Name", SelectedValuePath = "Id", MinWidth = 180, Margin = new(0, 4, 8, 4) };
        AutomationProperties.SetName(projects, "Team project");
        var workflow = Pick("Workflow", ["Discuss   ·   No project tools", "Investigate   ·   Inspect a project", "Build & review   ·   Edit a project"], current.Workflow == "discuss" ? 0 : current.Build ? 2 : 1);
        var lead = Pick("Lead", ["Codex", "Claude Code"], current.Lead == "codex" ? 0 : 1);
        var codex = Pick("Codex specialty", Roles, Array.IndexOf(Roles, current.CodexRole));
        var claude = Pick("Claude Code specialty", Roles, Array.IndexOf(Roles, current.ClaudeRole));
        var pause = Toggle("Pause before sharing each report", current.Pause);
        var retry = Toggle("Allow one correction round if the reviewer requests changes", current.Rounds == 2);
        var connected = Toggle("Open interactive native tools in this chat", current.Connected);
        var local = Toggle("Let local specialists list folders and read files", current.LocalTools);
        var allow = Toggle("Turn off Local only for the whole gateway when I save", false);
        var exclusion = Toggle("Remove API participants from this chat", false);
        exclusion.Visibility = ShowIf(chat.Members.Any(m => !m.Item.Local));
        allow.Visibility = ShowIf(catalog.LocalOnly);
        var save = Btn("Use team", (_, _) => dialog.DialogResult = true, true);
        var cancel = Btn("Cancel", (_, _) => dialog.DialogResult = false);
        cancel.IsCancel = true;
        DockAt(foot, save, Dock.Right); DockAt(foot, cancel, Dock.Right);
        bool remove = false, manage = false;
        if (chat.Pair != null) DockAt(foot, Btn("Remove pair", (_, _) => { remove = true; dialog.DialogResult = false; }), Dock.Left);
        var refresh = new Button { Content = "Recheck", Margin = new(0, 4, 8, 4) };
        var signIn = Btn("Check sign-ins", (_, _) => { manage = true; dialog.DialogResult = false; });
        signIn.Visibility = Visibility.Collapsed;
        DockAt(check, refresh, Dock.Right);
        DockAt(check, signIn, Dock.Right);
        check.Children.Add(account);
        body.Children.Add(check);
        body.Children.Add(Note("LLMR blocks API-key routes. Subscription limits apply. Disable paid overages and check credit settings in both accounts before use.", 13));
        body.Children.Add(allow);
        body.Children.Add(exclusion);
        var controls = new System.Windows.Controls.Primitives.UniformGrid { Columns = 3, Margin = new(0, 8, 0, 5) };
        foreach (var (label, field) in new[] { ("Lead", lead), ("Codex specialty", codex), ("Claude Code specialty", claude) })
        {
            var column = new StackPanel(); column.Children.Add(Note(label, 13, "#232B41", true)); column.Children.Add(field); controls.Children.Add(column);
        }
        body.Children.Add(controls);
        body.Children.Add(Note("Workflow", 13, "#232B41", true));
        body.Children.Add(workflow);
        var scope = new StackPanel();
        var row = new DockPanel();
        DockAt(row, Btn("Open Projects", (_, _) => { manage = true; dialog.DialogResult = false; }), Dock.Right);
        row.Children.Add(projects);
        scope.Children.Add(row);
        var access = Note("", 13);
        scope.Children.Add(access); scope.Children.Add(connected);
        var warning = Note("Native settings and integrations may access external systems, modify files or incur charges. Review each tool’s permissions.", 13, "#96451B");
        scope.Children.Add(warning);
        scope.Children.Add(local);
        scope.Children.Add(Note("Each local model gets up to two read requests. Its report may quote project content to the other participants.", 13));
        scope.Children.Add(retry);
        body.Children.Add(scope);
        body.Children.Add(pause);
        var flow = Note("", 14, "#4035A4", true);
        body.Children.Add(Card(flow, "#F1F0FF"));
        body.Children.Add(Note("Use Add local models in the sidebar to invite up to four specialists. Only choose runtimes you trust to stay on this device.", 13));
        void Update()
        {
            bool project = workflow.SelectedIndex > 0, build = workflow.SelectedIndex == 2;
            scope.Visibility = ShowIf(project);
            retry.Visibility = ShowIf(build);
            warning.Visibility = ShowIf(connected.IsChecked == true);
            access.Text = projects.SelectedItem == null ? "Add or select a trusted project first." : connected.IsChecked == true ? "Respond to native prompts directly in Team chat." : build ? "The partner edits saved files. The lead plans and reviews. Save open drafts first." : "Project tools inspect saved files. Editing is disabled in this mode.";
            string first = lead.SelectedIndex == 0 ? "Codex" : "Claude Code", second = lead.SelectedIndex == 0 ? "Claude Code" : "Codex";
            flow.Text = (!build && !IsTeam) ? "Auto chooses one specialist. Switch to Team for collaboration." : first + "   →   " + (chat.Members.Any(m => m.Item.Local) ? "Local feedback   →   " : "") + second + (build ? " edits" : " reviews") + "   →   " + first + (build ? " checks" : " decides");
            save.IsEnabled = !loading && verified && (!project || projects.SelectedItem != null) && (allow.Visibility != Visibility.Visible || allow.IsChecked == true) && (exclusion.Visibility != Visibility.Visible || exclusion.IsChecked == true);
        }
        async Task Load()
        {
            refresh.IsEnabled = false; loading = true; verified = false; Update();
            account.Text = "Checking subscription logins…";
            try
            {
                var status = await gateway.Request<Logins>("groups/status");
                verified = status.Ready && status.CanLaunch;
                account.Foreground = ColorOf(verified ? "#14684D" : "#96451B");
                account.Text = verified ? "✓  " + string.Join("      ✓  ", status.Tools.Select(t => AgentName(t.Name) + " · " + t.Billing)) : status.Reason + "   Open Workspace → Projects to check both logins.";
                allow.Visibility = ShowIf(status.LocalOnly);
                var data = await gateway.Request<JsonElement>("projects");
                var selected = projects.SelectedValue as string ?? current.ProjectId;
                projects.ItemsSource = data.GetProperty("projects").EnumerateArray().Where(p => p.GetProperty("available").GetBoolean()).Select(p => new SavedProject(p.GetProperty("id").GetString()!, p.GetProperty("name").GetString()!)).ToArray();
                projects.SelectedValue = selected;
                if (projects.SelectedIndex < 0 && projects.Items.Count == 1) projects.SelectedIndex = 0;
            }
            catch (Exception err) { verified = false; account.Text = Explain(err); }
            finally { loading = false; refresh.IsEnabled = true; signIn.Visibility = ShowIf(!verified); Update(); }
        }
        foreach (var item in new[] { projects, lead, workflow }) item.SelectionChanged += (_, _) => Update();
        foreach (var item in new[] { connected, allow, exclusion }) { item.Checked += (_, _) => Update(); item.Unchecked += (_, _) => Update(); }
        refresh.Click += async (_, _) => await Load();
        Update(); dialog.Loaded += async (_, _) => await Load();
        if (dialog.ShowDialog() != true)
        {
            if (remove) { chat.Pair = null; ChangedMembers(); }
            if (manage) OpenWorkspace("projects");
            return;
        }
        var project = workflow.SelectedIndex == 0 ? null : projects.SelectedItem as SavedProject;
        var options = new TeamOptions(new[] { "discuss", "decide", "build" }[workflow.SelectedIndex], project?.Id ?? "", project?.Name ?? "", lead.SelectedIndex == 0 ? "codex" : "claude", (string)codex.SelectedItem, (string)claude.SelectedItem, pause.IsChecked == true, project != null && connected.IsChecked == true, project != null && local.IsChecked == true, workflow.SelectedIndex == 2 && retry.IsChecked == true ? 2 : 1);
        ApplyPair(options, allow.Visibility == Visibility.Visible && allow.IsChecked == true);
    }
    async void ApplyPair(TeamOptions options, bool allow)
    {
        var active = chat;
        using var cancel = new CancellationTokenSource(TimeSpan.FromSeconds(15));
        Busy(cancel);
        try
        {
            if (allow)
            {
                await gateway.Request<JsonElement>("policy", new { local_only = false }, cancel.Token);
                await Refresh();
            }
            if (chat != active || cancel.IsCancellationRequested) return;
            chat.Members.RemoveAll(m => !m.Item.Local);
            chat.Pair = options;
            if (options.Build) Strategy.SelectedIndex = 0;
            ChangedMembers();
            Alert.Visibility = Visibility.Collapsed;
            ProgressText.Text = "Team updated. Review the plan before any task is sent.";
        }
        catch (Exception err) { Warn(err); }
        finally { Busy(null); }
    }
}
