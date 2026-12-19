using System.IO;
using System.IO.Compression;
using System.Text;
using System.Text.RegularExpressions;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Xml;
using UglyToad.PdfPig;
using UglyToad.PdfPig.DocumentLayoutAnalysis.TextExtractor;

namespace LLMR.Desktop;

// A snapshot contains only a shareable label, visible text and optional
// sanitized pixels. Never retain a source file handle or absolute path.
internal sealed record SharedFile(string Path, string Text, string? Png = null, BitmapSource? Thumbnail = null);
internal sealed record ImageRecipient(string Id, string Label, bool Native, bool Local, bool? Vision = null);

internal static class TeamFiles
{
    const int TextLimit = 32768, ImageLimit = 6 << 20;
    static readonly UTF8Encoding Utf8 = new(false, true);
    static readonly Regex PrivateName = new(@"(?i)(^\.|^~\$|(^|[-_.])(credentials?|secrets?|passwords?|id_rsa|id_ed25519|tokens?|api[-_]?keys?|private[-_]?key)([-_.]|$)|\.(env|pem|pfx|p12|key|kdbx|jks|der|keystore)$|^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])(\.|$))", RegexOptions.CultureInvariant);
    static bool SafeName(string name) => name.Length is > 0 and <= 255 && name.TrimEnd(' ', '.') == name &&
        !PrivateName.IsMatch(name) && name.IndexOfAny(Path.GetInvalidFileNameChars()) < 0 &&
        !name.Any(c => char.IsControl(c) || char.GetUnicodeCategory(c) == System.Globalization.UnicodeCategory.Format);
    public static bool Allowed(string absolutePath)
    {
        try
        {
            if (!Path.IsPathFullyQualified(absolutePath) || absolutePath.Length < 4 || !char.IsAsciiLetter(absolutePath[0]) || absolutePath[1] != ':' || absolutePath.AsSpan(2).Contains(':')) return false;
            string path = Path.GetFullPath(absolutePath);
            var root = Path.GetPathRoot(path)!;
            if (new DriveInfo(root).DriveType is not (DriveType.Fixed or DriveType.Removable or DriveType.Ram)) return false;
            var current = path;
            while (current.Length > root.Length)
            {
                if (!SafeName(Path.GetFileName(current))) return false;
                var attr = File.GetAttributes(current);
                if ((attr & (FileAttributes.ReparsePoint | FileAttributes.System | FileAttributes.Offline)) != 0 || current == path && attr.HasFlag(FileAttributes.Hidden)) return false;
                current = Path.GetDirectoryName(current)!;
            }
            return path.Length > root.Length;
        }
        catch { return false; }
    }
    public static void Check(IReadOnlyList<SharedFile> files)
    {
        if (files.Count > 8 || files.Count(f => f.Png != null) > 4) throw new Notice("Choose up to eight files, including up to four images.");
        if (files.Select(f => f.Path).Distinct(StringComparer.OrdinalIgnoreCase).Count() != files.Count) throw new Notice("Two attachments have the same name. Remove one or rename a copy.");
        if (files.Any(f => f.Path.Length > 4096 || f.Path.Split('/').Any(s => !SafeName(s)))) throw new Notice("Use visible, non-sensitive filenames and project-relative paths.");
        if (files.Sum(f => Utf8.GetByteCount(f.Text)) > TextLimit) throw new Notice("The text exceeds 32 KiB. Attach fewer files or share a smaller excerpt.");
        if (files.Sum(f => (f.Png?.Length ?? 0) / 4 * 3) > ImageLimit + 8) throw new Notice("Images exceed 6 MiB combined. Crop screenshots or remove an image.");
    }
    public static async Task<SharedFile> FromProject(Gateway gateway, string id, string path)
    {
        var file = await gateway.Request<ProjectSnapshot>("studio/read", new { id, path });
        if (file.Path != path) throw new Notice("The file changed. Choose it again.");
        return TextFile(file.Path, file.Text);
    }
    sealed record ProjectSnapshot(string Path, string Text);
    static SharedFile TextFile(string name, string text)
    {
        text = text.TrimStart('\uFEFF');
        if (string.IsNullOrWhiteSpace(text) || text.Any(c => char.IsControl(c) && c != '\r' && c != '\n' && c != '\t')) throw new Notice("No usable text. For a scan, attach a screenshot of the relevant page.");
        var file = new SharedFile(name, text);
        Check([file]);
        return file;
    }

    public static SharedFile Load(string absolutePath, string? relative = null)
    {
        if (!Allowed(absolutePath)) throw new Notice("Choose a visible local file. Links, system files and sensitive paths are excluded.");
        string name = relative?.Replace('\\', '/') ?? Path.GetFileName(absolutePath);
        var ext = Path.GetExtension(absolutePath).ToLowerInvariant();
        try
        {
            bool image = ext is ".png" or ".jpg" or ".jpeg" or ".bmp" or ".gif" or ".tif" or ".tiff";
            if (ext is ".doc" or ".docm" or ".dotm") throw new Notice("Save a copy as .docx or plain text before attaching.");
            using var input = new FileStream(absolutePath, FileMode.Open, FileAccess.Read, FileShare.Read);
            if (!Allowed(absolutePath)) throw new Notice("The path changed. Select the file again.");
            int cap = image || ext is ".pdf" or ".docx" ? 12 << 20 : TextLimit + 3;
            if (input.Length > cap) throw new Notice("Use up to 12 MiB per source image or document and 32 KiB combined text. Try an excerpt.");
            if (image)
            {
                var decoder = BitmapDecoder.Create(input, BitmapCreateOptions.IgnoreColorProfile, BitmapCacheOption.None);
                if (decoder.Frames.Count != 1) throw new Notice("Choose a single still image. For animations and multi-page images, attach a screenshot.");
                return Image(decoder.Frames[0], name);
            }
            if (ext == ".docx") return TextFile(name, WordText(input));
            if (ext == ".pdf") return TextFile(name, PdfText(input));
            var bytes = new byte[(int)input.Length]; input.ReadExactly(bytes);
            return TextFile(name, Utf8.GetString(bytes));
        }
        catch (Notice) { throw; }
        catch (Exception) { throw new Notice($"Couldn’t open {name}. Choose UTF-8 text, a still image or an unencrypted PDF or DOCX file."); }
    }
    public static SharedFile Image(BitmapSource bitmap, string name)
    {
        int w = bitmap.PixelWidth, h = bitmap.PixelHeight;
        if (w <= 0 || h <= 0 || w > 16000 || h > 16000 || (long)w * h > 32000000) throw new Notice("Image too large. Crop it to 32 megapixels or less.");
        double factor = Math.Min(1d, 2048d / Math.Max(w, h));
        BitmapSource resized = factor < 1 ? new TransformedBitmap(bitmap, new ScaleTransform(factor, factor)) : bitmap;
        // Copy pixels into a fresh frame, excluding EXIF, source URLs and other metadata.
        var converted = new FormatConvertedBitmap(resized, PixelFormats.Bgra32, null, 0);
        w = converted.PixelWidth; h = converted.PixelHeight;
        var pixels = new byte[4 * w * h]; converted.CopyPixels(pixels, 4 * w, 0);
        for (int i = 3; i < pixels.Length; i += 4) if (pixels[i] == 0) pixels[i - 3] = pixels[i - 2] = pixels[i - 1] = 0;
        var clean = BitmapSource.Create(w, h, 96, 96, PixelFormats.Bgra32, null, pixels, 4 * w);
        clean.Freeze();
        var encoder = new PngBitmapEncoder();
        encoder.Frames.Add(BitmapFrame.Create(clean));
        using var data = new MemoryStream(); encoder.Save(data);
        if (data.Length > ImageLimit) throw new Notice("The normalized image exceeds 6 MiB. Crop it and try again.");
        var result = new SharedFile(name, "", Convert.ToBase64String(data.GetBuffer(), 0, (int)data.Length), clean);
        Check([result]);
        return result;
    }
    static void Bound(StringBuilder text) { if (text.Length > TextLimit) throw new Notice("The extracted text exceeds 32 KiB. Export the relevant pages or paste an excerpt."); }
    static string PdfText(Stream source)
    {
        using var pdf = PdfDocument.Open(source);
        if (pdf.NumberOfPages > 80) throw new Notice("Choose a PDF of up to 80 pages or export the relevant section.");
        var text = new StringBuilder();
        foreach (var page in pdf.GetPages())
        {
            if (text.Length > 0) text.AppendLine();
            text.Append(ContentOrderTextExtractor.GetText(page));
            Bound(text);
        }
        return text.ToString().Trim();
    }
    // Only the body XML is parsed. Links, macros, embedded objects and
    // external entity resolution are never invoked.
    static string WordText(Stream source)
    {
        using var archive = new ZipArchive(source, ZipArchiveMode.Read);
        var entry = archive.GetEntry("word/document.xml");
        if (entry == null || entry.Length > 4 << 20) throw new Notice("Choose a smaller Word document with readable body text.");
        using var stream = entry.Open();
        using var xml = XmlReader.Create(stream, new XmlReaderSettings { DtdProcessing = DtdProcessing.Prohibit, XmlResolver = null, MaxCharactersInDocument = 4 << 20 });
        var text = new StringBuilder(); bool reading = false;
        while (xml.Read())
        {
            if (xml.NodeType == XmlNodeType.Element)
            {
                reading = xml.LocalName == "t" && !xml.IsEmptyElement;
                if (xml.LocalName == "tab") text.Append('\t');
                if (xml.LocalName == "br") text.AppendLine();
            }
            else if (xml.NodeType == XmlNodeType.EndElement)
            {
                reading = false;
                if (xml.LocalName == "p") text.AppendLine();
            }
            else if (reading && xml.NodeType is XmlNodeType.Text or XmlNodeType.SignificantWhitespace or XmlNodeType.Whitespace or XmlNodeType.CDATA) text.Append(xml.Value);
            Bound(text);
        }
        return text.ToString().Trim();
    }
}
