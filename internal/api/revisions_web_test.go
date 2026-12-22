package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/MoanSubs/internal/store"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

const fixOsh = "2000000000000001"

// webPost submits a form as a same-origin browser would, without following
// the redirect.
func webPost(t *testing.T, c *http.Client, ts *httptest.Server, path string, form url.Values) (int, string, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return webDo(t, c, ts, req)
}

func webDo(t *testing.T, c *http.Client, ts *httptest.Server, req *http.Request) (int, string, string) {
	t.Helper()
	req.Header.Set("Origin", ts.URL)
	noFollow := *c
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header.Get("Location")
}

func webGet(t *testing.T, c *http.Client, ts *httptest.Server, path string) (int, string, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
	return webDo(t, c, ts, req)
}

func postFix(t *testing.T, c *http.Client, ts *httptest.Server, id int64, body, action string) (int, string, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("body", body)
	_ = mw.WriteField("action", action)
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/track/%d/fix", ts.URL, id), &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return webDo(t, c, ts, req)
}

// fixFixture is a titled track by "webuser", plus a second logged-in account.
func fixFixture(t *testing.T) (ts *httptest.Server, st *store.Store, owner, other *http.Client, up uploadResponse) {
	t.Helper()
	ts, st, owner, token := sessionServer(t)
	resp := doUpload(t, ts, token, map[string]any{
		"oshash": fixOsh, "duration_ms": 13000, "lang": "en", "body": revOrigSRT, "title": "Fix Me",
	})
	up = decodeJSON[uploadResponse](t, resp)
	createWebAccount(t, ts, "fixer")
	other = jarClient(t)
	doLogin(t, other, ts, "fixer", testAccountPassword)
	return ts, st, owner, other, up
}

func currentTrack(t *testing.T, st *store.Store, releaseID int64) store.SubtitleTrackSummary {
	t.Helper()
	m, err := st.TrackSummariesByReleaseIDs(context.Background(), []int64{releaseID})
	if err != nil || len(m[releaseID]) != 1 {
		t.Fatalf("summaries = %+v, %v; want exactly one listed track", m, err)
	}
	return m[releaseID][0]
}

func TestFix_CheckPublishHistoryAndRevert(t *testing.T) {
	ts, st, owner, other, up := fixFixture(t)

	code, page, _ := webGet(t, other, ts, fmt.Sprintf("/track/%d/fix", up.TrackID))
	if code != 200 || !strings.Contains(page, "Hello there my friend") {
		t.Fatalf("fix form = %d, want the current text prefilled", code)
	}

	code, page, _ = postFix(t, other, ts, up.TrackID, revSmallFixSRT, "check")
	if code != 200 || !strings.Contains(page, "Publish the fix") || !strings.Contains(page, "<del>Hello there my friend</del>") {
		t.Fatalf("check = %d, want a diff and a publish button", code)
	}
	if got := currentTrack(t, st, up.ReleaseID); got.ID != up.TrackID {
		t.Fatal("checking a fix must not publish it")
	}

	code, page, loc := postFix(t, other, ts, up.TrackID, revSmallFixSRT, "publish")
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=fixed") {
		t.Fatalf("publish = %d %q: %s", code, loc, page)
	}
	head := currentTrack(t, st, up.ReleaseID)
	if head.Revision != 2 {
		t.Fatalf("revision = %d, want 2", head.Revision)
	}

	rel := fmt.Sprintf("/release/%d", up.ReleaseID)
	_, page, _ = webGet(t, owner, ts, rel)
	newer, older := strings.Index(page, "Revision 2 "), strings.Index(page, "Revision 1 ")
	if newer < 0 || older < newer || !strings.Contains(page, "Put back") {
		t.Errorf("history not rendered newest first (rev 2 at %d, rev 1 at %d)", newer, older)
	}
	_, anon, _ := webGet(t, http.DefaultClient, ts, rel)
	if strings.Contains(anon, "Put back") || strings.Contains(anon, "fixer") {
		t.Error("anonymous page offers a revert or names an account that asked for no credit")
	}

	code, page, _ = webGet(t, http.DefaultClient, ts, fmt.Sprintf("/track/%d/diff", head.ID))
	if code != 200 || !strings.Contains(page, "<ins>Hey there my friend</ins>") {
		t.Errorf("diff = %d, want the changed line", code)
	}
	if _, _, loc := webGet(t, other, ts, fmt.Sprintf("/track/%d/fix", up.TrackID)); loc != fmt.Sprintf("/track/%d/fix", head.ID) {
		t.Errorf("fixing an old version redirects to %q, want the current one", loc)
	}

	_, me, _ := webGet(t, owner, ts, "/me")
	if !strings.Contains(me, "Changed by someone else") {
		t.Error("the original uploader is not told on /me")
	}
	if _, me, _ := webGet(t, other, ts, "/me"); strings.Contains(me, "Changed by someone else") {
		t.Error("the person who made the change is told about it")
	}

	back := url.Values{"track_id": {fmt.Sprint(up.TrackID)}}
	if code, page, _ := webPost(t, owner, ts, rel+"/revert", back); code != http.StatusSeeOther {
		t.Fatalf("revert = %d: %s", code, page)
	}
	head = currentTrack(t, st, up.ReleaseID)
	got, err := st.GetSubtitleTrack(context.Background(), head.ID)
	if err != nil || got.Revision != 3 || !strings.Contains(got.Body, "Hello there my friend") {
		t.Errorf("after revert: %+v, %v; want revision 3 with the first text", got, err)
	}
	if code, _, _ := webPost(t, owner, ts, rel+"/revert", back); code != http.StatusConflict {
		t.Errorf("reverting to what is already current = %d, want 409", code)
	}
	if _, me, _ := webGet(t, owner, ts, "/me"); strings.Contains(me, "Changed by someone else") {
		t.Error("still told after putting their own version back")
	}
}

func TestFix_DeclinedIsAskedNotStored(t *testing.T) {
	ts, st, _, other, up := fixFixture(t)
	for _, body := range []string{revTooDifferentSRT, revRetimeSRT} {
		code, page, _ := postFix(t, other, ts, up.TrackID, body, "publish")
		if code != 200 || !strings.Contains(page, "Add as a separate subtitle") || strings.Contains(page, "Publish the fix") {
			t.Errorf("declined publish = %d, want the separate-subtitle offer", code)
		}
		currentTrack(t, st, up.ReleaseID)
	}
	if code, _, _ := postFix(t, other, ts, up.TrackID, revTooDifferentSRT, "separate"); code != http.StatusSeeOther {
		t.Errorf("separate = %d, want 303", code)
	}
	m, _ := st.TrackSummariesByReleaseIDs(context.Background(), []int64{up.ReleaseID})
	if len(m[up.ReleaseID]) != 2 {
		t.Errorf("tracks = %d, want 2", len(m[up.ReleaseID]))
	}
	if code, _, _ := postFix(t, other, ts, up.TrackID, revOrigSRT, "publish"); code != http.StatusBadRequest {
		t.Errorf("unchanged text = %d, want 400", code)
	}
}

// Fixing a typo must not launder a transcript into a human-made subtitle,
// and the original must still be able to come back.
func TestFix_MachineMadeStaysLabelled(t *testing.T) {
	ts, st, owner, token := sessionServer(t)
	up := decodeJSON[uploadResponse](t, doUpload(t, ts, token, map[string]any{
		"oshash": fixOsh, "duration_ms": 13000, "lang": "en", "title": "Robot",
		"body": "WEBVTT\n\nNOTE\n[scriptorium] Generated by scriptorium\n\n" +
			"00:00:01.000 --> 00:00:03.000\nHello there my friend\n\n00:00:10.000 --> 00:00:12.000\nGoodbye now dear friend\n",
	}))
	if !up.Generated {
		t.Skip("fixture marker not detected")
	}
	if code, page, _ := postFix(t, owner, ts, up.TrackID, revSmallFixSRT, "publish"); code != http.StatusSeeOther {
		t.Fatalf("publish = %d: %s", code, page)
	}
	if head := currentTrack(t, st, up.ReleaseID); !head.Generated && !head.DeclaredGenerated {
		t.Error("a fixed transcript lost its machine-made label")
	}
	if code, page, _ := webPost(t, owner, ts, fmt.Sprintf("/release/%d/revert", up.ReleaseID),
		url.Values{"track_id": {fmt.Sprint(up.TrackID)}}); code != http.StatusSeeOther {
		t.Errorf("revert = %d: %s", code, page)
	}
}

func TestModLock_StopsFixesAndReverts(t *testing.T) {
	ts, st, owner, other, up := fixFixture(t)
	if code, _, _ := webPost(t, other, ts, fmt.Sprintf("/mod/track/%d/lock", up.TrackID), nil); code != http.StatusNotFound {
		t.Fatalf("lock by a plain user = %d, want 404", code)
	}
	if err := st.SetAccountRole(context.Background(), "fixer", "mod"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := postFix(t, owner, ts, up.TrackID, revSmallFixSRT, "publish"); code != http.StatusSeeOther {
		t.Fatal("setup fix failed")
	}
	head := currentTrack(t, st, up.ReleaseID)
	if code, _, _ := webPost(t, other, ts, fmt.Sprintf("/mod/track/%d/lock", up.TrackID), nil); code != http.StatusSeeOther {
		t.Fatal("lock failed")
	}
	revert := url.Values{"track_id": {fmt.Sprint(up.TrackID)}}
	if code, _, _ := webPost(t, other, ts, fmt.Sprintf("/release/%d/revert", up.ReleaseID), revert); code != http.StatusLocked {
		t.Errorf("revert by a mod on a locked chain = %d, want 423", code)
	}
	if code, _, _ := postFix(t, other, ts, head.ID, revSmallFixSRT2, "publish"); code != http.StatusLocked && code != http.StatusOK {
		t.Errorf("fix on a locked chain = %d", code)
	}
	if got := currentTrack(t, st, up.ReleaseID); got.ID != head.ID {
		t.Error("a locked chain moved")
	}
	_, page, _ := webGet(t, other, ts, fmt.Sprintf("/mod/track/%d", head.ID))
	if !strings.Contains(page, "Allow changes again") || !strings.Contains(page, "webuser") {
		t.Error("mod page lacks the unlock button or the uploader")
	}
	if code, _, _ := webPost(t, other, ts, fmt.Sprintf("/mod/track/%d/unlock", up.TrackID), nil); code != http.StatusSeeOther {
		t.Fatal("unlock failed")
	}
	if code, _, _ := webPost(t, other, ts, fmt.Sprintf("/release/%d/revert", up.ReleaseID), revert); code != http.StatusSeeOther {
		t.Errorf("revert after unlock = %d, want 303", code)
	}
}

func TestOwnTrack_ManageWithdrawRestore(t *testing.T) {
	ts, st, owner, other, up := fixFixture(t)
	path := fmt.Sprintf("/me/track/%d", up.TrackID)
	if code, _, _ := webGet(t, other, ts, path); code != http.StatusNotFound {
		t.Fatalf("someone else's track = %d, want 404", code)
	}
	save := url.Values{"action": {"save"}, "kind": {"sdh"}, "authorship": {"credited"}, "generated": {"on"}}
	if code, page, _ := webPost(t, owner, ts, path, save); code != http.StatusSeeOther {
		t.Fatalf("save = %d: %s", code, page)
	}
	if got := currentTrack(t, st, up.ReleaseID); got.Kind != "sdh" || got.Authorship != "credited" || !got.DeclaredGenerated {
		t.Errorf("after save: %+v", got)
	}
	if code, _, _ := webPost(t, other, ts, path, url.Values{"action": {"withdraw"}}); code != http.StatusNotFound {
		t.Errorf("withdrawing someone else's = %d, want 404", code)
	}
	if code, _, _ := webPost(t, owner, ts, path, url.Values{"action": {"withdraw"}}); code != http.StatusSeeOther {
		t.Fatal("withdraw failed")
	}
	if code, _, _ := webGet(t, owner, ts, fmt.Sprintf("/release/%d", up.ReleaseID)); code != http.StatusNotFound {
		t.Errorf("release with its only track withdrawn = %d, want 404", code)
	}
	if code, _, _ := webPost(t, owner, ts, path, url.Values{"action": {"restore"}}); code != http.StatusSeeOther {
		t.Fatal("restore failed")
	}

	if err := st.WithdrawTrack(context.Background(), up.TrackID, "takedown"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := webPost(t, owner, ts, path, url.Values{"action": {"restore"}}); code != http.StatusConflict {
		t.Errorf("undoing a moderator's takedown = %d, want 409", code)
	}
}

func TestDiffCues(t *testing.T) {
	c := func(sec int, text string) subtitle.Cue {
		return subtitle.Cue{Start: time.Duration(sec) * time.Second, End: time.Duration(sec+1) * time.Second, Text: text}
	}
	before := []subtitle.Cue{c(1, "same"), c(2, "gone"), c(3, "typo"), c(5, "moved")}
	after := []subtitle.Cue{c(1, "same"), c(3, "fixed"), c(4, "new"), c(6, "moved")}
	d := diffCues(before, after)
	if d.Changed != 4 {
		t.Fatalf("changed = %d, want 4: %+v", d.Changed, d.Rows)
	}
	if d.Rows[0].New != "" || d.Rows[1].New != "fixed" || d.Rows[2].Old != "" || d.Rows[3].NewAt != "00:00:06" {
		t.Errorf("rows = %+v", d.Rows)
	}

	var many []subtitle.Cue
	for i := range 1000 {
		many = append(many, c(i, fmt.Sprint("line ", i)))
	}
	if d := diffCues(many, nil); len(d.Rows) != maxDiffRows || d.Hidden() != 1000-maxDiffRows {
		t.Errorf("rows = %d, hidden = %d; want the cap and the rest counted", len(d.Rows), d.Hidden())
	}
}
