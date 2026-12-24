using System.Globalization;
using System.Runtime.CompilerServices;
using Cove.Core.Entities;
using Cove.Core.Enums;
using Cove.Plugins;
using Microsoft.EntityFrameworkCore;
using Microsoft.Extensions.DependencyInjection;

namespace MoanSubs.Cove;

/// <summary>Reads videos from Cove's database.</summary>
internal static class Library
{
    private const int PageSize = 100;

    public static async Task<List<VideoInfo>> LoadAsync(DbContext db, IReadOnlyCollection<int> ids, CancellationToken ct) =>
        (await Query(db).Where(v => ids.Contains(v.Id)).ToListAsync(ct)).Select(Read).OfType<VideoInfo>().ToList();

    public static async Task<int> CountAsync(IExtensionServiceScopeFactory scopes, CancellationToken ct)
    {
        await using var scope = scopes.CreateAsyncScope();
        return await scope.ServiceProvider.GetRequiredService<DbContext>().Set<Video>().CountAsync(ct);
    }

    public static async IAsyncEnumerable<Page> PagesAsync(
        IExtensionServiceScopeFactory scopes, [EnumeratorCancellation] CancellationToken ct = default)
    {
        for (var last = 0; ;)
        {
            List<Video> videos;
            await using (var scope = scopes.CreateAsyncScope())
                videos = await Query(scope.ServiceProvider.GetRequiredService<DbContext>())
                    .Where(v => v.Id > last).OrderBy(v => v.Id).Take(PageSize).ToListAsync(ct);
            if (videos.Count == 0)
                yield break;
            last = videos[^1].Id;
            yield return new(videos.Count, videos.Select(Read).OfType<VideoInfo>().ToList());
        }
    }

    private static IQueryable<Video> Query(DbContext db) => db.Set<Video>().AsNoTracking().AsSplitQuery()
        .Include(x => x.Files).ThenInclude(f => f.Fingerprints)
        .Include(x => x.RemoteIds)
        .Include(x => x.Studio)
        .Include(x => x.VideoPerformers).ThenInclude(p => p.Performer);

    private static VideoInfo? Read(Video v)
    {
        var file = v.Files.FirstOrDefault(f => f.Id == v.PrimaryFileId);
        if (file == null)
            return null; // also a clip, which is a part of another video's file
        string? Print(string type) => file.Fingerprints.FirstOrDefault(p => p.Type == type)?.Value;
        return new()
        {
            Id = v.Id,
            Path = Path.GetFullPath(file.Path),
            Oshash = Print("oshash"),
            Phash = Print("phash"),
            Md5 = Print("md5"),
            DurationSeconds = file.Duration,
            Title = v.Title,
            // Cove keeps "2020" as the first of January; as a full date that would argue against a match.
            Date = v.DatePrecision == DatePrecision.Day ? v.Date?.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture) : null,
            Studio = v.Studio?.Name,
            Performers = v.VideoPerformers.Select(p => p.Performer?.Name).OfType<string>().ToList(),
            StashIds = v.RemoteIds.Select(r => new StashId { Endpoint = r.Endpoint, Id = r.RemoteId }).ToList(),
        };
    }
}
