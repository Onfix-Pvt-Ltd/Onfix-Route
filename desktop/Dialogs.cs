using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;

namespace LLMR.Desktop;

public partial class Shell
{
    Window Dialog(string title, double width, double height)
    {
        var bounds = SystemParameters.WorkArea;
        return new Window
        {
            Title = title,
            Owner = this,
            WindowStartupLocation = WindowStartupLocation.CenterOwner,
            Width = Math.Min(width, bounds.Width * .93),
            Height = Math.Min(height, bounds.Height * .91),
            MinHeight = 475,
            MinWidth = 580,
            Background = Brushes.White,
            ShowInTaskbar = false,
            Icon = Icon,
            FontSize = 14,
            FontFamily = FontFamily,
            UseLayoutRounding = true
        };
    }
    static void DockAt(DockPanel panel, UIElement item, Dock dock)
    {
        DockPanel.SetDock(item, dock);
        panel.Children.Add(item);
    }
    void ChooseModels(object sender, RoutedEventArgs e)
    {
        if (!online || pending != null) return;
        var dialog = Dialog("Choose models", 745, 675);
        var root = new DockPanel { Margin = new(24, 17, 18, 19) };
        dialog.Content = root;
        var header = new StackPanel();
        DockAt(root, header, Dock.Top);
        header.Children.Add(Note("Choose your participants", 23, "#1C2338", true));
        header.Children.Add(Note(chat.Pair == null ? "Select up to four local or API models. For subscription tools choose Codex + Claude Code in Team chat." : "Codex and Claude Code are on this team. Add up to four local specialists. Hosted APIs are excluded.", 14));
        var options = new WrapPanel { Margin = new(0, 5, 0, 3) };
        header.Children.Add(options);
        var state = Note("Checking connected models…", 13);
        header.Children.Add(state);
        var search = new TextBox { Margin = new(0, 5, 5, 8), ToolTip = "Filter by name, provider or address" };
        System.Windows.Automation.AutomationProperties.SetName(search, "Filter by model or provider");
        var filter = new DockPanel();
        DockAt(filter, Note("Search   "), Dock.Left); filter.Children.Add(search);
        header.Children.Add(filter);
        var choices = new StackPanel();
        var foot = new DockPanel { Margin = new(0, 12, 0, 0) };
        DockAt(root, foot, Dock.Bottom);
        var selected = new List<Model>(chat.Members.Select(m => m.Item));
        bool manage = false;
        var save = Btn("Use models", (_, _) => dialog.DialogResult = true, true);
        var providers = Btn("Other providers", (_, _) => { manage = true; dialog.DialogResult = false; });
        var cancel = Btn("Cancel", (_, _) => dialog.DialogResult = false);
        cancel.IsCancel = true;
        DockAt(foot, save, Dock.Right);
        DockAt(foot, cancel, Dock.Right);
        DockAt(foot, providers, Dock.Left);
        var count = Note("", 13);
        count.VerticalAlignment = VerticalAlignment.Center;
        foot.Children.Add(count);
        root.Children.Add(new ScrollViewer { Content = choices, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });
        void Count()
        {
            count.Text = $"{selected.Count} of 4 selected";
            save.IsEnabled = (selected.Count > 0 || chat.Pair != null) && selected.Count <= 4;
        }
        bool Eligible(Model m) => m.Provider is not ("chatgpt" or "demo") && !string.IsNullOrEmpty(m.Revision) && (chat.Pair == null || m.Local);
        bool Available(Model m) => m.Status is "ready" or "discovered" && m.Health?.State != "issue";
        void Render()
        {
            choices.Children.Clear();
            Count();
            var entries = catalog.Models.Where(Eligible).OrderByDescending(m => selected.Any(s => s.Id == m.Id)).ThenByDescending(m => m.Local).ThenBy(m => m.Title);
            var needle = search.Text.Trim();
            foreach (var m in entries.Where(m => (m.Display + " " + m.Provider).Contains(needle, StringComparison.OrdinalIgnoreCase)))
            {
                var box = new StackPanel();
                box.Children.Add(Note(m.Title, 15, "#1F2942", true));
                string health = Available(m) ? (m.Status == "ready" ? "Ready" : "Reply untested") : m.Detail ?? "Check Providers";
                box.Children.Add(Note((m.Local ? "Local" : "API") + "   ·   " + m.Provider + "   ·   " + m.Destination + "   ·   " + health, 13));
                var check = new CheckBox
                {
                    Content = box,
                    IsChecked = selected.Any(s => s.Id == m.Id),
                    IsEnabled = Available(m),
                    HorizontalContentAlignment = HorizontalAlignment.Stretch,
                    VerticalContentAlignment = VerticalAlignment.Center,
                    Padding = new(12, 0, 0, 0),
                    Cursor = System.Windows.Input.Cursors.Hand
                };
                check.Checked += (_, _) =>
                {
                    if (selected.Count >= 4) { check.IsChecked = false; state.Text = "Deselect a participant before adding another."; return; }
                    selected.Add(m); Count();
                };
                check.Unchecked += (_, _) => { selected.RemoveAll(item => item.Id == m.Id); Count(); };
                var card = Card(check);
                card.Padding = new(14, 5, 12, 5); card.Margin = new(0, 2, 7, 4);
                choices.Children.Add(card);
            }
            if (choices.Children.Count == 0)
            {
                choices.Children.Add(Note(needle.Length > 0 ? "No matching models." : "No eligible models yet.", 17, "#333C55", true));
                choices.Children.Add(Note("Start a local runtime with a text model loaded, then choose its Discover button above."));
            }
        }
        bool loading = false;
        async Task Load(string? provider = null)
        {
            if (loading) return;
            loading = true;
            options.IsEnabled = save.IsEnabled = search.IsEnabled = choices.IsEnabled = false;
            try
            {
                if (provider != null)
                {
                    state.Text = "Looking for local models…";
                    var op = catalog.Accounts.Any(a => a.Provider == provider) ? "refresh" : "connect";
                    await gateway.Request<JsonElement>("workspace/" + op, new { provider });
                }
                await Refresh();
                int removed = selected.RemoveAll(m => !catalog.Models.Any(c => c.Id == m.Id && c.Revision == m.Revision && Available(c)));
                state.Text = removed > 0 ? "A connection changed or is unavailable. Reselect it after checking Providers." :
                    chat.Pair != null ? "Only add runtimes you trust to perform inference locally." : catalog.LocalOnly ? "Local only is on. Discovery lists models without sending a prompt." : "Hosted API models can incur charges. Review the destinations before starting.";
            }
            catch (Exception err) { state.Text = Explain(err); }
            finally
            {
                options.IsEnabled = search.IsEnabled = choices.IsEnabled = true;
                loading = false;
                Render();
            }
        }
        foreach (var (id, name) in new[] { ("ollama", "Ollama"), ("lmstudio", "LM Studio"), ("llamacpp", "llama.cpp") })
            options.Children.Add(Btn("Discover " + name, async (_, _) => await Load(id)));
        search.TextChanged += (_, _) => Render();
        dialog.Loaded += async (_, _) => await Load();
        if (dialog.ShowDialog() == true)
        {
            bool changed = !selected.Select(m => (m.Id, m.Revision)).SequenceEqual(chat.Members.Select(m => (m.Item.Id, m.Item.Revision)));
            chat.Members = selected.Select(m => (m, chat.Members.FirstOrDefault(old => old.Item.Id == m.Id).Role ?? "General")).ToList();
            if (changed) ChangedMembers(); else Draw();
        }
        else if (manage) OpenWorkspace("providers");
    }
    bool Confirm(Plan plan, string prompt, Sharing sharing, Pair[] history)
    {
        var dialog = Dialog("Review task", 715, 710);
        var root = new DockPanel { Margin = new(25, 20, 20, 19) };
        dialog.Content = root;
        var footer = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right, Margin = new(0, 14, 0, 0) };
        var cancel = Btn("Back", (_, _) => dialog.DialogResult = false);
        cancel.IsCancel = true;
        footer.Children.Add(cancel);
        bool hosted = plan.Steps.Any(s => !s.Local);
        var run = Btn(hosted ? "Start with API access" : "Start task", (_, _) => dialog.DialogResult = true, true);
        footer.Children.Add(run);
        DockAt(root, footer, Dock.Bottom);
        var content = new StackPanel { Margin = new(0, 0, 12, 0) };
        root.Children.Add(new ScrollViewer { Content = content, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });
        content.Children.Add(Note("Review task", 24, "#222B43", true));
        string cost = plan.CostUsd == null ? "Price unknown" : $"Estimate up to USD {plan.CostUsd:0.#########}";
        content.Children.Add(Note($"{plan.Calls} {(plan.Calls == 1 ? "call" : "calls")}   ·   {cost}   ·   {Seconds.Text}s limit", 15, "#4639C7", true));
        if (hosted)
            content.Children.Add(Card(Note("Hosted API charges may apply. Your message, included history and attachment can leave this device. Reviews include the draft. The lead receives the critiques.", 14, "#823912"), "#FFF4E8"));
        else content.Children.Add(Note("All destinations are on this device. Check that your runtime uses local inference."));
        content.Children.Add(Note(plan.Reason));
        if (gateway.Legacy && Project.SelectedItem is SavedProject p)
            content.Children.Add(Note("Coding Q&A   ·   " + p.Name + "   ·   No automatic file sharing"));
        var steps = new StackPanel();
        int i = 0;
        foreach (var step in plan.Steps)
        {
            steps.Children.Add(Note($"{++i}.   {StepName(step)}", 14, "#232B43", true));
            steps.Children.Add(Note((step.Local ? "Local" : "API") + "   ·   " + step.Destination + sharing.Route(step.Id), 13));
        }
        content.Children.Add(Card(steps));
        content.Children.Add(Note("Your message", 15, "#232B43", true));
        content.Children.Add(Readable(prompt));
        foreach (var pair in history)
            content.Children.Add(new Expander { Header = "Earlier question and answer", Content = Readable(pair.Question + "\n\n" + pair.Answer), Margin = new(0, 8, 0, 0) });
        AppendSharedFiles(content, sharing.Files);
        content.Children.Add(Note($"{history.Length} prior turns   ·   {sharing.Files.Length} attachments   ·   No access to your folders or commands", 13));
        return dialog.ShowDialog() == true;
    }
}
