using System.Text.RegularExpressions;

namespace MoanSubs.Cove;

internal static partial class Language
{
    [GeneratedRegex(@"\A([a-z]{2,3})(?:[-_][a-z0-9]{1,8})*\z", RegexOptions.IgnoreCase)]
    private static partial Regex Tag();

    /// <summary>
    /// The bare language of a tag ("pt-BR" gives "pt"), or null. It ends up in a file name, where
    /// Cove reads two or three letters and nothing else.
    /// </summary>
    public static string? Base(string? tag)
    {
        var m = Tag().Match(tag?.Trim() ?? "");
        if (!m.Success)
            return null;
        var b = m.Groups[1].Value.ToLowerInvariant();
        return b == "und" ? null : b;
    }
}
