# MoanSubs for Cove

A [Cove](https://yourcove.net) extension that does what the Stash plugin does.
How to install and use it is in [docs/user/cove.md](../docs/user/cove.md).

## Layout

| | |
|---|---|
| `src/MoanSubsExtension.cs` | Cove's side: UI parts, endpoints with their permissions, jobs |
| `src/Library.cs` | reading videos from Cove's database |
| `src/SubtitleService.cs` | search, badges and download |
| `src/Publisher.cs` | what goes out under the account: pushes and details |
| `src/Bulk.cs` | the jobs over the whole library |
| `src/Matcher.cs`, `src/Hashes.cs` | the matching, a port of `plugin/match.go` and `hash/` |
| `src/ui.mjs`, `src/ui.css` | tab, card badge and account panel; plain JavaScript, no build step |
| `tests/` | unit tests |

The matching exists twice, in Go and in C#. Both run the cases in
[`testdata/matching`](../testdata/matching), so change those first.

## Building

With the .NET 10 SDK, from the repository root:

```sh
make cove-test
make cove        # dist-cove/com.anastylosis.moansubs-0.0.0.zip
```

Install the ZIP in Cove with **Install from ZIP…**; doing it again replaces the
installed one.

## What to know about Cove

- **The settings are not private.** `GET /api/plugins/{id}/config` answers any
  signed-in user, so the upload token must not become a setting in
  `extension.json`. A test guards that. It is in the extension's own store,
  which Cove opens only to those with `extensions.configure`.
- **Cove caches a `GET` for a second** and does not drop it when a scan writes.
  The tab waits that out before it refreshes the page, or the new subtitle would
  not show in the player.
- **Partial dates** are stored as the first day ("2020" is 2020-01-01). Only a
  full date is sent to the name matcher.
- **The subtitle belongs to the user Cove runs as**, which is root in its Docker
  image.

## Releasing

A `v*` tag builds the ZIP and attaches it to the release. Cove's
[registry](https://github.com/yourcove/officialextensionregistry) needs a pull
request for the first version and for each one after it.
