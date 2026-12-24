using System.Text.Json;
using System.Text.Json.Serialization;

namespace MoanSubs.Cove;

internal static class Json
{
    public static readonly JsonSerializerOptions Options = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };
}

// The server's API. A field an older server does not send keeps its default.

internal sealed record TrackSummary
{
    public long Id { get; init; }
    public string Lang { get; init; } = "";
    public bool Generated { get; init; }
    public string? License { get; init; }
    public long Downloads { get; init; }
    public int Up { get; init; }
    public int Down { get; init; }
    public string? Kind { get; init; }
    public string? KindLabel { get; init; }
    public string? CreditedTo { get; init; }
}

internal sealed record StashId
{
    public string Endpoint { get; init; } = "";
    [JsonPropertyName("stash_id")]
    public string Id { get; init; } = "";
}

internal sealed record Sibling
{
    public long Id { get; init; }
    public long ReleaseId { get; init; }
    public string Lang { get; init; } = "";
    public bool Generated { get; init; }
    public long Downloads { get; init; }
    /// <summary>Null when nobody has checked, which is not the same as 0.</summary>
    public long? OffsetMs { get; init; }
    public string? OffsetSource { get; init; }
    public int Fits { get; init; }
    public int Misfits { get; init; }
    public bool SyncVerified { get; init; }
}

internal sealed record Release
{
    public long Id { get; init; }
    public string Oshash { get; init; } = "";
    public string? Phash { get; init; }
    public long DurationMs { get; init; }
    public string? Title { get; init; }
    public List<TrackSummary>? Tracks { get; init; }
    public List<StashId>? StashIds { get; init; }
    public List<Sibling>? Siblings { get; init; }
}

internal sealed record Track
{
    public long Id { get; init; }
    public string Lang { get; init; } = "";
    public string Body { get; init; } = "";
    public bool Generated { get; init; }
    public long OffsetMs { get; init; }
}

internal sealed record ServerVersion
{
    public string Version { get; init; } = "";
    public List<string>? Features { get; init; }
    public List<string>? StashEndpoints { get; init; }
}

internal sealed record PhashBlock(int Block, string Val);

internal sealed record StashIdQuery(string Ehash, string StashId);

internal sealed record BatchRequest
{
    public List<string>? OshashPrefixes { get; init; }
    public List<PhashBlock>? PhashBlocks { get; init; }
    public List<StashIdQuery>? StashIds { get; init; }
}

internal sealed record BatchResponse(Dictionary<string, List<Release>?>? Results);

internal sealed record ExactRequest(string Oshash, string? Phash, int MaxDistance);

internal sealed record ExactResponse(List<Release>? Releases);

internal sealed record MatchRequest
{
    public string? Stem { get; init; }
    public string? Title { get; init; }
    public string? Date { get; init; }
    public string? Studio { get; init; }
    public List<string>? Performers { get; init; }
    public long DurationMs { get; init; }
}

internal sealed record MatchCandidate
{
    public Release Release { get; init; } = new();
    public string? Date { get; init; }
    /// <summary>Release minus video, the other way round from <see cref="Candidate.DurationDeltaMs"/>.</summary>
    public long DeltaMs { get; init; }
    public List<string>? Reasons { get; init; }
}

internal sealed record MatchResponse(List<MatchCandidate>? Candidates);

internal sealed record UploadRequest
{
    public required string Oshash { get; init; }
    public string? Phash { get; init; }
    public string? Md5 { get; init; }
    public long DurationMs { get; init; }
    public required string Lang { get; init; }
    public required string Body { get; init; }
    public string? Title { get; init; }
    public string? Stem { get; init; }
    public string? Date { get; init; }
    public string? Studio { get; init; }
    public List<string>? Performers { get; init; }
    public List<StashId>? StashIds { get; init; }
    public string? Kind { get; init; }
    public string? KindLabel { get; init; }
}

internal sealed record UploadResult(long TrackId, bool Duplicate);

/// <summary>What a video is, sent without a subtitle.</summary>
internal sealed record DetailsEntry
{
    public required string Oshash { get; init; }
    public string? Title { get; init; }
    public string? Date { get; init; }
    public string? Studio { get; init; }
    public List<string>? Performers { get; init; }
    public List<StashId>? StashIds { get; init; }
}

internal sealed record DetailsRequest(List<DetailsEntry> Entries);

internal sealed record DetailsResult(bool Known, bool Recorded, string? Error);

internal sealed record DetailsResponse(List<DetailsResult>? Results);

internal sealed record VoteRequest(int Value, string? Reason, string? Note);

internal sealed record VoteCounts(int Up, int Down);

internal sealed record PreviewLine(long StartMs, long EndMs, string Text);

internal sealed record Preview
{
    public int Cues { get; init; }
    public long FirstMs { get; init; }
    public long LastMs { get; init; }
    public long LongestGapMs { get; init; }
    public long LongestGapAtMs { get; init; }
    public List<List<PreviewLine>>? Sections { get; init; }
}

/// <summary>The title is optional, because the server shows it to everyone.</summary>
internal sealed record SubtitleRequest(string Oshash, string? Phash, long DurationMs, string Lang, string? Title);

internal sealed record RequestAnswer(string Lang, int People, bool Available, long ReleaseId);

internal sealed record FitRequest(long ReleaseId, bool Fits);

internal sealed record FitCounts(int Fits, int Misfits);

// What the tab gets.

internal static class Confidence
{
    public const string Exact = "exact";
    public const string High = "high";
    public const string Offer = "offer";
    public const string Name = "name";
}

internal sealed record Candidate
{
    public required Release Release { get; init; }
    public required string Confidence { get; init; }
    /// <summary>-1 when it was not matched by phash.</summary>
    public int HammingDistance { get; init; } = -1;
    public long DurationDeltaMs { get; init; }
    public bool CrossRelease { get; init; }
    public List<string>? Reasons { get; init; }
    public string? Date { get; init; }
    /// <summary>The release the track was timed for, when that is another cut of the video.</summary>
    public long SiblingOf { get; init; }
    public long? SiblingOffsetMs { get; init; }
    public string? SiblingOffsetSource { get; init; }
    public int SiblingFits { get; init; }
    public int SiblingMisfits { get; init; }
    public bool SiblingVerified { get; init; }
}

/// <param name="Features">What the server can do, for what the tab may offer.</param>
/// <param name="Languages">The preference, so the tab can tell that one of them is missing.</param>
internal sealed record SearchResult(
    List<Candidate> Candidates, int HiddenGenerated, bool PhashKnown, IReadOnlyList<string> Features, IReadOnlyList<string> Languages);

/// <param name="Available">There is one already, at <paramref name="Url"/>, and nothing was asked.</param>
internal sealed record RequestResult(string Lang, int People, bool Available, string? Url);

/// <summary>What the badge on a video card says; no confidence when there is nothing.</summary>
internal sealed record BadgeStatus(int Matches, string? Best);

internal sealed record SidecarInfo(string Name, string Lang, string Kind);

/// <summary>What the tab may offer to send.</summary>
internal sealed record ShareStatus(bool HasToken, bool Hidden, bool Details, List<SidecarInfo> Files);

internal sealed record DownloadResult(string Path, string Lang, bool LangNormalized, long OffsetMs, string? ScanJobId);
