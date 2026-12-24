using System.Net;
using System.Text;
using Microsoft.Extensions.Logging.Abstractions;

namespace MoanSubs.Cove.Tests;

public sealed class ServiceTests : IDisposable
{
    private const string Id = "11111111-2222-3333-4444-555555555555";
    private readonly string _dir = Directory.CreateTempSubdirectory("moansubs-").FullName;
    private readonly List<string> _requests = [];

    public void Dispose() => Directory.Delete(_dir, recursive: true);

    private VideoInfo Video(string? phash = "0123456789abcdef") => new()
    {
        Path = Path.Combine(_dir, "My.Clip.mp4"), Oshash = "00000000deadbeef", Phash = phash, DurationSeconds = 600,
        StashIds = [new() { Endpoint = "https://box.example.test/graphql", Id = Id }],
    };

    private SubtitleService Service(Dictionary<string, (int Status, string Body)> answers, Settings? settings = null) =>
        new(new(new HttpClient(new Fake(async r =>
        {
            var body = r.Content == null ? "" : await r.Content.ReadAsStringAsync();
            _requests.Add($"{r.RequestUri!.PathAndQuery} {body}");
            var key = body.Contains("stash_ids") ? "ids" : r.RequestUri.AbsolutePath;
            var (status, text) = answers.GetValueOrDefault(key, (404, "nope"));
            return new((HttpStatusCode)status) { Content = new StringContent(text, Encoding.UTF8, "application/json") };
        })), "https://subs.example.test/",
            patience: Patience.Tab with { FirstDelay = TimeSpan.FromMinutes(1) }), settings ?? new(), NullLogger.Instance);

    private sealed class Fake(Func<HttpRequestMessage, Task<HttpResponseMessage>> answer) : HttpMessageHandler
    {
        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage r, CancellationToken ct) => answer(r);
    }

    private static string Release(long id, string oshash, string tracks) =>
        $$"""{"id":{{id}},"oshash":"{{oshash}}","phash":null,"duration_ms":600000,"tracks":[{{tracks}}],"stash_ids":[]}""";

    private static string Track(long id, string lang, bool ai = false, string kind = "default") =>
        $$"""{"id":{{id}},"lang":"{{lang}}","generated":{{(ai ? "true" : "false")}},"kind":"{{kind}}","license":"CC0"}""";

    private static string Results(params (string Key, string[]? Releases)[] buckets) =>
        "{\"results\":{" + string.Join(",", buckets.Select(b =>
            $"\"{b.Key}\":" + (b.Releases == null ? "null" : "[" + string.Join(",", b.Releases) + "]"))) + "}}";

    private static (int, string) Version(string rest = "\"features\":[\"match\"]") => (200, $$"""{"version":"1",{{rest}}}""");

    [Fact]
    public async Task Search_puts_ids_first_and_sends_no_whole_hash()
    {
        var res = await Service(new()
        {
            ["/api/v1/version"] = Version(),
            ["ids"] = (200, Results(("stash:db5b0c4be8c9:" + Id, [Release(2, "ffffffffffffffff", Track(20, "en"))]))),
            ["/api/v1/lookup/batch"] = (200, Results(("oshash:00000", [Release(1, "00000000deadbeef", Track(10, "en")), Release(2, "ffffffffffffffff", "")]), ("phash:0:24", null))),
        }).SearchAsync(Video(), TestContext.Current.CancellationToken);

        Assert.Equal([2, 1], res.Candidates.Select(c => c.Release.Id));
        Assert.Equal([true, false], res.Candidates.Select(c => c.CrossRelease));
        Assert.Equal(["same box.example.test scene"], res.Candidates[0].Reasons!);
        Assert.DoesNotContain(_requests, r => r.Contains("deadbeef") || r.Contains("0123456789abcdef") || r.Contains("My.Clip"));
    }

    [Fact]
    public async Task Search_leaves_out_ids_the_server_does_not_take()
    {
        await Service(new()
        {
            ["/api/v1/version"] = Version("\"stash_endpoints\":[\"https://other.example.test/graphql\"]"),
            ["/api/v1/lookup/batch"] = (200, """{"results":{}}"""),
        }).SearchAsync(Video(), TestContext.Current.CancellationToken);
        Assert.DoesNotContain(_requests, r => r.Contains("stash_ids"));
    }

    [Fact]
    public async Task Search_falls_back_to_the_name_only_when_nothing_matched()
    {
        var res = await Service(new()
        {
            ["/api/v1/version"] = Version(),
            ["ids"] = (500, ""),
            ["/api/v1/lookup/batch"] = (200, """{"results":{}}"""),
            ["/api/v1/match"] = (200, $$"""{"verdict":"CONFIRMED","candidates":[{"release":{{Release(3, "ffffffffffffffff", Track(30, "en"))}},"date":"2020-01-02","delta_ms":700,"reasons":["title"]}]}"""),
        }).SearchAsync(Video(null), TestContext.Current.CancellationToken);
        var c = Assert.Single(res.Candidates);
        Assert.Equal((Confidence.Name, -700L, "2020-01-02"), (c.Confidence, c.DurationDeltaMs, c.Date));
        Assert.False(res.PhashKnown);
        Assert.Equal(["match"], res.Features);
        Assert.Contains(_requests, r => r.StartsWith("/api/v1/match") && r.Contains("\"stem\":\"My.Clip\"") && !r.Contains("mp4"));
    }

    [Fact]
    public async Task Search_sorts_by_preference_and_hides_generated()
    {
        var res = await Service(new()
        {
            ["/api/v1/version"] = Version(),
            ["/api/v1/lookup/batch"] = (200, Results(("oshash:00000", [Release(1, "00000000deadbeef",
                string.Join(",", Track(1, "de"), Track(2, "pt-BR"), Track(3, "en"), Track(4, "en", kind: "sdh"), Track(5, "en", ai: true)))]))),
        }, new() { Languages = ["en", "pt"], PreferredKind = "sdh", SkipGenerated = true })
            .SearchAsync(Video(), TestContext.Current.CancellationToken);
        Assert.Equal([4, 3, 2, 1], res.Candidates.Single().Release.Tracks!.Select(t => t.Id));
        Assert.Equal(1, res.HiddenGenerated);
    }

    [Theory]
    [InlineData(429, "{}", "limiting requests")]
    [InlineData(400, """{"error":"bad prefix"}""", "bad prefix")]
    [InlineData(200, "<html>", "did not answer like a MoanSubs server")]
    public async Task Search_explains_a_failure(int status, string body, string expected)
    {
        var e = await Assert.ThrowsAsync<MoanSubsException>(() => Service(new()
        {
            ["/api/v1/version"] = Version(),
            ["/api/v1/lookup/batch"] = (status, body),
        }).SearchAsync(Video(), TestContext.Current.CancellationToken));
        Assert.Contains(expected, e.Message);
    }

    private SubtitleService WithTrack(string lang, string body = "1\\n00:00:01,000 --> 00:00:02,000\\nHi\\n") =>
        Service(new() { ["/api/v1/subtitles/5"] = (200, $$"""{"id":5,"lang":"{{lang}}","body":"{{body}}","offset_ms":1500}""") });

    [Fact]
    public async Task Download_writes_the_sidecar_and_rescans_only_that_video()
    {
        string? scanned = null;
        var res = await WithTrack("pt-BR").DownloadAsync(Video(), 5, 9, false, p => { scanned = p; return "job"; }, TestContext.Current.CancellationToken);
        Assert.Equal(new DownloadResult(Path.Combine(_dir, "My.Clip.pt.srt"), "pt", true, 1500, "job"), res);
        Assert.Equal(Video().Path, scanned);
        Assert.StartsWith("1\n00:00:01,000", File.ReadAllText(res.Path));
        Assert.Single(Directory.GetFiles(_dir));
        Assert.StartsWith("/api/v1/subtitles/5?for_release=9 ", Assert.Single(_requests));
    }

    [Fact]
    public async Task Download_replaces_a_file_only_when_told()
    {
        var path = Path.Combine(_dir, "My.Clip.en.srt");
        File.WriteAllText(path, "mine");
        await Assert.ThrowsAsync<SidecarExistsException>(() =>
            WithTrack("en").DownloadAsync(Video(), 5, 0, false, _ => "", TestContext.Current.CancellationToken));
        Assert.Equal("mine", File.ReadAllText(path));
        await WithTrack("en").DownloadAsync(Video(), 5, 0, true, _ => "", TestContext.Current.CancellationToken);
        Assert.Contains("Hi", File.ReadAllText(path));
        Assert.Single(Directory.GetFiles(_dir));
    }

    [Theory]
    [InlineData("../../x", "Hi")]
    [InlineData("und", "Hi")]
    [InlineData("en", "")]
    public async Task Download_refuses_what_it_cannot_store(string lang, string body)
    {
        await Assert.ThrowsAsync<MoanSubsException>(() =>
            WithTrack(lang, body).DownloadAsync(Video(), 5, 0, true, _ => "", TestContext.Current.CancellationToken));
        Assert.Empty(Directory.GetFileSystemEntries(_dir));
    }

    [Fact]
    public async Task Download_survives_a_failed_rescan()
    {
        var res = await WithTrack("en").DownloadAsync(Video(), 5, 0, false, _ => throw new InvalidOperationException(), TestContext.Current.CancellationToken);
        Assert.Null(res.ScanJobId);
        Assert.True(File.Exists(res.Path));
    }
}
