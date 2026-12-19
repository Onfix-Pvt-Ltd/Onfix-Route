using System.IO;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace LLMR.Desktop;

internal sealed record TextContext(string Mode, string Prompt, Pair[] History, Attachment? Document,
    [property: JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)] Attachment[]? Files);

internal sealed record Sharing(SharedFile[] Files, string[] Recipients)
{
    public int ImageCount => Files.Count(f => f.Png != null);
    public int PixelsFor(string id) => Recipients.Contains(id) ? ImageCount : 0;
    public string Route(string id) => ImageCount == 0 ? "" : PixelsFor(id) > 0 ? "   ·   Images" : "   ·   Descriptions";
    public string Names => Files.Length == 0 ? "" : "   ·   " + string.Join(", ", Files.Select(f => f.Path));
    public TextContext Context(string mode, string prompt, Pair[] history)
    {
        var docs = Files.Select(f => new Attachment(f.Path, f.Text)).ToArray();
        return docs.Length == 1 && ImageCount == 0 ? new(mode, prompt, history, docs[0], null) : new(mode, prompt, history, null, docs.Length == 0 ? null : docs);
    }
    public object Request(object fields)
    {
        if (Recipients.Length == 0) return fields;
        // Images are never serialized into the task prompt, history or an
        // ordinary text-only review. The gateway binds them to this plan.
        var obj = JsonSerializer.SerializeToNode(fields, new JsonSerializerOptions { PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower })!.AsObject();
        obj["vision"] = JsonSerializer.SerializeToNode(new { recipients = Recipients, images = Files.Where(f => f.Png != null).Select(f => new { path = f.Path, png = f.Png }) });
        return obj;
    }
}
public partial class Shell
{
    async Task<Sharing?> PrepareSharing(Chat active, CancellationToken token)
    {
        var files = active.Files.ToArray();
        TeamFiles.Check(files);
        bool images = files.Any(f => f.Png != null);
        if (!gateway.TeamFilesEnabled && (images || files.Length > 1)) throw new Notice("Reopen Desktop with the new gateway for images and multiple files. You can still attach one text file.");
        if (!images) return new(files, []);
        List<ImageRecipient> roster = [];
        if (active.Pair != null)
        {
            roster.Add(new("codex", "Codex", true, false));
            roster.Add(new("claude", "Claude Code", true, false));
        }
        var local = active.Members.Where(m => m.Item.Local && m.Item.Provider is "lmstudio" or "ollama" or "llamacpp").Select(m => new Member(m.Item.Id, m.Item.Revision, m.Role.ToLowerInvariant())).ToArray();
        Dictionary<string, bool> vision = [];
        if (local.Length > 0)
        {
            ProgressText.Text = "Checking local image support…";
            vision = await gateway.Request<Dictionary<string, bool>>("studio/team-vision", new { members = local }, token);
            token.ThrowIfCancellationRequested();
            if (closing || active != chat) return null;
        }
        roster.AddRange(active.Members.Select(m => new ImageRecipient(m.Item.Id, m.Item.Title, false, m.Item.Local, vision.TryGetValue(m.Item.Id, out var seen) ? seen : null)));
        var ids = ChooseImageRecipients(files, roster);
        if (ids == null) return null;
        if (roster.Any(m => m.Vision == false && ids.Contains(m.Id))) throw new Notice("A selected runtime reports that it only accepts text.");
        if (ids.Length != roster.Count && files.Any(f => f.Png != null && string.IsNullOrWhiteSpace(f.Text))) throw new Notice("Add an image description for text-only participants.");
        return new(files, ids);
    }
}
