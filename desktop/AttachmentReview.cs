using System.IO;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Imaging;

namespace LLMR.Desktop;

public partial class Shell
{
    // Each review starts from the current roster. A previous approval never
    // grants a newly added model access to the next screenshot.
    string[]? ChooseImageRecipients(IReadOnlyList<SharedFile> files, IReadOnlyList<ImageRecipient> recipients)
    {
        var images = files.Where(f => f.Png != null).ToArray();
        if (images.Length == 0) return [];
        var missing = images.Count(f => string.IsNullOrWhiteSpace(f.Text));
        var dialog = Dialog("Image sharing", 830, Math.Clamp(455 + 60 * Math.Max(images.Length, recipients.Count), 585, 790));
        var root = new DockPanel { Margin = new(24, 15, 18, 15) };
        dialog.Content = root;

        var header = new StackPanel { Margin = new(0, 0, 6, 12) };
        DockAt(root, header, Dock.Top);
        header.Children.Add(Note("Who can see the images?", 24, "#1C2338", true));
        header.Children.Add(Note(IsTeam
            ? "Choose who receives the images shown here. Other participants get your descriptions. Reports can also describe what’s visible."
            : "Auto sends your task only to the chosen specialist. Decide which candidates can receive images if selected."));

        var footer = new DockPanel { Margin = new(0, 10, 0, 0) };
        DockAt(root, footer, Dock.Bottom);
        var next = Btn("Review sharing", (_, _) => dialog.DialogResult = true, true);
        var back = Btn("Back", (_, _) => dialog.DialogResult = false);
        back.IsCancel = true;
        AutomationProperties.SetAutomationId(next, "ReviewSharing");
        AutomationProperties.SetAutomationId(back, "BackToAttachments");
        KeyboardNavigation.SetTabIndex(back, 900);
        KeyboardNavigation.SetTabIndex(next, 901);
        var actions = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Center };
        actions.Children.Add(back);
        actions.Children.Add(next);
        DockAt(footer, actions, Dock.Right);
        var state = Note("", 13);
        state.VerticalAlignment = VerticalAlignment.Center;
        state.Margin = new(0, 0, 14, 0);
        AutomationProperties.SetAutomationId(state, "ImageSharingStatus");
        AutomationProperties.SetLiveSetting(state, AutomationLiveSetting.Polite);
        footer.Children.Add(state);

        var columns = new Grid { Margin = new(0, 0, 6, 0) };
        columns.ColumnDefinitions.Add(new() { Width = new GridLength(1, GridUnitType.Star) });
        columns.ColumnDefinitions.Add(new() { Width = new GridLength(22) });
        columns.ColumnDefinitions.Add(new() { Width = new GridLength(1, GridUnitType.Star) });
        root.Children.Add(new ScrollViewer { Content = columns, VerticalScrollBarVisibility = ScrollBarVisibility.Auto });

        var previews = new StackPanel();
        columns.Children.Add(previews);
        previews.Children.Add(Note(images.Length == 1 ? "1 image" : $"{images.Length} images", 16, "#242D46", true));
        foreach (var file in images)
        {
            var box = new StackPanel();
            box.Children.Add(SharingThumbnail(file, images.Length == 1 ? 162 : 86));
            box.Children.Add(Note(file.Path, 14, "#242D46", true));
            if (string.IsNullOrWhiteSpace(file.Text))
                box.Children.Add(Note("No description", 13, "#875013"));
            else
            {
                var caption = Readable(file.Text);
                caption.FontSize = 13;
                caption.MaxHeight = 102;
                caption.VerticalScrollBarVisibility = ScrollBarVisibility.Auto;
                AutomationProperties.SetName(caption, "Description for " + file.Path);
                box.Children.Add(caption);
            }
            previews.Children.Add(Card(box));
        }
        previews.Children.Add(Note("Select a preview to enlarge it. Use Back to edit a description.", 13));

        var people = new StackPanel();
        Grid.SetColumn(people, 2);
        columns.Children.Add(people);
        people.Children.Add(Note(IsTeam ? "Participants" : "Auto candidates", 16, "#242D46", true));
        var choices = new List<(ImageRecipient Person, CheckBox Check)>();
        foreach (var person in recipients)
        {
            var label = new StackPanel();
            label.Children.Add(Note(person.Label, 14, "#232B41", true));
            var detail = Note("", 13);
            label.Children.Add(detail);
            var check = new CheckBox
            {
                Content = label,
                IsChecked = person.Vision ?? person.Native,
                IsEnabled = person.Vision != false,
                HorizontalContentAlignment = HorizontalAlignment.Stretch,
                VerticalContentAlignment = VerticalAlignment.Center,
                Padding = new(11, 0, 0, 0),
                Cursor = person.Vision == false ? Cursors.Arrow : Cursors.Hand
            };
            AutomationProperties.SetAutomationId(check, "ImageRecipient" + choices.Count);
            AutomationProperties.SetName(check, "Share images with " + person.Label);
            KeyboardNavigation.SetTabIndex(check, 10 + choices.Count);
            var card = Card(check);
            card.BorderThickness = new(1);
            card.Margin = new(0, 4, 0, 4);
            card.Padding = new(13, 5, 11, 5);
            people.Children.Add(card);
            choices.Add((person, check));
            void DescribeChoice()
            {
                bool selected = check.IsChecked == true;
                var source = person.Native ? "Subscription" : person.Local ? "Local" : "API";
                detail.Text = person.Vision switch
                {
                    false => "Text only   ·   Description",
                    true => (selected ? "Images" : "Description only") + "   ·   Runtime reports image support",
                    null => source + (selected ? "   ·   Images" : "   ·   Description only")
                };
                detail.Foreground = ColorOf(selected ? "#4534B2" : "#55627B");
                card.Background = ColorOf(selected ? "#F2F1FF" : "#FFFFFF");
                card.BorderBrush = ColorOf(selected ? "#C4BFFD" : "#DFE3EF");
                AutomationProperties.SetHelpText(check, detail.Text);
            }
            DescribeChoice();
            check.Checked += (_, _) => { DescribeChoice(); RefreshSharing(); };
            check.Unchecked += (_, _) => { DescribeChoice(); RefreshSharing(); };
        }
        people.Children.Add(Note("LLMR checks local model capabilities when available. Confirm image support for other models before selecting them. A failed image request stops the task.", 13));

        void RefreshSharing()
        {
            var selected = choices.Count(c => c.Check.IsChecked == true);
            bool needsText = selected < recipients.Count && missing > 0;
            next.IsEnabled = !needsText && recipients.Count > 0;
            state.Foreground = ColorOf(next.IsEnabled ? "#4134A6" : "#8B4317");
            state.Text = recipients.Count == 0 ? "Go back and add a participant."
                : needsText && recipients.Any(r => r.Vision == false) ? "Text-only models need a description for every image. Go back and add the missing descriptions in the previews."
                : needsText ? "Go back and add a description to each image, or select everyone if all support images."
                : selected == 0 ? "Descriptions only. No images will be sent."
                : $"{selected} of {recipients.Count} can receive images. Review the route next.";
        }
        RefreshSharing();
        dialog.Loaded += (_, _) => (choices.FirstOrDefault(c => c.Check.IsEnabled).Check as System.Windows.Controls.Control ?? back).Focus();
        if (dialog.ShowDialog() != true) return null;
        return choices.Where(c => c.Check.IsChecked == true).Select(c => c.Person.Id).ToArray();
    }

    static void AppendSharedFiles(StackPanel body, IReadOnlyList<SharedFile> files)
    {
        if (files.Count == 0) return;
        body.Children.Add(Note($"Attachments   ·   {files.Count}", 15, "#232B41", true));
        foreach (var file in files)
        {
            var panel = new StackPanel();
            if (file.Png != null) panel.Children.Add(SharingThumbnail(file, 135));
            if (!string.IsNullOrWhiteSpace(file.Text))
            {
                var text = Readable(file.Text);
                text.MaxHeight = 245;
                text.VerticalScrollBarVisibility = ScrollBarVisibility.Auto;
                AutomationProperties.SetName(text, file.Png == null ? "File text " + file.Path : "Image description " + file.Path);
                panel.Children.Add(text);
            }
            var title = (file.Png == null ? "Text" : "Image") + "   ·   " + file.Path;
            var item = new Expander
            {
                Header = Note(title, 14, "#342C98", true),
                Content = Card(panel),
                Margin = new(0, 2, 0, 2)
            };
            AutomationProperties.SetName(item, "Review " + file.Path);
            body.Children.Add(item);
        }
    }

    static Button SharingThumbnail(SharedFile file, double height)
    {
        var thumb = new Image { Source = file.Thumbnail, Height = height, Stretch = Stretch.Uniform };
        RenderOptions.SetBitmapScalingMode(thumb, BitmapScalingMode.HighQuality);
        var preview = Btn("", (sender, _) =>
        {
            var owner = Window.GetWindow((Button)sender);
            if (owner == null) return;
            using var input = new MemoryStream(Convert.FromBase64String(file.Png!));
            var bitmap = new BitmapImage();
            bitmap.BeginInit();
            bitmap.CacheOption = BitmapCacheOption.OnLoad;
            bitmap.StreamSource = input;
            bitmap.EndInit();
            bitmap.Freeze();
            var bounds = SystemParameters.WorkArea;
            var window = new Window
            {
                Owner = owner,
                Title = file.Path,
                Icon = owner.Icon,
                ShowInTaskbar = false,
                WindowStartupLocation = WindowStartupLocation.CenterOwner,
                FontFamily = owner.FontFamily,
                FontSize = 14,
                Width = Math.Min(1080, bounds.Width * .94),
                Height = Math.Min(800, bounds.Height * .92)
            };
            var content = new DockPanel { Margin = new(14) };
            var close = Btn("Close", (_, _) => window.Close());
            close.HorizontalAlignment = HorizontalAlignment.Right;
            close.IsCancel = true;
            DockAt(content, close, Dock.Bottom);
            var full = new Image { Source = bitmap, Stretch = Stretch.Uniform };
            AutomationProperties.SetName(full, file.Path);
            content.Children.Add(full);
            window.Content = content;
            window.ShowDialog();
        });
        preview.Content = thumb;
        preview.Margin = new(0, 1, 0, 5);
        preview.Padding = new(4);
        preview.ToolTip = "Enlarge " + file.Path;
        AutomationProperties.SetName(preview, "Enlarge " + file.Path);
        return preview;
    }
}
