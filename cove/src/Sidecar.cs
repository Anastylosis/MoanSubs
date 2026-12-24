using System.Text;

namespace MoanSubs.Cove;

internal sealed class SidecarExistsException(string path)
    : Exception($"{System.IO.Path.GetFileName(path)} already exists.");

internal static class Sidecar
{
    /// <summary>The server's own limit on a subtitle.</summary>
    public const int MaxBytes = 2 * 1024 * 1024;

    public static string PathFor(string videoPath, string lang) => Path.ChangeExtension(videoPath, null) + $".{lang}.srt";

    /// <summary>
    /// Writes the subtitle through a temporary file, so that a full disk never leaves half of one
    /// behind. An existing file may be hand-made and is replaced only when asked.
    /// </summary>
    public static async Task WriteAsync(string path, string body, bool overwrite, CancellationToken ct)
    {
        var bytes = Encoding.UTF8.GetBytes(body);
        if (bytes.Length is 0 or > MaxBytes)
            throw new MoanSubsException($"The server sent a subtitle of {bytes.Length} bytes; not writing it.");
        if (!overwrite && File.Exists(path))
            throw new SidecarExistsException(path);

        var temp = $"{path}.tmp-{Guid.NewGuid():N}";
        try
        {
            await using (var f = new FileStream(temp, FileMode.CreateNew, FileAccess.Write))
            {
                await f.WriteAsync(bytes, ct);
                f.Flush(flushToDisk: true);
            }
            if (!OperatingSystem.IsWindows())
                File.SetUnixFileMode(temp, UnixFileMode.UserRead | UnixFileMode.UserWrite | UnixFileMode.GroupRead | UnixFileMode.OtherRead);
            try
            {
                File.Move(temp, path, overwrite);
            }
            catch (IOException) when (!overwrite && File.Exists(path))
            {
                throw new SidecarExistsException(path);
            }
        }
        finally
        {
            File.Delete(temp);
        }
    }
}
