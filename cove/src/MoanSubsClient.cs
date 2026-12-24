using System.Net;
using System.Net.Http.Json;
using System.Text.Json;

namespace MoanSubs.Cove;

/// <summary>Something went wrong that the message explains to the user.</summary>
internal sealed class MoanSubsException(string message, HttpStatusCode? status = null) : Exception(message)
{
    public HttpStatusCode? Status { get; } = status;
}

internal sealed class MoanSubsClient(HttpClient http, string baseUrl)
{
    public const int MaxResponseBytes = 4 * 1024 * 1024;

    private readonly string _base =
        Uri.TryCreate(baseUrl, UriKind.Absolute, out var u) && (u.Scheme == Uri.UriSchemeHttp || u.Scheme == Uri.UriSchemeHttps)
            ? baseUrl.TrimEnd('/')
            : throw new MoanSubsException($"\"{baseUrl}\" is not a server URL. It has to start with https:// or http://.");

    /// <summary>
    /// The default lookup: sends the start of the oshash and the blocks of the phash, never a whole
    /// hash, and returns every release that shares one.
    /// </summary>
    public async Task<List<Release>> LookupBucketsAsync(string oshash, ulong? phash, CancellationToken ct)
    {
        var res = await PostAsync<BatchResponse>("/api/v1/lookup/batch", new BatchRequest
        {
            OshashPrefixes = [oshash[..5]],
            PhashBlocks = phash is { } p ? Hashes.PhashBlocks(p).Select((v, i) => new PhashBlock(i, v)).ToList() : null,
        }, ct);
        return (res.Results ?? []).Values.SelectMany(r => r ?? []).DistinctBy(r => r.Id).OrderBy(r => r.Id).ToList();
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

    public Task<ServerVersion> VersionAsync(CancellationToken ct) =>
        SendAsync<ServerVersion>(new(HttpMethod.Get, _base + "/api/v1/version"), ct);

    /// <summary>A track, shifted by the server to fit <paramref name="forRelease"/> when that is not 0.</summary>
    public Task<Track> GetTrackAsync(long id, long forRelease, CancellationToken ct) =>
        SendAsync<Track>(new(HttpMethod.Get,
            $"{_base}/api/v1/subtitles/{id}" + (forRelease > 0 ? $"?for_release={forRelease}" : "")), ct);

    private Task<T> PostAsync<T>(string path, object body, CancellationToken ct) =>
        SendAsync<T>(new(HttpMethod.Post, _base + path)
        {
            Content = JsonContent.Create(body, body.GetType(), options: Json.Options),
        }, ct);

    private async Task<T> SendAsync<T>(HttpRequestMessage request, CancellationToken ct)
    {
        using var _ = request;
        try
        {
            using var response = await http.SendAsync(request, ct);
            if (!response.IsSuccessStatusCode)
                throw new MoanSubsException(await DescribeAsync(response, ct), response.StatusCode);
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
