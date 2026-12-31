# What a node does

Besides answering the plugin, the Cove extension and MoanDrop.

## With an upload

- **Nothing is stored raw.** Every upload is parsed and re-rendered, which
  is what makes sanitization meaningful rather than advisory.
- **Machine-generated subtitles are detected, not self-declared.** The
  server looks for [Scriptorium](https://github.com/Anastylosis/Scriptorium)
  provenance markers in the raw bytes *before* sanitization strips them,
  and labels the track accordingly no matter what the uploader claimed.
- **Timing is sanity-checked** against the release's duration; a subtitle
  whose cues contradict the video is rejected.
- **Tracks carry a kind** – `default`, `cc`, `sdh`, `forced`, or `other`
  with a short label – naming what a track *is*, not how good it is.
  Declared, not enforced: trusted from the uploader (or corrected by a
  moderator) the same way license is, never forced from detection the way
  the AI flag above is.
- **Quality is settled by voting, not curation.** Any account can up- or
  down-vote a track it didn't upload; a down-vote must pick a reason (out
  of sync, wrong content, wrong language, low quality, spam). The resulting
  score is the default ordering – human before machine-generated, then by
  score, then downloads – so the best-regarded subtitle for a release
  surfaces on its own. Enough net downvotes, or a single `spam` vote, flags
  a track for an operator.

See [MANUAL.md](../MANUAL.md) for the upload pipeline and moderation tools.

## On the web, and for operators

- **Web catalogue.** `/browse`, `/search`, `/release/{id}` and `/u/{name}`
  give the node a browsable face for releases that have name metadata. Kept
  out of search engines by default (`MOANSUBS_INDEXABLE=true` opts in).
- **Browser upload.** `/upload` takes a subtitle when the plugin isn't
  handy. Pointing it at the *video* file computes `oshash` and probes
  duration in the browser – the video is never uploaded, and never even
  read in full, since oshash only needs its first and last 64 KiB. If the
  browser can decode the container it also approximates the phash the way
  Stash does; expect a few bits of drift from ffmpeg's value, which is
  well inside what matching tolerates. A kind dropdown lets you label the
  subtitle – `default`, `cc`, `sdh`, `forced`, or `other` with a custom
  label – and the server suggests `sdh` if it detects bracketed sound cues,
  musical notes, or speaker labels, a choice you can override.
- **Stash-box lookups.** "Find on stash-box" on `/upload` and a release
  page fills in title/date/studio/performers/id from a stash-box you have
  a personal key for – set on `/me`, one endpoint at a time; the node
  never holds a key of its own (SECURITY.md). Results are shown for
  review, never saved silently. An operator can catch a whole corpus up
  with `moansubs stashbox backfill`, using their own key for that one run.
- **Works.** Releases that are the same video cut differently can be
  grouped, so each offers the others' subtitles with the timing shift
  needed to fit – the case fingerprinting cannot see, because a trimmed
  intro moves every frame Stash samples.
- **Mirroring.** `moansubs dump` writes every non-withdrawn release and
  track as gzip JSONL; `moansubs import` reads it into another node,
  matching by `oshash` and skipping what it already has, so re-running is
  always safe. A mirror inherits the same notice-and-takedown obligations
  as the node it copies ([TAKEDOWN.md](../TAKEDOWN.md)).
- **Contact.** `/contact` publishes the operator's address and the
  takedown procedure; it is a 404 until `MOANSUBS_CONTACT_EMAIL` (or
  `MOANSUBS_CONTACT=true`) is set, so an unconfigured node never serves a
  hollow page for crawlers to cache.
- **Terms and privacy.** `/terms` and `/privacy` are always served and
  linked from every page's footer. The privacy page is rendered from the
  node's own configuration (age gate, session lifetime, analytics,
  contact), so a self-hosted node never claims what it doesn't do. Neither
  names a legal entity, jurisdiction or log retention period; an operator
  who needs those adds them in a fork.
- **Removal requests.** Every release page carries a per-track, anonymous
  removal-request form – no account needed, since the rights-holder or the
  person depicted is exactly the party least likely to have one
  ([TAKEDOWN.md](../TAKEDOWN.md)).

## Age gate

Every human page – not the API, not a download – sits behind a one-click
18+ interstitial, with an RTA label in the page head so parental-control
filters can block the site directly. This is a click-through baseline,
**not** age or identity verification: no ID, no face check, nothing
collected beyond a cookie recording that someone clicked through. An
operator in a jurisdiction that requires real verification needs a
third-party provider in front of this node. `MOANSUBS_AGE_GATE=false`
turns the interstitial off for an operator handling it another way.
