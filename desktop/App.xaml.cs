using System.IO;
using System.Runtime.InteropServices;
using System.Windows;
using System.Security.Cryptography;
using System.Text;

namespace LLMR.Desktop;

public partial class App : Application
{
    Mutex? instance;
    [DllImport("user32.dll")] static extern bool ShowWindowAsync(IntPtr hwnd, int cmd);
    [DllImport("user32.dll")] static extern bool SetForegroundWindow(IntPtr hwnd);
    [DllImport("user32.dll")] static extern bool IsIconic(IntPtr hwnd);
    [DllImport("user32.dll")] static extern IntPtr FindWindow(string? cls, string title);
    internal static string ProfileId => Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(Gateway.Home.ToUpperInvariant())))[..12];
    internal static bool Separate { get; private set; }
    static string Caption => Separate ? "LLMR Desktop · Separate profile" : "LLMR Desktop";
    protected override void OnStartup(StartupEventArgs e)
    {
        base.OnStartup(e);
        Separate = e.Args.SequenceEqual(new[] { "--separate" });
        if (Separate)
        {
            var root = Environment.GetEnvironmentVariable("LLMR_HOME");
            if (string.IsNullOrWhiteSpace(root)) root = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LLMR");
            Environment.SetEnvironmentVariable("LLMR_HOME", Path.Combine(root, "DesktopProfile"));
        }
        instance = new Mutex(true, @"Local\LLMR.Desktop." + ProfileId, out bool fresh);
        if (!fresh)
        {
            var h = FindWindow(null, Caption);
            if (h != IntPtr.Zero) { if (IsIconic(h)) ShowWindowAsync(h, 9); SetForegroundWindow(h); }
            instance.Dispose();
            instance = null;
            Shutdown();
            return;
        }
        MainWindow = new Shell { Title=Caption };
        MainWindow.Show();
    }
    protected override void OnExit(ExitEventArgs e)
    {
        instance?.ReleaseMutex();
        instance?.Dispose();
        base.OnExit(e);
    }
}
