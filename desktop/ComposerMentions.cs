using System.IO;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;

namespace LLMR.Desktop;

public partial class Shell
{
    readonly List<string> mentionPaths = [];
    CancellationTokenSource? mentionLoad;
    int mentionRevision, mentionStart, mentionIndex;
    string mentionQuery = "";
    bool searchingProject, changingProject, truncatedProject;

    void InitMentions()
    {
        Prompt.TextChanged += (_, _) =>
        {
            if (Prompt.IsKeyboardFocused && online && pending == null) ScheduleSearch();
        };
        Prompt.SelectionChanged += (_, _) =>
        {
            if (MentionPanel.IsVisible && Prompt.IsKeyboardFocused) ScheduleSearch();
        };
        Prompt.PreviewKeyDown += SearchKey;
        MentionProject.SelectionChanged += (_, _) =>
        {
            if (changingProject || !MentionPanel.IsVisible) return;
            if (MentionProject.SelectedValue is string id)
            {
                FindProjectFiles(id);
                Prompt.Focus();
            }
        };
        Team.IsVisibleChanged += (_, _) => { if (!Team.IsVisible) DismissSearch(); };
        PreviewMouseDown += (_, _) =>
        {
            if (MentionPanel.IsVisible && !MentionPanel.IsMouseOver && !Prompt.IsMouseOver && !ProjectMention.IsMouseOver)
                DismissSearch();
        };
    }

    void StartMention(object sender, RoutedEventArgs e)
    {
        if (pending != null || !online) return;
        Prompt.Focus();
        if (MentionPanel.IsVisible) return;
        int at = Prompt.SelectionStart;
        string prefix = at > 0 && !char.IsWhiteSpace(Prompt.Text[at - 1]) ? " @" : "@";
        Prompt.SelectedText = prefix;
        Prompt.CaretIndex = at + prefix.Length;
        ScheduleSearch();
    }

    void ScheduleSearch()
    {
        // WPF raises TextChanged before it finalizes the caret position.
        int revision = ++mentionRevision;
        Dispatcher.InvokeAsync(() =>
        {
            if (revision != mentionRevision || !online || pending != null || !Prompt.IsKeyboardFocused) return;
            string text = Prompt.Text;
            int end = Prompt.CaretIndex, start = end;
            while (start > 0 && !char.IsWhiteSpace(text[start - 1])) start--;
            if (Prompt.SelectionLength != 0 || start == end || text[start] != '@' || end - start > 256)
            {
                DismissSearch();
                return;
            }
            mentionStart = start;
            mentionQuery = text[(start + 1)..end].Replace('\\', '/');
            if (!MentionPanel.IsVisible) OpenSearch();
            else if (MentionProject.SelectedIndex >= 0) RenderMatches();
        });
    }

    void DismissMention(object sender, RoutedEventArgs e)
    {
        DismissSearch();
        Prompt.Focus();
    }

    void DismissSearch()
    {
        mentionRevision++;
        mentionLoad?.Cancel();
        mentionLoad = null;
        MentionPanel.Visibility = Visibility.Collapsed;
        MentionResults.Children.Clear();
        MentionProject.ItemsSource = null;
        mentionPaths.Clear();
    }

    async void OpenSearch()
    {
        MentionPanel.Visibility = Visibility.Visible;
        MentionHint.Text = "Checking saved projects…";
        MentionProject.IsEnabled = false;
        using var operation = new CancellationTokenSource();
        mentionLoad = operation;
        try
        {
            var data = await gateway.Request<JsonElement>("projects", null, operation.Token);
            if (operation.IsCancellationRequested) return;
            var available = data.GetProperty("projects").EnumerateArray()
                .Where(p => p.GetProperty("available").GetBoolean())
                .Select(p => new SavedProject(p.GetProperty("id").GetString()!, p.GetProperty("name").GetString()!)).ToList();
            var fixedId = chat.Pair?.ProjectId;
            if (gateway.Legacy) fixedId = Project.SelectedValue as string;
            if (!string.IsNullOrEmpty(fixedId)) available.RemoveAll(p => p.Id != fixedId);
            changingProject = true;
            MentionProject.ItemsSource = available;
            MentionProject.IsEnabled = available.Count > 1;
            MentionProject.SelectedIndex = available.Count == 1 ? 0 : -1;
            changingProject = false;
            if (available.Count == 1) FindProjectFiles(available[0].Id);
            else MentionHint.Text = available.Count == 0 ? "Open a trusted folder in Projects, then try @ again." : "Choose a project to search its saved files.";
        }
        catch (Exception err) { if (!operation.IsCancellationRequested) MentionHint.Text = Explain(err); }
        finally { if (mentionLoad == operation) mentionLoad = null; }
    }

    // Search only the project registry's checked directory listings. File
    // contents are fetched separately, after an explicit click or Enter.
    async void FindProjectFiles(string id)
    {
        mentionLoad?.Cancel();
        using var operation = new CancellationTokenSource();
        mentionLoad = operation;
        mentionPaths.Clear();
        truncatedProject = false;
        searchingProject = true;
        RenderMatches();
        try
        {
            var dirs = new Queue<string>();
            dirs.Enqueue("");
            int requests = 0;
            while (dirs.Count != 0 && requests < 60 && mentionPaths.Count < 2000)
            {
                string path = dirs.Dequeue();
                var data = await gateway.Request<JsonElement>("studio/list", new { id, path }, operation.Token);
                if (operation.IsCancellationRequested) return;
                requests++;
                var entries = data.GetProperty("entries");
                if (entries.GetArrayLength() >= 100) truncatedProject = true;
                foreach (var item in entries.EnumerateArray())
                {
                    var name = item.GetProperty("name").GetString()!;
                    string relative = path.Length == 0 ? name : path + "/" + name;
                    if (item.GetProperty("dir").GetBoolean())
                    {
                        if (!IgnoredDirectories.Contains(name)) dirs.Enqueue(relative);
                    }
                    else mentionPaths.Add(relative);
                }
                if (requests == 1 || requests % 10 == 0) RenderMatches();
            }
            truncatedProject |= dirs.Count > 0;
            searchingProject = false;
            RenderMatches();
        }
        catch (Exception err)
        {
            if (operation.IsCancellationRequested) return;
            searchingProject = false;
            MentionHint.Text = Explain(err);
        }
        finally { if (mentionLoad == operation) mentionLoad = null; }
    }

    void RenderMatches()
    {
        string? active = (MentionResults.Children.Count > mentionIndex ? MentionResults.Children[mentionIndex] as Button : null)?.Tag as string;
        mentionIndex = 0;
        MentionResults.Children.Clear();
        var matches = mentionPaths.Where(path => path.Contains(mentionQuery, StringComparison.OrdinalIgnoreCase))
            .OrderByDescending(path => Path.GetFileName(path).StartsWith(mentionQuery, StringComparison.OrdinalIgnoreCase))
            .ThenBy(path => path.Length).ThenBy(path => path, StringComparer.OrdinalIgnoreCase).Take(20);
        foreach (string path in matches)
        {
            int i = MentionResults.Children.Count;
            if (path == active) mentionIndex = i;
            var line = new DockPanel { Width = 1 };
            line.SetBinding(WidthProperty, new System.Windows.Data.Binding("ViewportWidth") { Source = MentionScroll });
            var action = new TextBlock { Text = "Attach", Margin = new(12, 0, 30, 0), Foreground = ColorOf("#4637BA"), FontSize = 13 };
            DockAt(line, action, Dock.Right);
            var label = new TextBlock
            {
                Text = path,
                FontSize = 14,
                FontWeight = FontWeights.Normal,
                Margin = new(8, 0, 0, 0),
                TextTrimming = TextTrimming.CharacterEllipsis,
                TextWrapping = TextWrapping.NoWrap
            };
            line.Children.Add(label);
            var b = Btn("", (_, _) => ChooseMention(path));
            Identify(b, "MentionResult" + i, "Attach " + path);
            b.Content = line;
            b.Tag = path;
            b.Margin = new(0, 1, 0, 1);
            b.Padding = new(0, 5, 0, 5);
            b.ToolTip = "Attach a snapshot of " + path;
            MentionResults.Children.Add(b);
        }
        MentionHint.Text = searchingProject ? "Searching saved files…" :
            MentionResults.Children.Count > 0 ? "Type to filter   ·   ↑↓ to select   ·   Enter to attach   ·   Esc to close" :
            "No matching files. Try a different name or use Attach.";
        if (truncatedProject && !searchingProject) MentionHint.Text += "   ·   Partial list";
        HighlightMatch();
    }

    void HighlightMatch()
    {
        for (int i = 0; i < MentionResults.Children.Count; i++)
        {
            var b = (Button)MentionResults.Children[i];
            b.BorderBrush = Brushes.Transparent;
            b.Background = i == mentionIndex ? ColorOf("#F0EFFF") : Brushes.White;
            b.Foreground = i == mentionIndex ? ColorOf("#38309A") : ColorOf("#232B41");
            if (i == mentionIndex) b.BringIntoView();
        }
    }

    void SearchKey(object sender, KeyEventArgs e)
    {
        if (!MentionPanel.IsVisible || Keyboard.Modifiers != ModifierKeys.None) return;
        if (e.Key == Key.Escape)
        {
            DismissSearch();
            e.Handled = true;
            return;
        }
        int count = MentionResults.Children.Count;
        if (count == 0) return;
        if (e.Key is Key.Up or Key.Down)
        {
            mentionIndex = (mentionIndex + count + (e.Key == Key.Up ? -1 : 1)) % count;
            HighlightMatch();
            e.Handled = true;
        }
        else if (e.Key is Key.Enter or Key.Tab)
        {
            ChooseMention((string)((Button)MentionResults.Children[mentionIndex]).Tag);
            e.Handled = true;
        }
    }

    void ChooseMention(string path)
    {
        if (pending != null || MentionProject.SelectedValue is not string id) return;
        int start = mentionStart, length = mentionQuery.Length + 1;
        var original = Prompt.Text;
        var query = mentionQuery;
        DismissSearch();
        if (start + length > original.Length || original.Substring(start, length).Replace('\\', '/') != "@" + query) return;
        void Insert()
        {
            string token = path.Contains(' ') ? $"@\"{path}\" " : $"@{path} ";
            Prompt.Select(start, length);
            Prompt.SelectedText = token;
            Prompt.CaretIndex = start + token.Length;
        }
        if (chat.Files.Any(f => f.Path.Equals(path, StringComparison.OrdinalIgnoreCase)))
        {
            Warn(new Notice("An attachment already has that name. Check its preview or remove it before attaching again."));
            return;
        }
        _ = AddAttachments(async ct =>
        {
            var file = await TeamFiles.FromProject(gateway, id, path).WaitAsync(ct);
            if (Prompt.Text != original) throw new Notice("The draft changed while opening the file. Select the reference again.");
            return [file];
        }, Insert);
    }
}
