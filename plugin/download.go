package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	stash "github.com/Anastylosis/stash-go"

	"github.com/Anastylosis/MoanSubs/client"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

// downloadLookupChunkSize caps how many scenes' keys go into one
// /api/v1/lookup/batch call, independent of FindScenes' own page size – a
// var (not const) so a test can shrink it instead of creating hundreds of
// scenes to observe chunking.
var downloadLookupChunkSize = 25

// downloadAllStats is the bulk download task's output.
type downloadAllStats struct {
	ScenesScanned int `json:"scenes_scanned"`
	// Downloaded counts sidecars written (or, in a dry run, that would have
	// been written), keyed by the bare language subtag.
	Downloaded map[string]int `json:"downloaded,omitempty"`
	// Skipped is a base-language caption that already existed on disk and
	// replace_existing_captions was off.
	Skipped int `json:"skipped"`
	// NoMatch is a scene the server had nothing for, or nothing in a
	// requested language – the ordinary answer for most of a library on a
	// young node, not a failure.
	NoMatch int `json:"no_match"`
	// SkippedGenerated is a scene that only had machine-made subtitles to
	// offer while skip_generated was on: found, but not wanted.
	SkippedGenerated int      `json:"skipped_generated,omitempty"`
	Errors           int      `json:"errors"`
	DryRun           bool     `json:"dry_run,omitempty"`
	Notes            []string `json:"notes,omitempty"`

	// scanDirs are the folders that got a caption Stash has not seen yet.
	scanDirs map[string]bool
}

func (st *downloadAllStats) note(format string, args ...any) {
	if len(st.Notes) < 20 {
		st.Notes = append(st.Notes, fmt.Sprintf(format, args...))
	}
}

func (st *downloadAllStats) downloaded(lang string) {
	if st.Downloaded == nil {
		st.Downloaded = map[string]int{}
	}
	st.Downloaded[lang]++
}

// downloadAll handles mode "download_all": walk the whole library, id
// ascending, batch-looking up each chunk of scenes and writing sidecars for
// the configured languages. Anonymous, like the single-scene download –
// pulling needs no account. Honors ctx cancellation (the RPC Stop call)
// between chunks, so a long run dies between writes rather than mid-write.
//
// Only hash-based evidence (levels 0-4: stash-box identity plus the
// bucketed oshash/phash lookup) ever writes a file here. The level-5 name
// scorer is offer-only in the interactive panel and must never run
// unattended, so this never calls it – unlike search(), there is no
// nameMatchFallback in this file at all.
func (a *app) downloadAll(ctx context.Context, dryRun bool) (any, error) {
	if !a.downloadAllLanguages && len(a.languages) == 0 {
		return nil, fmt.Errorf(`download_all: set "languages" or enable "download all languages" in the plugin settings before running this task`)
	}

	const perPage = 100
	st := &downloadAllStats{DryRun: dryRun}
	var stopped error

pageLoop:
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			st.note("stopped early: %v", err)
			break
		}
		scenes, total, err := a.findScenes(ctx, page, perPage)
		if err != nil {
			return nil, fmt.Errorf("download_all: page %d: %w", page, err)
		}
		if len(scenes) == 0 {
			break
		}

		for start := 0; start < len(scenes); start += downloadLookupChunkSize {
			if err := ctx.Err(); err != nil {
				st.note("stopped early: %v", err)
				break pageLoop
			}
			end := min(start+downloadLookupChunkSize, len(scenes))
			if stopped = a.downloadSceneChunk(ctx, scenes[start:end], dryRun, st); stopped != nil {
				break pageLoop
			}
		}

		if total > 0 {
			logProgress(float64(st.ScenesScanned) / float64(total))
		}
		logInfo("download: scanned %d scenes, %d errors", st.ScenesScanned, st.Errors)
	}

	a.scanWritten(ctx, st)
	logProgress(1)
	// Stash discards a task's return value, so the log is the only place a
	// run's outcome can be read.
	for _, n := range st.Notes {
		logInfo("download_all: %s", n)
	}
	perLang := make([]string, 0, len(st.Downloaded))
	for lang, n := range st.Downloaded {
		perLang = append(perLang, fmt.Sprintf("%s=%d", lang, n))
	}
	sort.Strings(perLang)
	verb := "wrote"
	if dryRun {
		verb = "would write"
	}
	written := strings.Join(perLang, " ")
	if written == "" {
		written = "nothing"
	}
	logInfo("download_all done: %d scenes scanned, %s %s, %d skipped (caption exists), %d skipped (machine-generated only), %d no match, %d errors",
		st.ScenesScanned, verb, written, st.Skipped, st.SkippedGenerated, st.NoMatch, st.Errors)
	if stopped != nil {
		return nil, fmt.Errorf("download stopped after %d scenes; run it again to go on: %w", st.ScenesScanned, stopped)
	}
	return st, nil
}

// scanWritten has Stash attach what was written, also after a stop: captions
// are read-only in GraphQL, and only a scan picks up the files.
func (a *app) scanWritten(ctx context.Context, st *downloadAllStats) {
	if len(st.scanDirs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	dirs := slices.Sorted(maps.Keys(st.scanDirs))
	if _, err := a.stash.MetadataScan(ctx, stash.ScanOptions{Paths: dirs}); err != nil {
		logError("captions written but metadata scan failed: %v – run a scan manually", err)
		return
	}
	logInfo("download_all: scanning %d folders to attach the captions", len(dirs))
}

// downloadSceneChunk resolves one batch's worth of scenes with a single
// /api/v1/lookup/batch call, then writes sidecars for whichever candidate
// ranks best per scene. The error it returns is one that ends the task.
func (a *app) downloadSceneChunk(ctx context.Context, scenes []stash.Scene, dryRun bool, st *downloadAllStats) error {
	type sceneInfo struct {
		scene      *stash.Scene
		keys       client.SceneKeys
		path       string
		durationMs int64
		stashIDs   []stash.StashID
	}

	var infos []sceneInfo
	for i := range scenes {
		st.ScenesScanned++
		oh, ph, durationMs, path, stashIDs, err := sceneKeys(&scenes[i])
		if err != nil {
			// No files or no oshash yet (Stash hasn't scanned it): nothing
			// to look up, same silent skip pushScene takes.
			continue
		}
		infos = append(infos, sceneInfo{
			scene: &scenes[i], keys: client.SceneKeys{OSHash: oh, PHash: ph},
			path: path, durationMs: durationMs, stashIDs: stashIDs,
		})
	}
	if len(infos) == 0 {
		return nil
	}

	batchKeys := make([]client.SceneKeys, len(infos))
	for i, inf := range infos {
		batchKeys[i] = inf.keys
	}

	var perScene [][]client.Release
	err := a.withRetry(ctx, func() error {
		var lerr error
		perScene, lerr = a.ms.LookupBucketsBatch(ctx, batchKeys)
		return lerr
	})
	if stopsTask(err) {
		return err
	}
	if err != nil {
		st.Errors += len(infos)
		st.note("looking up %d scenes: %v", len(infos), err)
		logWarning("download_all: batch lookup: %v", err)
		return nil
	}

	for i, inf := range infos {
		if err := ctx.Err(); err != nil {
			st.note("stopped early: %v", err)
			return nil
		}

		// Bucketed lookup only (fromExactMode false): a whole-library
		// unattended sweep never sends full fingerprints, regardless of the
		// exact_mode setting – that opt-in is for one scene at a time.
		hashCandidates := rankCandidates(perScene[i], inf.keys.OSHash, inf.keys.PHash, inf.durationMs, false)
		var candidates []Candidate
		if len(inf.stashIDs) > 0 {
			// An id names the scene, not the cut: unattended writes get
			// the same duration gate as hash matches.
			byID, err := a.stashIdentityCandidates(ctx, inf.scene.ID, inf.stashIDs, inf.keys.OSHash, inf.durationMs)
			if err != nil {
				return err
			}
			for _, c := range byID {
				delta := c.DurationDeltaMs
				if delta < 0 {
					delta = -delta
				}
				if delta > durationGate.Milliseconds() {
					st.note("scene %s: stash-box identity match to release %d differs by %dms in duration, skipping for unattended download", inf.scene.ID, c.Release.ID, delta)
					continue
				}
				candidates = append(candidates, c)
			}
		}
		if len(candidates) > 0 {
			seen := make(map[int64]bool, len(candidates))
			for _, c := range candidates {
				seen[c.Release.ID] = true
			}
			for _, c := range hashCandidates {
				if !seen[c.Release.ID] {
					candidates = append(candidates, c)
				}
			}
		} else {
			candidates = hashCandidates
		}

		var dropped []client.TrackSummary
		if a.skipGenerated {
			candidates, dropped = dropGenerated(candidates)
		}
		noMatch := func() {
			if len(selectTracksForDownload(dropped, a.languages, a.downloadAllLanguages)) > 0 {
				st.SkippedGenerated++
			} else {
				st.NoMatch++
			}
		}
		if len(candidates) == 0 {
			noMatch()
			continue
		}

		top := candidates[0]
		sortTracksByPreference(top.Release.Tracks, a.languages, a.preferredKind)
		tracks := selectTracksForDownload(top.Release.Tracks, a.languages, a.downloadAllLanguages)
		if len(tracks) == 0 {
			noMatch()
			continue
		}

		// Only a true sibling grouping (a subtitle authored for another
		// cut, WP-C9a) asks the server to retime; an ordinary cross-release
		// phash match is served exactly as authored, same as the
		// interactive panel (moansubs.js forRelease comment).
		var forRelease int64
		if top.SiblingOf != 0 {
			forRelease = top.Release.ID
		}

		for _, t := range tracks {
			if err := ctx.Err(); err != nil {
				st.note("stopped early: %v", err)
				return nil
			}
			if err := a.downloadTrack(ctx, inf.path, t, forRelease, dryRun, st); err != nil {
				return err
			}
		}
	}
	return nil
}

// selectTracksForDownload picks at most one track per base language from an
// already preference-sorted track list: languages is the configured
// preference order, and allLanguages (download_all_languages) widens that
// to every language the release has. Grouping by base, not the raw stored
// tag, is what keeps two variants of one language (pt-BR and pt-PT, or a
// default and an sdh track) from producing two sidecars that would collide
// on disk – the sort's kind tiebreak already put the preferred one first.
func selectTracksForDownload(tracks []client.TrackSummary, languages []string, allLanguages bool) []client.TrackSummary {
	seen := make(map[string]bool, len(tracks))
	var out []client.TrackSummary
	for _, t := range tracks {
		base, err := subtitle.BaseLang(t.Lang)
		if err != nil || seen[base] {
			continue
		}
		if !allLanguages && !slices.Contains(languages, base) {
			continue
		}
		seen[base] = true
		out = append(out, t)
	}
	return out
}

// downloadTrack writes one track's sidecar, or counts what a dry run would
// have written. The existing-caption check runs before any network fetch,
// on the track summary's own language – cheap, and it means a skip never
// costs a round trip to the server.
func (a *app) downloadTrack(ctx context.Context, scenePath string, t client.TrackSummary, forRelease int64, dryRun bool, st *downloadAllStats) error {
	lang, err := ResolveCaptionLang(t.Lang)
	if err != nil {
		st.Errors++
		st.note("track %d: %v", t.ID, err)
		return nil
	}

	path := SidecarPath(scenePath, lang)
	if _, statErr := os.Stat(path); statErr == nil && !a.replaceExistingCaptions {
		st.Skipped++
		return nil
	}

	if dryRun {
		st.downloaded(lang.Base)
		st.note("would write %s (%s)", path, lang.Base)
		return nil
	}

	var track *client.Track
	err = a.withRetry(ctx, func() error {
		var terr error
		track, terr = a.ms.GetTrackFor(ctx, t.ID, forRelease)
		return terr
	})
	if stopsTask(err) {
		return err
	}
	if err != nil {
		st.Errors++
		st.note("downloading track %d: %v", t.ID, err)
		logWarning("download_all: track %d: %v", t.ID, err)
		return nil
	}

	lang, err = ResolveCaptionLang(track.Lang)
	if err != nil {
		st.Errors++
		st.note("track %d: %v", t.ID, err)
		return nil
	}
	_, needsScan, err := WriteSidecar(scenePath, lang, track.Body, a.replaceExistingCaptions)
	if err != nil {
		st.Errors++
		st.note("writing %s: %v", path, err)
		return nil
	}
	if needsScan {
		if st.scanDirs == nil {
			st.scanDirs = map[string]bool{}
		}
		st.scanDirs[filepath.Dir(scenePath)] = true
	}
	st.downloaded(lang.Base)
	logInfo("download_all: wrote %s", path)
	return nil
}
