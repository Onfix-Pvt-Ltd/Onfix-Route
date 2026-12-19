using System.IO;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using LLMR.Desktop;

// Exercise the actual WPF paste handler using synthetic data objects. Keep
// the user's clipboard and provider profile entirely out of the test.
internal static class Program
{
    [STAThread] static void Main()
    {
        var home=Environment.GetEnvironmentVariable("LLMR_HOME")!;
        if(!Path.GetFileName(home).StartsWith("ui-test-"))throw new InvalidOperationException();
        var source=Environment.GetEnvironmentVariable("LLMR_FIXTURE")!;
        var app=new App();
        app.InitializeComponent();
        var timer=new DispatcherTimer{Interval=TimeSpan.FromMilliseconds(130)};
        int last=0;
        timer.Tick+=(_,_)=>{
            var file=Path.Combine(home,"paste-"+(last+1)+".txt");
            if(!File.Exists(file)||app.MainWindow is not Shell shell)return;
            string op=File.ReadAllText(file).Trim();
            if(op.Length==0)return;
            var box=(TextBox)shell.FindName("Prompt");
            var data=new DataObject(); string format;
            switch(op){
                case "screen":
                    format="PNG";data.SetData(format,new MemoryStream(File.ReadAllBytes(Path.Combine(source,"screen.png"))),false);break;
                case "folder":
                    format=DataFormats.FileDrop;data.SetData(format,new[]{Path.Combine(source,"Design")});break;
                case "paths":
                    format=DataFormats.UnicodeText;data.SetData(format,string.Join("\r\n",new[]{"guide.pdf","brief.docx"}.Select(s=>"\""+Path.Combine(source,s)+"\"")));break;
                default:throw new InvalidOperationException();
            }
            last++;
            box.RaiseEvent(new DataObjectPastingEventArgs(data,false,format));
        };
        timer.Start();
        app.Run();
    }
}
