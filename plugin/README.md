# moansubs Stash plugin

Finds subtitles for your Stash scenes on a [moansubs](../README.md) server,
downloads them as sidecar files, and pushes your own subtitles back.

Two halves, one directory: **`moansubs-plugin`** is a static Go binary Stash
runs over its RPC plugin interface, and does all the work – including every
network call to the moansubs server. It talks to its parent Stash through
[stash-go](https://github.com/Anastylosis/stash-go), the shared client.
**`moansubs.js`** is the UI layer, and only ever talks to Stash's own GraphQL
endpoint.

- [Install](#install) · [Settings](#settings) · [What you see](#what-you-see)
- [Tasks](#tasks) · [Finding scenes by subtitle](#finding-scenes-by-subtitle)
  · [Subtitles from another cut](#subtitles-from-another-cut)
- [Where task output goes](#where-task-output-goes) ·
  [Troubleshooting](#troubleshooting)

## Install

The exec half is a native binary, so every install path is
platform-specific: pick the one matching the system **Stash itself**
runs on, which is not necessarily the one running the moansubs server.
Stash in Docker needs a Linux build, also on a Windows or macOS host.

### From the package source (recommended)

Stash → **Settings → Plugins → Available Plugins → Add Source**, with:

| Stash runs on | Source URL |
|---|---|
| Linux or Docker, amd64 | `https://plugins.moansubs.org/plugin/amd64/index.yml` |
| Linux or Docker, arm64 | `https://plugins.moansubs.org/plugin/arm64/index.yml` |
| Windows | `https://plugins.moansubs.org/plugin/windows-amd64/index.yml` |
| macOS, Apple silicon | `https://plugins.moansubs.org/plugin/darwin-arm64/index.yml` |
| macOS, Intel | `https://plugins.moansubs.org/plugin/darwin-amd64/index.yml` |

In the Add Source dialog use Name `MoanSubs`, the Source URL above, and
Local path `moansubs` (the subfolder under Stash's plugins directory that
packages from this source install into). Then install **moansubs** from that
source. Later releases show up as
upgrades in the same place. Adding the index for the wrong platform
installs a binary that cannot execute – Stash reports the plugin as
failing to start.

### From a release archive

```sh
# from https://github.com/Anastylosis/MoanSubs/releases/latest
tar xzf moansubs-plugin-<version>-linux-amd64.tar.gz -C <stash plugins dir>
```

The same command works in a Windows or macOS terminal with the
`windows-amd64`, `darwin-arm64` or `darwin-amd64` archive. The binaries
aren't signed. If macOS blocks one you downloaded in a browser, run
`xattr -d com.apple.quarantine` on `moansubs-plugin`.

### From source

Build with `make plugin`, then copy `moansubs.yml`, `moansubs.js` and your
platform's binary (renamed to `moansubs-plugin`, `chmod +x`; on Windows
`moansubs-plugin.exe`) into `<stash plugins dir>/moansubs/`.

Whichever route: if the plugin doesn't appear, Stash → **Settings →
Plugins → Reload plugins** (not needed on Stash 0.31.1 after a package
install). Then run the **Probe** task – it fails loudly with the reason if anything is
misconfigured. After install the plugin works against the public node
(https://moansubs.org) with no configuration except an upload token if you
want to upload or vote.

> **How the index site is built** (maintainer note, not an install step.)
> The index site (https://plugins.moansubs.org) is this repository's
> `gh-pages` branch: the release workflow writes the `index.yml` files,
> and the page around them is hand-maintained. It carries no analytics
> deliberately – the tag would have to be hardcoded into a public branch,
> and the tracker's hostname is not something to publish permanently in
> git history.

## Settings

| Setting | Meaning |
|---|---|
| **moansubs server URL** | Base URL of a moansubs server. Leave empty for the public node (https://moansubs.org), or set to e.g. `https://subs.example` or `http://moansubs:8080` when both run in Docker on one host (see MANUAL.md on hairpin NAT). |
| **Upload token** | Your account's API token – register by opening the server's address in a browser (`/register`), or ask the operator on an invite-only node; your token is on the account page (`/me`) if you ever need it again. Only needed for pushing; downloads are anonymous. |
| **Stash API key** | Recommended if your Stash has auth: the session cookie Stash hands plugins expires mid-run on long tasks. |
| **Hide the per-scene push button** | Off. Ticking it stops the *Push local subs* button from appearing on scene pages. It reads as an opt-out because a Stash checkbox cannot default to checked – an unticked box means the button is offered. |
| **Full-hash lookup** | Off by default. Sends complete fingerprints to the server for wider fuzzy matching (Hamming ≤8 instead of ≤4) – reveals your exact hashes to the node operator. Separate from this setting: a scene's own stash-box ids, when Stash has any, go along on every lookup either way. |
| **Preferred languages** | Empty by default. BCP-47 tags in preference order, comma-separated (e.g. `en,pl`). Sorts the per-scene panel's tracks so a preferred language's tracks come first – it never hides any track in the panel (the bulk download task, however, needs this or **Download all languages** set, or it errors out), and an unparseable entry is dropped with a log line rather than disabling the rest of the list. |
| **Preferred subtitle kind** | Empty (meaning `default`). One of `default`, `cc`, `sdh`, `forced`, `other`. Breaks a tie between same-language tracks in the sort above – e.g. prefer `sdh` over `default` when both exist for your top language. |
| **Skip machine-generated subtitles** | Off: AI subtitles are offered like any other. On, the per-scene panel hides them and says how many, and the bulk download passes them over; scenes with nothing else are counted separately in its summary. |
| **Download all languages (bulk tasks)** | Off. The bulk download task fetches every language a release has instead of stopping at **Preferred languages**. No effect on the per-scene panel, which always lists everything. The bulk download refuses to run unless this is on or **Preferred languages** is set (`download_all: set "languages" or enable ...`). |
| **Replace existing captions (bulk tasks)** | Off. Governs unattended/bulk download paths only – the per-scene panel always warns, names the file, and requires a second *Overwrite* click before replacing anything on disk. |

**Enable phash generation in Stash** (Settings → Tasks → Generate →
Perceptual hashes). Without phash, only byte-identical files match, which
across different people's libraries is nearly never.

## What you see

- **Scene page → "Subtitles" section**: *Find subtitles* lists candidates
  with their evidence – **Exact match** (identical file, or the scene's own
  stash-box id – StashDB, FansDB, … – matching a release's, shown first and
  labelled with the reason "same StashDB scene" even when the fingerprints
  themselves differ, since the id identifies the scene across every
  encode; flagged **sync?** when the file is another one), **Different
  encode** (near phash, duration agrees; flagged **sync?** because timing
  may be off by a few seconds), **Possible match** (full-hash mode only;
  never auto-applied). A candidate carrying a stash-box id shows a
  "StashDB ↗" (or "FansDB ↗", …) link straight to that scene – rendered as a
  live link only when the release's stored endpoint is genuinely `http:` or
  `https:`; anything else (a malicious or corrupted node could hand back
  something else) shows as plain text instead. If hash-based lookup finds nothing at all, and the
  scene's title/filename was pushed with name metadata, a **Name match**
  candidate may appear instead – a title/filename score from the server,
  always offer-only regardless of how confident the server is, shown with
  its reasons so you can judge it yourself. The scene's date is sent along
  with a name-match query and, when the server has one on file for a
  candidate, shown as "dated YYYY-MM-DD" with a disagreement flagged among
  the reasons. Tracks show their language, license, and an **AI** badge
  when the subtitle was machine-generated (auto-detected server-side, not
  self-declared). A track also shows its **kind** – `cc`, `sdh`, `forced`,
  or the uploader's own short label for `other` – unless it's `default`,
  the unremarkable common case that gets no badge at all. The **Preferred
  languages** and **Preferred subtitle kind** settings sort each
  candidate's tracks so your preference comes first; every track still
  shows, unless **Skip machine-generated subtitles** is on – a preference sorts and preselects, it never hides
  anything you came to find.
- **Votes**: each track row shows its tallies – `↓<downloads> ▲<up>
  ▼<down>` – plus ▲/▼ buttons, shown whenever the server advertises the
  `votes` feature. ▲ casts an up-vote immediately; ▼ opens an inline
  reason picker (one of the five closed-vocabulary reasons, plus an
  optional 300-character note) with a confirm button. Re-voting on the
  same track replaces your previous vote rather than adding a second one.
  Needs an upload token (Settings above); without one the buttons are
  disabled with a "set an upload token to vote" tooltip. You cannot vote
  on your own upload – a mirror-imported track (no uploader) has no such
  restriction.
- **Preview** opens a few lines of a track with their times, shifted the way
  the download would be. Shown when the server advertises `preview`.
- **Fits / Doesn't fit** appear on a track made for another cut (feature
  `fit`) and report on that track and the release the local file matched.
  Other rows have no such pairing on the server.
- **Request** appears when nothing was found, or nothing in one of the
  **Preferred languages** (feature `requests`). The title is sent only with
  its box ticked, because the server shows it publicly.
- **Download** writes `<video stem>.<lang>.srt` next to the scene file and
  triggers a metadata scan when needed. Regional language tags lose their
  region in the filename (`pt-BR` → `.pt.srt`) because Stash only attaches
  bare ISO 639 subtags – the panel tells you when this happens. An
  existing caption file is never overwritten without an explicit
  *Overwrite* click – the panel names the file and says it will be
  replaced, and that click is the confirmation. One language is one
  sidecar, permanently: a caption filename can't carry a kind, so choosing
  a second kind for a language that already has a file on disk replaces
  it, and afterwards nothing on disk records which kind the file actually
  is (the warning says "a caption already exists for en", never which kind
  the existing one was). Choosing the wrong kind means clicking Overwrite
  again with the right one.
- **Push local subs**: a second button next to *Find subtitles*, shown
  only when this scene already has sidecar subtitles on disk **and** an
  upload token is set – the two things a push needs, so a button that
  appears is a button that will do something. Clicking it expands a small
  form: which sidecar to push – *all files* (default; each with the kind
  its filename says) or a single one, in which case a **kind** picker
  appears (pre-set from the filename; `other…` adds a label field) – and a
  *Push* button. It uploads with the same rules and the same name
  metadata as the library-wide task below, and reports what happened
  (uploaded / already there / skipped) in the panel. The disk check runs on the Stash machine,
  not in the browser, so it sees files a metadata scan hasn't picked up
  yet; suffix-less captions (`<stem>.srt`) are not counted, because the
  push skips them. Turn the button off entirely with the *Hide the
  per-scene push button* setting; the toggle applies to the next scene
  page you open, with no reload needed. The button carries a **kind**
  select: left on *auto-detect*, each sidecar's kind is inferred from its
  own filename suffix (below); choosing anything else overrides every
  sidecar this click pushes, all at once – picking `other` reveals a
  short label field next to it. The detector never looks at content, only
  the filename, and a server predating the `kinds` feature simply ignores
  whatever is picked here.
- **Send scene details**: a third button, offered whenever you have an
  upload token and the server advertises the capability. It tells the
  server what this scene *is* – title, date, studio, performers and
  stash-box ids, straight from Stash – and uploads no subtitle at all.
  This is the answer to "my library is well curated but I have nothing to
  contribute for this scene": the server may know your release only as a
  filename, and one click fixes that. Your scene's **filename is
  deliberately not sent**; this records what a scene is, and a filename is
  what a file is called. Nothing is ever sent automatically – not on a
  download, not on a search – because receiving a subtitle and telling a
  node what your library contains are two different things to agree to.
- **Scene cards** get a small **CC** badge when the server has subtitles
  for that scene. Badges for a whole wall resolve in one batched call; if
  the server is down they simply don't appear.

## Tasks

Settings → Tasks → **Plugin tasks**. Every task is safe to re-run.

- **Probe** – connectivity/diagnostics check; also reports the server's
  version and feature list (`GET /api/v1/version`), so you can tell an
  older node apart from a real connection failure. **A Probe that passes
  logs nothing at all**: its verdict is a result the plugin's own panel
  renders, not a log line. Only a *failing* Probe writes to the log. So an
  empty log after running it is the success case, not a missing message –
  do not go hunting in Settings → Logs for it.
- **Push subtitles (dry run)** – walks the library and reports which
  sidecar files *would* be uploaded. Needs no upload token: nothing is
  sent, so this works before you have an account.
- **Push subtitles** – uploads every sidecar subtitle in the library. See
  [below](#push-subtitles).
- **Download subtitles (dry run)** – reports which sidecars *would* be
  written, without downloading anything.
- **Download subtitles** – downloads across the whole library. See
  [below](#download-subtitles).
- **Contribute scene details (dry run)** – lists what would be sent,
  sending nothing. Needs no token.
- **Contribute scene details** – sends it, batched, for every scene Stash
  has anything to say about. Needs an upload token.

### Push subtitles

Uploads every sidecar subtitle in the library. To push a single scene
instead, use the *Push local subs* button on its page.

Needs an upload token (Settings above), and stops immediately without one
rather than failing file by file. Safe to re-run: the server reports a
duplicate instead of storing a second copy. Suffix-less captions
(`<stem>.srt`) and non-language suffixes are skipped, and the server
additionally rejects subtitles whose timing contradicts the video. See
[Limits and outages](#limits-and-outages) for what happens on a 429.

Each file's **kind** is inferred from a Plex/Emby-style filename suffix –
`.en.sdh.srt`, `.en.cc.srt`, `.en.forced.srt` – falling back to `default`
when there is none. This library-wide task has no per-file UI to ask
through, so it always infers rather than prompting; the per-scene *Push
local subs* form, pushing a single file, is the way to override one. `other` is
never inferred, since it needs a short label a filename can't carry.

Each upload carries whatever **name metadata** Stash reports for the scene
– title, filename stem, date, studio, performers. That is what later lets a
scene with no phash still turn up a **Name match** on someone else's
server; a scene missing a field simply pushes without it.

The scene's **stash-box ids** (StashDB, FansDB, …) go along too when Stash
has any, which is what lets **Exact match** rank a same-scene,
different-encode hit ahead of ordinary phash matching. Ids are filtered
before the push is sent: malformed ones are dropped, the list is capped at
five (the server's limit), and so is any id whose endpoint is missing from
the server's advertised `stash_endpoints` allow-list
(`GET /api/v1/version`). If anything was dropped, the plugin logs it once
for that scene.

### Download subtitles

Walks the whole library, looks each scene up through the batched
`/api/v1/lookup/batch` endpoint (many scenes per request, never one), and
writes a sidecar for the **Preferred languages** setting – or every
language the release has, if **Download all languages** is on. Anonymous,
like a single-scene download: no upload token needed.

A scene whose base-language caption already exists on disk is skipped
without a network round trip, unless **Replace existing captions** is on –
there is no per-file prompt in a library-wide task, so this setting is the
only say you get over replacing what is already there.

Matching stops at hash evidence (the same **Exact match**/**Different
encode**/**Possible match** levels the panel shows, plus the scene's own
stash-box id): the **Name match** fallback never runs here. It is
offer-only in the interactive panel for a reason – an unattended task
writing a file on a title/filename guess is exactly the failure that rule
exists to prevent. Unlike the panel, a stash-box identity match is also
held to the same duration gate as a hash match here: nobody is looking at
the delta to judge it, so an identity hit whose duration disagrees too much
is counted as no match instead of downloaded blind.

Safe to re-run (existing captions are left alone by default) and
`Stop`-able mid-run: cancelling lands between chunks, never mid-write, so
whatever was already written stays written and the reported counts are
exact for what actually happened. See
[Limits and outages](#limits-and-outages) for what happens on a 429.

Reports how many sidecars were written per language, plus scenes with no
match. Captions are read-only in GraphQL and only attach through a metadata
scan, so the task ends, also after a Stop, by starting one for the folders
it wrote to.

### Limits and outages

Every bulk task treats a request the server did not take the same way, so
that no scene is lost to it:

- **429**: waits exactly the server's `Retry-After`, or by a delay that
  doubles up to five minutes when an old server sends none.
- **502, 503, 504 or no answer**: waits by the same doubling delay, for up to
  ten minutes, provided the server has answered before in this run.
  Otherwise the address is probably wrong, and the task ends at once.
- **401**, a request that waited two hours, or an outage that lasts: the
  task ends with an error that says how far it got. Run it again to go on.

Each wait is logged at Info. A call from the scene page waits at most ten
seconds in total and then says when to try again.

### Contribute scene details

Neither contribute task uploads a subtitle – they tell the server what your
scenes *are*, nothing more. Scenes the server holds no release for come
back "not known" and are counted, not retried: a sweep over a large library
will legitimately name plenty of scenes a given node has never heard of,
and that is an answer rather than a failure.

Why bother: on the server, name metadata is *evidence* rather than a field,
and what a release displays is derived from everyone's evidence.
Contributing a scene you can identify improves what everybody else sees for
that scene, including people pulling subtitles for a completely different
encode of it. Entries carrying a stash-box id are worth the most – a node
can act on those without a moderator reviewing them first.

An older node without the capability refuses the whole run up front with
one message, rather than failing per batch.

## Finding scenes by subtitle

Filtering the library by which scenes *have* subtitles is Stash's own
feature rather than this plugin's: **Scenes → Filter → Captions**.

| Criterion | Shows |
|---|---|
| Captions *is not null* | Every scene with a subtitle attached. |
| Captions *is null* | Every scene with none. |
| Captions *equals* `pl` | Scenes with a Polish subtitle. |

The language values are the bare ISO 639 subtags Stash parsed off the
caption filenames – the same restriction the Download note above
describes, so a track downloaded as `pt-BR` filters as `pt`.

That filter reads library state, so a subtitle this plugin downloads
appears in it only once the metadata scan attaching it has finished:
until then the file is on disk but Stash holds no caption record to
filter on.

The filter and the **CC** badge answer different questions, and pairing
them is the point – filter to *Captions is null* for the scenes you have
nothing for, and the badges on that wall mark the ones the server can
fill. Saved, it stays a standing worklist.

## Subtitles from another cut

A scene sometimes matches a release whose subtitles were authored against a
*different* cut of the same video – someone trimmed a few seconds of dead
footage from the head, or re-encoded at another frame rate. The panel
offers those too, and says plainly which kind of match each one is:

| Badge | Meaning |
|---|---|
| *(none)* | Authored for this exact file. |
| `sync +3.08s` | Authored for another cut, and the server shifts it by that much on download – the file you get is already corrected. |
| `sync unknown` | Authored for another cut, and nobody has recorded how far out it is. Offered as-is; it may not line up. |
| `sync?` | A near-identical phash, not a recorded grouping. Sync may be off by a second or two. |

The first three are the important distinction. A subtitle that is silently
three seconds early looks identical to one that fits until you watch it,
which is exactly the failure this replaces – the old panel collapsed every
one of these into a single amber `sync?`.

Nothing with an unknown sync is ever downloaded on your behalf: it takes an
explicit click, because a subtitle that is quietly wrong is worse than one
that is obviously missing.

Note that a re-cut is invisible to fingerprinting. Stash's phash samples
frames at fixed fractions of the runtime, so trimming an intro shifts every
sample – two copies of one film can be 14 bits apart with no shared hash
block. These candidates reach you because the server *grouped* the
releases, not because the hashes matched.

## Where task output goes

Everything a task reports – Probe's verdict included – goes to Stash's own
log: **Settings → Logs** in the UI, and the Stash container's stdout. The
plugin never writes a log file of its own.

The exception is Probe: it reports through its result panel, not the log,
and says nothing when it passes (see Tasks above).

**Stash's log level decides whether you see any of it.** Stash drops
anything below the configured level before storing it, so an instance set
to `Warning` shows nothing logged at Info, and a task that ran perfectly
looks identical to one whose output vanished. If Probe seems to produce
nothing at all, check **Settings → Logging → Log Level** before assuming
the task failed.

What the plugin logs, and at which level:

| Level | What appears |
|---|---|
| Error | Probe could not reach the server or read its version – the one failure Probe exists to surface |
| Warning | Anything that silently degraded: a scene's phash was unparseable, stash ids were dropped, the name-match fallback was skipped or failed, a language was written as a bare subtag, a push or badge failed for one scene, a bulk task failed a track |
| Info | The running commentary of a task that is working: candidate counts, files written, per-file push results, the push and bulk-download summaries |

So a node at `Warning` still surfaces every failure and every silent
degrade; raising it to `Info` adds the detail of what a working task did.
Nothing the plugin considers a problem is Info-only.

Stash's log level is global, so raising it makes every other plugin more
verbose too.

## Troubleshooting

- **Nothing happens / no candidates ever**: run **Probe**. Then check the
  scene actually has an oshash (it always does after a scan) and ideally a
  phash.
- **Probe ran but printed nothing**: that is what success looks like – a
  passing Probe logs nothing and reports through its own panel instead.
  Raising the log level will not make it appear. A Probe that *failed*
  logs at Error and is visible at any level.
- **A caption downloaded but doesn't show in the player**: reload the page
  first; if it's still missing, check the panel's message – if a metadata
  scan was triggered, wait for it to finish. The plugin refuses up front to
  write filenames Stash can't attach, so a written file should always
  appear after the scan.
- **Everything the plugin logs shows as Error in Stash's log**: your
  plugin binary predates the log-envelope fix; update it.
- **Uploads fail with 429**: you hit the server's per-token upload budget;
  the operator can raise `MOANSUBS_UPLOAD_RATE_PER_HOUR` (MANUAL.md).
- **A bulk task logs "waiting ... for the moansubs server"**: normal
  progress, not a stuck task; see [Limits and outages](#limits-and-outages).
- **Against an old node**: the plugin checks `GET /api/v1/version` before
  trying the **Name match** fallback. A pre-0.2 node has no version
  endpoint at all (404), which is treated the same as a current node that
  simply doesn't list `"match"` in its features – either way the fallback
  is skipped with one log line ("server ... has no name matching; upgrade
  the node") instead of failing the search. Hash-based lookup, downloads,
  and uploads are unaffected; only the no-phash name fallback degrades.
