using System.Text;

namespace MoanSubs.Cove;

internal sealed record PushResult
{
    public int Uploaded { get; set; }
    public int Duplicates { get; set; }
    public int Skipped { get; set; }
    public int Errors { get; set; }
    public List<string> Notes { get; } = [];
}

internal sealed record DetailsCounts
{
    public int Sent { get; set; }
    public int Recorded { get; set; }
    public int Unknown { get; set; }
    public int Skipped { get; set; }
    public int Errors { get; set; }
    public List<string> Notes { get; } = [];
}

/// <summary>Everything that sends something under the user's account.</summary>
internal sealed class Publisher(MoanSubsClient client)
{
    private const int MaxNotes = 20;
    private const int MaxLabel = 40;
    private static readonly string[] Kinds = ["default", "cc", "sdh", "forced", "other"];
    private static readonly string[] FileKinds = ["cc", "sdh", "forced"];
    private static readonly UTF8Encoding StrictUtf8 = new(false, throwOnInvalidBytes: true);

    /// <summary>
    /// The subtitles next to a video: its name, a language, perhaps a kind, then .srt or .vtt. One
    /// without a language is left out, since nobody could find it.
    /// </summary>
    public static List<SidecarInfo> Discover(string videoPath)
    {
        var stem = Path.GetFileNameWithoutExtension(videoPath) + ".";
        var found = new List<SidecarInfo>();
        var names = new DirectoryInfo(Path.GetDirectoryName(videoPath)!).EnumerateFiles()
            .Select(f => f.Name).Order(StringComparer.Ordinal).ToList();
        foreach (var ext in new[] { ".srt", ".vtt" })
            foreach (var name in names)
            {
                if (!name.StartsWith(stem, StringComparison.Ordinal) || !name.EndsWith(ext, StringComparison.Ordinal)
                    || name.Length <= stem.Length + ext.Length)
                    continue;
                var parts = name[stem.Length..^ext.Length].Split('.');
                var kind = parts.Length == 2 ? parts[1].ToLowerInvariant() : "default";
                // "sdh" alone would pass for a language.
                if (parts.Length > 2 || (parts.Length == 2 && !FileKinds.Contains(kind))
                    || FileKinds.Contains(parts[0].ToLowerInvariant()) || Language.Base(parts[0]) == null)
                    continue;
                found.Add(new(name, parts[0], kind));
            }
        return found;
    }

    public async Task<ShareStatus> StatusAsync(VideoInfo video, bool hidden, CancellationToken ct)
    {
        // Without a token there is nothing to offer, so the server is not asked.
        if (hidden || !client.HasToken)
            return new(client.HasToken, hidden, false, []);
        var details = false;
        try
        {
            details = await client.HasAsync("metadata", ct);
        }
        catch (MoanSubsException)
        {
            // A server that is away must not greet everyone who opens the tab with an error.
        }
        return new(true, false, details, Discover(video.Path));
    }

    /// <param name="only">One file name, or null for every subtitle of the video.</param>
    /// <param name="kind">Overrides what the file name says.</param>
    public async Task<PushResult> PushAsync(VideoInfo video, string? only, string? kind, string? label, CancellationToken ct)
    {
        (kind, label) = CheckKind(kind, label);
        var result = new PushResult();
        await PushAsync(video, only, kind, label, false, result, ct);
        return result;
    }

    public async Task PushAsync(
        VideoInfo video, string? only, string? kind, string? label, bool dryRun, PushResult result, CancellationToken ct)
    {
        if (Hashes.ParseOshash(video.Oshash) is not { } oshash)
            return;
        foreach (var file in Discover(video.Path).Where(f => string.IsNullOrEmpty(only) || f.Name == only))
        {
            var path = Path.Combine(Path.GetDirectoryName(video.Path)!, file.Name);
            string body;
            try
            {
                if (new FileInfo(path).Length > Sidecar.MaxBytes)
                {
                    result.Skipped++;
                    Note(result.Notes, $"{file.Name} is over {Sidecar.MaxBytes >> 20} MiB");
                    continue;
                }
                body = await File.ReadAllTextAsync(path, StrictUtf8, ct);
            }
            catch (DecoderFallbackException)
            {
                result.Skipped++;
                Note(result.Notes, $"{file.Name} is not UTF-8; convert it first");
                continue;
            }
            catch (Exception e) when (e is IOException or UnauthorizedAccessException)
            {
                result.Errors++;
                Note(result.Notes, $"{file.Name}: {e.Message}");
                continue;
            }
            if (dryRun)
            {
                result.Uploaded++;
                Note(result.Notes, $"would send {path} ({file.Lang})");
                continue;
            }

            var kinds = await client.HasAsync("kinds", ct);
            try
            {
                var answer = await client.UploadAsync(new()
                {
                    Oshash = oshash,
                    Phash = Hashes.ParsePhash(video.Phash) is { } p ? Hashes.FormatPhash(p) : null,
                    Md5 = Text(video.Md5, int.MaxValue),
                    DurationMs = video.DurationMs,
                    Lang = file.Lang,
                    Body = body,
                    Title = Text(video.Title, 300),
                    Stem = Text(video.Stem, 255),
                    Date = video.Date,
                    Studio = Text(video.Studio, 200),
                    Performers = Names(video),
                    StashIds = Ids(await client.AcceptedAsync(video.StashIds, ct)),
                    Kind = kinds ? kind ?? file.Kind : null,
                    KindLabel = kinds ? label : null,
                }, ct);
                if (answer.Duplicate)
                    result.Duplicates++;
                else
                    result.Uploaded++;
            }
            catch (MoanSubsException e) when (!e.StopsJob)
            {
                result.Errors++;
                Note(result.Notes, $"{file.Name}: {e.Message}");
            }
        }
    }

    /// <param name="withTitle">The server shows the title to everyone, so it goes along only when told.</param>
    public async Task<RequestResult> RequestAsync(VideoInfo video, string? lang, bool withTitle, CancellationToken ct)
    {
        var oshash = Hashes.ParseOshash(video.Oshash)
            ?? throw new MoanSubsException("This video has no oshash yet. Rescan it in Cove first.");
        lang = Text(lang, int.MaxValue) ?? throw new MoanSubsException("Say which language you want.");
        return await client.RequestAsync(new(oshash,
            Hashes.ParsePhash(video.Phash) is { } p ? Hashes.FormatPhash(p) : null,
            video.DurationMs, lang, withTitle ? Text(video.Title, 300) : null), ct);
    }

    public async Task RequireDetailsAsync(CancellationToken ct)
    {
        if (!await client.HasAsync("metadata", ct))
            throw new MoanSubsException("This MoanSubs server is too old to take details without a subtitle.");
    }

    public async Task<DetailsCounts> SendDetailsAsync(VideoInfo video, CancellationToken ct)
    {
        await RequireDetailsAsync(ct);
        var counts = new DetailsCounts();
        if (await DetailsAsync(video, ct) is { } entry)
            await SendDetailsAsync([entry], counts, ct);
        else
            counts.Skipped++;
        return counts;
    }

    public async Task SendDetailsAsync(List<DetailsEntry> entries, DetailsCounts counts, CancellationToken ct)
    {
        List<DetailsResult> results;
        try
        {
            results = await client.SendDetailsAsync(entries, ct);
        }
        catch (MoanSubsException e) when (!e.StopsJob && entries.Count > 1)
        {
            counts.Errors += entries.Count;
            Note(counts.Notes, e.Message);
            return;
        }
        counts.Sent += entries.Count;
        foreach (var r in results)
        {
            if (!string.IsNullOrEmpty(r.Error))
            {
                counts.Errors++;
                Note(counts.Notes, r.Error);
            }
            else if (!r.Known)
                counts.Unknown++;
            else if (r.Recorded)
                counts.Recorded++;
        }
    }

    /// <summary>
    /// What Cove knows about the video, or null when that is nothing. The file name stays out: it
    /// says what somebody called a file, not what the video is.
    /// </summary>
    public async Task<DetailsEntry?> DetailsAsync(VideoInfo video, CancellationToken ct)
    {
        if (Hashes.ParseOshash(video.Oshash) is not { } oshash)
            return null;
        var entry = new DetailsEntry
        {
            Oshash = oshash,
            Title = Text(video.Title, 300),
            Date = video.Date,
            Studio = Text(video.Studio, 200),
            Performers = Names(video),
            StashIds = Ids(await client.AcceptedAsync(video.StashIds, ct)),
        };
        return entry == new DetailsEntry { Oshash = oshash } ? null : entry;
    }

    private static (string? Kind, string? Label) CheckKind(string? kind, string? label)
    {
        kind = Text(kind, int.MaxValue);
        label = Text(label, int.MaxValue);
        if (kind != null && !Kinds.Contains(kind))
            throw new MoanSubsException($"The kind has to be one of {string.Join(", ", Kinds)}.");
        if (kind == "other" && label == null)
            throw new MoanSubsException("The kind \"other\" needs a label.");
        if (label != null && (kind != "other" || label.Length > MaxLabel || label.Any(char.IsControl)))
            throw new MoanSubsException($"A label is only for the kind \"other\", in at most {MaxLabel} plain characters.");
        return (kind, label);
    }

    /// <summary>A field of at most <paramref name="max"/> characters, the server's own limit, or null for an empty one.</summary>
    private static string? Text(string? value, int max)
    {
        value = value?.Trim();
        if (string.IsNullOrEmpty(value))
            return null;
        var runes = value.EnumerateRunes();
        return value.Length <= max ? value : string.Concat(runes.Take(max));
    }

    private static List<string>? Names(VideoInfo video)
    {
        var names = video.Performers.Select(p => Text(p, 100)).OfType<string>().Take(50).ToList();
        return names.Count > 0 ? names : null;
    }

    private static List<StashId>? Ids(List<StashId> ids) => ids.Count > 0 ? ids : null;

    /// <summary>Keeps the first few; a whole library could make thousands.</summary>
    public static void Note(List<string> notes, string text)
    {
        if (notes.Count < MaxNotes)
            notes.Add(text);
    }
}
