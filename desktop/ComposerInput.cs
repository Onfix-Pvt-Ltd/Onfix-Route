using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media.Imaging;
using Microsoft.Win32;

namespace LLMR.Desktop;

public partial class Shell
{
    sealed record FileChoice(string Absolute, string Label, bool Explicit);

    void InitFileInput()
    {
        // A text box disables its usual Paste command for an image-only
        // clipboard, so intercept the keyboard gesture before command routing.
        PreviewKeyDown += (_, e) =>
        {
            if (e.Handled || !Team.IsVisible || pending != null || !online || closing ||
                Keyboard.FocusedElement is TextBox other && other != Prompt) return;
            if (!(e.Key == Key.V && Keyboard.Modifiers == ModifierKeys.Control ||
                  e.Key == Key.Insert && Keyboard.Modifiers == ModifierKeys.Shift)) return;
            try
            {
                if (Clipboard.GetDataObject() is { } data && (Prompt.IsKeyboardFocused || IsFileTransfer(data)))
                    e.Handled = PasteAttachment(data);
            }
            catch { e.Handled = true; Warn(new Notice("Couldn’t read the clipboard. Copy again or use Attach.")); }
        };
        DataObject.AddPastingHandler(Prompt, (_, e) =>
        {
            try { if (PasteAttachment(e.SourceDataObject)) e.CancelCommand(); }
            catch { e.CancelCommand(); Warn(new Notice("Couldn’t read the clipboard. Try a fresh copy.")); }
        });
        ComposerArea.PreviewDragEnter += DragFiles;
        ComposerArea.PreviewDragOver += DragFiles;
        ComposerArea.PreviewDragLeave += (_, _) => FileDropZone.Visibility = Visibility.Collapsed;
        ComposerArea.PreviewDrop += (_, e) =>
        {
            FileDropZone.Visibility = Visibility.Collapsed;
            if (!IsFileTransfer(e.Data)) return;
            e.Handled = true;
            e.Effects = DragDropEffects.None;
            if (!online || pending != null || !e.AllowedEffects.HasFlag(DragDropEffects.Copy)) return;
            try { if (PasteAttachment(e.Data)) e.Effects = DragDropEffects.Copy; }
            catch { Warn(new Notice("Couldn’t open the drop. Choose local files with Attach.")); }
        };
    }

    static bool IsFileTransfer(IDataObject data) =>
        data.GetDataPresent(DataFormats.FileDrop) || data.GetDataPresent("PNG", false) || data.GetDataPresent(DataFormats.Bitmap);

    void DragFiles(object sender, DragEventArgs e)
    {
        if (!IsFileTransfer(e.Data)) return;
        e.Handled = true;
        bool allowed = online && pending == null && e.AllowedEffects.HasFlag(DragDropEffects.Copy);
        e.Effects = allowed ? DragDropEffects.Copy : DragDropEffects.None;
        FileDropZone.Visibility = ShowIf(allowed);
    }

    bool PasteAttachment(IDataObject data)
    {
        if (pending != null || !online) return false;
        if (data.GetDataPresent(DataFormats.FileDrop) && data.GetData(DataFormats.FileDrop) is string[] items)
        {
            _ = ImportPaths(items);
            return true;
        }
        if (IsFileTransfer(data))
        {
            BitmapSource? bitmap = null;
            if (data.GetData("PNG", false) is MemoryStream png && png.Length <= 20 * 1024 * 1024)
            {
                using var copy = new MemoryStream(png.ToArray());
                var decoder = new PngBitmapDecoder(copy, BitmapCreateOptions.None, BitmapCacheOption.OnDemand);
                var frame = decoder.Frames[0];
                if (frame.PixelWidth * (long)frame.PixelHeight <= 32_000_000) bitmap = new WriteableBitmap(frame);
            }
            bitmap ??= data.GetData(DataFormats.Bitmap) as BitmapSource;
            if (bitmap == null) throw new InvalidDataException();
            if (!bitmap.IsFrozen) bitmap = bitmap.Clone();
            bitmap.Freeze();
            int n = 1;
            while (chat.Files.Any(f => string.Equals(f.Path, $"Screenshot {n}.png", StringComparison.OrdinalIgnoreCase))) n++;
            _ = AddAttachments(ct => Task.Run(() => new[] { TeamFiles.Image(bitmap, $"Screenshot {n}.png") }, ct));
            return true;
        }
        if (data.GetData(DataFormats.UnicodeText) is not string text || text.Length > 32768) return false;
        var lines = text.Split(['\r', '\n'], StringSplitOptions.TrimEntries | StringSplitOptions.RemoveEmptyEntries);
        if (lines.Length == 0) return false;
        var paths = lines.Select(line => Path.TrimEndingDirectorySeparator(line.Trim('"', '\''))).ToArray();
        if (!paths.Any(p => Path.IsPathFullyQualified(p) && (p.StartsWith(@"\\", StringComparison.Ordinal) ||
            p.Length > 2 && char.IsAsciiLetter(p[0]) && p[1] == ':'))) return false;
        ConfirmPaths(paths, text);
        return true;
    }

    void ConfirmPaths(string[] paths, string original)
    {
        var active = chat;
        var dialog = Dialog("Attach from path", 645, 375);
        dialog.MinHeight = 300;
        dialog.Height = Math.Min(SystemParameters.WorkArea.Height * .9, 350 + Math.Min(5, paths.Length) * 19);
        var root = new DockPanel { Margin = new(24, 17, 18, 18) };
        dialog.Content = root;
        DockAt(root, Note(paths.Length == 1 ? "Attach this item?" : $"Attach {paths.Length} items?", 22, "#1C2338", true), Dock.Top);
        DockAt(root, Note("Attach reads the selected files on this device. For folders you’ll choose which files to include. Full local paths stay out of the message."), Dock.Top);
        var footer = new DockPanel { Margin = new(0, 12, 0, 0), LastChildFill = false };
        DockAt(root, footer, Dock.Bottom);
        DockAt(root, Note("Paste as text puts the full paths in your message and can expose them to participants.", 13, "#8C4218"), Dock.Bottom);
        var list = Readable(string.Join("\n", paths));
        list.VerticalScrollBarVisibility = ScrollBarVisibility.Auto;
        list.Background = ColorOf("#F7F8FD");
        list.FontSize = 14;
        list.Padding = new(10);
        root.Children.Add(list);
        bool asText = false;
        var attach = Btn("Attach files", (_, _) => dialog.DialogResult = true, true);
        attach.IsEnabled = paths.All(Path.IsPathFullyQualified);
        if (!attach.IsEnabled) attach.ToolTip = "Paste one complete local path per line to attach files.";
        var keep = Btn("Paste as text", (_, _) => { asText = true; dialog.DialogResult = false; });
        var cancel = Btn("Cancel", (_, _) => dialog.DialogResult = false);
        cancel.IsCancel = true;
        Identify(attach, "FilePathAttach", "Attach files");
        Identify(keep, "FilePathText", "Paste as text");
        DockAt(footer, attach, Dock.Right);
        DockAt(footer, keep, Dock.Right);
        DockAt(footer, cancel, Dock.Left);
        bool approved = dialog.ShowDialog() == true;
        if (chat != active || !online || pending != null || closing) return;
        if (approved) _ = ImportPaths(paths);
        else if (asText)
        {
            int start = Prompt.SelectionStart;
            Prompt.SelectedText = original;
            Prompt.CaretIndex = start + original.Length;
            Prompt.Focus();
        }
    }

    void AttachFile(object sender, RoutedEventArgs e)
    {
        if (!online || pending != null) return;
        DismissSearch();
        var picker = new OpenFileDialog
        {
            Title = "Choose up to eight files",
            CheckFileExists = true,
            DereferenceLinks = false,
            Multiselect = true,
            Filter = "All files|*.*|Images|*.png;*.jpg;*.jpeg;*.bmp|Documents and text|*.pdf;*.docx;*.txt;*.md;*.csv;*.json;*.xml;*.log"
        };
        if (picker.ShowDialog(this) == true) _ = ImportPaths(picker.FileNames);
    }

    async Task ImportPaths(string[] paths)
    {
        await AddAttachments(async ct =>
        {
            var (choices, filtered) = await Task.Run(() => ScanSelection(paths, ct), ct);
            ct.ThrowIfCancellationRequested();
            if (choices.Any(c => !c.Explicit) || filtered)
            {
                var selected = SelectFiles(choices, filtered);
                if (selected.Length == 0) return [];
                choices = selected;
            }
            if (choices.Length + chat.Files.Count > 8) throw new Notice("Attach up to 8 files in total. Remove one or choose fewer files.");
            return await Task.Run(() => choices.Select(c =>
            {
                ct.ThrowIfCancellationRequested();
                return TeamFiles.Load(c.Absolute, c.Label);
            }).ToArray(), ct);
        });
    }

    static readonly HashSet<string> IgnoredDirectories = new(StringComparer.OrdinalIgnoreCase)
        { "node_modules", "vendor", "bin", "obj", "dist", "build", "target", "__pycache__" };

    // Read only directory metadata until the user explicitly selects files.
    static (FileChoice[], bool) ScanSelection(string[] paths, CancellationToken ct)
    {
        if (paths.Length is 0 or > 8) throw new Notice("Choose up to eight files or folders at once.");
        var folders = new Queue<(string Absolute, string Label)>();
        var files = new List<FileChoice>();
        bool filtered = false;
        foreach (string path in paths)
        {
            ct.ThrowIfCancellationRequested();
            if (!TeamFiles.Allowed(path)) throw new Notice("Choose accessible local files or folders without links, hidden items or sensitive names.");
            var absolute = Path.TrimEndingDirectorySeparator(Path.GetFullPath(path));
            var label = Path.GetFileName(absolute);
            if (Directory.Exists(absolute))
            {
                if (label.Length == 0) throw new Notice("Choose a project folder instead of an entire drive.");
                folders.Enqueue((absolute, label));
            }
            else files.Add(new FileChoice(absolute, label, true));
        }
        int visited = 0;
        while (folders.Count != 0)
        {
            var dir = folders.Dequeue();
            if (!TeamFiles.Allowed(dir.Absolute)) { filtered = true; continue; }
            try
            {
                foreach (var item in Directory.EnumerateFileSystemEntries(dir.Absolute))
                {
                    ct.ThrowIfCancellationRequested();
                    if (++visited > 700 || files.Count >= 200)
                    {
                        folders.Clear();
                        filtered = true;
                        break;
                    }
                    string name = Path.GetFileName(item);
                    if (!TeamFiles.Allowed(item)) { filtered = true; continue; }
                    string label = dir.Label + "/" + name;
                    if (Directory.Exists(item))
                    {
                        if (IgnoredDirectories.Contains(name)) { filtered = true; continue; }
                        folders.Enqueue((item, label));
                    }
                    else files.Add(new FileChoice(item, label, false));
                }
            }
            catch (Exception err) when (err is IOException or UnauthorizedAccessException) { filtered = true; }
        }
        if (files.Count == 0) throw new Notice("No available files here. Choose a smaller, accessible folder.");
        return (files.OrderBy(c => c.Label, StringComparer.OrdinalIgnoreCase).ToArray(), filtered);
    }

    FileChoice[] SelectFiles(FileChoice[] choices, bool filtered)
    {
        int available = 8 - chat.Files.Count;
        if (available <= 0) throw new Notice("Remove an attachment before adding more.");
        var dialog = Dialog("Select files", 690, 640);
        var root = new DockPanel { Margin = new(24, 18, 18, 18) };
        dialog.Content = root;
        DockAt(root, Note("Choose files to attach", 22, "#1C2338", true), Dock.Top);
        DockAt(root, Note("Only selected files will be read. Check the relative names before you attach."), Dock.Top);
        if (filtered) DockAt(root, Note("Some items are excluded. For large folders, drop a subfolder to narrow the list.", 13, "#8C4218"), Dock.Top);
        DockAt(root, Note("Filter by filename or path", 13, "#232B41", true), Dock.Top);
        var filter = new DockPanel { Margin = new(0, 0, 0, 10) };
        var search = new TextBox { Margin = new(0, 4, 8, 4) };
        var clear = Btn("Clear filter", (_, _) => { search.Clear(); search.Focus(); });
        Identify(clear, "ClearFileFilter", "Clear filter");
        DockAt(filter, clear, Dock.Right);
        Identify(search, "FilterDroppedFiles", "Filter files");
        filter.Children.Add(search);
        DockAt(root, filter, Dock.Top);
        var empty = Note("No matching files. Try another filter.", 13);
        DockAt(root, empty, Dock.Top);
        var footer = new DockPanel { Margin = new(0, 10, 0, 0) };
        DockAt(root, footer, Dock.Bottom);
        var count = Note("", 13);
        count.VerticalAlignment = VerticalAlignment.Center;
        var attach = Btn("Attach selected", (_, _) => dialog.DialogResult = true, true);
        Identify(attach, "AttachSelectedFiles", "Attach selected");
        var cancel = Btn("Cancel", (_, _) => dialog.DialogResult = false);
        cancel.IsCancel = true;
        DockAt(footer, attach, Dock.Right);
        DockAt(footer, cancel, Dock.Right);
        footer.Children.Add(count);
        var items = new StackPanel();
        root.Children.Add(new ScrollViewer { Content = items, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });
        var selected = choices.Where(c => c.Explicit).ToHashSet();
        void Update()
        {
            int left = available - selected.Count;
            int hidden = selected.Count(c => !c.Label.Contains(search.Text.Trim(), StringComparison.OrdinalIgnoreCase));
            var remaining = left < 0 ? $"Remove {-left} to continue" : $"{left} {(left == 1 ? "slot" : "slots")} left";
            count.Text = $"{selected.Count} selected   ·   {remaining}" + (hidden == 0 ? "" : $"   ·   {hidden} selected outside filter");
            clear.IsEnabled = search.Text.Length > 0;
            empty.Visibility = ShowIf(!choices.Any(c => c.Label.Contains(search.Text.Trim(), StringComparison.OrdinalIgnoreCase)));
            attach.IsEnabled = selected.Count > 0 && selected.Count <= available;
        }
        foreach (var choice in choices)
        {
            var check = new CheckBox
            {
                Content = new TextBlock { Text = choice.Label, TextWrapping = TextWrapping.Wrap },
                IsChecked = selected.Contains(choice),
                Padding = new(8, 0, 0, 0),
                Margin = new(4, 6, 10, 6)
            };
            Identify(check, "SelectFile" + items.Children.Count, choice.Label);
            check.Checked += (_, _) => { selected.Add(choice); Update(); };
            check.Unchecked += (_, _) => { selected.Remove(choice); Update(); };
            items.Children.Add(check);
        }
        search.TextChanged += (_, _) =>
        {
            for (int i = 0; i < choices.Length; i++)
                items.Children[i].Visibility = ShowIf(choices[i].Label.Contains(search.Text.Trim(), StringComparison.OrdinalIgnoreCase));
            Update();
        };
        Update();
        dialog.Loaded += (_, _) => search.Focus();
        return dialog.ShowDialog() == true ? choices.Where(selected.Contains).ToArray() : [];
    }
}
