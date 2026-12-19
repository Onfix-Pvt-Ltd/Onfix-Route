using System.ComponentModel;
using System.Globalization;
using System.IO;
using System.Text;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using Microsoft.Win32;

namespace LLMR.Desktop;

public partial class Shell : Window
{
    static readonly string[] Roles = ["General", "UI", "Performance", "Tests", "Architecture", "Review"];
    readonly Gateway gateway = new();
    readonly List<Chat> chats = [];
    sealed record SavedProject(string Id, string Name);
    sealed class Chat : INotifyPropertyChanged
    {
        public event PropertyChangedEventHandler? PropertyChanged;
        string name = "New conversation";
        public string Name { get => name; set { name = value; PropertyChanged?.Invoke(this, new(nameof(Name))); } }
        public List<(Model Item, string Role)> Members = [];
        public TeamOptions? Pair;
        public List<Pair> History = [];
        public string Draft = "";
        public bool Share;
        public List<SharedFile> Files = [];
        public int Strategy;
        public string Seconds = "180", Budget = "";
        public StackPanel Log = new();
    }
    Chat chat = new();
    Catalog catalog = new([], [], true);
    CancellationTokenSource? pending;
    bool online, finished, closing;
    static Brush ColorOf(string value) => (Brush)new BrushConverter().ConvertFromString(value)!;
    static TextBlock Note(string value, double size = 14, string color = "#55627B", bool strong = false) =>
        new()
        {
            Text = value,
            FontSize = size,
            Foreground = ColorOf(color),
            TextWrapping = TextWrapping.Wrap,
            FontWeight = strong ? FontWeights.SemiBold : FontWeights.Normal,
            Margin = new(0, 4, 0, 5),
            LineHeight = size * 1.45
        };
    static Button Btn(string title, RoutedEventHandler handler, bool primary = false)
    {
        Button b = new() { Content = title, Margin = new(0, 4, 8, 4) };
        if (primary) b.Style = (Style)Application.Current.FindResource("Action");
        b.Click += handler;
        return b;
    }
    static Border Card(UIElement content, string fill = "#F8F9FD") => new()
    {
        Background = ColorOf(fill),
        CornerRadius = new(10),
        Padding = new(15, 11, 15, 12),
        Margin = new(0, 4, 0, 10),
        Child = content
    };
    static TextBox Readable(string text) => new()
    {
        Text = text,
        IsReadOnly = true,
        IsReadOnlyCaretVisible = true,
        TextWrapping = TextWrapping.Wrap,
        Background = Brushes.Transparent,
        BorderThickness = new(0),
        Padding = new(0, 5, 0, 4),
        FontSize = 15
    };
    public Shell()
    {
        InitializeComponent();
        InitComposer();
        BuildGuide();
        Select(Team, TeamTab);
        CreateChat();
        Ready(false);
        Width = Math.Min(Width, SystemParameters.WorkArea.Width * .94);
        Height = Math.Min(Height, SystemParameters.WorkArea.Height * .93);
    }
    async void Start(object sender, RoutedEventArgs e)
    {
        try
        {
            await gateway.ConnectAsync();
            await Refresh();
            Ready(true);
        }
        catch (Exception err) { Connection.Text = "Disconnected"; Warn(err); }
    }
    void Ready(bool ready)
    {
        online = ready;
        ComposerBusy(!ready);
        WorkTab.IsEnabled = Setup.IsEnabled = Review.IsEnabled = FirstAction.IsEnabled = JoinPair.IsEnabled = ready;
    }
    void SeparateProfile(object sender, RoutedEventArgs e)
    {
        if (App.Separate) return;
        if (MessageBox.Show(this, "Use the bundled gateway in a second window? This profile has its own provider settings and project list. No credentials or chats are copied. Your current gateway stays running.",
            "Open separate profile", MessageBoxButton.OKCancel, MessageBoxImage.Information) != MessageBoxResult.OK) return;
        try
        {
            System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo(Environment.ProcessPath!, "--separate") { UseShellExecute = false });
        }
        catch { Warn(new Notice("Windows could not open the separate profile.")); }
    }
    void SignedOut()
    {
        pending?.Cancel();
        Threads.Items.Clear();
        chats.Clear();
        Prompt.Clear();
        Messages.Children.Clear();
        chat = new();
        catalog = new([], [], true);
        CreateChat();
        Ready(false);
        Connection.Text = "Signed out";
        Select(Team, TeamTab);
        Warn(new Notice("Signed out. Close and reopen LLMR Desktop to use your local profile again."));
    }
    async Task Refresh()
    {
        catalog = await gateway.Request<Catalog>("workspace");
        if (gateway.Legacy)
        {
            var projects = await gateway.Request<JsonElement>("projects");
            var saved = Project.SelectedValue;
            Project.ItemsSource = projects.GetProperty("projects").EnumerateArray()
                .Where(p => p.GetProperty("available").GetBoolean())
                .Select(p => new SavedProject(p.GetProperty("id").GetString()!, p.GetProperty("name").GetString()!)).ToArray();
            Project.SelectedValue = saved;
            LegacyPanel.Visibility = Visibility.Visible;
        }
        Connection.Text = (catalog.LocalOnly ? "Local only" : "Hosted allowed") + (gateway.OwnsServer ? "   ·   Desktop service" : "   ·   Shared service");
        Connection.Foreground = ColorOf("#14684D");
    }
    void Warn(Exception err)
    {
        AlertText.Text = Explain(err);
        Alert.Visibility = Visibility.Visible;
    }
    static string Explain(Exception err) => err switch
    {
        Notice n => n.Message,
        OperationCanceledException => "Stopped or timed out. Started requests may count toward usage. No automatic retry.",
        InvalidDataException or JsonException => "Incomplete reply. Review the completed steps before trying again.",
        _ => "LLMR could not complete the operation. Check the local gateway and reopen Desktop if it has stopped."
    };
    void Dismiss(object sender, RoutedEventArgs e) => Alert.Visibility = Visibility.Collapsed;
    void Select(FrameworkElement view, Button button)
    {
        foreach (var section in new FrameworkElement[] { Team, Work, Guide })
            section.Visibility = section == view ? Visibility.Visible : Visibility.Collapsed;
        foreach (var b in new[] { TeamTab, WorkTab, HelpTab })
        {
            b.Background = ColorOf(b == button ? "#EEECFF" : "#FFFFFF");
            b.Foreground = ColorOf(b == button ? "#4338CA" : "#526079");
        }
    }
    async void ShowTeam(object sender, RoutedEventArgs e)
    {
        Select(Team, TeamTab);
        if (online && pending == null)
            try { await Refresh(); } catch (Exception err) { Warn(err); }
    }
    void ShowGuide(object sender, RoutedEventArgs e) => Select(Guide, HelpTab);
    void Shortcut(object sender, KeyEventArgs e)
    {
        if (e.Key == Key.F1) ShowGuide(this, e);
        else if (Keyboard.Modifiers != ModifierKeys.Control) return;
        else if (e.Key == Key.D1) ShowTeam(this, e);
        else if (e.Key == Key.D2) Navigate(WorkTab, e);
        else if (e.Key == Key.Enter && Team.IsVisible && Review.IsEnabled) ReviewTask(this, e);
        else return;
        e.Handled = true;
    }
    void Typed(object sender, TextChangedEventArgs e)
    {
        if (Placeholder != null) Placeholder.Visibility = Prompt.Text.Length == 0 ? Visibility.Visible : Visibility.Collapsed;
    }
    void SaveDraft()
    {
        chat.Draft = Prompt.Text;
        chat.Strategy = Math.Max(0, Strategy.SelectedIndex);
        chat.Seconds = Seconds.Text;
        chat.Budget = Budget.Text;
        chat.Share = History.IsChecked == true;
    }
    void NewChat(object sender, RoutedEventArgs e) => CreateChat();
    void CreateChat()
    {
        SaveDraft();
        var next = new Chat
        {
            Name = $"Chat {chats.Count + 1}",
            Members = [.. chat.Members],
            Strategy = chat.Strategy,
            Seconds = chat.Seconds,
            Budget = chat.Budget,
            Pair = chat.Pair is { } p ? p with { Connected = false, LocalTools = false, Pause = true, Workflow = "discuss", ProjectId = "" } : null
        };
        chats.Add(next);
        Threads.Items.Add(next);
        Threads.SelectedItem = next;
    }
    void SwitchThread(object sender, SelectionChangedEventArgs e)
    {
        if (Threads.SelectedItem is not Chat next) return;
        SaveDraft();
        chat = next;
        Heading.Text = next.Name;
        Prompt.Text = chat.Draft;
        Strategy.SelectedIndex = chat.Strategy;
        History.IsChecked = chat.Share;
        Seconds.Text = chat.Seconds;
        Budget.Text = chat.Budget;
        Messages.Children.Clear();
        Messages.Children.Add(chat.Log);
        ProgressText.Text = "";
        Draw();
        Transcript.ScrollToEnd();
    }
    void Describe(object sender, SelectionChangedEventArgs e) => Draw();
    bool IsTeam => Strategy.SelectedIndex == 0;
    void Draw()
    {
        var n = chat.Members.Count;
        StrategyHint.Text = IsTeam ? "2–4 models. The lead revises after independent reviews." : "1–4 models. One specialist answers each task.";
        MemberCount.Text = $"{n} of 4";
        Roster.Children.Clear();
        foreach (var (model, role) in chat.Members)
        {
            var box = new StackPanel();
            var row = new DockPanel();
            var remove = Btn("×", (_, _) =>
            {
                chat.Members.RemoveAll(m => m.Item.Id == model.Id);
                ChangedMembers();
            });
            remove.Style = (Style)FindResource("Link"); remove.Margin = new(0); remove.ToolTip = "Remove " + model.Title;
            DockPanel.SetDock(remove, Dock.Right);
            row.Children.Add(remove);
            var label = Note(model.Title, 14, "#232B41", true);
            label.TextWrapping = TextWrapping.NoWrap;
            label.TextTrimming = TextTrimming.CharacterEllipsis;
            label.ToolTip = model.Display;
            row.Children.Add(label);
            box.Children.Add(row);
            box.Children.Add(Note((model.Local ? "Local" : "API") + "   ·   " + model.Provider, 12));
            var roles = new ComboBox { ItemsSource = Roles, SelectedItem = role };
            System.Windows.Automation.AutomationProperties.SetName(roles, model.Title + " specialty");
            roles.SelectionChanged += (_, _) =>
            {
                var i = chat.Members.FindIndex(m => m.Item.Id == model.Id);
                if (i >= 0 && roles.SelectedItem is string picked) chat.Members[i] = (model, picked);
            };
            box.Children.Add(roles);
            var panel = Card(box, "#FFFFFF"); panel.Padding = new(10, 6, 10, 10);
            Roster.Children.Add(panel);
        }
        Add.Content = n == 0 ? "+   Add models" : "Change models";
        Welcome.Visibility = chat.Log.Children.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
        bool enough = n >= (IsTeam ? 2 : 1);
        WelcomeTitle.Text = enough ? "What should we work on?" : "Who should work on this?";
        WelcomeText.Text = IsTeam ? (n == 0 ? "Combine Codex and Claude Code with local specialists, or choose your own models to discuss files and images." : "One model drafts, the others review, and the lead brings their feedback into a final answer.") : "Choose specialists and let LLMR pick one for each turn. You can check the choice before sending.";
        FirstAction.Content = enough ? "Try an example" : "Choose models";
        DrawPair();
        History.Visibility = chat.History.Count == 0 ? Visibility.Collapsed : Visibility.Visible;
        DrawComposer();
    }
    void ChangedMembers()
    {
        History.IsChecked = false;
        if (chat.History.Count > 0) ProgressText.Text = "Participants changed. Earlier turns stay private unless you choose to share them.";
        Draw();
    }
    void GetStarted(object sender, RoutedEventArgs e)
    {
        if (chat.Pair == null && chat.Members.Count < (IsTeam ? 2 : 1)) { ChooseModels(sender, e); return; }
        if (Prompt.Text.Length == 0) Prompt.Text = chat.Pair?.Workflow switch
        {
            "decide" => "Trace how this project handles a failed request. Identify one concrete reliability risk, cite the files and agree on a focused test. Leave files unchanged.",
            "build" => "Find a missing edge case in an existing test suite. Add one focused test following the project’s conventions, then review the saved diff and explain what is still unverified.",
            _ => "How can SmartServe prevent double bookings when two people reserve the last table? Recommend one approach and a test that could prove it wrong."
        };
        Prompt.Focus();
        Prompt.CaretIndex = Prompt.Text.Length;
    }
    void Busy(CancellationTokenSource? operation)
    {
        pending = operation;
        bool free = pending == null;
        ComposerBusy(!free || !online);
        Setup.IsEnabled = Attach.IsEnabled = History.IsEnabled = Prompt.IsEnabled = FirstAction.IsEnabled = JoinPair.IsEnabled = free && online;
        Review.Visibility = free ? Visibility.Visible : Visibility.Collapsed;
        Stop.Visibility = free ? Visibility.Collapsed : Visibility.Visible;
    }
    void StopTask(object sender, RoutedEventArgs e) => pending?.Cancel();
    async void ReviewTask(object sender, RoutedEventArgs e)
    {
        if (pending != null || !online) return;
        if (chat.Pair == null && chat.Members.Count < (IsTeam ? 2 : 1)) { ChooseModels(sender, e); return; }
        if (string.IsNullOrWhiteSpace(Prompt.Text)) { Prompt.Focus(); Warn(new Notice("Enter a task to review.")); return; }
        var active = chat;
        var prompt = Prompt.Text.Trim();
        using var cancel = new CancellationTokenSource(TimeSpan.FromMinutes(active.Pair == null ? 12 : 36));
        Busy(cancel);
        Alert.Visibility = Visibility.Collapsed;
        ProgressText.Text = "Preparing a preview on this device…";
        try
        {
            var sharing = await PrepareSharing(active, cancel.Token);
            if (sharing == null) { ProgressText.Text = "Canceled. Nothing sent."; return; }
            if (active.Pair is { } pair)
            {
                await ReviewMixed(active, pair, prompt, sharing, cancel);
                return;
            }
            if (!int.TryParse(Seconds.Text, out int seconds) || seconds < 15 || seconds > 300)
                throw new Notice("Choose 15 to 300 seconds under Task limits.");
            decimal? budget = null;
            if (!string.IsNullOrWhiteSpace(Budget.Text))
            {
                if (!decimal.TryParse(Budget.Text, NumberStyles.AllowDecimalPoint, CultureInfo.InvariantCulture, out var amount) || amount < 0)
                    throw new Notice("Enter the USD limit as a nonnegative number, such as 0.05.");
                budget = amount;
            }
            var history = History.IsChecked == true ? active.History.TakeLast(3).ToArray() : [];
            var members = active.Members.Select(m => new Member(m.Item.Id, m.Item.Revision, m.Role.ToLowerInvariant())).ToArray();
            string id = "";
            if (gateway.Legacy)
                id = Project.SelectedValue as string ?? throw new Notice("This earlier gateway needs a saved project. Choose one on the left, or open a folder in Projects.");
            var plan = await gateway.Request<Plan>(gateway.Legacy ? "studio/plan" : "studio/team-plan", sharing.Request(new
            {
                id,
                strategy = IsTeam ? "team" : "auto",
                members,
                seconds,
                budget,
                context = sharing.Context(gateway.Legacy ? "ask" : "discuss", prompt, history)
            }), cancel.Token);
            if (plan.Steps.Any(s => s.Pixels != sharing.PixelsFor(s.Id)) || plan.Calls != plan.Steps.Length || plan.Calls != (IsTeam ? members.Length + 1 : 1) ||
                (IsTeam && (plan.Steps[0].Stage != "draft" || plan.Steps[^1].Stage != "final" || plan.Steps[0].Id != plan.Steps[^1].Id ||
                plan.Steps[1..^1].Any(s => s.Stage != "review") || plan.Steps.Select(s => s.Id).Distinct().Count() != members.Length)) ||
                (!IsTeam && plan.Steps[0].Stage != "solo") ||
                plan.Steps.Any(s => !active.Members.Any(m => m.Item.Id == s.Id && m.Item.Local == s.Local && m.Item.Destination == s.Destination && m.Item.ModelName == s.Model)))
                throw new InvalidDataException();
            if (closing || cancel.IsCancellationRequested || !Confirm(plan, prompt, sharing, history))
            {
                await gateway.Request<JsonElement>("studio/reject", new { id, plan.Token });
                ProgressText.Text = "Canceled. No model was contacted.";
                return;
            }
            if (active.Log.Children.Count == 0)
            {
                active.Name = $"Chat {chats.IndexOf(active) + 1}   ·   " + string.Join(" ", prompt.Split((char[]?)null, StringSplitOptions.RemoveEmptyEntries));
                if (active.Name.Length > 46) active.Name = active.Name[..45] + "…";
                Heading.Text = active.Name;
            }
            var question = new StackPanel();
            question.Children.Add(Note("You" + sharing.Names, 13, "#493BC4", true));
            question.Children.Add(Readable(prompt));
            active.Log.Children.Add(Card(question, "#F0EFFF"));
            Welcome.Visibility = Visibility.Collapsed;
            var status = plan.Steps.Select(step =>
            {
                var box = new Expander { Header = StepName(step) + "   ·   Waiting", IsEnabled = false, Padding = new(5), Margin = new(0, 3, 0, 3) };
                active.Log.Children.Add(box); return box;
            }).ToArray();
            var timer = System.Diagnostics.Stopwatch.StartNew();
            ProgressText.Text = "Waiting for the first model…";
            Transcript.ScrollToEnd();
            var answer = await gateway.Run(plan, id, ev =>
            {
                var row = status[ev.Index];
                string stage = StepName(plan.Steps[ev.Index]);
                row.Header = stage + "   ·   " + ev.State;
                if (ev.State == "running") ProgressText.Text = stage + "…";
                if (ev.Text != null || ev.Error != null)
                {
                    row.Content = Readable(ev.Text ?? ev.Error!);
                    row.IsEnabled = true;
                }
            }, cancel.Token);
            active.Log.Children.Remove(status[^1]);
            active.Log.Children.Add(Note("Final answer   ·   " + plan.Steps[^1].Model, 16, "#4435BF", true));
            active.Log.Children.Add(Readable(answer));
            var copy = Btn("Copy answer", (_, _) =>
            {
                try { Clipboard.SetText(answer); ProgressText.Text = "Answer copied."; } catch { Warn(new Notice("Select the answer and copy it manually.")); }
            });
            var actions = new WrapPanel();
            actions.Children.Add(copy);
            if (!gateway.Legacy)
            {
                var roster = members.Select(m => new
                {
                    id = m.Id,
                    revision = m.Revision,
                    role = m.Role,
                    label = active.Members.First(x => x.Item.Id == m.Id).Item.Title
                }).ToArray();
                var task = new { type = "editor-team", strategy = IsTeam ? "team" : "auto", members = roster, seconds, budget, text = answer };
                actions.Children.Add(Btn("Continue in editor", (_, _) => OpenWorkspace("projects", task), true));
                actions.Children.Add(Btn("Draft for Native agents", (_, _) => OpenWorkspace("agents", new { type = "native-draft", text = answer })));
            }
            active.Log.Children.Add(actions);
            active.History.Add(new Pair(prompt, answer));
            active.Files.Clear();
            Prompt.Clear();
            ProgressText.Text = $"Complete   ·   {plan.Calls} {(plan.Calls == 1 ? "call" : "calls")}   ·   {timer.Elapsed.TotalSeconds:0.0}s";
            Draw();
            Transcript.ScrollToEnd();
        }
        catch (Exception err)
        {
            ProgressText.Text = "Task incomplete. Your draft is still here.";
            Warn(err);
        }
        finally { Busy(null); }
    }
    static string StepName(Step step) => (step.Stage switch { "draft" => "Draft", "review" => "Review", "final" => "Revision", _ => "Answer" }) + "   ·   " + step.Model + "   ·   " + step.Role;
    async void CloseRequested(object? sender, CancelEventArgs e)
    {
        if (finished) return;
        e.Cancel = true;
        if (closing) return;
        SaveDraft();
        if ((workspace != null || pending != null || chats.Any(c => c.Log.Children.Count > 0 || c.Draft.Length > 0 || c.Files.Count > 0)) &&
            MessageBox.Show(this, "Closing clears session chats, drafts and unsaved edits. Save your work first. Active desktop tasks may stop." +
                (gateway.OwnsServer ? " The local gateway will also stop." : ""), "Close LLMR Desktop?", MessageBoxButton.YesNo, MessageBoxImage.Question, MessageBoxResult.No) != MessageBoxResult.Yes) return;
        closing = true;
        IsEnabled = false;
        pending?.Cancel();
        EndTerminal();
        workspace?.Dispose();
        await gateway.DisposeAsync();
        finished = true;
        Close();
    }
}
