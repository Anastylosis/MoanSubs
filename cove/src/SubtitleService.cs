using Microsoft.Extensions.Logging;

namespace MoanSubs.Cove;

/// <summary>What the lookup needs to know about a video, taken from its primary file.</summary>
internal sealed record VideoInfo
{
    public int Id { get; init; }
    public required string Path { get; init; }
    public string? Oshash { get; init; }
    public string? Phash { get; init; }
    public string? Md5 { get; init; }
    public double DurationSeconds { get; init; }
    public string? Title { get; init; }
    public string? Date { get; init; }
    public string? Studio { get; init; }
    public List<string> Performers { get; init; } = [];
    public List<StashId> StashIds { get; init; } = [];

    public long DurationMs => (long)(DurationSeconds * 1000);
    public string Stem => System.IO.Path.GetFileNameWithoutExtension(Path);
}

internal sealed class SubtitleService(MoanSubsClient client, Settings settings, ILogger logger)
{
    public async Task<SearchResult> SearchAsync(VideoInfo video, CancellationToken ct)
    {
        var oshash = Hashes.ParseOshash(video.Oshash)
            ?? throw new MoanSubsException("This video has no oshash yet. Rescan it in Cove first.");
        var phash = Hashes.ParsePhash(video.Phash);

        // An id names the scene itself, whatever the encode, so it goes before any fingerprint.
        var candidates = await ByStashIdAsync(video, oshash, ct);
        var releases = settings.ExactMode
            ? await client.LookupExactAsync(oshash, phash, ct)
            : (await client.LookupBucketsAsync([(oshash, phash)], ct))[0];
        var known = candidates.Select(c => c.Release.Id).ToHashSet();
        candidates.AddRange(Matcher.Rank(releases, oshash, phash, video.DurationMs, settings.ExactMode)
            .Where(c => !known.Contains(c.Release.Id)));

        if (candidates.Count == 0)
            candidates = await ByNameAsync(video, ct);

        var hidden = 0;
        if (settings.SkipGenerated)
            (candidates, hidden) = Matcher.DropGenerated(candidates);
        return new(candidates.Select(c => c with
        {
            Release = c.Release with { Tracks = Matcher.Sort(c.Release.Tracks ?? [], settings.Languages, settings.PreferredKind) },
        }).ToList(), hidden, phash != null, (await client.VersionAsync(ct)).Features ?? [], settings.Languages);
    }

    public async Task<DownloadResult> DownloadAsync(
        VideoInfo video, long trackId, long forRelease, bool overwrite, Func<string, string> rescan, CancellationToken ct)
    {
        var (path, lang, track) = await WriteAsync(video, trackId, forRelease, overwrite, ct);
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

    public async Task<(string Path, string Lang, Track Track)> WriteAsync(
        VideoInfo video, long trackId, long forRelease, bool overwrite, CancellationToken ct)
    {
        var track = await client.GetTrackAsync(trackId, forRelease, ct);
        var lang = Language.Base(track.Lang)
            ?? throw new MoanSubsException($"The track's language \"{track.Lang}\" cannot be written in a file name Cove understands.");
        var path = Sidecar.PathFor(video.Path, lang);
        await Sidecar.WriteAsync(path, track.Body, overwrite, ct);
        return (path, lang, track);
    }

    /// <summary>Which of the videos have subtitles, by fingerprint alone, for the badges on a page of cards.</summary>
    public async Task<Dictionary<int, BadgeStatus>> BadgesAsync(IEnumerable<VideoInfo> videos, CancellationToken ct)
    {
        var known = videos
            .Select(v => (Video: v, Oshash: Hashes.ParseOshash(v.Oshash), Phash: Hashes.ParsePhash(v.Phash)))
            .Where(v => v.Oshash != null)
            .ToList();
        if (known.Count == 0)
            return [];
        var releases = await client.LookupBucketsAsync(known.Select(v => (v.Oshash!, v.Phash)).ToList(), ct);
        return known.Zip(releases).ToDictionary(x => x.First.Video.Id, x =>
        {
            var c = Matcher.Rank(x.Second, x.First.Oshash!, x.First.Phash, x.First.Video.DurationMs, false);
            return new BadgeStatus(c.Count, c.FirstOrDefault()?.Confidence);
        });
    }

    public async Task<List<Candidate>> ByStashIdAsync(VideoInfo video, string oshash, CancellationToken ct)
    {
        var ids = await client.AcceptedAsync(video.StashIds, ct);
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
        catch (MoanSubsException e) when (!e.StopsJob)
        {
            logger.LogWarning("MoanSubs lookup by stash-box id failed: {Message}", e.Message);
            return [];
        }
    }

    // Names are weak evidence, so only when nothing else matched, and never more than an offer.
    private async Task<List<Candidate>> ByNameAsync(VideoInfo video, CancellationToken ct)
    {
        if (video.DurationMs <= 0 || !await client.HasAsync("match", ct))
            return [];
        try
        {
            return (await client.MatchAsync(new()
            {
                Stem = video.Stem,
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
