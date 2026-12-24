using System.Net;
using System.Net.Http.Json;
using System.Text.Json;

namespace MoanSubs.Cove;

/// <summary>Something went wrong that the message explains to the user.</summary>
internal sealed class MoanSubsException(string message, HttpStatusCode? status = null) : Exception(message)
{
    public HttpStatusCode? Status { get; } = status;
    public TimeSpan? RetryAfter { get; init; }
    /// <summary>The server could not be reached at all.</summary>
    public bool Unreachable { get; init; }
    /// <summary>The server did not take a request however long the job waited.</summary>
    public bool Busy { get; init; }

    /// <summary>Whether every other video would meet the same.</summary>
    public bool StopsJob => Busy || Status == HttpStatusCode.Unauthorized;
}

/// <summary>How long one request may wait before the server counts as gone. The defaults are for a job.</summary>
internal sealed record Patience
{
    /// <summary>For somebody who looks at a spinner.</summary>
    public static readonly Patience Tab = new() { Limit = TimeSpan.FromSeconds(10), IsJob = false };

    public bool IsJob { get; init; } = true;
    /// <summary>For the rate limit, which on a default server lets an upload through every two minutes.</summary>
    public TimeSpan Limit { get; init; } = TimeSpan.FromHours(2);
    /// <summary>For an outage, such as a restart.</summary>
    public TimeSpan Outage { get; init; } = TimeSpan.FromMinutes(10);
    public TimeSpan FirstDelay { get; init; } = TimeSpan.FromSeconds(2);
    public Action<string>? OnWait { get; init; }
}

internal sealed class MoanSubsClient(HttpClient http, string baseUrl, string? token = null, Patience? patience = null)
{
    public const int MaxDetails = 25;
    private const int MaxStashIds = 5;
    private const int MaxBatchKeys = 100;
    private static readonly TimeSpan MaxDelay = TimeSpan.FromMinutes(5);

    public const int MaxResponseBytes = 4 * 1024 * 1024;

    private readonly Patience _patience = patience ?? Patience.Tab;
    private bool _reached;
    private readonly string _base =
        Uri.TryCreate(baseUrl, UriKind.Absolute, out var u) && (u.Scheme == Uri.UriSchemeHttp || u.Scheme == Uri.UriSchemeHttps)
            ? baseUrl.TrimEnd('/')
            : throw new MoanSubsException($"\"{baseUrl}\" is not a server URL. It has to start with https:// or http://.");

    public bool HasToken => !string.IsNullOrEmpty(token);

    /// <summary>
    /// The default lookup: sends the start of each oshash and the blocks of each phash, never a
    /// whole hash. The answer has, for each video, every release that shares one.
    /// </summary>
    public async Task<List<List<Release>>> LookupBucketsAsync(
        IReadOnlyList<(string Oshash, ulong? Phash)> videos, CancellationToken ct)
    {
        static IEnumerable<(string Key, string? Prefix, PhashBlock? Block)> Keys((string Oshash, ulong? Phash) v)
        {
            yield return ($"oshash:{v.Oshash[..5]}", v.Oshash[..5], null);
            if (v.Phash is not { } p)
                yield break;
            foreach (var (val, i) in Hashes.PhashBlocks(p).Select((val, i) => (val, i)))
                yield return ($"phash:{i}:{val}", null, new(i, val));
        }

        var found = new Dictionary<string, List<Release>?>();
        foreach (var part in videos.SelectMany(Keys).DistinctBy(k => k.Key).Chunk(MaxBatchKeys))
        {
            var res = await PostAsync<BatchResponse>("/api/v1/lookup/batch", new BatchRequest
            {
                OshashPrefixes = part.Select(k => k.Prefix).OfType<string>().ToList(),
                PhashBlocks = part.Select(k => k.Block).OfType<PhashBlock>().ToList(),
            }, ct);
            foreach (var (key, releases) in res.Results ?? [])
                found[key] = releases;
        }
        return videos.Select(v => Keys(v).SelectMany(k => found.GetValueOrDefault(k.Key) ?? [])
            .DistinctBy(r => r.Id).OrderBy(r => r.Id).ToList()).ToList();
    }

    public async Task<List<Release>> LookupExactAsync(string oshash, ulong? phash, CancellationToken ct) =>
        (await PostAsync<ExactResponse>("/api/v1/lookup/exact",
            new ExactRequest(oshash, phash is { } p ? Hashes.FormatPhash(p) : null, 8), ct)).Releases ?? [];

    /// <summary>Releases by stash-box id, in the order of <paramref name="ids"/>.</summary>
    public async Task<List<(StashId Id, Release Release)>> LookupStashIdsAsync(IReadOnlyList<StashId> ids, CancellationToken ct)
    {
        if (ids.Count == 0)
            return [];
        var queries = ids.Select(i => new StashIdQuery(Hashes.EndpointHash(i.Endpoint), i.Id)).ToList();
        var res = await PostAsync<BatchResponse>("/api/v1/lookup/batch", new BatchRequest { StashIds = queries }, ct);
        return ids.Zip(queries)
            .SelectMany(q => (res.Results?.GetValueOrDefault($"stash:{q.Second.Ehash}:{q.Second.StashId}") ?? [])
                .Select(r => (q.First, r)))
            .DistinctBy(x => x.r.Id)
            .ToList();
    }

    public async Task<List<MatchCandidate>> MatchAsync(MatchRequest request, CancellationToken ct) =>
        (await PostAsync<MatchResponse>("/api/v1/match", request, ct)).Candidates ?? [];

    private ServerVersion? _version;

    public async Task<ServerVersion> VersionAsync(CancellationToken ct)
    {
        try
        {
            return _version ??= await SendAsync<ServerVersion>(HttpMethod.Get, "/api/v1/version", null, false, ct);
        }
        catch (MoanSubsException e) when (e.Status == HttpStatusCode.NotFound)
        {
            return _version = new(); // older than the endpoint
        }
    }

    public async Task<bool> HasAsync(string feature, CancellationToken ct) =>
        (await VersionAsync(ct)).Features?.Contains(feature) == true;

    /// <summary>The ids that are valid and that this server takes, in its own spelling.</summary>
    public async Task<List<StashId>> AcceptedAsync(IReadOnlyList<StashId> ids, CancellationToken ct)
    {
        if (ids.Count == 0)
            return [];
        var accepted = (await VersionAsync(ct)).StashEndpoints ?? [];
        return ids
            .Select(i => (Endpoint: Hashes.NormalizeEndpoint(i.Endpoint), Id: Hashes.ParseStashId(i.Id)))
            .Where(i => i.Endpoint != null && i.Id != null)
            .Where(i => accepted.Count == 0 || accepted.Contains("*") || accepted.Contains(i.Endpoint!))
            .Select(i => new StashId { Endpoint = i.Endpoint!, Id = i.Id! })
            .Distinct()
            .Take(MaxStashIds)
            .ToList();
    }

    public Task<UploadResult> UploadAsync(UploadRequest request, CancellationToken ct) =>
        SendAsync<UploadResult>(HttpMethod.Post, "/api/v1/subtitles", request, true, ct);

    public async Task<List<DetailsResult>> SendDetailsAsync(List<DetailsEntry> entries, CancellationToken ct) =>
        (await SendAsync<DetailsResponse>(HttpMethod.Post, "/api/v1/metadata", new DetailsRequest(entries), true, ct)).Results ?? [];

    /// <summary>Votes 1 or -1, or takes the vote back with 0.</summary>
    public async Task<VoteCounts> VoteAsync(long track, VoteRequest vote, CancellationToken ct)
    {
        var path = $"/api/v1/subtitles/{track}/vote";
        if (vote.Value != 0)
            return await SendAsync<VoteCounts>(HttpMethod.Put, path, vote, true, ct);
        await SendAsync<object>(HttpMethod.Delete, path, null, true, ct, emptyAnswer: true);
        return await SendAsync<VoteCounts>(HttpMethod.Get, path + "s", null, false, ct);
    }

    /// <summary>A track, shifted by the server to fit <paramref name="forRelease"/> when that is not 0.</summary>
    public Task<Track> GetTrackAsync(long id, long forRelease, CancellationToken ct) =>
        SendAsync<Track>(HttpMethod.Get,
            $"/api/v1/subtitles/{id}" + (forRelease > 0 ? $"?for_release={forRelease}" : ""), null, false, ct);

    /// <summary>A few lines of a track, timed as the download would be.</summary>
    public Task<Preview> PreviewAsync(long id, long forRelease, CancellationToken ct) =>
        SendAsync<Preview>(HttpMethod.Get,
            $"/api/v1/subtitles/{id}/preview" + (forRelease > 0 ? $"?for_release={forRelease}" : ""), null, false, ct);

    public async Task<RequestResult> RequestAsync(SubtitleRequest request, CancellationToken ct)
    {
        var r = await SendAsync<RequestAnswer>(HttpMethod.Post, "/api/v1/requests", request, true, ct);
        return new(r.Lang, r.People, r.Available, r is { Available: true, ReleaseId: > 0 } ? $"{_base}/release/{r.ReleaseId}" : null);
    }

    /// <summary>Says whether a track lined up with a release: 1, -1, or 0 to take the report back.</summary>
    public async Task<FitCounts> FitAsync(long track, long release, int value, CancellationToken ct)
    {
        if (release <= 0 || value is < -1 or > 1)
            throw new MoanSubsException("A fit report needs a release and a value of 1, -1 or 0.");
        var path = $"/api/v1/subtitles/{track}/fit";
        if (value != 0)
            return await SendAsync<FitCounts>(HttpMethod.Put, path, new FitRequest(release, value == 1), true, ct);
        await SendAsync<object>(HttpMethod.Delete, $"{path}?release_id={release}", null, true, ct, emptyAnswer: true);
        return new(0, 0);
    }

    private Task<T> PostAsync<T>(string path, object body, CancellationToken ct) =>
        SendAsync<T>(HttpMethod.Post, path, body, false, ct);

    private async Task<T> SendAsync<T>(
        HttpMethod method, string path, object? body, bool authorized, CancellationToken ct, bool emptyAnswer = false)
    {
        if (authorized && !HasToken)
            throw new MoanSubsException("This needs a MoanSubs account. Set its upload token in Settings → Extensions first.");
        var waited = TimeSpan.Zero;
        var delay = _patience.FirstDelay;
        while (true)
        {
            using var request = new HttpRequestMessage(method, _base + path);
            if (body != null)
                request.Content = JsonContent.Create(body, body.GetType(), options: Json.Options);
            if (authorized)
                request.Headers.Authorization = new("Bearer", token);
            try
            {
                var answer = await SendOnceAsync<T>(request, emptyAnswer, ct);
                _reached = true;
                return answer;
            }
            catch (MoanSubsException e) when (WaitFor(e) is { } limit)
            {
                var wait = e.RetryAfter ?? delay;
                if (waited + wait > limit)
                {
                    if (!_patience.IsJob)
                        throw;
                    throw new MoanSubsException($"{e.Message} It did not take a request for {waited:hh\\:mm\\:ss}.", e.Status) { Busy = true };
                }
                _patience.OnWait?.Invoke($"waiting {wait.TotalSeconds:0} s for the MoanSubs server");
                await Task.Delay(wait, ct);
                waited += wait;
                delay = delay * 2 < MaxDelay ? delay * 2 : MaxDelay;
            }
        }
    }

    /// <summary>How long to keep trying after this failure, or null when trying again cannot help.</summary>
    private TimeSpan? WaitFor(MoanSubsException e)
    {
        _reached |= e.Status != null;
        if (e.Status == HttpStatusCode.TooManyRequests)
            return _patience.Limit;
        if (!_patience.IsJob)
            return null;
        if (e.Status is HttpStatusCode.BadGateway or HttpStatusCode.ServiceUnavailable or HttpStatusCode.GatewayTimeout)
            return _patience.Outage;
        // One that never answered is more likely a wrong address than an outage.
        return e.Unreachable ? _reached ? _patience.Outage : TimeSpan.Zero : null;
    }

    private async Task<T> SendOnceAsync<T>(HttpRequestMessage request, bool emptyAnswer, CancellationToken ct)
    {
        try
        {
            using var response = await http.SendAsync(request, ct);
            if (!response.IsSuccessStatusCode)
                throw new MoanSubsException(await DescribeAsync(response, ct), response.StatusCode)
                {
                    RetryAfter = response.Headers.RetryAfter?.Delta,
                };
            if (emptyAnswer)
                return default!;
            return await response.Content.ReadFromJsonAsync<T>(Json.Options, ct)
                ?? throw new JsonException("empty answer");
        }
        catch (JsonException)
        {
            throw new MoanSubsException($"{_base} did not answer like a MoanSubs server. Check the server URL in the settings.");
        }
        catch (Exception e) when (e is HttpRequestException or InvalidOperationException)
        {
            throw new MoanSubsException($"Could not reach {_base}: {e.Message}") { Unreachable = e is HttpRequestException };
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            throw new MoanSubsException($"{_base} took too long to answer.") { Unreachable = true };
        }
    }

    private static async Task<string> DescribeAsync(HttpResponseMessage response, CancellationToken ct)
    {
        if (response.StatusCode == HttpStatusCode.TooManyRequests)
            return response.Headers.RetryAfter?.Delta is { } wait
                ? $"The MoanSubs server is limiting requests. Try again in {Math.Ceiling(wait.TotalSeconds)} s."
                : "The MoanSubs server is limiting requests. Try again in a moment.";
        var text = await response.Content.ReadAsStringAsync(ct);
        try
        {
            using var doc = JsonDocument.Parse(text);
            if (doc.RootElement.ValueKind == JsonValueKind.Object
                && doc.RootElement.TryGetProperty("error", out var e) && e.ValueKind == JsonValueKind.String)
                return $"The MoanSubs server says: {e.GetString()}";
        }
        catch (JsonException)
        {
            // Not from the server itself; the status says enough.
        }
        return $"The MoanSubs server answered with HTTP {(int)response.StatusCode}.";
    }
}
