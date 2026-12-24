package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Anastylosis/MoanSubs/internal/provenance"
	"github.com/Anastylosis/MoanSubs/internal/store"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

const (
	previewSectionCues = 5
	previewSections    = 3
	// One stored cue can be as large as a whole upload.
	maxPreviewCueRunes = 200
)

type previewCue struct {
	StartMs int64  `json:"start_ms"`
	EndMs   int64  `json:"end_ms"`
	Text    string `json:"text"`
}

type trackPreview struct {
	Cues           int            `json:"cues"`
	FirstMs        int64          `json:"first_ms"`
	LastMs         int64          `json:"last_ms"`
	LongestGapMs   int64          `json:"longest_gap_ms"`
	LongestGapAtMs int64          `json:"longest_gap_at_ms"`
	Sections       [][]previewCue `json:"sections"`
}

type previewResponse struct {
	ID              int64  `json:"id"`
	ReleaseID       int64  `json:"release_id"`
	Lang            string `json:"lang"`
	Generated       bool   `json:"generated"`
	GeneratedSource string `json:"generated_source,omitempty"`
	OffsetMs        int64  `json:"offset_ms,omitempty"`
	OffsetFrom      string `json:"offset_source,omitempty"`
	trackPreview
}

// buildPreview samples a stored body near its start, middle and end: the
// opening alone is often intro talk or nearly empty.
func buildPreview(body string) (trackPreview, error) {
	parsed, err := subtitle.Parse([]byte(body))
	if err != nil {
		return trackPreview{}, err
	}
	// The generator's own annotation is not dialogue, and sits at the very
	// start or end, where it would falsify the first or last time.
	cues := slices.DeleteFunc(slices.Clone(parsed), func(c subtitle.Cue) bool {
		return strings.Contains(c.Text, provenance.Marker) || strings.Contains(c.Text, provenance.MarkerScriptorium)
	})
	if len(cues) == 0 {
		cues = parsed
	}
	slices.SortStableFunc(cues, func(a, b subtitle.Cue) int { return cmp.Compare(a.Start, b.Start) })

	p := trackPreview{Cues: len(cues), FirstMs: cues[0].Start.Milliseconds()}
	end := cues[0].End
	for _, c := range cues[1:] {
		if gap := (c.Start - end).Milliseconds(); gap > p.LongestGapMs {
			p.LongestGapMs, p.LongestGapAtMs = gap, end.Milliseconds()
		}
		end = max(end, c.End)
	}
	p.LastMs = end.Milliseconds()

	n := len(cues)
	starts := []int{0}
	size := n
	if n > previewSections*previewSectionCues {
		size = previewSectionCues
		starts = []int{n / 20, n/2 - size/2, n - n/20 - size}
	}
	for _, at := range starts {
		section := make([]previewCue, 0, size)
		for _, c := range cues[at : at+size] {
			section = append(section, previewCue{
				StartMs: c.Start.Milliseconds(), EndMs: c.End.Milliseconds(), Text: previewText(c.Text),
			})
		}
		p.Sections = append(p.Sections, section)
	}
	return p, nil
}

var previewTags = strings.NewReplacer("<i>", "", "</i>", "", "<b>", "", "</b>", "")

func previewText(s string) string {
	s = previewTags.Replace(s)
	if utf8.RuneCountInString(s) > maxPreviewCueRunes {
		s = string([]rune(s)[:maxPreviewCueRunes]) + "…"
	}
	return s
}

// handlePreviewSubtitle implements GET /api/v1/subtitles/{id}/preview. It
// never counts as a download, which would let a look skew the rankings.
func (s *Server) handlePreviewSubtitle(w http.ResponseWriter, r *http.Request) {
	served, ok := s.loadServedTrack(w, r)
	if !ok {
		return
	}
	p, err := buildPreview(served.body)
	if err != nil {
		log.Printf("api: buildPreview(track %d): %v", served.track.ID, err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	t := served.track
	writeJSON(w, http.StatusOK, previewResponse{
		ID: t.ID, ReleaseID: t.ReleaseID, Lang: t.Lang,
		Generated:       t.Generated || t.DeclaredGenerated,
		GeneratedSource: generatedSource(t.Generated, t.DeclaredGenerated),
		OffsetMs:        served.offsetMs,
		OffsetFrom:      served.offsetSource,
		trackPreview:    p,
	})
}

// servedTrack is a visible track with its body timed for the release the
// caller asked about.
type servedTrack struct {
	track        *store.SubtitleTrack
	release      *store.Release
	body         string
	offsetMs     int64
	offsetSource string
}

// loadServedTrack is everything GET /api/v1/subtitles/{id} and its preview
// share: the per-IP limit (checked before the id parse and any DB read),
// visibility and for_release. On false the response is already written.
func (s *Server) loadServedTrack(w http.ResponseWriter, r *http.Request) (servedTrack, bool) {
	key := limiterKey(s.clientIP(r))
	if !s.DownloadLimiter.Allow(key) {
		writeRateLimited(w, s.DownloadLimiter, key, "download rate limit exceeded")
		return servedTrack{}, false
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return servedTrack{}, false
	}

	ctx := r.Context()
	track, err := s.Store.GetSubtitleTrack(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such subtitle track")
		return servedTrack{}, false
	}
	if err != nil {
		log.Printf("api: GetSubtitleTrack: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return servedTrack{}, false
	}
	if track.WithdrawnAt != nil {
		writeError(w, http.StatusGone, "track withdrawn")
		return servedTrack{}, false
	}

	// A withdrawn release hides all its tracks even when the track itself
	// isn't individually marked (WP-A1) – GetReleaseByID is deliberately
	// unfiltered so this check can see that.
	release, err := s.Store.GetReleaseByID(ctx, track.ReleaseID)
	if err != nil {
		log.Printf("api: GetReleaseByID: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return servedTrack{}, false
	}
	if release.WithdrawnAt != nil {
		writeError(w, http.StatusGone, "release withdrawn")
		return servedTrack{}, false
	}

	var forID int64
	if v := r.URL.Query().Get("for_release"); v != "" {
		forID, err = strconv.ParseInt(v, 10, 64)
		if err != nil || forID <= 0 {
			writeError(w, http.StatusBadRequest, "for_release must be a positive release id")
			return servedTrack{}, false
		}
	}
	body, offsetMs, source, err := s.timedFor(ctx, track, forID)
	if err != nil {
		log.Printf("api: timing track %d for release %d: %v", track.ID, forID, err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return servedTrack{}, false
	}
	return servedTrack{track: track, release: release, body: body, offsetMs: offsetMs, offsetSource: source}, true
}

// timedFor returns the track's body timed against another release of the
// same work – the sibling case, where one encode carries extra footage at
// the head and the subtitle would otherwise run early. The stored body is
// never modified. An empty source means no shift was applied: none was
// asked for, or no sync is recorded, which is served unshifted rather than
// guessed.
func (s *Server) timedFor(ctx context.Context, track *store.SubtitleTrack, forID int64) (body string, offsetMs int64, source string, err error) {
	if forID == 0 || forID == track.ReleaseID {
		return track.Body, 0, "", nil
	}
	off, err := s.Store.Offset(ctx, track.ID, forID)
	if errors.Is(err, store.ErrNotFound) {
		return track.Body, 0, "", nil
	}
	if err != nil {
		return "", 0, "", err
	}
	body, err = shiftSRT(track.Body, time.Duration(off.OffsetMs)*time.Millisecond)
	if err != nil {
		return "", 0, "", err
	}
	return body, off.OffsetMs, off.Source, nil
}

// previewView is the release page's open preview (?preview=<track id>). A
// plain reload rather than a script: this page's CSP allows none.
type previewView struct {
	TrackID   int64
	ReleaseID int64
	Error     string
	Cues      int
	First     string
	Last      string
	Runtime   string
	Gap       string
	GapAt     string
	Sections  [][]previewLine
}

type previewLine struct{ At, Text string }

// releasePreview resolves ?preview= against the tracks this page already
// lists, so it can never open one the page would not show. Nil when none is
// asked for.
func (s *Server) releasePreview(r *http.Request, release store.Release, data releasePageData) *previewView {
	id, err := strconv.ParseInt(r.URL.Query().Get("preview"), 10, 64)
	if err != nil {
		return nil
	}
	if !slices.ContainsFunc(data.Release.Tracks, func(t catalogueTrack) bool { return t.ID == id }) &&
		!slices.ContainsFunc(data.Siblings, func(t siblingTrackView) bool { return t.TrackID == id }) {
		return nil
	}
	v := &previewView{TrackID: id, ReleaseID: release.ID}
	if !s.DownloadLimiter.Allow(limiterKey(s.clientIP(r))) {
		v.Error = "Too many previews and downloads from your address. Try again in a minute."
		return v
	}
	v.Error = "This subtitle can't be previewed right now."
	track, err := s.Store.GetSubtitleTrack(r.Context(), id)
	if err != nil || track.WithdrawnAt != nil {
		if err != nil {
			log.Printf("api: GetSubtitleTrack (preview): %v", err)
		}
		return v
	}
	body, _, _, err := s.timedFor(r.Context(), track, release.ID)
	if err != nil {
		log.Printf("api: timing track %d for release %d: %v", id, release.ID, err)
		return v
	}
	p, err := buildPreview(body)
	if err != nil {
		log.Printf("api: buildPreview(track %d): %v", id, err)
		return v
	}
	v.Error = ""
	v.Cues, v.First, v.Last = p.Cues, clock(p.FirstMs), clock(p.LastMs)
	if release.DurationMs > 0 {
		v.Runtime = clock(release.DurationMs)
	}
	if p.LongestGapMs >= time.Minute.Milliseconds() {
		v.Gap, v.GapAt = clock(p.LongestGapMs), clock(p.LongestGapAtMs)
	}
	for _, section := range p.Sections {
		lines := make([]previewLine, len(section))
		for i, c := range section {
			lines[i] = previewLine{At: clock(c.StartMs), Text: strings.ReplaceAll(c.Text, "\n", "\n          ")}
		}
		v.Sections = append(v.Sections, lines)
	}
	return v
}

func clock(ms int64) string {
	sec := ms / 1000
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}
