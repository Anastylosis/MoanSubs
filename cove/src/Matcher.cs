namespace MoanSubs.Cove;

/// <summary>
/// Picks the real matches out of the buckets the server returned, as plugin/match.go does for
/// Stash. The server never learns which one it was.
/// </summary>
internal static class Matcher
{
    public static List<Candidate> Rank(
        IEnumerable<Release> releases, string oshash, ulong? phash, long durationMs, bool exactMode)
    {
        var found = new List<Candidate>();
        foreach (var r in releases)
        {
            var delta = durationMs - r.DurationMs;
            if (r.Oshash == oshash)
            {
                found.Add(new() { Release = r, Confidence = Confidence.Exact, DurationDeltaMs = delta });
                found.AddRange(Siblings(r, delta));
                continue;
            }

            if (phash is not { } own || Hashes.ParsePhash(r.Phash) is not { } theirs)
                continue;

            var distance = Hashes.Hamming(own, theirs);
            var off = Math.Abs(delta);
            var confidence = distance <= 4 && off <= 1000 ? Confidence.High
                : exactMode && distance <= 8 && off <= 5000 ? Confidence.Offer
                : null;
            if (confidence != null)
                found.Add(new()
                {
                    Release = r, Confidence = confidence, HammingDistance = distance,
                    DurationDeltaMs = delta, CrossRelease = true,
                });
        }

        return found.OrderBy(c => c.Confidence switch
        {
            Confidence.Exact => 0,
            Confidence.High => 1,
            _ => 2,
        }).ToList();
    }

    /// <summary>
    /// Tracks timed for another cut of the video. Never more than an offer, even with a known
    /// shift: the grouping itself is only advice.
    /// </summary>
    private static IEnumerable<Candidate> Siblings(Release r, long delta) =>
        (r.Siblings ?? []).Select(s => new Candidate
        {
            Release = r with
            {
                Siblings = null,
                Tracks = [new() { Id = s.Id, Lang = s.Lang, Generated = s.Generated, Downloads = s.Downloads }],
            },
            Confidence = Confidence.Offer,
            DurationDeltaMs = delta,
            CrossRelease = true,
            SiblingOf = s.ReleaseId,
            SiblingOffsetMs = s.OffsetMs,
            SiblingOffsetSource = s.OffsetMs == null ? null : s.OffsetSource,
            SiblingFits = s.Fits,
            SiblingMisfits = s.Misfits,
            SiblingVerified = s.SyncVerified,
        });

    public static List<TrackSummary> Sort(IEnumerable<TrackSummary> tracks, IReadOnlyList<string> languages, string kind) =>
        tracks.OrderBy(t =>
            {
                var i = Language.Base(t.Lang) is { } b ? languages.ToList().IndexOf(b) : -1;
                return i < 0 ? languages.Count : i;
            })
            .ThenBy(t => t.Kind == kind ? 0 : 1)
            .ToList();

    public static (List<Candidate> Kept, int Dropped) DropGenerated(IEnumerable<Candidate> candidates)
    {
        var kept = new List<Candidate>();
        var dropped = 0;
        foreach (var c in candidates)
        {
            var all = c.Release.Tracks ?? [];
            var human = all.Where(t => !t.Generated).ToList();
            dropped += all.Count - human.Count;
            if (human.Count > 0)
                kept.Add(c with { Release = c.Release with { Tracks = human } });
        }
        return (kept, dropped);
    }
}
