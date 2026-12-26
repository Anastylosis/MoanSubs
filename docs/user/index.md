# What this is

moansubs is a shared subtitle database for [Stash](https://github.com/stashapp/stash)
and [Cove](https://yourcove.net) libraries. Someone subtitles a scene once; everyone else who has that scene
gets the subtitle too – even though their copy is a different encode with a
completely different filename.

That works because subtitles here are matched to the **video itself**, not
its name. Stash and Cove already compute a fingerprint for every scene – a cheap
file-identity hash (`oshash`) and, once you turn it on, a *perceptual* hash
(`phash`) that survives re-encoding. moansubs keys subtitles on those
fingerprints, so a re-rip, a different container, or a renamed file still
finds the same subtitles.

Every subtitle in the catalogue is released under
[CC0](https://creativecommons.org/publicdomain/zero/1.0/) – public domain,
no attribution required, do what you like with it. Using the site to search
or download costs nothing and needs no account.

## Four doors, one catalogue

- **The Stash plugin** adds a Subtitles panel to every scene page, plus a
  badge on scene cards that already have something. This is the easiest way
  in if you use Stash – see [Installing the plugin](stash/install.md).
- **The Cove extension** does the same on Cove's video pages: a Subtitles
  tab, badges on the cards, and jobs for a whole library. See
  [Cove extension](cove.md).
- **MoanDrop** is a desktop app – a drag-and-drop window plus a
  command-line tool – for everyone else: no Stash or Cove, no account needed
  just to find and download. See
  [Installing MoanDrop](desktop/index.md).
- **The website** lets you browse, search, upload, and vote without Stash,
  Cove or MoanDrop open at all – useful from a phone, or for a file nothing
  else has scanned yet. See [Browsing and registering](web/index.md).

Download something through any of the four and it's there through the
others too – they're all windows onto the same server.
