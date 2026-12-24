using System.Globalization;
using Cove.Core.Auth;
using Cove.Core.Entities;
using Cove.Core.Enums;
using Cove.Core.Interfaces;
using Cove.Plugins;
using Cove.Sdk;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using Microsoft.EntityFrameworkCore;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Logging;

namespace MoanSubs.Cove;

public sealed class MoanSubsExtension : CoveExtensionBase, IApiExtension
{
    private static readonly HttpClient Http = CreateHttpClient();

    public override UIManifest GetUIManifest() => ManifestBuilder()
        .AddTab(new UITabContribution("moansubs", "Subtitles", "video", Id, "SubtitlesTab"))
        .Build();

    public void MapEndpoints(IEndpointRouteBuilder endpoints)
    {
        var root = $"/api/ext/{Id}/videos/{{id:int}}";

        endpoints.MapGet(root + "/subtitles", (int id, HttpContext http, CancellationToken ct) =>
                RunAsync(http, id, (service, video) => service.SearchAsync(video, ct), ct))
            .RequireCovePermission(Permissions.VideosRead)
            .RequireCoveEntityAccess(EntityKinds.Video, "id", Permissions.VideosRead);

        endpoints.MapPost(root + "/subtitles/{track:long}",
                (int id, long track, HttpContext http, CancellationToken ct, long forRelease = 0, bool overwrite = false) =>
                    RunAsync(http, id, (service, video) => service.DownloadAsync(video, track, forRelease, overwrite,
                        path => http.RequestServices.GetRequiredService<IScanService>()
                            .StartScan(new() { Paths = [path], Rescan = true }), ct), ct))
            .RequireCovePermission(Permissions.FilesWrite, Permissions.LibraryScan)
            .RequireCoveEntityAccess(EntityKinds.Video, "id", Permissions.LibraryScan);
    }

    private async Task<IResult> RunAsync<T>(
        HttpContext http, int id, Func<SubtitleService, VideoInfo, Task<T>> action, CancellationToken ct)
    {
        var logger = http.RequestServices.GetRequiredService<ILoggerFactory>().CreateLogger("MoanSubs");
        try
        {
            var video = await LoadAsync(http.RequestServices.GetRequiredService<DbContext>(), id, ct);
            if (video == null)
                return Error(StatusCodes.Status404NotFound, "This video has no file.");
            var settings = Settings.From(http.RequestServices.GetRequiredService<CoveConfiguration>()
                .PluginConfigurations.GetValueOrDefault(Id));
            var service = new SubtitleService(new(Http, settings.ServerUrl), settings, logger);
            return Results.Json(await action(service, video), Json.Options);
        }
        catch (SidecarExistsException e)
        {
            return Error(StatusCodes.Status409Conflict, e.Message);
        }
        catch (MoanSubsException e)
        {
            return Error(StatusCodes.Status502BadGateway, e.Message);
        }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException)
        {
            logger.LogError(e, "MoanSubs could not write a subtitle");
            return Error(StatusCodes.Status500InternalServerError,
                $"Cove cannot write next to the video: {e.Message} The media folder has to be writable for Cove.");
        }
    }

    private static IResult Error(int status, string message) =>
        Results.Json(new { error = message }, Json.Options, statusCode: status);

    private static async Task<VideoInfo?> LoadAsync(DbContext db, int id, CancellationToken ct)
    {
        var v = await db.Set<Video>().AsNoTracking().AsSplitQuery()
            .Include(x => x.Files).ThenInclude(f => f.Fingerprints)
            .Include(x => x.RemoteIds)
            .Include(x => x.Studio)
            .Include(x => x.VideoPerformers).ThenInclude(p => p.Performer)
            .FirstOrDefaultAsync(x => x.Id == id, ct);
        var file = v?.Files.FirstOrDefault(f => f.Id == v.PrimaryFileId);
        if (v == null || file == null)
            return null;

        string? Print(string type) => file.Fingerprints.FirstOrDefault(p => p.Type == type)?.Value;
        return new()
        {
            Path = Path.GetFullPath(file.Path),
            Oshash = Print("oshash"),
            Phash = Print("phash"),
            DurationSeconds = file.Duration,
            Title = v.Title,
            // Cove keeps "2020" as the first of January; as a full date that would argue against a match.
            Date = v.DatePrecision == DatePrecision.Day ? v.Date?.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture) : null,
            Studio = v.Studio?.Name,
            Performers = v.VideoPerformers.Select(p => p.Performer?.Name).OfType<string>().ToList(),
            StashIds = v.RemoteIds.Select(r => new StashId { Endpoint = r.Endpoint, Id = r.RemoteId }).ToList(),
        };
    }

    private static HttpClient CreateHttpClient()
    {
        var http = new HttpClient(new SocketsHttpHandler { PooledConnectionLifetime = TimeSpan.FromMinutes(5) })
        {
            Timeout = TimeSpan.FromSeconds(30),
            MaxResponseContentBufferSize = MoanSubsClient.MaxResponseBytes,
        };
        http.DefaultRequestHeaders.UserAgent.ParseAdd("moansubs-cove");
        return http;
    }
}
