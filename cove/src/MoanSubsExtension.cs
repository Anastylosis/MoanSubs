using Cove.Core.Auth;
using Cove.Core.Entities;
using Cove.Core.Interfaces;
using Cove.Plugins;
using Cove.Sdk;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using Microsoft.EntityFrameworkCore;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Logging;
using IJobProgress = Cove.Plugins.IJobProgress;

namespace MoanSubs.Cove;

internal sealed record PushRequest(string? File, string? Kind, string? KindLabel);

internal sealed record AskRequest(string? Lang, bool WithTitle);

internal sealed record FitReport(long ReleaseId, int Value);

internal sealed record AccountRequest(string? Token);

public sealed class MoanSubsExtension : JobExtensionBase, IApiExtension, IStatefulExtension
{
    private const string TokenKey = "token";
    private const int MaxBadges = 100;
    private static readonly HttpClient Http = CreateHttpClient();

    private IExtensionStore? _store;
    private IServiceProvider? _services;

    public void SetStore(IExtensionStore store) => _store = store;

    public override Task InitializeAsync(IServiceProvider services, CancellationToken ct = default)
    {
        _services = services;
        return Task.CompletedTask;
    }

    public override UIManifest GetUIManifest() => ManifestBuilder()
        .AddTab(new UITabContribution("moansubs", "Subtitles", "video", Id, "SubtitlesTab"))
        .AddSlot("video-card-content", "CardBadge")
        .AddSettingsSection("extensions", "MoanSubs account", "AccountPanel")
        .Build();

    protected override void DefineJobs()
    {
        Job("check", "Check the connection", (_, progress, ct) => RunJobAsync(progress,
                (client, settings, logger, _) => Bulk.CheckAsync(client, settings, logger, ct), ct),
            "Asks the MoanSubs server for its version");
        foreach (var dryRun in new[] { true, false })
        {
            var (id, name) = dryRun ? ("-dry-run", " (dry run)") : ("", "");
            Job("download" + id, "Download subtitles" + name, (_, progress, ct) => RunBulkAsync(progress, (bulk, services) =>
                    bulk.DownloadAsync(dryRun, paths => Rescan(services, paths), ct), ct),
                dryRun ? "Reports what the bulk download would write" : "Gets subtitles in your preferred languages for the whole library");
            Job("push" + id, "Push subtitles" + name, (_, progress, ct) => RunBulkAsync(progress, (bulk, _) => bulk.PushAsync(dryRun, ct), ct),
                dryRun ? "Reports which subtitle files would be sent" : "Sends every subtitle file in the library to the server; safe to repeat");
            Job("details" + id, "Send video details" + name, (_, progress, ct) => RunBulkAsync(progress, (bulk, _) => bulk.SendDetailsAsync(dryRun, ct), ct),
                dryRun ? "Reports which videos' details would be sent" : "Tells the server titles, dates, studios, performers and stash-box ids; no subtitles");
        }
    }

    public void MapEndpoints(IEndpointRouteBuilder endpoints)
    {
        var root = $"/api/ext/{Id}";
        var video = root + "/videos/{id:int}";

        endpoints.MapGet(video + "/subtitles", (int id, HttpContext http, CancellationToken ct) =>
                RunAsync(http, id, x => new SubtitleService(x.Client, x.Settings, x.Logger).SearchAsync(x.Video, ct), ct))
            .RequireCovePermission(Permissions.VideosRead)
            .RequireCoveEntityAccess(EntityKinds.Video, "id", Permissions.VideosRead);

        Restrict(endpoints.MapPost(video + "/subtitles/{track:long}",
            (int id, long track, HttpContext http, CancellationToken ct, long forRelease = 0, bool overwrite = false) =>
                RunAsync(http, id, x => new SubtitleService(x.Client, x.Settings, x.Logger).DownloadAsync(
                    x.Video, track, forRelease, overwrite, path => Rescan(http.RequestServices, [path]), ct), ct)));
        endpoints.MapGet(video + "/subtitles/{track:long}/preview",
                (int id, long track, HttpContext http, CancellationToken ct, long forRelease = 0) =>
                    RunAsync(http, x => x.Client.PreviewAsync(track, forRelease, ct), ct))
            .RequireCovePermission(Permissions.VideosRead)
            .RequireCoveEntityAccess(EntityKinds.Video, "id", Permissions.VideosRead);
        Restrict(endpoints.MapPut(video + "/subtitles/{track:long}/fit",
            (int id, long track, FitReport body, HttpContext http, CancellationToken ct) =>
                RunAsync(http, x => x.Client.FitAsync(track, body.ReleaseId, body.Value, ct), ct)));
        Restrict(endpoints.MapPost(video + "/request", (int id, AskRequest body, HttpContext http, CancellationToken ct) =>
            RunAsync(http, id, x => new Publisher(x.Client).RequestAsync(x.Video, body.Lang, body.WithTitle, ct), ct)));
        Restrict(endpoints.MapGet(video + "/share", (int id, HttpContext http, CancellationToken ct) =>
            RunAsync(http, id, x => new Publisher(x.Client).StatusAsync(x.Video, x.Settings.HidePushButton, ct), ct)));
        Restrict(endpoints.MapPost(video + "/push", (int id, PushRequest body, HttpContext http, CancellationToken ct) =>
            RunAsync(http, id, x => new Publisher(x.Client).PushAsync(x.Video, body.File, body.Kind, body.KindLabel, ct), ct)));
        Restrict(endpoints.MapPost(video + "/details", (int id, HttpContext http, CancellationToken ct) =>
            RunAsync(http, id, x => new Publisher(x.Client).SendDetailsAsync(x.Video, ct), ct)));

        endpoints.MapPut(root + "/tracks/{track:long}/vote", (long track, VoteRequest vote, HttpContext http, CancellationToken ct) =>
                RunAsync(http, x => x.Client.VoteAsync(track, vote, ct), ct))
            .RequireCovePermission(Permissions.FilesWrite, Permissions.LibraryScan);

        // Without an entity check this needs the right to see every video, so it tells nothing about
        // one that is hidden from the caller.
        endpoints.MapPost(root + "/badges", (int[] ids, HttpContext http, CancellationToken ct) => RunAsync(http, async x =>
            {
                var videos = await Library.LoadAsync(
                    http.RequestServices.GetRequiredService<DbContext>(), ids.Distinct().Take(MaxBadges).ToList(), ct);
                return await new SubtitleService(x.Client, x.Settings, x.Logger).BadgesAsync(videos, ct);
            }, ct))
            .RequireCovePermission(Permissions.VideosRead);

        // The token goes in and never comes out.
        endpoints.MapGet(root + "/account", async (CancellationToken ct) => Results.Json(new { has_token = await TokenAsync(ct) != null }))
            .RequireCovePermission(Permissions.ExtensionsConfigure);
        endpoints.MapPut(root + "/account", async (AccountRequest body, CancellationToken ct) =>
            {
                if (_store == null)
                    return Error(StatusCodes.Status500InternalServerError, "Cove gave the extension no place to keep the token.");
                var token = body.Token?.Trim();
                if (token?.Any(c => c is <= ' ' or > '~') == true)
                    return Error(StatusCodes.Status400BadRequest, "That is not an upload token.");
                if (string.IsNullOrEmpty(token))
                    await _store.DeleteAsync(TokenKey, ct);
                else
                    await _store.SetAsync(TokenKey, token, ct);
                return Results.Json(new { has_token = !string.IsNullOrEmpty(token) });
            })
            .RequireCovePermission(Permissions.ExtensionsConfigure);
    }

    /// <summary>For what changes the library or speaks with the account's name.</summary>
    private static void Restrict(RouteHandlerBuilder endpoint) => endpoint
        .RequireCovePermission(Permissions.FilesWrite, Permissions.LibraryScan)
        .RequireCoveEntityAccess(EntityKinds.Video, "id", Permissions.LibraryScan);

    private static string Rescan(IServiceProvider services, List<string> paths) =>
        services.GetRequiredService<IScanService>().StartScan(new() { Paths = paths, Rescan = true });

    private async Task<string?> TokenAsync(CancellationToken ct) =>
        _store != null && await _store.GetAsync(TokenKey, ct) is { Length: > 0 } token ? token : null;

    private async Task<(MoanSubsClient Client, Settings Settings, ILogger Logger)> ConnectAsync(
        IServiceProvider services, Action<string>? onWait, CancellationToken ct)
    {
        var settings = Settings.From(services.GetRequiredService<CoveConfiguration>().PluginConfigurations.GetValueOrDefault(Id));
        var logger = services.GetRequiredService<ILoggerFactory>().CreateLogger("MoanSubs");
        var patience = onWait == null ? Patience.Tab : new()
        {
            OnWait = text =>
            {
                logger.LogInformation("MoanSubs: {Text}", text);
                onWait(text);
            },
        };
        return (new(Http, settings.ServerUrl, await TokenAsync(ct), patience), settings, logger);
    }

    private async Task RunJobAsync(
        IJobProgress progress, Func<MoanSubsClient, Settings, ILogger, Action<double, string>, Task<string>> action, CancellationToken ct)
    {
        var done = 0.0;
        var (client, settings, logger) = await ConnectAsync(_services!, text => progress.Report(done, text), ct);
        progress.Report(1, await action(client, settings, logger, (now, text) => progress.Report(done = now, text)));
    }

    private Task RunBulkAsync(IJobProgress progress, Func<Bulk, IServiceProvider, Task<string>> action, CancellationToken ct) =>
        RunJobAsync(progress, async (client, settings, logger, report) =>
        {
            var scopes = _services!.GetRequiredService<IExtensionServiceScopeFactory>();
            await using var scope = scopes.CreateAsyncScope();
            return await action(new(client, settings, logger, Library.PagesAsync(scopes, ct),
                await Library.CountAsync(scopes, ct), report), scope.ServiceProvider);
        }, ct);

    private sealed record Call(MoanSubsClient Client, Settings Settings, ILogger Logger);

    private sealed record VideoCall(MoanSubsClient Client, Settings Settings, ILogger Logger, VideoInfo Video);

    private Task<IResult> RunAsync<T>(HttpContext http, int id, Func<VideoCall, Task<T>> action, CancellationToken ct) =>
        RunAsync(http, async x =>
        {
            var video = (await Library.LoadAsync(http.RequestServices.GetRequiredService<DbContext>(), [id], ct)).SingleOrDefault()
                ?? throw new NoFileException();
            return await action(new(x.Client, x.Settings, x.Logger, video));
        }, ct);

    private async Task<IResult> RunAsync<T>(HttpContext http, Func<Call, Task<T>> action, CancellationToken ct)
    {
        try
        {
            var (client, settings, logger) = await ConnectAsync(http.RequestServices, null, ct);
            return Results.Json(await action(new(client, settings, logger)), Json.Options);
        }
        catch (NoFileException)
        {
            return Error(StatusCodes.Status404NotFound, "This video has no file.");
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
            http.RequestServices.GetRequiredService<ILoggerFactory>().CreateLogger("MoanSubs")
                .LogError(e, "MoanSubs could not use the video's folder");
            return Error(StatusCodes.Status500InternalServerError,
                $"Cove cannot use the video's folder: {e.Message} To save a subtitle, Cove has to be able to write there.");
        }
    }

    private sealed class NoFileException : Exception;

    private static IResult Error(int status, string message) =>
        Results.Json(new { error = message }, Json.Options, statusCode: status);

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
