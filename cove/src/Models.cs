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
}

internal sealed record SearchResult(List<Candidate> Candidates, int HiddenGenerated, bool PhashKnown);

internal sealed record DownloadResult(string Path, string Lang, bool LangNormalized, long OffsetMs, string? ScanJobId);
