package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"

	"github.com/Anastylosis/MoanSubs/internal/store"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

// revisedRow is one of the viewer's uploads that someone else has changed.
type revisedRow struct {
	ReleaseID int64
	Release   string
	Lang      string
	HeadID    int64
	Revision  int
	Date      string
	By        string
}

func revisedRows(tracks []store.RevisedTrack) []revisedRow {
	out := make([]revisedRow, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, revisedRow{
			ReleaseID: t.ReleaseID, Release: displayTitle(store.Release{Title: t.ReleaseTitle, Stem: t.ReleaseStem}),
			Lang: t.Lang, HeadID: t.HeadID, Revision: t.HeadRevision, Date: t.HeadCreatedAt.Format("2006-01-02"),
			By: creditedTo(t.HeadAuthorship, t.HeadUploader),
		})
	}
	return out
}

// ownTrackData is /me/track/{id}: what an uploader may change about their
// own upload.
type ownTrackData struct {
	Title        string
	TrackID      int64
	ReleaseID    int64
	ReleaseTitle string
	Lang         string
	Kind         string
	KindLabel    string
	Kinds        []string
	Authorship   string
	Detected     bool
	Declared     bool
	Withdrawn    bool
	CanRestore   bool
	Notice       string
	Error        string
}

// ownTrack resolves the logged-in uploader and their track, answering 404
// for anyone else's. On false the response is already written.
func (s *Server) ownTrack(w http.ResponseWriter, r *http.Request) (*authResult, *store.OwnTrack, bool) {
	ares, err := authenticateWeb(r.Context(), s.Store, r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil, nil, false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil, nil, false
	}
	track, err := s.Store.OwnTrackByID(r.Context(), id, ares.Account.ID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return nil, nil, false
	}
	if err != nil {
		log.Printf("api: OwnTrackByID: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, nil, false
	}
	return ares, track, true
}

func (s *Server) renderOwnTrack(w http.ResponseWriter, r *http.Request, ares *authResult, t *store.OwnTrack, status int, notice, msg string) {
	data := ownTrackData{
		Title: fmt.Sprintf("Your upload #%d", t.ID), TrackID: t.ID, ReleaseID: t.ReleaseID,
		ReleaseTitle: displayTitle(store.Release{Title: t.ReleaseTitle, Stem: t.ReleaseStem}), Lang: t.Lang,
		Kind: t.Kind, Kinds: subtitle.ValidKinds, Authorship: t.Authorship,
		Detected: t.Generated, Declared: t.DeclaredGenerated,
		Withdrawn: t.WithdrawnAt != nil, CanRestore: t.SelfWithdrawn && !t.ReleaseWithdrawn,
		Notice: notice, Error: msg,
	}
	if t.KindLabel != nil {
		data.KindLabel = *t.KindLabel
	}
	s.renderPage(w, withAuth(r, ares), status, "me_track.html", data, true)
}

func (s *Server) handleOwnTrack(w http.ResponseWriter, r *http.Request) {
	ares, track, ok := s.ownTrack(w, r)
	if !ok {
		return
	}
	notice := ""
	if r.URL.Query().Has("saved") {
		notice = "Saved."
	}
	s.renderOwnTrack(w, r, ares, track, http.StatusOK, notice, "")
}

// handleOwnTrackSubmit implements POST /me/track/{id}: action is "save",
// "withdraw" or "restore".
func (s *Server) handleOwnTrackSubmit(w http.ResponseWriter, r *http.Request) {
	ares, track, ok := s.ownTrack(w, r)
	if !ok || !checkOrigin(w, r) {
		return
	}
	capFormBody(w, r)
	if err := r.ParseForm(); err != nil {
		s.renderOwnTrack(w, r, ares, track, http.StatusBadRequest, "", "could not read the submitted form")
		return
	}
	ctx, me := r.Context(), ares.Account.ID

	var err error
	switch r.PostFormValue("action") {
	case "withdraw":
		err = s.Store.WithdrawOwnTrack(ctx, track.ID, me)
	case "restore":
		err = s.Store.RestoreOwnTrack(ctx, track.ID, me)
	case "save":
		kind, label, kerr := subtitle.NormalizeKind(r.PostFormValue("kind"), r.PostFormValue("kind_label"))
		authorship, aerr := subtitle.NormalizeAuthorship(r.PostFormValue("authorship"))
		if ferr := errors.Join(kerr, aerr); ferr != nil {
			s.renderOwnTrack(w, r, ares, track, http.StatusBadRequest, "", ferr.Error())
			return
		}
		if err = s.Store.UpdateSubtitleTrackKind(ctx, track.ID, kind, optString(label), me); err == nil {
			_, _, err = s.Store.UpdateSubtitleTrackAuthorship(ctx, track.ID, &authorship, r.PostFormValue("generated") != "", me)
		}
	default:
		s.renderOwnTrack(w, r, ares, track, http.StatusBadRequest, "", "unknown action")
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.renderOwnTrack(w, r, ares, track, http.StatusConflict, "", "that can't be done to this upload any more")
	case errors.Is(err, store.ErrNotHead):
		s.renderOwnTrack(w, r, ares, track, http.StatusConflict, "", "someone has published another version in its place since, so it can't return to its old spot")
	case err != nil:
		log.Printf("api: managing track %d: %v", track.ID, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		http.Redirect(w, r, fmt.Sprintf("/me/track/%d?saved", track.ID), http.StatusSeeOther)
	}
}
