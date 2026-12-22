package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanSubs/internal/store"
)

// order reports whether the titles appear in page in the given order.
func order(page string, titles ...string) bool {
	at := -1
	for _, title := range titles {
		i := strings.Index(page, ">"+title+"<")
		if i <= at {
			return false
		}
		at = i
	}
	return true
}

func TestFinding_FiltersSortsAndLists(t *testing.T) {
	ts, st, token := newTestServer(t)
	up := func(osh, title, studio, date string, performers []string, generated bool) uploadResponse {
		resp := doUpload(t, ts, token, map[string]any{
			"oshash": osh, "duration_ms": 60000, "lang": "en", "body": basicSRT, "title": title,
			"studio": studio, "performers": performers, "date": date, "generated": generated,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("upload %s = %d", title, resp.StatusCode)
		}
		return decodeJSON[uploadResponse](t, resp)
	}
	alpha := up("3000000000000001", "Alpha", "North & Co", "2024-05-01", []string{"Ann Example", "Bea Example"}, false)
	up("3000000000000002", "Beta", "north & co", "2025-01-01", []string{"Ann Example"}, true)
	up("3000000000000003", "Gamma", "South", "", nil, false)
	for range 3 {
		if err := st.IncrementDownloads(context.Background(), alpha.TrackID); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		path          string
		want, notWant []string
	}{
		{"/browse", []string{"Gamma", "Beta", "Alpha"}, nil},
		{"/browse?sort=downloads", []string{"Alpha", "Gamma", "Beta"}, nil},
		{"/browse?sort=date", []string{"Beta", "Alpha", "Gamma"}, nil},
		{"/browse?studio=NORTH+%26+Co", []string{"Beta", "Alpha"}, []string{"Gamma"}},
		{"/browse?performer=bea+example", []string{"Alpha"}, []string{"Beta", "Gamma"}},
		{"/browse?human=1", []string{"Gamma", "Alpha"}, []string{"Beta"}},
		{"/search?q=beta&human=1", nil, []string{"Beta"}},
		{"/search?q=beta", []string{"Beta"}, nil},
	} {
		resp, page := getPage(t, ts.URL+tc.path)
		if resp.StatusCode != http.StatusOK || !order(page, tc.want...) {
			t.Errorf("GET %s = %d, want %v in that order", tc.path, resp.StatusCode, tc.want)
		}
		for _, no := range tc.notWant {
			if strings.Contains(page, ">"+no+"<") {
				t.Errorf("GET %s lists %s", tc.path, no)
			}
		}
	}

	_, studios := getPage(t, ts.URL+"/studios")
	if strings.Count(strings.ToLower(studios), "north &amp; co</a>") != 1 || !strings.Contains(studios, `<span class="note">2</span>`) {
		t.Error("/studios should fold spellings that differ in case into one entry counting 2")
	}
	resp, performers := getPage(t, ts.URL+"/performers")
	if !order(performers, "Ann Example", "Bea Example") {
		t.Error("/performers is not ordered by release count")
	}
	if resp.Header.Get("X-Robots-Tag") == "" {
		t.Error("/performers must stay out of search engines")
	}
}

func TestUploaderPage_ShowsTitlesNotFilenamesWhenIndexable(t *testing.T) {
	st := openTestStore(t)
	srv := NewServer(st)
	stem := "Some.Private.Filename"
	named := store.AccountTrackSummary{ReleaseID: 7, ReleaseStem: &stem}
	if got := srv.listedTitle(named); got != "Some Private Filename" {
		t.Errorf("closed node: %q", got)
	}
	srv.Indexable = true
	if got := srv.listedTitle(named); got != "Release 7" {
		t.Errorf("indexable node: %q, want no filename", got)
	}
}
