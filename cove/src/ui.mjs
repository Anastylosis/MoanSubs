import { createElement as h, useEffect, useRef, useState } from "@cove/runtime/react";
import { extensionFetch } from "@cove/runtime/api";
import { useQueryClient } from "@cove/runtime/react-query";

const ROOT = "/api/ext/com.anastylosis.moansubs/videos/";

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

function TrackRow({ track, busy, onDownload }) {
  const kind = track.kind === "other" && track.kind_label ? track.kind_label : track.kind;
  return h("div", { className: "moansubs-track" },
    h("strong", null, track.lang),
    kind && kind !== "default" ? badge(kind, "plain", "Subtitle kind") : null,
    track.generated ? badge("AI", "plain", "Machine-generated; the quality varies more.") : null,
    h("span", { className: "moansubs-muted" },
      [track.license, "↓" + track.downloads, "▲" + track.up, "▼" + track.down, track.credited_to && "by " + track.credited_to]
        .filter(Boolean).join("  ")),
    h("button", { type: "button", className: "moansubs-button moansubs-push", disabled: busy, onClick: onDownload }, "Download"));
}

function CandidateCard({ c, busy, onDownload }) {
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
      h(TrackRow, { key: t.id, track: t, busy, onDownload: () => onDownload(t.id, c.sibling_of ? c.release.id : 0) })));
}

function SubtitlesTab({ entityId }) {
  const queries = useQueryClient();
  const [result, setResult] = useState(null);
  const [busy, setBusy] = useState("");
  const [note, setNote] = useState(null);
  const shown = useRef(entityId);

  useEffect(() => {
    shown.current = entityId;
    setResult(null);
    setNote(null);
    setBusy("");
    return () => { shown.current = null; };
  }, [entityId]);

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
    if (here()) setNote({ kind: "good", text });
  });

  const hidden = result ? result.hidden_generated : 0;
  return h("div", { className: "moansubs" },
    h("div", { className: "moansubs-line" },
      h("button", { type: "button", className: "moansubs-button", disabled: !!busy, onClick: search },
        busy === "search" ? "Searching…" : result ? "Search again" : "Find subtitles"),
      busy === "download" ? h("span", { className: "moansubs-muted" }, "Downloading…") : null),
    note
      ? h("div", { className: "moansubs-note moansubs-" + note.kind, role: "status" }, note.text,
          note.retry ? h("button", { type: "button", className: "moansubs-button", onClick: note.retry }, "Replace it") : null)
      : null,
    result && !result.phash_known
      ? h("div", { className: "moansubs-note" }, "This video has no phash, so subtitles made for another encode are hard to find. Generate phashes in Cove to find more.")
      : null,
    hidden ? h("div", { className: "moansubs-muted" }, hidden + " machine-generated " + (hidden === 1 ? "track" : "tracks") + " hidden by your setting.") : null,
    result && !result.candidates.length ? h("div", { className: "moansubs-muted" }, "No subtitles found for this video.") : null,
    result
      ? result.candidates.map((c, i) =>
          h(CandidateCard, { key: c.release.id + "-" + c.sibling_of + "-" + i, c, busy: !!busy, onDownload: download }))
      : null);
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

export default { components: { SubtitlesTab } };
