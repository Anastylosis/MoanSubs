# Browsing and registering

The website works without Stash or Cove and without an account for anything that
doesn't involve uploading or voting.

## Browse and search

- **Browse** lists every release that has a title, newest first. Filter by
  language, or change the order to most downloaded, best rated or release
  date.
- **Studios** and **performers** have their own lists, linked from Browse,
  and every studio and performer name on a release page leads to the rest of
  their releases.
- **Search** matches words against stored titles, filenames, studios, and
  performers – a few distinctive words beat pasting a whole filename.
- **Only with a human-made subtitle**, on both, leaves out releases whose
  subtitles are all machine-made.

Either one takes you to a **release page**, which lists that release's
subtitle tracks with a **Download .srt** link next to each one – no
account needed to download.

**Preview**, beside it, shows a few lines from near the start, the middle and
the end, how many lines there are, when the last one ends and the longest
stretch without text. It is enough to spot the wrong scene, the wrong
language or an unfinished file. It can't tell you whether the timing fits
your copy: the site never sees your video.

## Fixing a subtitle

Found a typo or a line that's off? **Suggest a fix** beside a subtitle opens
its text for editing (you need an account). **Check my changes** shows what
would change; nothing is published until you confirm. Your version then
becomes the one everyone gets, and votes and downloads carry over.

Fixes are meant to stay small. If too much changes, or if you only moved the
timing of the whole file, the page offers to add yours as a separate
subtitle instead.

Every earlier version stays listed under the subtitle, with what changed
each time. **Put back** makes an old version current again, so a bad change
is one click to undo.

Your account page lists your uploads that someone else has changed since.
**Manage** beside an upload lets you correct its kind or credit, or withdraw
it.

## Asking for a subtitle

**Requests** lists videos people want subtitles for. With an account you can
add yourself to one with **I want this too**, or answer it with **Upload it**.

To ask for another language of something already here, use **Need another
language?** on its release page. For a video the site doesn't know yet, use
MoanDrop: it offers to ask when it finds nothing. The title you give is
public. Your account page shows when a subtitle arrives; no emails are sent.

## Registering

Click **Create one** on the front page, or go to `/register`. All it
asks for is a name and a password:

- No email is collected anywhere.
- Your name is **public** – it appears on your profile page, on the
  subtitles you upload with "credit me", and in any mirror of this
  database. Deleting your account removes it from this site; mirrors that
  already copied it keep it.
- On an invite-only node, registration also asks for an invite code –
  get one from an existing member or the operator.

After registering, your account page (`/me`) shows your **API token**
once on the registration page and always after that on `/me` – paste it
into the **Upload token** setting of the Stash plugin or the Cove extension if you want to push or
vote from there too. The same login also lets you upload and vote
straight from the website; see [Uploading from the browser](upload.md)
and [Votes and stash-box](votes-and-stashbox.md).

## Deleting your account

**Delete account** at the bottom of `/me` asks for your password once more
and then removes the account for good: name, password, API token,
sessions, votes, fit reports, stash-box keys and invite codes. Subtitles
you uploaded stay on the site without your name. Dumps published before
the deletion may still carry your name on uploads you marked "credit me";
those copies can't be recalled.
