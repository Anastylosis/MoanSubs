# Cove extension

Adds a **Subtitles** tab to the video page in [Cove](https://yourcove.net).
It needs Cove 1.9.0 or later.

## Installing

1. Copy the link to `com.anastylosis.moansubs-<version>.zip` from the
   [latest release](https://github.com/Anastylosis/MoanSubs/releases/latest).
2. In Cove, open **Settings → Extensions → Discover**, then the three-dot menu
   and **Install from URL…**. With the ZIP already downloaded, use **Install
   from ZIP…** instead.
3. Cove warns about an unverified extension, as it does for every one that is
   not from its own registry. Confirm to install.

One ZIP fits every platform Cove runs on.

## Before you search

- **Generate phashes in Cove.** Two people rarely have byte-identical files, so
  the phash is what finds most subtitles. Phashes made by Cove older than 1.6.0
  can be a few bits off; generate them again, with overwriting on.
- **Cove has to be able to write to the media folder.** The subtitle is saved
  next to the video. With a read-only mount you can search, but not download.

## Finding a subtitle

Open a video, choose the **Subtitles** tab and press **Find subtitles**. Nothing
is sent before that. Each result says why it was offered:

| Label | Meaning |
|---|---|
| Exact match | The same file, or the same scene by its stash-box id |
| Different encode | The same video in another file |
| Possible match | Probably the same video; check the timing |
| Name match | Only the names agree |

A **sync** label means that the subtitle was timed for another file.

**Download** saves `<video>.<language>.srt` and has Cove rescan that one video.
A subtitle that is already there is replaced only if you confirm it.

Downloading needs Cove's permissions to write files and to scan the library.
Searching needs only the permission to see the video.

## Settings

Under **Settings → Extensions**, on MoanSubs:

- **MoanSubs server URL**: empty means the public node.
- **Preferred languages** and **Preferred subtitle kind** sort the tracks. They
  never hide one.
- **Hide machine-generated subtitles** does hide them, and says how many.
- **Full-hash lookup** finds looser matches, but shows the server operator the
  exact fingerprints of your files.

Every signed-in user of your Cove can read these settings.
