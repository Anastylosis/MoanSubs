# Cove extension

Adds a **Subtitles** tab to the video page in [Cove](https://yourcove.net), a badge
to the video cards, and jobs for the whole library.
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

Open a video, choose the **Subtitles** tab and press **Find subtitles**. Each result says why it was offered:

| Label | Meaning |
|---|---|
| Exact match | The same file, or the same scene by its stash-box id |
| Different encode | The same video in another file |
| Possible match | Probably the same video; check the timing |
| Name match | Only the names agree |

A **sync** label means that the subtitle was timed for another file.

**Preview** shows a few lines from the start, middle and end, with the times you
would get, the number of lines and the longest gap. It saves nothing.

**Download** saves `<video>.<language>.srt` and has Cove rescan that one video.
A subtitle that is already there is replaced only if you confirm it.

## Badges on the cards

A **Subtitles** badge on a video card says that the server has some: green for
the same file, orange for another encode. For this, the extension looks up the
videos on every page of cards you open. It sends the same shortened fingerprints
as a search, never whole ones, and no names.

## Asking for a subtitle

When nothing is found, or nothing in one of your preferred languages, a form under
the results lets you ask for it. The website's **Requests** page then lists the
video, with the number of people who want it.

That page is public. The video's title is shown there only if you tick the box;
without it, people see "Untitled video" and the length, which tells them little.
If the server has a
subtitle in that language already, you get a link to it instead.

## Sharing and voting

These and asking for a subtitle need an account on the server. Copy its upload token from the website's
`/me` page to **Settings → Extensions → MoanSubs account**. The Subtitles tab
then has:

- **Push local subs**: uploads the subtitle files next to the video, all of them
  or one with a kind you choose. Their names need a language, such as
  `video.en.srt` or `video.en.sdh.srt`, and the text has to be UTF-8.
- **Send video details**: tells the server the title, date, studio, performers
  and stash-box ids. No subtitle is uploaded.
- **▲** and **▼** on each subtitle. Press the same arrow again to take the vote
  back. You cannot vote on your own uploads.
- **Fits** and **Doesn't fit** on a subtitle made for another cut: say it once you
  have watched it with your file, and the next person sees the count. For one made
  for your own file, vote it down with **Out of sync** instead.

There is one token for the whole Cove: everyone who may download does all of
this with that account.

## Jobs for the whole library

Under **Settings → Extensions**, on MoanSubs. Each one but the first also has a
dry run, which only reports. The result is in Cove's job list, with a few
examples in its log.

| Job | What it does |
|---|---|
| Check the connection | Asks the server for its version |
| Download subtitles | Gets subtitles in your preferred languages, then rescans the videos that got one |
| Push subtitles | Uploads every subtitle file; safe to repeat |
| Send video details | Sends the details of every video |

The bulk download only trusts fingerprints and stash-box ids, and only when the
lengths agree within a second. Names need you to look, so it never uses them.

### When the server limits you

Every server limits how much one account or address may send in a given time, and
a big library goes over that. The jobs then wait for as long as the server asks and
go on; no video is left out. A default server takes 30 new uploads an hour, so the
first push of a few hundred subtitles runs for many hours.

You can stop a job and run it again later. What the server already has is not
counted against the limit, so it quickly gets back to where it was.

A server that is restarting is waited for as well, up to ten minutes. If it stays
away, or keeps refusing for two hours, the job fails and says how far it got.

## Who may do what

| | Needs in Cove |
|---|---|
| Search, preview | permission to see the video |
| Badges | permission to see all videos |
| Download, share, vote, ask for a subtitle, say whether one fits | permissions to write files and to scan the library |
| Token, settings, jobs | permission to configure extensions |

## Settings

Under **Settings → Extensions**, on MoanSubs:

- **MoanSubs server URL**: empty means the public node.
- **Preferred languages** and **Preferred subtitle kind** sort the tracks. They
  never hide one.
- **Hide machine-generated subtitles** does hide them, and says how many.
- **Full-hash lookup** finds looser matches, but shows the server operator the
  exact fingerprints of your files. Badges and jobs never use it.
- **Hide the sharing buttons** leaves them out of the tab.
- **Download all languages** and **Replace existing subtitles** change only the
  bulk download. Without the first one, it needs preferred languages.

Every signed-in user of your Cove can read these settings. The token is not one
of them: only those who may configure extensions can get at it.
