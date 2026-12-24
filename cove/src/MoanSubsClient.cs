using System.Net;
using System.Net.Http.Json;
using System.Text.Json;

namespace MoanSubs.Cove;

/// <summary>Something went wrong that the message explains to the user.</summary>
internal sealed class MoanSubsException(string message, HttpStatusCode? status = null) : Exception(message)
{
    public HttpStatusCode? Status { get; } = status;
    public TimeSpan? RetryAfter { get; init; }
}

/// <param name="patient">Wait and go on when the server limits requests, as the bulk jobs do.</param>
internal sealed class MoanSubsClient(HttpClient http, string baseUrl, string? token = null, bool patient = false)
{
    public const int MaxDetails = 25;
    private const int MaxStashIds = 5;
    private const int MaxBatchKeys = 100;
    private const int MaxRetries = 5;

    public const int MaxResponseBytes = 4 * 1024 * 1024;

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

    private Task<T> PostAsync<T>(string path, object body, CancellationToken ct) =>
        SendAsync<T>(HttpMethod.Post, path, body, false, ct);

    private async Task<T> SendAsync<T>(
        HttpMethod method, string path, object? body, bool authorized, CancellationToken ct, bool emptyAnswer = false)
    {
        if (authorized && !HasToken)
            throw new MoanSubsException("This needs a MoanSubs account. Set its upload token in Settings → Extensions first.");
        for (var attempt = 0; ; attempt++)
        {
            using var request = new HttpRequestMessage(method, _base + path);
            if (body != null)
                request.Content = JsonContent.Create(body, body.GetType(), options: Json.Options);
            if (authorized)
                request.Headers.Authorization = new("Bearer", token);
            try
            {
                return await SendOnceAsync<T>(request, emptyAnswer, ct);
            }
            catch (MoanSubsException e) when (patient && attempt < MaxRetries && e.Status == HttpStatusCode.TooManyRequests)
            {
                await Task.Delay(e.RetryAfter ?? TimeSpan.FromSeconds(1 << attempt), ct);
            }
        }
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
            throw new MoanSubsException($"Could not reach {_base}: {e.Message}");
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            throw new MoanSubsException($"{_base} took too long to answer.");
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
