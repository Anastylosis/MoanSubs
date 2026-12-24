using System.Net;
using Microsoft.Extensions.Logging;

namespace MoanSubs.Cove;

/// <summary>What the lookup needs to know about a video, taken from its primary file.</summary>
internal sealed record VideoInfo
{
    public required string Path { get; init; }
    public string? Oshash { get; init; }
    public string? Phash { get; init; }
    public double DurationSeconds { get; init; }
    public string? Title { get; init; }
    public string? Date { get; init; }
    public string? Studio { get; init; }
    public List<string> Performers { get; init; } = [];
    public List<StashId> StashIds { get; init; } = [];

    public long DurationMs => (long)(DurationSeconds * 1000);
}

internal sealed class SubtitleService(MoanSubsClient client, Settings settings, ILogger logger)
{
    private const int MaxStashIds = 5;

    public async Task<SearchResult> SearchAsync(VideoInfo video, CancellationToken ct)
    {
        var oshash = Hashes.ParseOshash(video.Oshash)
            ?? throw new MoanSubsException("This video has no oshash yet. Rescan it in Cove first.");
        var phash = Hashes.ParsePhash(video.Phash);
        var version = await VersionAsync(ct);

        // An id names the scene itself, whatever the encode, so it goes before any fingerprint.
        var candidates = await ByStashIdAsync(video, oshash, version, ct);
        var releases = settings.ExactMode
            ? await client.LookupExactAsync(oshash, phash, ct)
            : await client.LookupBucketsAsync(oshash, phash, ct);
        var known = candidates.Select(c => c.Release.Id).ToHashSet();
        candidates.AddRange(Matcher.Rank(releases, oshash, phash, video.DurationMs, settings.ExactMode)
            .Where(c => !known.Contains(c.Release.Id)));

        if (candidates.Count == 0)
            candidates = await ByNameAsync(video, version, ct);

        var hidden = 0;
        if (settings.SkipGenerated)
            (candidates, hidden) = Matcher.DropGenerated(candidates);
        return new(candidates.Select(c => c with
        {
            Release = c.Release with { Tracks = Matcher.Sort(c.Release.Tracks ?? [], settings.Languages, settings.PreferredKind) },
        }).ToList(), hidden, phash != null);
    }

    public async Task<DownloadResult> DownloadAsync(
        VideoInfo video, long trackId, long forRelease, bool overwrite, Func<string, string> rescan, CancellationToken ct)
    {
        var track = await client.GetTrackAsync(trackId, forRelease, ct);
        var lang = Language.Base(track.Lang)
            ?? throw new MoanSubsException($"The track's language \"{track.Lang}\" cannot be written in a file name Cove understands.");
        var path = Sidecar.PathFor(video.Path, lang);
        await Sidecar.WriteAsync(path, track.Body, overwrite, ct);

        string? job = null;
        try
        {
            job = rescan(video.Path);
        }
        catch (Exception e)
        {
            // The subtitle is there; a scan by hand still attaches it.
            logger.LogError(e, "MoanSubs wrote {Path}, but the rescan did not start", path);
        }
        return new(path, lang, !string.Equals(lang, track.Lang, StringComparison.OrdinalIgnoreCase), track.OffsetMs, job);
    }

    private async Task<ServerVersion> VersionAsync(CancellationToken ct)
    {
        try
        {
            return await client.VersionAsync(ct);
        }
        catch (MoanSubsException e) when (e.Status == HttpStatusCode.NotFound)
        {
            return new(); // older than the endpoint
        }
    }

    private async Task<List<Candidate>> ByStashIdAsync(
        VideoInfo video, string oshash, ServerVersion version, CancellationToken ct)
    {
        var accepted = version.StashEndpoints ?? [];
        var ids = video.StashIds
            .Select(i => (Endpoint: Hashes.NormalizeEndpoint(i.Endpoint), Id: Hashes.ParseStashId(i.Id)))
            .Where(i => i.Endpoint != null && i.Id != null)
            .Where(i => accepted.Count == 0 || accepted.Contains("*") || accepted.Contains(i.Endpoint!))
            .Select(i => new StashId { Endpoint = i.Endpoint!, Id = i.Id! })
            .Distinct()
            .Take(MaxStashIds)
            .ToList();
        try
        {
            return (await client.LookupStashIdsAsync(ids, ct)).Select(x => new Candidate
            {
                Release = x.Release,
                Confidence = Confidence.Exact,
                DurationDeltaMs = video.DurationMs - x.Release.DurationMs,
                CrossRelease = x.Release.Oshash != oshash, // the same scene, not the same file
                Reasons = [$"same {new Uri(x.Id.Endpoint).Host} scene"],
            }).ToList();
        }
        catch (MoanSubsException e)
        {
            logger.LogWarning("MoanSubs lookup by stash-box id failed: {Message}", e.Message);
            return [];
        }
    }

    // Names are weak evidence, so only when nothing else matched, and never more than an offer.
    private async Task<List<Candidate>> ByNameAsync(VideoInfo video, ServerVersion version, CancellationToken ct)
    {
        if (video.DurationMs <= 0 || version.Features?.Contains("match") != true)
            return [];
        try
        {
            return (await client.MatchAsync(new()
            {
                Stem = Path.GetFileNameWithoutExtension(video.Path),
                Title = video.Title,
                Date = video.Date,
                Studio = video.Studio,
                Performers = video.Performers,
                DurationMs = video.DurationMs,
            }, ct)).Select(m => new Candidate
            {
                Release = m.Release,
                Confidence = Confidence.Name,
                DurationDeltaMs = -m.DeltaMs,
                Reasons = m.Reasons,
                Date = m.Date,
            }).ToList();
        }
        catch (MoanSubsException e)
        {
            logger.LogWarning("MoanSubs lookup by name failed: {Message}", e.Message);
            return [];
        }
    }
}
