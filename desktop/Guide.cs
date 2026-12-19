using System.IO;
using System.Windows;
using System.Windows.Controls;

namespace LLMR.Desktop;
public partial class Shell
{
    void BuildGuide()
    {
        using var guide = new StreamReader(typeof(Shell).Assembly.GetManifestResourceStream("DesktopGuide")!);
        Lessons.Children.Add(Note("Working with multiple agents", 30, "#1B2540", true));
        if (!App.Separate)
        {
            var separate = Btn("Open separate profile", SeparateProfile);
            separate.HorizontalAlignment = HorizontalAlignment.Left;
            Lessons.Children.Add(separate);
        }
        StackPanel box = Lessons;
        while (guide.ReadLine() is string line)
        {
            if (line.StartsWith("# ") || string.IsNullOrWhiteSpace(line)) continue;
            if (line.StartsWith("## "))
            {
                box = new StackPanel();
                var card = Card(box, "White"); card.Margin = new(0, 15, 0, 0); card.Padding = new(24, 15, 24, 17);
                Lessons.Children.Add(card);
                box.Children.Add(Note(line[3..], 19, "#342C98", true));
                var actions = new WrapPanel { Margin = new(0, 7, 0, 5) };
                void Jump(string label, string route)
                {
                    var b = Btn(label, Navigate);
                    b.Tag = route;
                    actions.Children.Add(b);
                }
                switch (line[3])
                {
                    case 'A': case '1': case '3': case '4': actions.Children.Add(Btn("Team chat", ShowTeam, true)); break;
                    case '2': actions.Children.Add(Btn("Choose models", (_, e) => { ShowTeam(this, e); ChooseModels(this, e); }, true)); Jump("Providers", "providers"); break;
                    case '5': Jump("Projects", "projects"); break;
                    case '6': Jump("Group chat", "groups"); Jump("Native agents", "agents"); break;
                    case '7': Jump("Providers", "providers"); Jump("Models", "models"); break;
                }
                box.Children.Add(actions);
            }
            else box.Children.Add(Note(line, 15, "#414F66"));
        }
    }
}
