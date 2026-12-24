using System.Globalization;
using System.Numerics;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;

namespace MoanSubs.Cove;

/// <summary>The C# side of the Go package <c>hash</c>; testdata/matching keeps the two alike.</summary>
internal static partial class Hashes
{
    [GeneratedRegex(@"\A[0-9a-f]{16}\z")]
    private static partial Regex OshashPattern();

    [GeneratedRegex(@"\A[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\z")]
    private static partial Regex StashIdPattern();

    [GeneratedRegex(@"\A(https?)://([^/?#@\s]+)([/?#]\S*)?\z", RegexOptions.IgnoreCase)]
    private static partial Regex EndpointPattern();

    public static string? ParseOshash(string? s)
    {
        s = s?.ToLowerInvariant();
        return s != null && OshashPattern().IsMatch(s) ? s : null;
    }

    public static ulong? ParsePhash(string? s) =>
        s is { Length: > 0 and <= 16 }
        && ulong.TryParse(s, NumberStyles.AllowHexSpecifier, CultureInfo.InvariantCulture, out var v) ? v : null;

    public static string FormatPhash(ulong h) => h.ToString("x16", CultureInfo.InvariantCulture);

    public static int Hamming(ulong a, ulong b) => BitOperations.PopCount(a ^ b);

    /// <summary>The five blocks the server indexes, four of 13 bits and one of 12.</summary>
    public static string[] PhashBlocks(ulong h) =>
        new[] { (h >> 51) & 0x1FFF, (h >> 38) & 0x1FFF, (h >> 25) & 0x1FFF, (h >> 12) & 0x1FFF, h & 0xFFF }
            .Select(b => b.ToString("x", CultureInfo.InvariantCulture)).ToArray();

    public static string? ParseStashId(string? s)
    {
        s = s?.Trim().ToLowerInvariant();
        return s != null && StashIdPattern().IsMatch(s) ? s : null;
    }

    // Not System.Uri: it adds and drops characters Go keeps, which changes the hash.
    public static string? NormalizeEndpoint(string? s)
    {
        var m = EndpointPattern().Match(s?.Trim() ?? "");
        return m.Success
            ? m.Groups[1].Value.ToLowerInvariant() + "://" + m.Groups[2].Value.ToLowerInvariant() + m.Groups[3].Value
            : null;
    }

    public static string EndpointHash(string normalized) =>
        Convert.ToHexStringLower(SHA256.HashData(Encoding.UTF8.GetBytes(normalized)))[..12];
}
