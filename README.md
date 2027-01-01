# moansubs

[![CI](https://github.com/Anastylosis/MoanSubs/actions/workflows/ci.yml/badge.svg)](https://github.com/Anastylosis/MoanSubs/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/Anastylosis/MoanSubs/branch/master/graph/badge.svg)](https://codecov.io/gh/Anastylosis/MoanSubs)
[![Go Reference](https://pkg.go.dev/badge/github.com/Anastylosis/MoanSubs.svg)](https://pkg.go.dev/github.com/Anastylosis/MoanSubs)
[![Release](https://img.shields.io/github/v/release/Anastylosis/MoanSubs)](https://github.com/Anastylosis/MoanSubs/releases/latest)
[![License](https://img.shields.io/github/license/Anastylosis/MoanSubs)](LICENSE)

**A shared subtitle database for [Stash](https://stashapp.cc)
and [Cove](https://yourcove.net) libraries.** Someone subtitles a scene once; everyone else who has that
scene gets the subtitle – even though their file is a different encode with
a different name.

Four pieces: a self-hostable **Go + Postgres server** that stores
subtitle tracks keyed by video fingerprints, a **Stash plugin** that
searches, downloads, and uploads them from the scene page, a
[**Cove extension**](https://docs.moansubs.org/cove/) that does the same there, and
[**MoanDrop**](https://github.com/Anastylosis/MoanDrop) – a desktop app
(drag-and-drop window + CLI) for people who run neither. A
public node runs at [moansubs.org](https://moansubs.org), and all
three clients point at it out of the box.

## Features

- **Matches on content, not names.** Subtitles are keyed on the fingerprints Stash
  computes anyway, so a different encode under a different name still finds them. Each
  candidate shows its evidence, and downloading is always your click.
- **On the scene page**: find, preview, download and vote. The subtitle is written as
  `<video stem>.<lang>.srt` and attached by a scan.
- **CC badges** on scene cards the server has subtitles for.
- **Whole library**: tasks that download what is missing and push what you have.
- **Scene details**: tell the server what a scene *is* – title, date, studio, performers,
  stash-box ids – without a subtitle. Never your filenames, and nothing automatically.
- **AI subtitles are labelled**, detected by the server whatever the uploader says.
- **Anonymous lookups**: no account needed. They send short hash prefixes instead of full
  fingerprints, plus the scene's stash-box ids, which do identify the scene.
  [API.md](API.md) states exactly what that does and does not leak.

[plugin/README.md](plugin/README.md) has the plugin in full. The
[Cove extension](cove/README.md) does the same in Cove 1.9.0 or later. Without either,
[MoanDrop](https://github.com/Anastylosis/MoanDrop) does it for any video file, in a
window or on the command line.

## How it works

```
┌────────────┐   bucketed lookup, download, push   ┌───────────────┐
│   Stash    │  ────────────────────────────────►  │   moansubs    │
│  + plugin  │  ◄────────────────────────────────  │  server + DB  │
└────────────┘        candidates + evidence        └───────────────┘
   matching happens here ─┘
```

A *perceptual hash* of the video's frames survives re-encoding, so two people with the
same scene match even though their files share neither name nor size. The server sends
back candidates for a few short hash prefixes, and the real matching happens on your
machine. [docs/matching.md](docs/matching.md) explains the levels of evidence.

## Quick start

### Use the public node

1. Add the package source in Stash (**Settings → Plugins → Available
   Plugins → Add Source**) and install **moansubs**:

   | Stash runs on | Source URL |
   |---|---|
   | Linux or Docker, amd64 | `https://plugins.moansubs.org/plugin/amd64/index.yml` |
   | Linux or Docker, arm64 | `https://plugins.moansubs.org/plugin/arm64/index.yml` |
   | Windows | `https://plugins.moansubs.org/plugin/windows-amd64/index.yml` |
   | macOS, Apple silicon | `https://plugins.moansubs.org/plugin/darwin-arm64/index.yml` |
   | macOS, Intel | `https://plugins.moansubs.org/plugin/darwin-amd64/index.yml` |

   In the Add Source dialog, enter Name `MoanSubs`, the Source URL from the
   table, and Local path `moansubs` (the subfolder under Stash's plugins
   directory that this source installs into).

   The exec half is a native binary and Stash's package source has no
   notion of platform, hence one index for each – match the system
   **Stash** runs on, not the one running the server. Stash in Docker needs
   a Linux index, also on a Windows or macOS host. The binary is static, so
   it runs in any Stash container regardless of base image.

2. If **moansubs** doesn't appear after installing, **Settings → Plugins →
   Reload plugins**. For a platform not in the table, build from source
   (`plugin/README.md`). The server URL already
   defaults to `https://moansubs.org`; leave it alone unless you're
   running your own. Downloading is anonymous – you need no account at
   all to start pulling subtitles.

3. **Enable phash generation** (Settings → Tasks → Generate → "Perceptual
   hashes"). This is the step that matters. Across different people's
   libraries `oshash` almost never matches – it needs byte-identical files
   – so phash is what actually finds anything.

To upload or vote, register at
[moansubs.org/register](https://moansubs.org/register) and paste the token
into the plugin's settings. No email required.

To build the plugin from source instead of installing it:

```sh
make plugin
mkdir -p /path/to/stash/plugins/moansubs
cp plugin/moansubs.yml plugin/moansubs.js /path/to/stash/plugins/moansubs/
cp plugin/dist/moansubs-plugin-linux-amd64 /path/to/stash/plugins/moansubs/moansubs-plugin
chmod +x /path/to/stash/plugins/moansubs/moansubs-plugin
```

### Run your own node

Requirements: Docker with the compose plugin, or Go 1.26+ and Postgres 14+
to run bare.

```sh
cp docker-compose.example.yml docker-compose.yml
# edit: set a real POSTGRES_PASSWORD and matching DATABASE_URL
docker compose up -d
curl http://localhost:8080/healthz   # -> ok
```

Then point the plugin's **moansubs server URL** setting at it.

Configuration is environment variables, optionally backed by a YAML file
(`config.example.yaml` is a full commented reference; the environment wins
over it). Accounts are minted from the CLI:

```sh
docker compose exec server moansubs account create <name>
docker compose exec server moansubs account list
```

`MOANSUBS_REGISTRATION` picks who else can get one: `open` (the default),
`invite` (a code from an existing member or the operator), or `closed`
(CLI only). [MANUAL.md](MANUAL.md) has every setting, every command, and
the operational notes – backups, rate limits, reverse proxies, the invite
economy.

For a **public** node, [`deploy/`](deploy/) is a reference compose stack:
Traefik with auto-TLS in front of the server, Postgres, and an opt-in
nightly backup sidecar (`pg_dump | gzip | rclone rcat`, 30-day retention).
It's generic – copy it, fill in the placeholders, and follow
[deploy/README.md](deploy/README.md) for first boot, upgrades, and a
restore drill.

## Safety

- Uploads are parsed and re-rendered, never stored raw, and rejected when their timing
  contradicts the video.
- Quality is settled by votes; spam and enough down-votes flag a track for the operator.
- Every page for people sits behind an 18+ click-through, and every release page has an
  anonymous removal-request form ([TAKEDOWN.md](TAKEDOWN.md)).

[docs/node.md](docs/node.md) describes this and the rest of what a node does: the web
catalogue, browser upload, works, mirroring.

## Status

Working v1, running in production at
[moansubs.org](https://moansubs.org) against a real Stash library. The
current version is the Release badge above. Server,
lookup/upload API, both plugin halves, the web catalogue, and public dumps
for mirroring are built and tested. Each release publishes binaries, the
container image, the plugin bundles, and the plugin package source.

## Documentation

| | |
|---|---|
| [docs.moansubs.org](https://docs.moansubs.org/) | End-user docs: the plugin, the website, kinds, reporting |
| [MANUAL.md](MANUAL.md) | Server CLI, configuration, operations |
| [API.md](API.md) | HTTP API and the fingerprint bucket contract |
| [docs/matching.md](docs/matching.md) | Why fingerprints, and what each match level means |
| [docs/node.md](docs/node.md) | What a node does with uploads, its web pages, the age gate |
| [plugin/README.md](plugin/README.md) | Plugin install, settings, tasks |
| [deploy/README.md](deploy/README.md) | Running a public node |
| [llm/](llm/README.md) | A skill that teaches AI assistants the API, the server and the plugin |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Cutting a release, workflows, testing |
| [SECURITY.md](SECURITY.md) | Security model and reporting |
| [TAKEDOWN.md](TAKEDOWN.md) | Content takedown requests |

## License

Copyright (C) 2026 Wasylq

Code: [AGPL-3.0-only](LICENSE), except the Go packages [`client`](client) and [`hash`](hash), which
are [MIT](client/LICENSE) so that any program can talk to a MoanSubs server. Releases up to v0.10.0
were GPL-3.0-only as a whole.

Uploaded subtitles: uploaders declare
[CC0](https://creativecommons.org/publicdomain/zero/1.0/); mirrored seed
content may carry a different per-track license (recorded in the track's
`license`/`source` fields). Node operators handle content complaints via
notice-and-takedown – see [TAKEDOWN.md](TAKEDOWN.md).
