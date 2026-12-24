import { createElement as h, useEffect, useRef, useState } from "@cove/runtime/react";
import { extensionFetch } from "@cove/runtime/api";
import { useQueryClient } from "@cove/runtime/react-query";

const EXT = "/api/ext/com.anastylosis.moansubs/";
const ROOT = EXT + "videos/";

const LEVELS = {
  exact: ["Exact match", "good"],
  high: ["Different encode", "good"],
  offer: ["Possible match", "warn"],
  name: ["Name match", "warn"],
};

async function call(path, init) {
  const res = await extensionFetch(path, { timeoutMs: 120000, ...init });
  const body = await res.json().catch(() => null);
  if (res.ok && body) return body;
  const text =
    (body && body.error) ||
    (res.status === 403 ? "Your account may not do this." : "Cove answered with HTTP " + res.status + ".");
  throw Object.assign(new Error(text), { status: res.status });
}

const send = (path, method, body) =>
  call(path, { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });

function button(text, props) {
  return h("button", { type: "button", ...props, className: "moansubs-button " + (props.className || "") }, text);
}

function badge(text, kind, title) {
  return h("span", { key: text, className: "moansubs-badge moansubs-" + kind, title }, text);
}

// A measured shift, an estimated one and an unchecked track are three different promises.
function syncBadge(c) {
  if (c.sibling_of && c.sibling_offset_ms != null) {
    const s = (c.sibling_offset_ms >= 0 ? "+" : "") + (c.sibling_offset_ms / 1000).toFixed(2) + "s";
    return c.sibling_offset_source === "duration-delta"
      ? badge("sync ~" + s, "warn", "Made for another cut of this video. The shift is estimated from the lengths; nobody has checked it. Applied on download.")
      : badge("sync " + s, "good", "Made for another cut of this video. Somebody with both files measured the shift. Applied on download.");
  }
  if (c.sibling_of) return badge("sync unknown", "warn", "Made for another cut of this video, and nobody has checked the timing.");
  if (c.cross_release) return badge("sync?", "warn", "Timed for a different file of this video, so it may be off.");
  return null;
}

function stashLink(s) {
  let url;
  try {
    url = new URL(s.endpoint);
  } catch {
    return null;
  }
  if (url.protocol !== "https:" && url.protocol !== "http:") return null;
  const href = s.endpoint.replace(/\/graphql\/?$/, "") + "/scenes/" + encodeURIComponent(s.stash_id);
  return h("a", { key: href, href, target: "_blank", rel: "noopener noreferrer" }, url.host + " ↗");
}

const REASONS = [
  ["out_of_sync", "Out of sync"],
  ["wrong_content", "Wrong content"],
  ["wrong_language", "Wrong language"],
  ["low_quality", "Low quality"],
  ["spam", "Spam"],
];

function useVote(track) {
  const [counts, setCounts] = useState({ up: track.up, down: track.down, mine: 0 });
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [reason, setReason] = useState(REASONS[0][0]);
  const [text, setText] = useState("");

  async function cast(value) {
    setBusy(true);
    setError("");
    try {
      const res = await send(EXT + "tracks/" + track.id + "/vote", "PUT",
        { value, reason: value < 0 ? reason : null, note: value < 0 && text.trim() ? text.trim() : null });
      setCounts({ ...res, mine: value });
      setAsking(false);
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }

  // Pressing the same arrow again takes the vote back.
  const arrow = (sign, value, hint, onClick) => (hasToken) => button(sign, {
    key: sign,
    disabled: busy || !hasToken,
    "aria-pressed": counts.mine === value,
    "aria-label": hint,
    title: hasToken ? (counts.mine === value ? "Take the vote back" : hint) : "Voting needs an upload token; see Settings → Extensions.",
    onClick: counts.mine === value ? () => cast(0) : onClick,
  });
  return {
    counts,
    arrows: (hasToken) => [
      arrow("▲", 1, "Vote up", () => cast(1))(hasToken),
      arrow("▼", -1, "Vote down", () => setAsking(!asking))(hasToken),
    ],
    form: asking
      ? h("div", { className: "moansubs-line" },
          h("select", { className: "moansubs-input", "aria-label": "What is wrong with it", value: reason, onChange: (e) => setReason(e.target.value) },
            REASONS.map(([value, label]) => h("option", { key: value, value }, label))),
          h("input", { className: "moansubs-input", "aria-label": "Note", placeholder: "Note (optional)", maxLength: 300, value: text, onChange: (e) => setText(e.target.value) }),
          button("Vote down", { disabled: busy, onClick: () => cast(-1) }),
          button("Cancel", { onClick: () => setAsking(false) }))
      : null,
    error: error ? h("div", { className: "moansubs-note moansubs-bad", role: "status" }, error) : null,
  };
}

function clock(ms) {
  const s = Math.max(0, Math.floor(ms / 1000));
  const two = (n) => String(n).padStart(2, "0");
  const hours = Math.floor(s / 3600);
  return (hours ? hours + ":" + two(Math.floor(s / 60) % 60) : Math.floor(s / 60)) + ":" + two(s % 60);
}

function PreviewBox({ p }) {
  return h("div", { className: "moansubs-card moansubs-wide" },
    h("div", { className: "moansubs-muted" }, p.cues + " lines, " + clock(p.first_ms) + " to " + clock(p.last_ms)
      + ", longest gap " + Math.round(p.longest_gap_ms / 1000) + "s at " + clock(p.longest_gap_at_ms)),
    (p.sections || []).map((lines, i) => h("div", { key: i },
      i ? h("div", { className: "moansubs-muted" }, "…") : null,
      lines.map((l, j) => h("div", { key: j }, h("span", { className: "moansubs-muted" }, clock(l.start_ms) + "  "), l.text)))));
}

// Only for a subtitle made for another cut. One made for this very file has the "Out of sync" vote,
// and for a mere near-phash match the server has no pairing to attach a report to.
function FitLine({ path, c, hasToken }) {
  const [state, setState] = useState({ fits: c.sibling_fits, misfits: c.sibling_misfits, mine: 0 });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function report(value) {
    const next = state.mine === value ? 0 : value;
    setBusy(true);
    setError("");
    try {
      const res = await send(path + "/fit", "PUT", { releaseId: c.release.id, value: next });
      setState(next
        ? { ...res, mine: next }
        : { fits: Math.max(0, state.fits - (value > 0)), misfits: Math.max(0, state.misfits - (value < 0)), mine: 0 });
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }

  const choice = (text, value, hint) => button(text, {
    disabled: busy || !hasToken,
    "aria-pressed": state.mine === value,
    title: hasToken ? hint + " Press again to take it back." : "Saying whether it fits needs an upload token; see Settings → Extensions.",
    onClick: () => report(value),
  });
  return h("div", { className: "moansubs-line moansubs-wide" },
    h("span", { className: "moansubs-muted" },
      "in sync: " + state.fits + " yes, " + state.misfits + " no" + (c.sibling_verified ? " (confirmed)" : "")),
    choice("Fits", 1, "I watched it with this file, and it lines up."),
    choice("Doesn't fit", -1, "I watched it with this file, and it does not line up."),
    error ? h("div", { className: "moansubs-note moansubs-bad", role: "status" }, error) : null);
}

const baseLang = (lang) => String(lang).toLowerCase().split(/[-_]/)[0];

// The preferred languages that none of the candidates has, or null when there is nothing to ask for.
function wanted(result) {
  const found = new Set(result.candidates.flatMap((c) => (c.release.tracks || []).map((t) => baseLang(t.lang))));
  const missing = result.languages.filter((l) => !found.has(baseLang(l)));
  return result.candidates.length && !missing.length ? null : missing;
}

function RequestForm({ path, missing, hasToken }) {
  const [lang, setLang] = useState(missing[0] || "");
  const [title, setTitle] = useState(false);
  const [busy, setBusy] = useState(false);
  const [answer, setAnswer] = useState(null);

  async function ask() {
    setBusy(true);
    setAnswer(null);
    try {
      const r = await send(path, "POST", { lang, withTitle: title });
      const link = r.available && /^https?:/.test(r.url || "") ? r.url : null;
      setAnswer(r.available
        ? ["The server has one already" + (link ? ": " : "."), link && h("a", { key: "a", href: link, target: "_blank", rel: "noopener noreferrer" }, link)]
        : "Asked for " + r.lang + ". " + (r.people === 1 ? "You are the first." : r.people + " people want it."));
    } catch (e) {
      setAnswer(e.message);
    } finally {
      setBusy(false);
    }
  }

  return h("div", { className: "moansubs-card" },
    h("div", null, "Ask for a subtitle in another language, or for the first one. The server shows how many people want it."),
    h("div", { className: "moansubs-line" },
      h("input", { className: "moansubs-input", "aria-label": "Language", placeholder: "Language, such as en", maxLength: 35, value: lang, onChange: (e) => setLang(e.target.value) }),
      h("label", null,
        h("input", { type: "checkbox", checked: title, onChange: (e) => setTitle(e.target.checked) }),
        " Show this video's title publicly, so that people know what to look for"),
      button("Request", {
        disabled: busy || !hasToken || !lang.trim(), onClick: ask,
        title: hasToken ? undefined : "Asking needs an upload token; see Settings → Extensions.",
      })),
    answer ? h("div", { role: "status" }, answer) : null);
}

function TrackRow({ track, c, path, busy, can, voting, onDownload }) {
  const vote = useVote(track);
  const [preview, setPreview] = useState(null);
  const [failed, setFailed] = useState("");
  const [loading, setLoading] = useState(false);

  async function togglePreview() {
    setFailed("");
    if (preview) return setPreview(null);
    setLoading(true);
    try {
      setPreview(await call(path + "/preview?forRelease=" + (c.sibling_of ? c.release.id : 0)));
    } catch (e) {
      setFailed(e.message);
    } finally {
      setLoading(false);
    }
  }

  const kind = track.kind === "other" && track.kind_label ? track.kind_label : track.kind;
  return h("div", { className: "moansubs-track" },
    h("strong", null, track.lang),
    kind && kind !== "default" ? badge(kind, "plain", "Subtitle kind") : null,
    track.generated ? badge("AI", "plain", "Machine-generated; the quality varies more.") : null,
    h("span", { className: "moansubs-muted" },
      [track.license, "↓" + track.downloads, "▲" + vote.counts.up, "▼" + vote.counts.down, track.credited_to && "by " + track.credited_to]
        .filter(Boolean).join("  ")),
    h("div", { className: "moansubs-line moansubs-push" },
      voting && can("votes") ? vote.arrows(voting.hasToken) : null,
      can("preview") ? button("Preview", { disabled: loading, "aria-expanded": !!preview, onClick: togglePreview }) : null,
      button("Download", { disabled: busy, onClick: onDownload })),
    vote.form,
    vote.error,
    failed ? h("div", { className: "moansubs-note moansubs-bad", role: "status" }, failed) : null,
    c.sibling_of && voting && can("fit") ? h(FitLine, { path, c, hasToken: voting.hasToken }) : null,
    preview ? h(PreviewBox, { p: preview }) : null);
}

function CandidateCard({ c, path, busy, can, voting, onDownload }) {
  const [label, kind] = LEVELS[c.confidence] || LEVELS.offer;
  const facts = [
    c.hamming_distance >= 0 && "phash distance " + c.hamming_distance,
    "length " + (c.duration_delta_ms >= 0 ? "+" : "") + (c.duration_delta_ms / 1000).toFixed(1) + "s",
    c.date && "dated " + c.date,
  ].filter(Boolean).join(", ");
  return h("div", { className: "moansubs-card" },
    h("div", { className: "moansubs-line" }, badge(label, kind), syncBadge(c), h("span", { className: "moansubs-muted" }, facts)),
    c.release.title ? h("div", null, c.release.title) : null,
    c.reasons && c.reasons.length
      ? h("div", { className: "moansubs-muted" }, c.reasons.map((r) => (r.startsWith("date mismatch") ? "⚠ " + r : r)).join(", "))
      : null,
    h("div", { className: "moansubs-line" }, (c.release.stash_ids || []).map(stashLink)),
    (c.release.tracks || []).map((t) =>
      h(TrackRow, { key: t.id, track: t, c, path: path + "/" + t.id, busy, can, voting, onDownload: () => onDownload(t.id, c.sibling_of ? c.release.id : 0) })));
}

const KINDS = ["default", "cc", "sdh", "forced", "other"];

function PushForm({ files, busy, onPush }) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState("default");
  const [label, setLabel] = useState("");
  const pick = (value) => {
    setName(value);
    setKind((files.find((f) => f.name === value) || {}).kind || "default");
  };
  return h("div", { className: "moansubs-card" },
    h("select", { className: "moansubs-input", "aria-label": "File", value: name, onChange: (e) => pick(e.target.value) },
      h("option", { value: "" }, "All files, with the kind from their names"),
      files.map((f) => h("option", { key: f.name, value: f.name }, f.name + " (" + f.lang + ", " + f.kind + ")"))),
    h("div", { className: "moansubs-line" },
      name
        ? h("select", { className: "moansubs-input", "aria-label": "Kind", value: kind, onChange: (e) => setKind(e.target.value) },
            KINDS.map((k) => h("option", { key: k, value: k }, "kind: " + k)))
        : null,
      name && kind === "other"
        ? h("input", { className: "moansubs-input", "aria-label": "Label", placeholder: "Label", maxLength: 40, value: label, onChange: (e) => setLabel(e.target.value) })
        : null,
      button("Push", {
        disabled: busy,
        onClick: () => onPush(name ? { file: name, kind, kindLabel: kind === "other" ? label : null } : {}),
      })));
}

const list = (parts, notes) => parts.filter(Boolean).join(", ") + (notes.length ? " – " + notes.join("; ") : "");

function SubtitlesTab({ entityId }) {
  const queries = useQueryClient();
  const [result, setResult] = useState(null);
  const [busy, setBusy] = useState("");
  const [note, setNote] = useState(null);
  const [share, setShare] = useState(null);
  const [pushing, setPushing] = useState(false);
  const shown = useRef(entityId);

  useEffect(() => {
    shown.current = entityId;
    setResult(null);
    setNote(null);
    setBusy("");
    setShare(null);
    setPushing(false);
    refreshShare();
    return () => { shown.current = null; };
  }, [entityId]);

  // Somebody who may not share gets a 403 here, and then no buttons.
  function refreshShare() {
    const video = entityId;
    call(ROOT + video + "/share").then((s) => { if (shown.current === video) setShare(s); }, () => {});
  }

  // Cove can move on to another video while a request runs; its answer is then dropped.
  async function run(what, action) {
    const video = entityId;
    const here = () => shown.current === video;
    setBusy(what);
    setNote(null);
    try {
      await action(here);
    } catch (e) {
      if (here()) setNote({ kind: "bad", text: e.message, retry: e.retry });
    } finally {
      if (here()) setBusy("");
    }
  }

  const search = () => run("search", async (here) => {
    const res = await call(ROOT + entityId + "/subtitles");
    if (here()) setResult(res);
  });

  const download = (track, forRelease, overwrite) => run("download", async (here) => {
    let res;
    try {
      res = await call(ROOT + entityId + "/subtitles/" + track + "?forRelease=" + forRelease + "&overwrite=" + !!overwrite, { method: "POST" });
    } catch (e) {
      if (e.status === 409) e.retry = () => download(track, forRelease, true);
      throw e;
    }
    let text = "Saved " + res.path + ".";
    if (res.lang_normalized) text += " Saved as \"" + res.lang + "\", because the file name cannot hold a region.";
    if (res.offset_ms) text += " Shifted by " + (res.offset_ms / 1000).toFixed(2) + "s to fit this file.";
    if (!res.scan_job_id) text += " The rescan did not start: rescan the video to see the subtitle.";
    else if (await attached(res.scan_job_id, here)) queries.invalidateQueries({ queryKey: ["video", entityId] });
    else text += " Cove is still scanning; the subtitle shows up when it is done.";
    if (here()) {
      setNote({ kind: "good", text });
      refreshShare();
    }
  });

  const push = (choice) => run("push", async (here) => {
    const r = await send(ROOT + entityId + "/push", "POST", choice);
    const text = list([
      r.uploaded && r.uploaded + " uploaded", r.duplicates && r.duplicates + " already there",
      r.skipped && r.skipped + " skipped", r.errors && r.errors + " failed",
      !(r.uploaded || r.duplicates || r.skipped || r.errors) && "Nothing to push",
    ], r.notes);
    if (here()) setNote({ kind: r.errors ? "bad" : "good", text });
  });

  const sendDetails = () => run("details", async (here) => {
    const r = await send(ROOT + entityId + "/details", "POST");
    const text = r.errors ? "The server refused the details."
      : r.recorded ? "Sent. The server has this video's details on record from your account."
      : r.unknown ? "Sent, but this server has no subtitles for your file, so there was nothing to attach the details to."
      : r.skipped ? "Nothing to send: Cove has no title, date, studio, performers or stash-box id for this video."
      : "Sent. The server knew all of it already.";
    if (here()) setNote({ kind: r.errors ? "bad" : "good", text: list([text], r.notes) });
  });

  const can = (name) => !!result && result.features.includes(name);
  const missing = result && share && can("requests") ? wanted(result) : null;
  const hidden = result ? result.hidden_generated : 0;
  return h("div", { className: "moansubs" },
    h("div", { className: "moansubs-line" },
      h("button", { type: "button", className: "moansubs-button", disabled: !!busy, onClick: search },
        busy === "search" ? "Searching…" : result ? "Search again" : "Find subtitles"),
      share && share.files.length
        ? button("Push local subs", { disabled: !!busy, "aria-expanded": pushing, title: "Upload the subtitles next to this video", onClick: () => setPushing(!pushing) })
        : null,
      share && share.details
        ? button("Send video details", {
            disabled: !!busy, onClick: sendDetails,
            title: "Tell the server this video's title, date, studio, performers and stash-box ids. No subtitle is uploaded.",
          })
        : null,
      busy === "push" || busy === "details" ? h("span", { className: "moansubs-muted" }, "Sending…") : null,
      busy === "download" ? h("span", { className: "moansubs-muted" }, "Downloading…") : null),
    note
      ? h("div", { className: "moansubs-note moansubs-" + note.kind, role: "status" }, note.text,
          note.retry ? h("button", { type: "button", className: "moansubs-button", onClick: note.retry }, "Replace it") : null)
      : null,
    pushing && share ? h(PushForm, { files: share.files, busy: !!busy, onPush: push }) : null,
    result && !result.phash_known
      ? h("div", { className: "moansubs-note" }, "This video has no phash, so subtitles made for another encode are hard to find. Generate phashes in Cove to find more.")
      : null,
    hidden ? h("div", { className: "moansubs-muted" }, hidden + " machine-generated " + (hidden === 1 ? "track" : "tracks") + " hidden by your setting.") : null,
    result && !result.candidates.length ? h("div", { className: "moansubs-muted" }, "No subtitles found for this video.") : null,
    result
      ? result.candidates.map((c, i) =>
          h(CandidateCard, { key: c.release.id + "-" + c.sibling_of + "-" + i, c, busy: !!busy, can, onDownload: download,
            path: ROOT + entityId + "/subtitles", voting: share ? { hasToken: share.has_token } : null }))
      : null,
    missing ? h(RequestForm, { key: entityId, path: ROOT + entityId + "/request", missing, hasToken: share.has_token }) : null);
}

const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

async function attached(job, here) {
  for (let i = 0; i < 40 && here(); i++) {
    const res = await extensionFetch("/api/jobs/" + job).catch(() => null);
    if (res && res.ok) {
      const { status } = await res.json();
      if (status === "completed") {
        // Cove answers a repeated GET from a one-second cache that a scan does not clear.
        await sleep(1200);
        return true;
      }
      if (status === "failed" || status === "cancelled") return false;
    }
    await sleep(500);
  }
  return false;
}

// One request for a whole page of cards, not one for each.
const badges = new Map(); // video id -> promise of its status
let waiting = [];

function badgeFor(id) {
  if (!badges.has(id))
    badges.set(id, new Promise((done) => {
      if (!waiting.length) setTimeout(flushBadges, 400);
      waiting.push({ id, done });
    }));
  return badges.get(id);
}

async function flushBadges() {
  const all = waiting;
  waiting = [];
  for (let i = 0; i < all.length; i += 100) {
    const part = all.slice(i, i + 100);
    // A server that is away must not get in the way of browsing.
    const found = await send(EXT + "badges", "POST", part.map((w) => w.id)).catch(() => ({}));
    part.forEach((w) => w.done(found[w.id]));
  }
}

function CardBadge({ video }) {
  const [status, setStatus] = useState(null);
  const id = video && video.id;
  useEffect(() => {
    let here = true;
    setStatus(null);
    if (id) badgeFor(id).then((s) => { if (here) setStatus(s); });
    return () => { here = false; };
  }, [id]);
  if (!status || !status.matches) return null;
  return h("div", { className: "moansubs-cardbadge" }, badge("Subtitles", status.best === "exact" ? "good" : "warn",
    status.best === "exact" ? "MoanSubs has subtitles for this video." : "MoanSubs has subtitles for another encode of this video."));
}

function AccountPanel() {
  const [hasToken, setHasToken] = useState(null);
  const [token, setToken] = useState("");
  const [note, setNote] = useState(null);
  useEffect(() => {
    call(EXT + "account").then((a) => setHasToken(a.has_token), (e) => setNote({ kind: "bad", text: e.message }));
  }, []);

  async function save(value) {
    try {
      const a = await send(EXT + "account", "PUT", { token: value });
      setHasToken(a.has_token);
      setToken("");
      setNote({ kind: "good", text: a.has_token ? "Token saved." : "Token removed." });
    } catch (e) {
      setNote({ kind: "bad", text: e.message });
    }
  }

  return h("div", { className: "moansubs" },
    h("div", { className: "moansubs-muted" },
      "Sharing, voting and asking for subtitles need the upload token of a MoanSubs account; finding and downloading do not. "
      + "Everyone who may download here then uses that account. The token is not shown again."),
    h("div", { className: "moansubs-line" },
      h("input", {
        className: "moansubs-input", type: "password", autoComplete: "off", "aria-label": "Upload token",
        placeholder: hasToken ? "A token is set" : "Upload token", value: token, onChange: (e) => setToken(e.target.value),
      }),
      button("Save", { disabled: !token.trim(), onClick: () => save(token) }),
      hasToken ? button("Remove", { onClick: () => save(null) }) : null),
    note ? h("div", { className: "moansubs-note moansubs-" + note.kind, role: "status" }, note.text) : null);
}

export default { components: { SubtitlesTab, CardBadge, AccountPanel } };
