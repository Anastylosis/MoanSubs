using System.Net;
using System.Text;
using System.Text.Json;
using Microsoft.Extensions.Logging.Abstractions;

namespace MoanSubs.Cove.Tests;

/// <summary>What goes out under the user's account, and the jobs over the whole library.</summary>
public sealed class PublishTests : IDisposable
{
    private const string Srt = "1\n00:00:01,000 --> 00:00:02,000\nHi\n";
    private const string SceneId = "11111111-2222-3333-4444-555555555555";
    private const string Features = """{"version":"1","features":["kinds","metadata","votes","match"]}""";
    private static CancellationToken Ct => TestContext.Current.CancellationToken;

    private readonly string _dir = Directory.CreateTempSubdirectory("moansubs-").FullName;
    private readonly List<(string Call, string? Auth, string Body)> _sent = [];
    private readonly Dictionary<string, Func<string, (int, string)>> _answers = new() { ["GET /api/v1/version"] = _ => (200, Features) };

    public void Dispose() => Directory.Delete(_dir, recursive: true);

    private MoanSubsClient Client(string? token = "tok", Patience? patience = null) =>
        new(new HttpClient(new Fake(this)), "https://subs.example.test", token, patience);

    private sealed class Fake(PublishTests test) : HttpMessageHandler
    {
        protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage r, CancellationToken ct)
        {
            var body = r.Content == null ? "" : await r.Content.ReadAsStringAsync(ct);
            var call = $"{r.Method} {r.RequestUri!.AbsolutePath}";
            test._sent.Add((call, r.Headers.Authorization?.ToString(), body));
            if (test._answers.TryGetValue("down", out var down) && down(call).Item1 != 0)
                throw new HttpRequestException("connection refused");
            var (status, text) = test._answers.TryGetValue(call, out var answer) ? answer(body) : (404, "");
            var res = new HttpResponseMessage((HttpStatusCode)status) { Content = new StringContent(text, Encoding.UTF8, "application/json") };
            if (status == 429)
                res.Headers.RetryAfter = new(TimeSpan.Zero);
            return res;
        }
    }

    private VideoInfo Video(int id, params string[] sidecars)
    {
        foreach (var s in sidecars)
            File.WriteAllText(Path.Combine(_dir, $"v{id}.{s}"), Srt);
        return new() { Id = id, Path = Path.Combine(_dir, $"v{id}.mp4"), Oshash = $"{id:x5}00000000001", DurationSeconds = 600, Title = $"Example {id}" };
    }

    private JsonElement Sent(string call) => JsonDocument.Parse(_sent.Single(s => s.Call == call).Body).RootElement;

    private const string Upload = "POST /api/v1/subtitles";

    [Fact]
    public async Task Push_sends_every_file_with_its_kind()
    {
        _answers[Upload] = b => (200, b.Contains("sdh") ? """{"track_id":2,"duplicate":true}""" : """{"track_id":1,"duplicate":false}""");
        var video = Video(1, "en.srt", "en.sdh.srt") with
        {
            Phash = "123", Studio = " ", Performers = ["Example Person"], Title = new string('x', 400),
            StashIds = [new() { Endpoint = "https://box.example.test/graphql", Id = SceneId }],
        };
        var r = await new Publisher(Client()).PushAsync(video, null, null, null, Ct);
        Assert.Equal((1, 1, 0, 0), (r.Uploaded, r.Duplicates, r.Skipped, r.Errors));
        var uploads = _sent.Where(s => s.Call == Upload).ToList();
        Assert.All(uploads, u => Assert.Equal("Bearer tok", u.Auth));
        var body = JsonDocument.Parse(uploads[1].Body).RootElement;
        Assert.Equal(("en", "default", "0000000000000123", "v1", 300, Srt), (body.GetProperty("lang").GetString(), body.GetProperty("kind").GetString(),
            body.GetProperty("phash").GetString(), body.GetProperty("stem").GetString(), body.GetProperty("title").GetString()!.Length, body.GetProperty("body").GetString()));
        Assert.False(body.TryGetProperty("studio", out _));
        Assert.Equal(SceneId, body.GetProperty("stash_ids")[0].GetProperty("stash_id").GetString());
        Assert.All(_sent.Where(s => s.Call.StartsWith("GET")), s => Assert.Null(s.Auth));
    }

    [Fact]
    public async Task Push_can_send_one_file_as_another_kind()
    {
        _answers[Upload] = _ => (200, "{}");
        await new Publisher(Client()).PushAsync(Video(1, "en.srt", "de.srt"), "v1.de.srt", "other", " signs ", Ct);
        var body = Sent(Upload);
        Assert.Equal(("de", "other", "signs"), (body.GetProperty("lang").GetString(), body.GetProperty("kind").GetString(), body.GetProperty("kind_label").GetString()));
    }

    [Fact]
    public async Task Push_leaves_the_kind_out_for_an_old_server()
    {
        _answers["GET /api/v1/version"] = _ => (404, "");
        _answers[Upload] = _ => (200, "{}");
        await new Publisher(Client()).PushAsync(Video(1, "en.sdh.srt"), null, null, null, Ct);
        Assert.False(Sent(Upload).TryGetProperty("kind", out _));
    }

    [Theory]
    [InlineData("loud", null)]
    [InlineData("other", " ")]
    [InlineData("sdh", "x")]
    public async Task Push_refuses_a_wrong_kind(string kind, string? label)
    {
        await Assert.ThrowsAsync<MoanSubsException>(() => new Publisher(Client()).PushAsync(Video(1, "en.srt"), null, kind, label, Ct));
        Assert.Empty(_sent);
    }

    [Fact]
    public async Task Push_skips_what_is_not_utf8_or_too_big()
    {
        var video = Video(1, "en.srt", "pl.srt");
        File.WriteAllBytes(Path.Combine(_dir, "v1.pl.srt"), [.. "za"u8, 0xbf, 0xf3, 0xb3, 0xe6]);
        File.WriteAllBytes(Path.Combine(_dir, "v1.en.srt"), new byte[Sidecar.MaxBytes + 1]);
        var r = await new Publisher(Client()).PushAsync(video, null, null, null, Ct);
        Assert.Equal((0, 2, 2), (r.Uploaded, r.Skipped, r.Notes.Count));
        Assert.Empty(_sent);
    }

    [Fact]
    public async Task Nothing_goes_out_without_a_token()
    {
        var publisher = new Publisher(Client(null));
        Assert.False((await publisher.StatusAsync(Video(1, "en.srt"), false, Ct)).HasToken);
        Assert.Empty(_sent);
        await Assert.ThrowsAsync<MoanSubsException>(() => Client(null).VoteAsync(5, new(1, null, null), Ct));
        await Assert.ThrowsAsync<MoanSubsException>(() => Job(new(), [Video(1)], null).PushAsync(false, Ct));
        Assert.Empty(_sent);
    }

    [Fact]
    public async Task Status_says_what_can_be_shared()
    {
        var s = await new Publisher(Client()).StatusAsync(Video(1, "en.srt"), false, Ct);
        Assert.Equal((true, true, "v1.en.srt"), (s.HasToken, s.Details, s.Files.Single().Name));
        _answers["GET /api/v1/version"] = _ => (500, "");
        Assert.False((await new Publisher(Client()).StatusAsync(Video(1), false, Ct)).Details);
        Assert.Empty((await new Publisher(Client()).StatusAsync(Video(1), true, Ct)).Files);
    }

    [Fact]
    public async Task Vote_and_take_it_back()
    {
        _answers["PUT /api/v1/subtitles/5/vote"] = _ => (200, """{"up":1,"down":2,"mine":{"value":-1}}""");
        _answers["DELETE /api/v1/subtitles/5/vote"] = _ => (204, "");
        _answers["GET /api/v1/subtitles/5/votes"] = _ => (200, """{"up":1,"down":1}""");
        Assert.Equal(new VoteCounts(1, 2), await Client().VoteAsync(5, new(-1, "spam", null), Ct));
        Assert.Equal("""{"value":-1,"reason":"spam"}""", _sent.Single().Body);
        Assert.Equal(new VoteCounts(1, 1), await Client().VoteAsync(5, new(0, null, null), Ct));
    }

    [Fact]
    public async Task Details_say_what_the_video_is_and_not_what_the_file_is_called()
    {
        _answers["POST /api/v1/metadata"] = _ => (200, """{"results":[{"known":true,"recorded":true}]}""");
        Assert.Equal(1, (await new Publisher(Client()).SendDetailsAsync(Video(1), Ct)).Recorded);
        Assert.DoesNotContain("v1", _sent.Single(s => s.Call.EndsWith("metadata")).Body);
        _sent.Clear();
        Assert.Equal(1, (await new Publisher(Client()).SendDetailsAsync(Video(2) with { Title = null }, Ct)).Skipped);
        Assert.DoesNotContain(_sent, s => s.Call.EndsWith("metadata"));
    }

    private Bulk Job(Settings settings, VideoInfo[] videos, string? token = "tok") =>
        new(Client(token, Quick), settings, NullLogger.Instance, Pages(videos), videos.Length, (_, _) => { });

    private static async IAsyncEnumerable<Page> Pages(VideoInfo[] videos)
    {
        foreach (var part in videos.Chunk(100))
        {
            await Task.Yield();
            yield return new(part.Length, [.. part]);
        }
    }

    private const string Lookup = "POST /api/v1/lookup/batch";

    /// <summary>For each video asked about, the release with the same oshash.</summary>
    private void Offer(Func<int, string> tracks) => _answers[Lookup] = b =>
    {
        var ask = JsonDocument.Parse(b).RootElement;
        Assert.True(ask.GetProperty("oshash_prefixes").GetArrayLength() <= 100);
        return (200, "{\"results\":{" + string.Join(",", ask.GetProperty("oshash_prefixes").EnumerateArray().Select(p => p.GetString()!)
            .Select(p => $$"""
                "oshash:{{p}}":[{"id":{{Convert.ToInt32(p, 16)}},"oshash":"{{p}}00000000001","duration_ms":600000,"tracks":[{{tracks(Convert.ToInt32(p, 16))}}]}]
                """)) + "}}");
    };

    private static string Track(int id, string lang, bool ai = false) => $$"""{"id":{{id}},"lang":"{{lang}}","generated":{{(ai ? "true" : "false")}}}""";

    [Fact]
    public async Task Bulk_download_writes_the_wanted_languages_and_rescans_once()
    {
        Offer(_ => string.Join(",", Track(1, "de"), Track(2, "pt-PT"), Track(3, "pt-BR"), Track(4, "en")));
        foreach (var (id, lang) in new[] { (2, "pt-PT"), (4, "en") })
            _answers[$"GET /api/v1/subtitles/{id}"] = _ => (200, JsonSerializer.Serialize(new { id, lang, body = Srt }));
        List<string>? scanned = null;
        var text = await Job(new() { Languages = ["en", "pt"] }, [Video(1, "en.srt"), Video(2)]).DownloadAsync(false, p => scanned = p, Ct);
        Assert.Equal("Downloaded 1 en, 2 pt. 2 videos: 0 without a match, 1 already there, 0 only machine-generated, 0 failed.", text);
        Assert.Equal(["v1.en.srt", "v1.pt.srt", "v2.en.srt", "v2.pt.srt"], Directory.GetFiles(_dir).Select(Path.GetFileName).Order(StringComparer.Ordinal));
        Assert.Equal(["v1.mp4", "v2.mp4"], scanned!.Select(Path.GetFileName));
    }

    [Fact]
    public async Task Bulk_dry_run_writes_nothing()
    {
        Offer(_ => Track(1, "en"));
        var text = await Job(new() { AllLanguages = true }, [Video(1)]).DownloadAsync(true, _ => Assert.Fail("rescan"), Ct);
        Assert.StartsWith("Would download 1 en.", text);
        Assert.Empty(Directory.GetFiles(_dir));
    }

    [Fact]
    public async Task Bulk_download_counts_what_is_only_machine_made()
    {
        Offer(id => Track(id, id == 3 ? "de" : "en", ai: true));
        var text = await Job(new() { Languages = ["en"], SkipGenerated = true }, [Video(1), Video(3)]).DownloadAsync(false, _ => { }, Ct);
        Assert.Contains("1 without a match, 0 already there, 1 only machine-generated", text);
    }

    [Theory]
    [InlineData(601000, 1)]
    [InlineData(601001, 0)]
    public async Task Bulk_download_wants_the_length_to_agree_with_an_id_and_never_uses_names(int length, int written)
    {
        _answers[Lookup] = b => (200, b.Contains("stash_ids")
            ? "{\"results\":{\"stash:" + Hashes.EndpointHash("https://box.example.test/graphql") + ":" + SceneId
                + "\":[{\"id\":9,\"oshash\":\"ffffffffffffffff\",\"duration_ms\":" + length + ",\"tracks\":[" + Track(1, "en") + "]}]}}"
            : """{"results":{}}""");
        var video = Video(1) with { StashIds = [new() { Endpoint = "https://box.example.test/graphql", Id = SceneId }] };
        Assert.Contains(written == 1 ? "1 en" : "1 without a match", await Job(new() { Languages = ["en"] }, [video]).DownloadAsync(true, _ => { }, Ct));
        Assert.DoesNotContain(_sent, s => s.Call.EndsWith("match"));
    }

    [Fact]
    public async Task Bulk_download_needs_languages() =>
        await Assert.ThrowsAsync<MoanSubsException>(() => Job(new(), [Video(1)]).DownloadAsync(false, _ => { }, Ct));

    private static readonly Patience Quick = new()
    {
        FirstDelay = TimeSpan.FromMilliseconds(1), Limit = TimeSpan.FromSeconds(5), Outage = TimeSpan.FromMilliseconds(20),
    };

    [Theory]
    [InlineData(429, 12)]
    [InlineData(503, 3)]
    public async Task Bulk_jobs_wait_instead_of_losing_a_file(int status, int refusals)
    {
        var left = refusals;
        _answers[Upload] = _ => left-- > 0 ? (status, "{}") : (200, "{}");
        Assert.StartsWith("Sent 1. 1 videos: 0 already there, 0 skipped, 0 failed", await Job(new(), [Video(1, "en.srt")]).PushAsync(false, Ct));
        Assert.Equal(refusals + 1, _sent.Count(s => s.Call == Upload));
    }

    [Fact]
    public async Task Bulk_jobs_stop_when_the_server_stays_away()
    {
        _answers["down"] = call => (call == Upload ? 1 : 0, "");
        var e = await Assert.ThrowsAsync<MoanSubsException>(() => Job(new(), [Video(1, "en.srt"), Video(2, "en.srt")]).PushAsync(false, Ct));
        Assert.StartsWith("Stopped after 0 of 2 videos.", e.Message);
        Assert.InRange(_sent.Count(s => s.Call == Upload), 2, 6);
    }

    [Fact]
    public async Task Bulk_jobs_do_not_wait_for_a_wrong_address()
    {
        _answers["down"] = _ => (1, "");
        await Assert.ThrowsAsync<MoanSubsException>(() => Job(new(), [Video(1, "en.srt")]).PushAsync(false, Ct));
        Assert.Single(_sent);
    }

    [Fact]
    public async Task Request_sends_the_title_only_when_told()
    {
        _answers["POST /api/v1/requests"] = _ => (200, """{"id":1,"lang":"de","people":3,"available":true,"release_id":7}""");
        var publisher = new Publisher(Client());
        Assert.Equal(new("de", 3, true, "https://subs.example.test/release/7"), await publisher.RequestAsync(Video(1), " de ", false, Ct));
        var body = Sent("POST /api/v1/requests");
        Assert.Equal("de", body.GetProperty("lang").GetString());
        Assert.False(body.TryGetProperty("title", out _));

        _sent.Clear();
        await publisher.RequestAsync(Video(1), "de", true, Ct);
        Assert.Equal("Example 1", Sent("POST /api/v1/requests").GetProperty("title").GetString());
        await Assert.ThrowsAsync<MoanSubsException>(() => publisher.RequestAsync(Video(1), " ", true, Ct));
        await Assert.ThrowsAsync<MoanSubsException>(() => new Publisher(Client(null)).RequestAsync(Video(1), "de", false, Ct));
    }

    [Fact]
    public async Task Fit_and_take_it_back()
    {
        const string path = "/api/v1/subtitles/5/fit";
        _answers["PUT " + path] = _ => (200, """{"fits":1,"misfits":2}""");
        _answers["DELETE " + path] = _ => (204, "");
        Assert.Equal(new(1, 2), await Client().FitAsync(5, 7, -1, Ct));
        var body = Sent("PUT " + path);
        Assert.Equal((7, false), (body.GetProperty("release_id").GetInt32(), body.GetProperty("fits").GetBoolean()));
        await Client().FitAsync(5, 7, 0, Ct);
        Assert.Equal("Bearer tok", _sent.Single(s => s.Call == "DELETE " + path).Auth);
        await Assert.ThrowsAsync<MoanSubsException>(() => Client().FitAsync(5, 0, 1, Ct));
    }

    [Fact]
    public async Task Preview_needs_no_account()
    {
        _answers["GET /api/v1/subtitles/5/preview"] = _ =>
            (200, """{"cues":2,"first_ms":1000,"last_ms":9000,"sections":[[{"start_ms":1000,"end_ms":2000,"text":"Hi"}]]}""");
        var p = await Client(null).PreviewAsync(5, 7, Ct);
        Assert.Equal((2, 9000, "Hi"), (p.Cues, p.LastMs, p.Sections![0][0].Text));
        Assert.Null(_sent.Single().Auth);
    }

    [Fact]
    public async Task Bulk_push_stops_at_a_refused_token()
    {
        _answers[Upload] = _ => (401, """{"error":"bad token"}""");
        await Assert.ThrowsAsync<MoanSubsException>(() => Job(new(), [Video(1, "en.srt"), Video(2, "en.srt")]).PushAsync(false, Ct));
        Assert.Single(_sent, s => s.Call == Upload);
    }

    [Fact]
    public async Task Bulk_details_go_in_groups()
    {
        _answers["POST /api/v1/metadata"] = b => (200, "{\"results\":[" + string.Join(",",
            JsonDocument.Parse(b).RootElement.GetProperty("entries").EnumerateArray().Select(_ => """{"known":false}""")) + "]}");
        var text = await Job(new(), Enumerable.Range(1, 60).Select(i => Video(i)).ToArray()).SendDetailsAsync(false, Ct);
        Assert.StartsWith("Sent details of 60 videos of 60: 0 recorded, 60 unknown", text);
        Assert.Equal(3, _sent.Count(s => s.Call.EndsWith("metadata")));
    }

    [Fact]
    public async Task Badges_take_few_requests_for_many_videos()
    {
        Offer(id => Track(id, "en"));
        var videos = Enumerable.Range(1, 90).Select(i => Video(i) with { Phash = $"{i * 7919:x16}" }).ToList();
        var found = await new SubtitleService(Client(), new(), NullLogger.Instance).BadgesAsync([.. videos, Video(500) with { Oshash = null }], Ct);
        Assert.Equal(90, found.Count);
        Assert.Equal(new BadgeStatus(1, "exact"), found[90]);
        Assert.InRange(_sent.Count, 2, 6);
    }
}
