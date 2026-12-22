package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Anastylosis/MoanSubs/hash"
	"github.com/Anastylosis/MoanSubs/internal/store"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

// RequestRateLimitPerHour is the per-account budget for asking for
// subtitles, joining and leaving requests.
const RequestRateLimitPerHour = 60

// subtitleRequest is POST /api/v1/requests' JSON body.
type subtitleRequest struct {
	OSHash     string `json:"oshash"`
	PHash      string `json:"phash"`
	DurationMs int64  `json:"duration_ms"`
	Lang       string `json:"lang"`
	Title      string `json:"title"`
}

// subtitleRequestResponse: Available means a subtitle already exists, on
// release ReleaseID, and nothing was recorded.
type subtitleRequestResponse struct {
	ID        int64  `json:"id,omitempty"`
	Lang      string `json:"lang"`
	People    int    `json:"people"`
	Available bool   `json:"available"`
	ReleaseID int64  `json:"release_id,omitempty"`
}

func (s *Server) requestSubtitle(ctx context.Context, account *store.Account, req subtitleRequest) (*store.SubtitleRequest, *apiError) {
	key := strconv.FormatInt(account.ID, 10)
	if !s.RequestLimiter.Allow(key) {
		return nil, rateLimitError(s.RequestLimiter, key, "request rate limit exceeded")
	}
	bad := func(msg string) *apiError { return &apiError{http.StatusBadRequest, msg, 0} }

	oshash, err := hash.ParseOSHash(req.OSHash)
	if err != nil {
		return nil, bad(err.Error())
	}
	var phash *hash.PHash
	if req.PHash != "" {
		p, err := hash.ParsePHash(req.PHash)
		if err != nil {
			return nil, bad(err.Error())
		}
		phash = &p
	}
	if req.DurationMs <= 0 {
		return nil, bad("duration_ms must be > 0")
	}
	lang, _, err := subtitle.CanonicalLang(req.Lang)
	if err != nil {
		return nil, bad("lang: no usable language in \"" + req.Lang + "\"")
	}
	title, aerr := validateNameField("title", req.Title, MaxTitleLen)
	if aerr != nil {
		return nil, aerr
	}

	// A withdrawn video must not come back as a request for it.
	if rel, err := s.Store.GetReleaseByOshashAny(ctx, oshash); err == nil && rel.WithdrawnAt != nil {
		return nil, &apiError{http.StatusGone, "release withdrawn", 0}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("api: GetReleaseByOshashAny (request): %v", err)
		return nil, &apiError{http.StatusInternalServerError, "internal error", 0}
	}

	got, err := s.Store.AddRequest(ctx, account.ID, store.NewRequest{
		OSHash: oshash, PHash: phash, DurationMs: req.DurationMs, Lang: lang, Title: title,
	})
	if err != nil {
		return nil, requestError("AddRequest", err)
	}
	return got, nil
}

func requestError(op string, err error) *apiError {
	switch {
	case errors.Is(err, store.ErrRequestRemoved):
		return &apiError{http.StatusGone, "this request was removed by a moderator", 0}
	case errors.Is(err, store.ErrTooManyRequests):
		return &apiError{http.StatusConflict, "you have too many open requests; take some back first", 0}
	case errors.Is(err, store.ErrNotFound):
		return &apiError{http.StatusNotFound, "no such request", 0}
	}
	log.Printf("api: %s: %v", op, err)
	return &apiError{http.StatusInternalServerError, "internal error", 0}
}

// handleRequestSubtitle implements POST /api/v1/requests.
func (s *Server) handleRequestSubtitle(w http.ResponseWriter, r *http.Request) {
	account, ok := s.authenticateStateChange(w, r)
	if !ok {
		return
	}
	var req subtitleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	got, aerr := s.requestSubtitle(r.Context(), account, req)
	if aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	status := http.StatusCreated
	if got.AnswerID != 0 {
		status = http.StatusOK
	}
	writeJSON(w, status, subtitleRequestResponse{
		ID: got.ID, Lang: got.Lang, People: got.People, Available: got.AnswerID != 0, ReleaseID: got.AnswerID,
	})
}

// -- web ---------------------------------------------------------------------

// requestRow is one request as /requests and /me show it.
type requestRow struct {
	ID        int64
	Title     string
	Duration  string
	Lang      string
	Date      string
	People    int
	Mine      bool
	Answered  bool
	ReleaseID int64 // the answer's page, 0 when it has none
}

func requestRows(in []store.SubtitleRequest) []requestRow {
	out := make([]requestRow, 0, len(in))
	for _, q := range in {
		row := requestRow{
			ID: q.ID, Title: "Untitled video", Duration: formatDuration(q.DurationMs), Lang: q.Lang,
			Date: q.CreatedAt.Format("2006-01-02"), People: q.People, Mine: q.Mine, Answered: q.AnswerID != 0,
		}
		if q.Title != nil {
			row.Title = *q.Title
		}
		if q.AnswerListed {
			row.ReleaseID = q.AnswerID
		}
		out = append(out, row)
	}
	return out
}

type requestsPageData struct {
	Title    string
	Lang     string
	LoggedIn bool
	Error    string
	Requests []requestRow
	Older    string
}

// handleRequests implements GET /requests: what people want and nobody has
// uploaded yet. Never indexed: titles here are whatever was typed.
func (s *Server) handleRequests(w http.ResponseWriter, r *http.Request) {
	s.renderRequests(w, r, http.StatusOK, "")
}

func (s *Server) renderRequests(w http.ResponseWriter, r *http.Request, status int, msg string) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if r.Method == http.MethodGet && !s.allowSearch(w, r) {
		return
	}
	var viewer int64
	ares := authFromContext(r)
	if ares == nil {
		if a, err := authenticateWeb(r.Context(), s.Store, r); err == nil {
			ares, r = a, withAuth(r, a)
		}
	}
	if ares != nil {
		viewer = ares.Account.ID
	}
	lang := strings.TrimSpace(r.URL.Query().Get("lang"))
	page := clampQueryInt(r, "page", 0, 0, store.MaxBrowsePage)
	list, err := s.Store.OpenRequests(r.Context(), viewer, lang, page)
	if err != nil {
		log.Printf("api: OpenRequests: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	data := requestsPageData{Title: "Requests", Lang: lang, LoggedIn: ares != nil, Error: msg, Requests: requestRows(list)}
	if len(list) == store.RequestPageSize && page < store.MaxBrowsePage {
		next := url.Values{"page": {strconv.Itoa(page + 1)}}
		if lang != "" {
			next.Set("lang", lang)
		}
		data.Older = "/requests?" + next.Encode()
	}
	s.renderPage(w, r, status, "requests.html", data, false)
}

// handleRequestAction implements POST /requests/{id}/join and /leave.
func (s *Server) handleRequestAction(op func(context.Context, int64, int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ares, err := authenticateWeb(r.Context(), s.Store, r)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if !checkOrigin(w, r) {
			return
		}
		r = withAuth(r, ares)
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		capFormBody(w, r)
		back := "/requests"
		if r.PostFormValue("back") == "/me" {
			back = "/me"
		}
		key := strconv.FormatInt(ares.Account.ID, 10)
		if !s.RequestLimiter.Allow(key) {
			aerr := rateLimitError(s.RequestLimiter, key, "too many changes for now, try again later")
			applyAPIErrorHeaders(w, aerr)
			s.renderRequests(w, r, aerr.status, aerr.msg)
			return
		}
		if err := op(r.Context(), id, ares.Account.ID); err != nil {
			aerr := requestError("request action", err)
			s.renderRequests(w, r, aerr.status, aerr.msg)
			return
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

func (s *Server) handleModRequestRemove(w http.ResponseWriter, r *http.Request) {
	ares, ok := s.requireWebRole(w, r, "mod")
	if !ok || !checkOrigin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.RemoveRequest(r.Context(), id); err != nil {
		aerr := requestError("RemoveRequest", err)
		http.Error(w, aerr.msg, aerr.status)
		return
	}
	log.Printf("api: mod %q removed request %d", ares.Account.Name, id)
	http.Redirect(w, r, "/requests", http.StatusSeeOther)
}

// handleReleaseRequest asks for another language of a release already here.
func (s *Server) handleReleaseRequest(w http.ResponseWriter, r *http.Request) {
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
	rel, err := s.Store.CatalogueRelease(r.Context(), releaseID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("api: CatalogueRelease (request): %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	req := subtitleRequest{OSHash: string(rel.OSHash), DurationMs: rel.DurationMs, Lang: r.PostFormValue("lang")}
	if rel.PHash != nil {
		req.PHash = rel.PHash.String()
	}
	if title := displayTitle(*rel); title != "(untitled)" {
		req.Title = string([]rune(title)[:min(len([]rune(title)), MaxTitleLen)])
	}
	got, aerr := s.requestSubtitle(r.Context(), ares.Account, req)
	if aerr != nil {
		applyAPIErrorHeaders(w, aerr)
		s.renderReleasePage(w, r, releaseID, aerr.status, aerr.msg)
		return
	}
	done := "requested"
	if got.AnswerID != 0 {
		done = "available"
	}
	http.Redirect(w, r, "/release/"+strconv.FormatInt(releaseID, 10)+"?done="+done, http.StatusSeeOther)
}

// uploadValuesFor prefills /upload for ?request=<id>, so an answer lands on
// the very video that was asked about.
func (s *Server) uploadValuesFor(r *http.Request, accountID int64) uploadFormValues {
	id, err := strconv.ParseInt(r.URL.Query().Get("request"), 10, 64)
	if err != nil {
		return uploadFormValues{}
	}
	q, err := s.Store.RequestByID(r.Context(), id, accountID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.Printf("api: RequestByID: %v", err)
		}
		return uploadFormValues{}
	}
	v := uploadFormValues{OSHash: q.OSHash, DurationMs: strconv.FormatInt(q.DurationMs, 10), LangOther: q.Lang}
	if q.PHash != nil {
		v.PHash = hash.PHashFromBigint(*q.PHash).String()
	}
	if q.Title != nil {
		v.Title = *q.Title
	}
	return v
}
