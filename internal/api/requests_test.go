package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanSubs/internal/store"
)

func askFor(t *testing.T, ts *httptest.Server, token string, body map[string]any) (int, subtitleRequestResponse) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/requests", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out subtitleRequestResponse
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestRequests_AskJoinAnswer(t *testing.T) {
	ts, st, owner, token := sessionServer(t)
	otherToken := createWebAccount(t, ts, "other")
	other := jarClient(t)
	doLogin(t, other, ts, "other", testAccountPassword)

	ask := map[string]any{"oshash": "4000000000000001", "phash": "f00df00df00df00d", "duration_ms": 60000, "lang": "pt", "title": "Wanted Clip"}
	if code, _ := askFor(t, ts, "", ask); code != http.StatusUnauthorized {
		t.Errorf("anonymous request = %d, want 401", code)
	}
	code, first := askFor(t, ts, token, ask)
	if code != http.StatusCreated || first.People != 1 || first.Available {
		t.Fatalf("request = %d %+v", code, first)
	}
	if _, again := askFor(t, ts, token, ask); again.ID != first.ID || again.People != 1 {
		t.Errorf("asking twice = %+v, want the same request with one person", again)
	}
	// A re-encode: other oshash, phash two bits away.
	reencode := map[string]any{"oshash": "4000000000000002", "phash": "f00df00df00df00e", "duration_ms": 60400, "lang": "pt"}
	if _, joined := askFor(t, ts, otherToken, reencode); joined.ID != first.ID || joined.People != 2 {
		t.Errorf("re-encode = %+v, want to join request %d", joined, first.ID)
	}

	_, page, _ := webGet(t, http.DefaultClient, ts, "/requests")
	if !strings.Contains(page, "Wanted Clip") || strings.Contains(page, "4000000000000001") {
		t.Error("/requests should show the title and never the fingerprint")
	}
	if _, page, _ := webGet(t, http.DefaultClient, ts, "/requests?lang=de"); strings.Contains(page, "Wanted Clip") {
		t.Error("language filter ignored")
	}
	if _, form, _ := webGet(t, other, ts, fmt.Sprintf("/upload?request=%d", first.ID)); !strings.Contains(form, "4000000000000001") {
		t.Error("the upload form is not filled in from the request")
	}

	// Answered by the re-encode, in a regional variant.
	resp := doUpload(t, ts, otherToken, map[string]any{
		"oshash": "4000000000000002", "phash": "f00df00df00df00e", "duration_ms": 60400, "lang": "pt-BR", "body": basicSRT, "title": "Wanted Clip",
	})
	up := decodeJSON[uploadResponse](t, resp)
	if _, page, _ := webGet(t, http.DefaultClient, ts, "/requests"); strings.Contains(page, "Wanted Clip") {
		t.Error("an answered request is still listed as open")
	}
	if _, me, _ := webGet(t, owner, ts, "/me"); !strings.Contains(me, fmt.Sprintf(`<a href="/release/%d"><b>available</b></a>`, up.ReleaseID)) {
		t.Error("/me does not point at the answer")
	}
	if code, got := askFor(t, ts, token, ask); code != http.StatusOK || !got.Available || got.ReleaseID != up.ReleaseID {
		t.Errorf("asking for what exists = %d %+v", code, got)
	}

	leave := fmt.Sprintf("/requests/%d/leave", first.ID)
	for _, c := range []*http.Client{owner, other} {
		if code, _, _ := webPost(t, c, ts, leave, nil); code != http.StatusSeeOther {
			t.Errorf("leave = %d", code)
		}
	}
	if _, err := st.RequestByID(context.Background(), first.ID, 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("request nobody wants: %v, want ErrNotFound", err)
	}
}

func TestRequests_ReleasePageAndModeratorRemoval(t *testing.T) {
	ts, st, owner, token := sessionServer(t)
	up := mkNamedUpload(t, ts, token, "4000000000000003", "Known Clip", "en")
	rel := fmt.Sprintf("/release/%d", up.ReleaseID)

	if _, _, loc := webPost(t, owner, ts, rel+"/request", url.Values{"lang": {"en"}}); !strings.HasSuffix(loc, "done=available") {
		t.Errorf("asking for a language that is there went to %q", loc)
	}
	if code, _, _ := webPost(t, owner, ts, rel+"/request", url.Values{"lang": {"???"}}); code != http.StatusBadRequest {
		t.Errorf("bad language = %d, want 400", code)
	}
	if _, _, loc := webPost(t, owner, ts, rel+"/request", url.Values{"lang": {"de"}}); !strings.HasSuffix(loc, "done=requested") {
		t.Fatalf("request went to %q", loc)
	}
	list, err := st.OpenRequests(context.Background(), 0, "", 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("open requests = %+v, %v", list, err)
	}

	remove := fmt.Sprintf("/mod/request/%d/remove", list[0].ID)
	if code, _, _ := webPost(t, owner, ts, remove, nil); code != http.StatusNotFound {
		t.Errorf("removal by a plain user = %d, want 404", code)
	}
	if err := st.SetAccountRole(context.Background(), "webuser", "mod"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := webPost(t, owner, ts, remove, nil); code != http.StatusSeeOther {
		t.Errorf("removal = %d", code)
	}
	if code, _, _ := webPost(t, owner, ts, rel+"/request", url.Values{"lang": {"de"}}); code != http.StatusGone {
		t.Errorf("filing a removed request again = %d, want 410", code)
	}

	if err := st.WithdrawRelease(context.Background(), up.ReleaseID, "takedown"); err != nil {
		t.Fatal(err)
	}
	if code, _ := askFor(t, ts, token, map[string]any{"oshash": "4000000000000003", "duration_ms": 60000, "lang": "fr"}); code != http.StatusGone {
		t.Errorf("request for a withdrawn video = %d, want 410", code)
	}
}

func TestRequests_GoWithTheAccount(t *testing.T) {
	ts, st, _, token := sessionServer(t)
	if code, _ := askFor(t, ts, token, map[string]any{"oshash": "4000000000000004", "duration_ms": 60000, "lang": "fr", "title": "Mine"}); code != http.StatusCreated {
		t.Fatal("request failed")
	}
	acc, err := st.GetAccountByName(context.Background(), "webuser")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAccount(context.Background(), acc.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := st.OpenRequests(context.Background(), 0, "", 0); err != nil || len(list) != 0 {
		t.Errorf("requests after account deletion = %+v, %v", list, err)
	}
}
