# How matching works

## Why not by title

Existing subtitle databases key on *titles*: you look up "The Matrix
(1999)", you get subtitles for The Matrix. That machinery does not work
for a Stash library. The content has no IMDb id, filenames are whatever
the person who made the file decided, and two people with the same scene
usually have two files that share neither name nor byte length.

Stash already computes exactly what's needed to fix that. Every scene
carries an `oshash` (a cheap file-identity hash) and, once you enable it,
a `phash` – a *perceptual* hash of the video's frames. A phash survives
re-encoding: the same scene at a different bitrate, resolution, or
container produces a hash a few bits away from the original, not a
different one. moansubs keys subtitles on those fingerprints, so matching
is on **content, not names**.

The practical consequence: your library and a stranger's library have
almost no filenames in common and essentially zero byte-identical files,
but they have the same *scenes*. That's the overlap moansubs trades on.

## A lookup

A lookup returns candidates with the evidence attached, strongest first.
Downloading is always your click – what the level changes is how much the
plugin vouches for a candidate before you make it.

| Level | Evidence | Means | Shown as |
|---|---|---|---|
| **0** | stash-box id (StashDB, FansDB, …) | The same *scene*, identified across every encode – ahead of hash matching, because an id is an identity, not a fingerprint | Exact match |
| **1–3** | `oshash` exact, or `phash` within Hamming 4 **and** duration within 1s | A byte-identical file, or the same content in a different encode | Exact match / Different encode |
| **4** | `phash` Hamming ≤8 with duration within 5s, when not already an exact-level match | Probably the same content, but timing may drift | Possible match |
| **5** | title/filename token score | This scene has no phash at all – the last-resort fallback | Name match |

Anything from a different encode is flagged **sync?**, since the timing was
cut against someone else's file. Level 4 only appears in full-hash mode,
where the wider fuzzy radius is available. Level 5 runs only when
hash-based lookup found nothing whatsoever, and stays offer-only
*regardless* of how confident the server is: a server saying CONFIRMED
there means "the name evidence is strong", not "this is the same file".
Scoring lives in the shared
[subtitlematch](https://github.com/Anastylosis/subtitlematch) module.

**Lookups are bucketed by default.** The client sends short hash prefixes
and 13-bit hash blocks, gets back candidate buckets, and does the real
matching locally – the server never needs your full fingerprints. This is
the lookup *mechanism*, not a privacy guarantee: [API.md](../API.md) states
exactly what it does and does not leak. Separately, and regardless of that
setting, the scene's own stash-box ids (level 0) go along on every lookup –
they identify the scene exactly, by design, since that's what makes them
stronger evidence than any fingerprint.

```
┌────────────┐   bucketed lookup, download, push   ┌───────────────┐
│   Stash    │  ────────────────────────────────►  │   moansubs    │
│  + plugin  │  ◄────────────────────────────────  │  server + DB  │
└────────────┘        candidates + evidence        └───────────────┘
   matching happens here ─┘
```
