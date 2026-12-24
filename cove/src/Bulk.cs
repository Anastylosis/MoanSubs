using Microsoft.Extensions.Logging;

namespace MoanSubs.Cove;

/// <summary>A part of the library: how many videos it went through, and the ones that have a file.</summary>
internal sealed record Page(int Seen, List<VideoInfo> Videos);

/// <summary>The jobs over the whole library. Each returns one line that says how it went.</summary>
internal sealed class Bulk(
    MoanSubsClient client, Settings settings, ILogger logger, IAsyncEnumerable<Page> library, int total, Action<double, string> report)
{
    /// <summary>How far a subtitle's video may differ in length when nobody looks at the match.</summary>
    private const long MaxDurationDelta = 1000;
    private const int LookupSize = 25;

    private int _seen;

    private async Task EachPageAsync(Func<List<VideoInfo>, Task> action, CancellationToken ct)
    {
        await foreach (var page in library.WithCancellation(ct))
        {
            try
            {
                await action(page.Videos);
            }
            catch (MoanSubsException e) when (e.StopsJob)
            {
                throw new MoanSubsException($"Stopped after {_seen} of {total} videos. {e.Message} Run it again to go on.", e.Status);
            }
            _seen += page.Seen;
            report(total > 0 ? Math.Min(1, (double)_seen / total) : 1, $"{_seen} of {total} videos");
        }
    }

    private string Finish(string summary, List<string> notes)
    {
        foreach (var note in notes)
            logger.LogInformation("MoanSubs: {Note}", note);
        logger.LogInformation("MoanSubs: {Summary}", summary);
        return summary;
    }

    /// <param name="rescan">Gets the videos that got a subtitle.</param>
    public async Task<string> DownloadAsync(bool dryRun, Action<List<string>> rescan, CancellationToken ct)
    {
        if (!settings.AllLanguages && settings.Languages.Count == 0)
            throw new MoanSubsException("Set the preferred languages, or turn on all languages, in the settings first.");
        await client.VersionAsync(ct); // a wrong address stops the job here, not once for each video

        var service = new SubtitleService(client, settings, logger);
        var counts = new DownloadCounts();
        var changed = new List<string>();
        try
        {
            await EachPageAsync(async videos =>
            {
                foreach (var part in videos.Chunk(LookupSize))
                    await DownloadAsync(part, service, dryRun, counts, changed, ct);
            }, ct);
        }
        finally
        {
            // Also after a stop: what was written so far should show up.
            if (changed.Count > 0)
                rescan(changed);
        }
        var written = counts.Written.Count == 0
            ? "nothing"
            : string.Join(", ", counts.Written.OrderBy(w => w.Key, StringComparer.Ordinal).Select(w => $"{w.Value} {w.Key}"));
        return Finish($"{(dryRun ? "Would download" : "Downloaded")} {written}. {_seen} videos: {counts.NoMatch} without a match, "
            + $"{counts.Existing} already there, {counts.Generated} only machine-generated, {counts.Errors} failed.", counts.Notes);
    }

    private sealed class DownloadCounts
    {
        public SortedDictionary<string, int> Written { get; } = [];
        public int Existing, NoMatch, Generated, Errors;
        public List<string> Notes { get; } = [];
    }

    private async Task DownloadAsync(
        IEnumerable<VideoInfo> videos, SubtitleService service, bool dryRun, DownloadCounts counts, List<string> changed, CancellationToken ct)
    {
        var known = videos
            .Select(v => (Video: v, Oshash: Hashes.ParseOshash(v.Oshash), Phash: Hashes.ParsePhash(v.Phash)))
            .Where(v => v.Oshash != null)
            .ToList();
        if (known.Count == 0)
            return;
        List<List<Release>> releases;
        try
        {
            // Never whole hashes here: that setting is for one video at a time.
            releases = await client.LookupBucketsAsync(known.Select(v => (v.Oshash!, v.Phash)).ToList(), ct);
        }
        catch (MoanSubsException e) when (!e.StopsJob)
        {
            counts.Errors += known.Count;
            Publisher.Note(counts.Notes, e.Message);
            return;
        }

        foreach (var ((video, oshash, phash), found) in known.Zip(releases))
        {
            ct.ThrowIfCancellationRequested();
            // An id names the scene, not the cut, so its length has to agree as well. Names never
            // count here: they need somebody to look.
            var candidates = (await service.ByStashIdAsync(video, oshash!, ct))
                .Where(c => Math.Abs(c.DurationDeltaMs) <= MaxDurationDelta).ToList();
            var ids = candidates.Select(c => c.Release.Id).ToHashSet();
            candidates.AddRange(Matcher.Rank(found, oshash!, phash, video.DurationMs, false).Where(c => !ids.Contains(c.Release.Id)));

            var kept = settings.SkipGenerated ? Matcher.DropGenerated(candidates).Kept : candidates;
            var tracks = kept.Count > 0 ? Select(kept[0]) : [];
            if (tracks.Count == 0)
            {
                if (settings.SkipGenerated && candidates.Any(c => Select(c).Any(t => t.Generated)))
                    counts.Generated++;
                else
                    counts.NoMatch++;
                continue;
            }
            var forRelease = kept[0].SiblingOf != 0 ? kept[0].Release.Id : 0;
            foreach (var track in tracks)
                await DownloadAsync(video, track, forRelease, service, dryRun, counts, changed, ct);
        }
    }

    /// <summary>One track for each language, since two would share a file name.</summary>
    private List<TrackSummary> Select(Candidate c) =>
        Matcher.Sort(c.Release.Tracks ?? [], settings.Languages, settings.PreferredKind)
            .Where(t => Language.Base(t.Lang) is { } b && (settings.AllLanguages || settings.Languages.Contains(b)))
            .DistinctBy(t => Language.Base(t.Lang))
            .ToList();

    private async Task DownloadAsync(
        VideoInfo video, TrackSummary track, long forRelease, SubtitleService service, bool dryRun,
        DownloadCounts counts, List<string> changed, CancellationToken ct)
    {
        var lang = Language.Base(track.Lang)!;
        var path = Sidecar.PathFor(video.Path, lang);
        if (!settings.ReplaceExisting && File.Exists(path))
        {
            counts.Existing++;
            return;
        }
        if (dryRun)
        {
            counts.Written[lang] = counts.Written.GetValueOrDefault(lang) + 1;
            Publisher.Note(counts.Notes, $"would write {path}");
            return;
        }
        try
        {
            await service.WriteAsync(video, track.Id, forRelease, settings.ReplaceExisting, ct);
            counts.Written[lang] = counts.Written.GetValueOrDefault(lang) + 1;
            if (changed.LastOrDefault() != video.Path)
                changed.Add(video.Path);
        }
        catch (Exception e) when (e is MoanSubsException { StopsJob: false } or SidecarExistsException or IOException or UnauthorizedAccessException)
        {
            counts.Errors++;
            Publisher.Note(counts.Notes, $"{path}: {e.Message}");
        }
    }

    public async Task<string> PushAsync(bool dryRun, CancellationToken ct)
    {
        await PrepareAsync(dryRun, ct);
        var publisher = new Publisher(client);
        var result = new PushResult();
        await EachPageAsync(async videos =>
        {
            foreach (var video in videos)
            {
                ct.ThrowIfCancellationRequested();
                try
                {
                    await publisher.PushAsync(video, null, null, null, dryRun, result, ct);
                }
                catch (Exception e) when (e is IOException or UnauthorizedAccessException)
                {
                    result.Errors++; // the folder is gone
                    Publisher.Note(result.Notes, e.Message);
                }
            }
        }, ct);
        return Finish($"{(dryRun ? "Would send" : "Sent")} {result.Uploaded}. {_seen} videos: {result.Duplicates} already there, "
            + $"{result.Skipped} skipped, {result.Errors} failed.", result.Notes);
    }

    public async Task<string> SendDetailsAsync(bool dryRun, CancellationToken ct)
    {
        await PrepareAsync(dryRun, ct);
        var publisher = new Publisher(client);
        await publisher.RequireDetailsAsync(ct);
        var counts = new DetailsCounts();
        await EachPageAsync(async videos =>
        {
            var entries = new List<DetailsEntry>();
            foreach (var video in videos)
            {
                if (await publisher.DetailsAsync(video, ct) is { } entry)
                    entries.Add(entry);
                else
                    counts.Skipped++;
            }
            if (dryRun)
            {
                counts.Sent += entries.Count;
                foreach (var e in entries)
                    Publisher.Note(counts.Notes, $"would send {e.Title ?? e.Oshash}{(e.StashIds == null ? "" : " (with stash-box id)")}");
                return;
            }
            foreach (var part in entries.Chunk(MoanSubsClient.MaxDetails))
                await publisher.SendDetailsAsync([.. part], counts, ct);
        }, ct);
        return Finish($"{(dryRun ? "Would send" : "Sent")} details of {counts.Sent} videos of {_seen}: {counts.Recorded} recorded, "
            + $"{counts.Unknown} unknown to the server, {counts.Skipped} with nothing to say, {counts.Errors} failed.", counts.Notes);
    }

    private async Task PrepareAsync(bool dryRun, CancellationToken ct)
    {
        if (!dryRun && !client.HasToken)
            throw new MoanSubsException("Set the upload token of your MoanSubs account in the settings first.");
        await client.VersionAsync(ct);
    }

    public static async Task<string> CheckAsync(MoanSubsClient client, Settings settings, ILogger logger, CancellationToken ct)
    {
        var version = await client.VersionAsync(ct);
        var text = $"{settings.ServerUrl} answers: version {version.Version}. "
            + (client.HasToken ? "An upload token is set." : "No upload token is set; you need one only to share and to vote.");
        logger.LogInformation("MoanSubs: {Summary} Features: {Features}", text, string.Join(", ", version.Features ?? []));
        return text;
    }
}
