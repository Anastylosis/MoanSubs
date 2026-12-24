using System.Text.Json;

namespace MoanSubs.Cove;

/// <summary>
/// The settings from extension.json. Cove shows these to every signed-in user, so an upload token
/// must never become one of them.
/// </summary>
internal sealed record Settings
{
    public const string DefaultServer = "https://moansubs.org";
    private static readonly string[] Kinds = ["default", "cc", "sdh", "forced", "other"];

    public string ServerUrl { get; init; } = DefaultServer;
    public IReadOnlyList<string> Languages { get; init; } = [];
    public string PreferredKind { get; init; } = "default";
    public bool SkipGenerated { get; init; }
    public bool ExactMode { get; init; }
    public bool HidePushButton { get; init; }
    /// <summary>The bulk download only.</summary>
    public bool AllLanguages { get; init; }
    /// <summary>The bulk download only; the tab always asks.</summary>
    public bool ReplaceExisting { get; init; }

    public static Settings From(IReadOnlyDictionary<string, object?>? values)
    {
        string Text(string key) => (values?.GetValueOrDefault(key)?.ToString() ?? "").Trim();
        // Cove stores a checkbox as a bool, as JSON, or as text, depending on where it came from.
        bool Flag(string key) => values?.GetValueOrDefault(key) switch
        {
            bool b => b,
            JsonElement { ValueKind: JsonValueKind.True } => true,
            var other => bool.TryParse(other?.ToString(), out var b) && b,
        };

        var kind = Text("preferred_kind").ToLowerInvariant();
        return new()
        {
            ServerUrl = Text("server_url") is { Length: > 0 } url ? url : DefaultServer,
            Languages = Text("languages").Split(',').Select(Language.Base).OfType<string>().Distinct().ToList(),
            PreferredKind = Kinds.Contains(kind) ? kind : "default",
            SkipGenerated = Flag("skip_generated"),
            ExactMode = Flag("exact_mode"),
            HidePushButton = Flag("hide_push_button"),
            AllLanguages = Flag("download_all_languages"),
            ReplaceExisting = Flag("replace_existing_captions"),
        };
    }
}
