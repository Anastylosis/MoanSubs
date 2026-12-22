package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/Anastylosis/MoanSubs/internal/store"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

// maxDiffRows bounds a rendered diff; the total is always stated.
const maxDiffRows = 200

// diffRow is one changed cue. Old is empty for an added line, New for a
// removed one.
type diffRow struct {
	OldAt, NewAt string
	Old, New     string
}

type cueDiff struct {
	Changed int
	Rows    []diffRow
}

func (d cueDiff) Hidden() int { return d.Changed - len(d.Rows) }

// diffCues pairs two cue lists in one pass: cues sharing a start time or a
// text belong together, anything else is an addition or a removal by time
// order. Linear on purpose, like subtitle.Divergence.
func diffCues(before, after []subtitle.Cue) cueDiff {
	var d cueDiff
	add := func(a, b *subtitle.Cue) {
		d.Changed++
		if len(d.Rows) >= maxDiffRows {
			return
		}
		var row diffRow
		if a != nil {
			row.OldAt, row.Old = clock(a.Start.Milliseconds()), a.Text
		}
		if b != nil {
			row.NewAt, row.New = clock(b.Start.Milliseconds()), b.Text
		}
		d.Rows = append(d.Rows, row)
	}
	i, j := 0, 0
	for i < len(before) && j < len(after) {
		a, b := &before[i], &after[j]
		switch {
		case a.Start == b.Start || a.Text == b.Text:
			if *a != *b {
				add(a, b)
			}
			i++
			j++
		case a.Start < b.Start:
			add(a, nil)
			i++
		default:
			add(nil, b)
			j++
		}
	}
	for ; i < len(before); i++ {
		add(&before[i], nil)
	}
	for ; j < len(after); j++ {
		add(nil, &after[j])
	}
	return d
}

// revisionDecline is why a proposal cannot continue a chain, "" when it can.
func (s *Server) revisionDecline(report subtitle.Report) string {
	switch {
	case report.PureRetime:
		return "retime"
	case report.TextDivergence > s.RevisionMaxDivergence:
		return "too_different"
	}
	return ""
}

func percent(f float64) string { return fmt.Sprintf("%.0f%%", f*100) }

// -- history on the release page ---------------------------------------------

// revisionView is one version in a track's history. By follows creditedTo:
// a name shows only when its owner asked for credit.
type revisionView struct {
	ID       int64
	Revision int
	Date     string
	By       string
	HasDiff  bool
}

// applyChains fills in each track's history and lock state.
func (s *Server) applyChains(ctx context.Context, tracks []catalogueTrack) error {
	roots := make([]int64, len(tracks))
	for i, t := range tracks {
		roots[i] = t.RootID
	}
	chains, err := s.Store.ChainsByRoot(ctx, roots)
	if err != nil {
		return err
	}
	for i := range tracks {
		live := map[int64]bool{}
		for _, c := range chains[tracks[i].RootID] {
			live[c.ID] = !c.Withdrawn
		}
		for _, c := range chains[tracks[i].RootID] {
			if c.Withdrawn {
				continue
			}
			tracks[i].Locked = tracks[i].Locked || c.Locked
			tracks[i].History = append(tracks[i].History, revisionView{
				ID: c.ID, Revision: c.Revision, Date: c.CreatedAt.Format("2006-01-02"),
				By:      creditedTo(c.Authorship, c.UploaderName),
				HasDiff: c.SupersedesID != nil && live[*c.SupersedesID],
			})
		}
	}
	return nil
}

// -- GET /track/{id}/diff ----------------------------------------------------

type trackDiffData struct {
	Title     string
	TrackID   int64
	ParentID  int64
	ReleaseID int64
	Revision  int
	Diff      cueDiff
}

// visibleTrack loads a track a reader may see: neither it nor its release
// withdrawn. On false the response is already written.
func (s *Server) visibleTrack(w http.ResponseWriter, r *http.Request, id int64) (*store.SubtitleTrack, *store.Release, bool) {
	track, err := s.Store.GetSubtitleTrack(r.Context(), id)
	if err == nil && track.WithdrawnAt == nil {
		var release *store.Release
		if release, err = s.Store.GetReleaseByID(r.Context(), track.ReleaseID); err == nil && release.WithdrawnAt == nil {
			return track, release, true
		}
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("api: loading track %d: %v", id, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, nil, false
	}
	http.NotFound(w, r)
	return nil, nil, false
}

// handleTrackDiff shows what a revision changed against the one it replaced.
func (s *Server) handleTrackDiff(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	key := limiterKey(s.clientIP(r))
	if !s.DownloadLimiter.Allow(key) {
		setRetryAfter(w, s.DownloadLimiter.RetryAfter(key))
		http.Error(w, "too many requests, try again in a minute", http.StatusTooManyRequests)
		return
	}
	track, _, ok := s.visibleTrack(w, r, id)
	if !ok {
		return
	}
	if track.SupersedesID == nil {
		http.NotFound(w, r)
		return
	}
	parent, _, ok := s.visibleTrack(w, r, *track.SupersedesID)
	if !ok {
		return
	}
	before, berr := subtitle.Parse([]byte(parent.Body))
	after, aerr := subtitle.Parse([]byte(track.Body))
	if err := errors.Join(berr, aerr); err != nil {
		log.Printf("api: diffing track %d: %v", id, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.renderPage(w, r, http.StatusOK, "track_diff.html", trackDiffData{
		Title: fmt.Sprintf("Changes in revision %d", track.Revision), TrackID: track.ID, ParentID: parent.ID,
		ReleaseID: track.ReleaseID, Revision: track.Revision, Diff: diffCues(before, after),
	}, false)
}

// -- /track/{id}/fix ---------------------------------------------------------

// fixData is the "Suggest a fix" page. Checked is set once a proposal has
// been compared with the current version.
type fixData struct {
	Title        string
	TrackID      int64
	ReleaseID    int64
	ReleaseTitle string
	Lang         string
	Generated    bool
	Body         string
	Credit       bool
	Error        string
	Checked      bool
	Diff         cueDiff
	Declined     string
	Divergence   string
	MaxAllowed   string
}

// fixTarget resolves the track a fix page is about: visible, unlocked, and
// the current version. An older version redirects to the current one.
func (s *Server) fixTarget(w http.ResponseWriter, r *http.Request) (*store.SubtitleTrack, *store.Release, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil, nil, false
	}
	track, release, ok := s.visibleTrack(w, r, id)
	if !ok {
		return nil, nil, false
	}
	chain, err := s.Store.TrackChain(r.Context(), id)
	if err != nil {
		log.Printf("api: TrackChain (fix): %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, nil, false
	}
	if head := chainHead(chain); head != nil && head.ID != id && r.Method == http.MethodGet {
		http.Redirect(w, r, fmt.Sprintf("/track/%d/fix", head.ID), http.StatusSeeOther)
		return nil, nil, false
	}
	return track, release, true
}

func newFixData(t *store.SubtitleTrack, rel *store.Release) fixData {
	return fixData{
		Title: "Suggest a fix", TrackID: t.ID, ReleaseID: rel.ID, ReleaseTitle: displayTitle(*rel),
		Lang: t.Lang, Generated: t.Generated || t.DeclaredGenerated, Body: t.Body,
	}
}

func (s *Server) handleFixForm(w http.ResponseWriter, r *http.Request) {
	ares, err := authenticateWeb(r.Context(), s.Store, r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	track, release, ok := s.fixTarget(w, r)
	if !ok {
		return
	}
	data := newFixData(track, release)
	if track.RevisionLocked {
		data.Error = "A moderator has paused changes to this subtitle for now."
	}
	s.renderPage(w, withAuth(r, ares), http.StatusOK, "fix.html", data, true)
}

// handleFixSubmit compares, publishes, or files the text as a track of its
// own, by the button pressed. A proposal the chain would decline is shown
// that verdict instead of being stored as something the person didn't ask for.
func (s *Server) handleFixSubmit(w http.ResponseWriter, r *http.Request) {
	ares, err := authenticateWeb(r.Context(), s.Store, r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if !checkOrigin(w, r) {
		return
	}
	r = withAuth(r, ares)
	track, release, ok := s.fixTarget(w, r)
	if !ok {
		return
	}
	data := newFixData(track, release)
	fail := func(status int, msg string) {
		data.Error = msg
		s.renderPage(w, r, status, "fix.html", data, true)
	}

	// Room for both ways of sending the text: the box and a file.
	r.Body = http.MaxBytesReader(w, r.Body, 2*subtitle.MaxBytes+formBodyCap)
	if err := r.ParseMultipartForm(2*subtitle.MaxBytes + formBodyCap); err != nil {
		fail(http.StatusBadRequest, "could not read the submitted form, or it is too large")
		return
	}
	data.Body, data.Credit = r.PostFormValue("body"), r.PostFormValue("credit") != ""
	if file, _, ferr := r.FormFile("file"); ferr == nil {
		defer func() { _ = file.Close() }()
		b, rerr := io.ReadAll(io.LimitReader(file, subtitle.MaxBytes+1))
		if rerr != nil {
			fail(http.StatusBadRequest, "could not read the uploaded file")
			return
		}
		data.Body = string(b)
	}

	proposed, err := subtitle.Parse([]byte(data.Body))
	if err != nil {
		fail(http.StatusBadRequest, "this can't be read as a subtitle: "+err.Error())
		return
	}
	current, err := subtitle.Parse([]byte(track.Body))
	if err != nil {
		log.Printf("api: parsing stored body of track %d: %v", track.ID, err)
		fail(http.StatusInternalServerError, "internal error")
		return
	}
	data.Body = subtitle.RenderSRT(proposed)
	if data.Body == track.Body {
		fail(http.StatusBadRequest, "nothing has changed yet")
		return
	}
	report := subtitle.Divergence(current, proposed)
	data.Checked, data.Diff, data.Declined = true, diffCues(current, proposed), s.revisionDecline(report)
	data.Divergence, data.MaxAllowed = percent(report.TextDivergence), percent(s.RevisionMaxDivergence)

	req := uploadRequest{
		OSHash: string(release.OSHash), DurationMs: release.DurationMs, Lang: track.Lang, Body: data.Body,
		Kind: track.Kind, Authorship: subtitle.AuthorshipShared,
		// An edited transcript is still a transcript; the stored text no
		// longer carries the marker detection would need.
		Generated: data.Generated,
	}
	if track.KindLabel != nil {
		req.KindLabel = *track.KindLabel
	}
	if data.Credit {
		req.Authorship = subtitle.AuthorshipCredited
	}
	switch action := r.PostFormValue("action"); {
	case action == "publish" && data.Declined == "":
		req.Supersedes = track.ID
	case action == "separate" && data.Declined != "":
	default:
		s.renderPage(w, r, http.StatusOK, "fix.html", data, true)
		return
	}

	resp, aerr := s.ingest(r.Context(), ares.Account, req)
	if aerr != nil {
		applyAPIErrorHeaders(w, aerr)
		fail(aerr.status, webRevisionMessage(aerr))
		return
	}
	if resp.Duplicate {
		fail(http.StatusConflict, fmt.Sprintf("this exact text is already stored as track %d; if it is an earlier version, use \"Put back\" in the release page's history", resp.TrackID))
		return
	}
	notice := "fixed"
	if req.Supersedes == 0 {
		notice = "added"
	}
	http.Redirect(w, r, fmt.Sprintf("/release/%d?done=%s", release.ID, notice), http.StatusSeeOther)
}

// -- POST /release/{id}/revert -----------------------------------------------

// handleReleaseRevert puts an earlier version back, as a new revision.
func (s *Server) handleReleaseRevert(w http.ResponseWriter, r *http.Request) {
	releaseID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ares, err := authenticateWeb(r.Context(), s.Store, r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if !checkOrigin(w, r) {
		return
	}
	r = withAuth(r, ares)
	capFormBody(w, r)
	trackID, err := strconv.ParseInt(r.PostFormValue("track_id"), 10, 64)
	if err != nil {
		s.renderReleasePage(w, r, releaseID, http.StatusBadRequest, "invalid track_id")
		return
	}
	if aerr := s.revertTo(r.Context(), ares.Account, releaseID, trackID); aerr != nil {
		applyAPIErrorHeaders(w, aerr)
		s.renderReleasePage(w, r, releaseID, aerr.status, webRevisionMessage(aerr))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/release/%d?done=reverted", releaseID), http.StatusSeeOther)
}

// revertTo supersedes the chain's head with trackID's body. The divergence
// limit does not apply: the text has already been part of this chain, and
// a string of small bad edits must stay undoable in one step.
func (s *Server) revertTo(ctx context.Context, account *store.Account, releaseID, trackID int64) *apiError {
	internal := &apiError{http.StatusInternalServerError, "internal error", 0}
	key := strconv.FormatInt(account.ID, 10)
	if !s.RevisionLimiter.Allow(key) {
		return rateLimitError(s.RevisionLimiter, key, "too many changes for now, try again later")
	}
	target, err := s.Store.GetSubtitleTrack(ctx, trackID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (target.ReleaseID != releaseID || target.WithdrawnAt != nil)) {
		return &apiError{http.StatusNotFound, "that version isn't available", 0}
	}
	if err != nil {
		log.Printf("api: GetSubtitleTrack (revert): %v", err)
		return internal
	}
	chain, err := s.Store.TrackChain(ctx, trackID)
	if err != nil {
		log.Printf("api: TrackChain (revert): %v", err)
		return internal
	}
	head := chainHead(chain)
	if head == nil || head.ID == target.ID || head.Body == target.Body {
		return &apiError{http.StatusConflict, "that is already the current version", 0}
	}
	// The wire meaning rather than detection alone: an edited transcript is
	// labelled by declaration and must stay replaceable by the original.
	if (target.Generated || target.DeclaredGenerated) && !head.Generated && !head.DeclaredGenerated {
		return &apiError{http.StatusConflict, "a machine-made version can't replace a human-made one; ask a moderator if the current one is bad", 0}
	}

	next := *target
	next.UploaderID = &account.ID
	if target.UploaderID == nil || *target.UploaderID != account.ID {
		next.Authorship = subtitle.AuthorshipShared
	}
	_, _, err = s.Store.SupersedeTrack(ctx, head.ID, next)
	switch {
	case errors.Is(err, store.ErrTrackLocked):
		return &apiError{http.StatusLocked, "a moderator has paused changes to this subtitle for now", 0}
	case errors.Is(err, store.ErrNotHead), errors.Is(err, store.ErrTrackWithdrawn):
		return &apiError{http.StatusConflict, "someone changed this subtitle at the same moment; look again", 0}
	case err != nil:
		log.Printf("api: SupersedeTrack (revert): %v", err)
		return internal
	}
	log.Printf("api: account %d put back track %d over track %d", account.ID, target.ID, head.ID)
	return nil
}

// -- moderator view ----------------------------------------------------------

// modRevisionRow is one version on /mod/track/{id}, withdrawn ones included
// and with the uploader always named.
type modRevisionRow struct {
	ID         int64
	Revision   int
	Date       string
	Uploader   string
	Withdrawn  bool
	Current    bool
	Divergence string
}

func (s *Server) modRevisions(ctx context.Context, trackID int64) (rows []modRevisionRow, locked bool, err error) {
	chain, err := s.Store.TrackChain(ctx, trackID)
	if err != nil {
		return nil, false, err
	}
	names, err := s.Store.ChainsByRoot(ctx, []int64{chain[0].RootID})
	if err != nil {
		return nil, false, err
	}
	uploader := map[int64]string{}
	for _, c := range names[chain[0].RootID] {
		if c.UploaderName != nil {
			uploader[c.ID] = *c.UploaderName
		}
	}
	cues := map[int64][]subtitle.Cue{}
	head := chainHead(chain)
	for _, t := range chain {
		locked = locked || t.RevisionLocked
		row := modRevisionRow{
			ID: t.ID, Revision: t.Revision, Date: t.CreatedAt.Format("2006-01-02"), Uploader: uploader[t.ID],
			Withdrawn: t.WithdrawnAt != nil, Current: head != nil && head.ID == t.ID,
		}
		if len(chain) > 1 {
			parsed, perr := subtitle.Parse([]byte(t.Body))
			if perr != nil {
				log.Printf("api: parsing stored body of track %d: %v", t.ID, perr)
			}
			cues[t.ID] = parsed
			if t.SupersedesID != nil {
				row.Divergence = percent(subtitle.Divergence(cues[*t.SupersedesID], parsed).TextDivergence)
			}
		}
		rows = append(rows, row)
	}
	return rows, locked, nil
}

func (s *Server) handleModTrackLock(w http.ResponseWriter, r *http.Request) {
	s.setTrackLock(w, r, true)
}
func (s *Server) handleModTrackUnlock(w http.ResponseWriter, r *http.Request) {
	s.setTrackLock(w, r, false)
}

func (s *Server) setTrackLock(w http.ResponseWriter, r *http.Request, locked bool) {
	ares, ok := s.requireWebRole(w, r, "mod")
	if !ok {
		return
	}
	if !checkOrigin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.SetRevisionLock(r.Context(), id, locked); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		log.Printf("api: SetRevisionLock: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	log.Printf("api: mod %q set revision lock of track %d to %t", ares.Account.Name, id, locked)
	http.Redirect(w, r, fmt.Sprintf("/mod/track/%d", id), http.StatusSeeOther)
}

// webRevisionMessage words the API's revision refusals for a page.
func webRevisionMessage(aerr *apiError) string {
	switch {
	case aerr.status == http.StatusLocked:
		return "A moderator has locked this subtitle, so it can't be changed for now."
	case aerr.status == http.StatusConflict && strings.Contains(aerr.msg, "no longer the head"):
		return "Someone published a newer version in the meantime. Open the release page and start from that one."
	}
	return strings.TrimPrefix(aerr.msg, "supersedes: ")
}
