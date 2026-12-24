using System.Text.Json;

namespace MoanSubs.Cove.Tests;

/// <summary>The cases the Go plugin has to pass too; see testdata/matching.</summary>
public class VectorTests
{
    private static readonly JsonElement Cases =
        JsonDocument.Parse(File.ReadAllText(Path.Combine(AppContext.BaseDirectory, "cases.json"))).RootElement;

    private static IEnumerable<(string In, JsonElement Case)> Of(string name) =>
        Cases.GetProperty(name).EnumerateArray().Select(c => (c.GetProperty("in").GetString()!, c));

    [Fact]
    public void Hashes_match_the_plugin()
    {
        foreach (var (s, c) in Of("oshash"))
            Assert.Equal(c.GetProperty("prefix").GetString(), Hashes.ParseOshash(s)?[..5]);
        foreach (var (s, c) in Of("phash"))
        {
            var h = Hashes.ParsePhash(s);
            Assert.Equal(c.GetProperty("full").GetString(), h is { } v ? Hashes.FormatPhash(v) : null);
            if (h is { } p)
                Assert.Equal(c.GetProperty("blocks").EnumerateArray().Select(b => b.GetString()!), Hashes.PhashBlocks(p));
        }
        foreach (var (s, c) in Of("endpoint"))
        {
            var n = Hashes.NormalizeEndpoint(s);
            Assert.Equal(c.GetProperty("normalized").GetString(), n);
            Assert.Equal(c.GetProperty("hash").GetString(), n == null ? null : Hashes.EndpointHash(n));
        }
    }

    [Fact]
    public void Sidecars_match_the_plugin()
    {
        var c = Cases.GetProperty("sidecar");
        var video = c.GetProperty("video").GetString()!;
        var dir = Directory.CreateTempSubdirectory("moansubs-");
        try
        {
            foreach (var f in c.GetProperty("files").EnumerateArray())
                File.WriteAllText(Path.Combine(dir.FullName, f.GetString()!), "");
            Assert.Equal(c.GetProperty("found").EnumerateArray().Select(f => f.GetString()),
                Publisher.Discover(Path.Combine(dir.FullName, video)).Select(f => $"{f.Name[(video.Length - 3)..]} {f.Lang} {f.Kind}"));
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public void Languages_match_the_plugin()
    {
        foreach (var (s, c) in Of("language"))
            Assert.Equal(c.GetProperty("base").GetString(), Language.Base(s));
    }

    [Theory]
    [InlineData("bucketed", true, false)]
    [InlineData("exact_mode", true, true)]
    [InlineData("no_phash", false, false)]
    public void Ranking_matches_the_plugin(string expected, bool withPhash, bool exactMode)
    {
        var r = Cases.GetProperty("rank");
        var got = Matcher.Rank(
            r.GetProperty("releases").Deserialize<List<Release>>(Json.Options)!,
            r.GetProperty("oshash").GetString()!,
            withPhash ? Hashes.ParsePhash(r.GetProperty("phash").GetString()) : null,
            r.GetProperty("duration_ms").GetInt64(), exactMode);
        Assert.Equal(
            r.GetProperty(expected).EnumerateArray().Select(x => x.GetString()!),
            got.Select(c => $"{c.Release.Id} {c.Confidence} {c.HammingDistance}"
                + (c.SiblingOf == 0 ? "" : $" sibling {c.SiblingOf} shift {c.SiblingOffsetMs?.ToString() ?? "unknown"}")));
    }
}
