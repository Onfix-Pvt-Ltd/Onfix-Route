using System.IO;
using System.Text;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Imaging;

namespace LLMR.Desktop;

public partial class Shell
{
    static void Identify(DependencyObject field, string id, string name)
    {
        AutomationProperties.SetAutomationId(field, id);
        AutomationProperties.SetName(field, name);
    }

    void InitComposer()
    {
        InitMentions();
        InitFileInput();
        FileStrip.PreviewMouseWheel += (_, e) =>
        {
            if (FileStrip.ScrollableWidth <= 0) return;
            FileStrip.ScrollToHorizontalOffset(FileStrip.HorizontalOffset - e.Delta);
            e.Handled = true;
        };
    }

    void ComposerBusy(bool busy)
    {
        if (busy) DismissSearch();
        FileStrip.IsEnabled = Attach.IsEnabled = ProjectMention.IsEnabled = !busy;
        if (busy) FileDropZone.Visibility = Visibility.Collapsed;
    }

    void DrawComposer()
    {
        DismissSearch();
        var files = chat.Files;
        FileChips.Children.Clear();
        FileStrip.Visibility = FileCount.Visibility = ShowIf(files.Count > 0);
        FileCount.Text = $"{files.Count}/8";
        Prompt.MinHeight = files.Count == 0 ? 68 : 52;
        for (int i = 0; i < files.Count; i++) FileChips.Children.Add(FileChip(files[i], i));
    }

    Border FileChip(SharedFile file, int index)
    {
        var row = new StackPanel { Orientation = Orientation.Horizontal };
        var mark = new Border
        {
            Width = 38,
            Height = 38,
            CornerRadius = new(5),
            Background = ColorOf("#E8E7FF"),
            Clip = new RectangleGeometry(new Rect(0, 0, 38, 38), 5, 5)
        };
        bool image = file.Png != null;
        if (file.Thumbnail != null)
        {
            mark.Child = new Image { Source = file.Thumbnail, Stretch = Stretch.UniformToFill };
            RenderOptions.SetBitmapScalingMode(mark, BitmapScalingMode.HighQuality);
        }
        else
        {
            string type = Path.GetExtension(file.Path).TrimStart('.').ToUpperInvariant();
            if (type.Length is 0 or > 4) type = "TXT";
            mark.Child = new TextBlock
            {
                Text = type,
                Foreground = ColorOf("#4841A5"),
                FontSize = 11,
                FontWeight = FontWeights.Bold,
                VerticalAlignment = VerticalAlignment.Center,
                HorizontalAlignment = HorizontalAlignment.Center
            };
        }
        row.Children.Add(mark);
        var labels = new StackPanel { Margin = new(9, 0, 3, 0), VerticalAlignment = VerticalAlignment.Center };
        var caption = Path.GetFileName(file.Path);
        labels.Children.Add(new TextBlock
        {
            Text = caption,
            FontWeight = FontWeights.SemiBold,
            FontSize = 13,
            MaxWidth = 154,
            TextTrimming = TextTrimming.CharacterEllipsis,
            TextWrapping = TextWrapping.NoWrap
        });
        int bytes = Encoding.UTF8.GetByteCount(file.Text);
        string size = bytes < 1024 ? $"{bytes} B" : $"{bytes / 1024d:0.#} KiB";
        bool describe = image && string.IsNullOrWhiteSpace(file.Text);
        labels.Children.Add(new TextBlock
        {
            Text = image ? describe ? "Add description" : "Image · Described" : $"Text · {size}",
            FontSize = 12,
            Foreground = ColorOf(describe ? "#4535BC" : "#526079"),
            FontWeight = FontWeights.Normal
        });
        row.Children.Add(labels);

        var preview = Btn("", (_, _) => PreviewFile(file));
        preview.Content = row;
        preview.ToolTip = $"Preview {file.Path}";
        preview.Background = preview.BorderBrush = Brushes.Transparent;
        preview.Padding = new(4, 4, 5, 4);
        preview.Margin = new(0);
        Identify(preview, $"PreviewFile{index}", "Preview " + file.Path);

        var remove = Btn("×", (_, _) =>
        {
            if (pending != null) return;
            chat.Files.Remove(file);
            DrawComposer();
            if (Prompt.Text.Contains("@" + file.Path, StringComparison.OrdinalIgnoreCase) ||
                Prompt.Text.Contains("@\"" + file.Path + "\"", StringComparison.OrdinalIgnoreCase))
                Warn(new Notice("Snapshot removed. Its @reference is still in your message. Delete the reference to keep the path private."));
            Prompt.Focus();
        });
        remove.Style = (Style)FindResource("Link");
        remove.ToolTip = "Remove " + file.Path;
        remove.FontSize = 17;
        remove.Foreground = ColorOf("#526079");
        remove.Padding = new(6, 1, 6, 2);
        remove.Margin = new(0, 0, 4, 0);
        remove.VerticalAlignment = VerticalAlignment.Center;
        Identify(remove, $"RemoveFile{index}", "Remove " + file.Path);
        var chip = new StackPanel { Orientation = Orientation.Horizontal };
        chip.Children.Add(preview);
        chip.Children.Add(remove);
        return new Border
        {
            Child = chip,
            Padding = new(1),
            CornerRadius = new(9),
            Background = ColorOf("#F7F8FD"),
            BorderBrush = ColorOf("#E1E4F1"),
            BorderThickness = new(1),
            Margin = new(0, 0, 7, 1)
        };
    }

    void PreviewFile(SharedFile file)
    {
        if (pending != null) return;
        var active = chat;
        var dialog = Dialog("Attachment preview", 740, 690);
        var root = new DockPanel { Margin = new(24, 17, 24, 19) };
        dialog.Content = root;
        var title = Note(file.Path, 20, "#1C2338", true);
        title.TextWrapping = TextWrapping.NoWrap;
        title.TextTrimming = TextTrimming.CharacterEllipsis;
        title.ToolTip = file.Path;
        DockAt(root, title, Dock.Top);
        var foot = new DockPanel { Margin = new(0, 12, 0, 0) };
        DockAt(root, foot, Dock.Bottom);
        bool image = file.Png != null;
        var close = Btn(image ? "Cancel" : "Done", (_, _) => dialog.DialogResult = false, !image);
        close.IsCancel = true;
        if (!image)
        {
            DockAt(root, Note("Only the name and the text below will be shared.", 13), Dock.Top);
            var text = Readable(file.Text);
            text.FontFamily = new FontFamily("Consolas");
            text.FontSize = 14;
            text.VerticalScrollBarVisibility = ScrollBarVisibility.Auto;
            text.Padding = new(14);
            text.Background = ColorOf("#F7F8FC");
            DockAt(foot, close, Dock.Right);
            foot.Children.Add(Note($"{Encoding.UTF8.GetByteCount(file.Text):N0} bytes of UTF-8 text", 13));
            root.Children.Add(text);
            dialog.ShowDialog();
            return;
        }

        var description = new TextBox
        {
            Text = file.Text,
            MinHeight = 74,
            MaxHeight = 110,
            TextWrapping = TextWrapping.Wrap,
            AcceptsReturn = true,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto
        };
        Identify(description, "ImageDescription", "Image description");
        var field = new StackPanel { Margin = new(0, 10, 0, 0) };
        field.Children.Add(Note("Image description", 15, "#222C44", true));
        field.Children.Add(Note("Describe what text-only participants should know. Choose who sees the image when you review the task.", 13));
        field.Children.Add(description);
        DockAt(root, field, Dock.Bottom);
        var error = Note("", 13, "#934117");
        var save = Btn("Save description", (_, _) =>
        {
            int i = active.Files.IndexOf(file);
            if (i < 0 || active != chat || pending != null) { dialog.DialogResult = false; return; }
            var copy = active.Files.ToArray();
            copy[i] = file with { Text = description.Text.Trim() };
            try { TeamFiles.Check(copy); }
            catch (Exception err) { error.Text = Explain(err); return; }
            active.Files[i] = copy[i];
            dialog.DialogResult = true;
        }, true);
        Identify(save, "SaveDescription", "Save description");
        DockAt(foot, save, Dock.Right);
        DockAt(foot, close, Dock.Right);
        foot.Children.Add(error);
        try
        {
            using var stream = new MemoryStream(Convert.FromBase64String(file.Png!));
            var bitmap = BitmapFrame.Create(stream, BitmapCreateOptions.None, BitmapCacheOption.OnLoad);
            var photo = new Image { Source = bitmap, Stretch = Stretch.Uniform };
            AutomationProperties.SetName(photo, file.Path);
            RenderOptions.SetBitmapScalingMode(photo, BitmapScalingMode.HighQuality);
            root.Children.Add(new Border { Child = photo, Background = ColorOf("#F2F4F9"), Padding = new(8), CornerRadius = new(9) });
            if (dialog.ShowDialog() == true) DrawComposer();
        }
        catch { Warn(new Notice("The image preview could not open. Remove the image and try a fresh copy.")); }
    }

    // An import is atomic. Stop, sign-out and a rejected selection all keep
    // the existing draft intact and cannot leak files into a different chat.
    async Task AddAttachments(Func<CancellationToken, Task<SharedFile[]>> read, Action? after = null)
    {
        if (pending != null || !online || closing) return;
        var active = chat;
        Alert.Visibility = Visibility.Collapsed;
        using var operation = new CancellationTokenSource();
        Busy(operation);
        ProgressText.Text = "Preparing attachments on this device…";
        try
        {
            var added = await read(operation.Token);
            operation.Token.ThrowIfCancellationRequested();
            if (active != chat || !online || closing) return;
            TeamFiles.Check([.. active.Files, .. added]);
            active.Files.AddRange(added);
            after?.Invoke();
            DrawComposer();
            FileStrip.ScrollToRightEnd();
        }
        catch (OperationCanceledException) when (operation.IsCancellationRequested) { }
        catch (Exception err)
        {
            if (active == chat && !closing) Warn(err is Notice ? err : new Notice("Couldn’t read the selected files. Check access and try a smaller selection."));
        }
        finally
        {
            Busy(null);
            if (active == chat && !closing)
            {
                ProgressText.Text = "";
                Prompt.Focus();
            }
        }
    }
}
