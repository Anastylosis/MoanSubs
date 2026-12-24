using System.Text.Json;

namespace MoanSubs.Cove.Tests;

public class SettingsTests
{
    [Fact]
    public void Nothing_set_means_the_public_node()
    {
        var s = Settings.From(null);
        Assert.Equal((Settings.DefaultServer, "default", false, false), (s.ServerUrl, s.PreferredKind, s.SkipGenerated, s.ExactMode));
        Assert.Equal(Settings.DefaultServer, Settings.From(new Dictionary<string, object?> { ["server_url"] = " " }).ServerUrl);
    }

    [Fact]
    public void Reads_values_however_Cove_stored_them()
    {
        var json = JsonSerializer.Deserialize<Dictionary<string, object?>>(
            """{"languages":" en, pt-BR,??,en","preferred_kind":"SDH","skip_generated":true,"exact_mode":"True"}""")!;
        var s = Settings.From(json);
        Assert.Equal(["en", "pt"], s.Languages);
        Assert.Equal(("sdh", true, true), (s.PreferredKind, s.SkipGenerated, s.ExactMode));
        Assert.True(Settings.From(new Dictionary<string, object?> { ["exact_mode"] = true }).ExactMode);
        Assert.Equal("default", Settings.From(new Dictionary<string, object?> { ["preferred_kind"] = "x" }).PreferredKind);
    }

    [Theory]
    [InlineData("moansubs.org")]
    [InlineData("http://")]
    [InlineData("file:///etc/passwd")]
    public void Refuses_what_is_not_a_server(string url) =>
        Assert.Throws<MoanSubsException>(() => new MoanSubsClient(new(), url));

    [Fact]
    public void Offers_no_secret_among_the_settings()
    {
        var manifest = File.ReadAllText(Path.Combine(AppContext.BaseDirectory, "extension.json"));
        Assert.DoesNotContain("token", manifest, StringComparison.OrdinalIgnoreCase);
    }
}
