package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/MoanSubs/internal/store"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

func previewBody(n int) string {
	cues := make([]subtitle.Cue, n)
	for i := range cues {
		at := time.Duration(i+1) * 10 * time.Second
		cues[i] = subtitle.Cue{Start: at, End: at + 2*time.Second, Text: fmt.Sprintf("line %d", i+1)}
	}
	return subtitle.RenderSRT(cues)
}

func TestBuildPreview_Sections(t *testing.T) {
	for _, tc := range []struct {
		cues  int
		first []string
	}{
		{1, []string{"line 1"}},
		{15, []string{"line 1"}},
		{16, []string{"line 1", "line 7", "line 12"}},
		{100, []string{"line 6", "line 49", "line 91"}},
	} {
		p, err := buildPreview(previewBody(tc.cues))
		if err != nil {
			t.Fatal(err)
		}
		var first []string
		seen := map[string]bool{}
		for _, s := range p.Sections {
			first = append(first, s[0].Text)
			for _, c := range s {
				if seen[c.Text] {
					t.Errorf("%d cues: %q shown twice", tc.cues, c.Text)
				}
				seen[c.Text] = true
			}
		}
		if !slices.Equal(first, tc.first) || p.Cues != tc.cues {
			t.Errorf("%d cues: got %d, sections starting %v, want %v", tc.cues, p.Cues, first, tc.first)
		}
	}
}

func TestBuildPreview_Facts(t *testing.T) {
	body := "1\n00:00:01,000 --> 00:00:02,000\nTranscribed by a machine [scriptorium]\n\n" +
		"2\n00:00:10,000 --> 00:01:00,000\n<i>long</i> line\n\n" +
		"3\n00:00:20,000 --> 00:00:21,000\n" + strings.Repeat("ż", 500) + "\n\n" +
		"4\n00:03:00,000 --> 00:03:02,500\nlast\n\n"
	p, err := buildPreview(body)
	if err != nil {
		t.Fatal(err)
	}
	// The overlap means the gap runs from the longer line's end, not line 3's.
	if p.Cues != 3 || p.FirstMs != 10_000 || p.LastMs != 182_500 || p.LongestGapMs != 120_000 || p.LongestGapAtMs != 60_000 {
		t.Errorf("facts = %+v", p)
	}
	if got := p.Sections[0][0].Text; got != "long line" {
		t.Errorf("markup kept: %q", got)
	}
	if got := []rune(p.Sections[0][1].Text); len(got) != maxPreviewCueRunes+1 {
		t.Errorf("long line is %d runes", len(got))
	}

	only := "1\n00:00:01,000 --> 00:00:02,000\n[stash-subs]\n\n"
	if p, err := buildPreview(only); err != nil || p.Cues != 1 {
		t.Errorf("a track of nothing but the marker: %+v, %v", p, err)
	}
}

func TestPreviewSubtitle(t *testing.T) {
	ts, st := webServer(t, true)
	ctx := context.Background()
	a := mkTitledRelease(t, st, "9fb6be9c13df176c", 2206920, "Preview Scene")
	b := mkTitledRelease(t, st, "244237405dbaece9", 2210000, "Preview Scene")
	var ids []int64
	for _, rel := range []int64{a.ID, b.ID} {
		id, err := st.CreateSubtitleTrack(ctx, store.SubtitleTrack{ReleaseID: rel, Lang: "en", Body: previewBody(40)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if _, err := st.LinkReleases(ctx, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetOffset(ctx, ids[0], b.ID, 3000, store.OffsetMeasured); err != nil {
		t.Fatal(err)
	}
	url := ts.URL + "/api/v1/subtitles/" + itoaAPI(ids[0]) + "/preview"

	_, raw := getBody(t, url)
	var p previewResponse
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if p.ID != ids[0] || p.Lang != "en" || p.Cues != 40 || p.FirstMs != 10_000 || len(p.Sections) != 3 || p.OffsetFrom != "" {
		t.Errorf("preview = %+v", p)
	}
	_, raw = getBody(t, url+"?for_release="+itoaAPI(b.ID))
	p = previewResponse{}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if p.FirstMs != 13_000 || p.OffsetMs != 3000 || p.OffsetFrom == "" {
		t.Errorf("sibling preview not retimed: %+v", p)
	}

	// The page: shut by default, open under the track asked for, retimed for
	// a sibling, and never for a track the page does not list.
	page := ts.URL + "/release/" + itoaAPI(b.ID)
	if _, body := getBody(t, page); strings.Contains(body, `id="preview"`) || !strings.Contains(body, "?preview="+itoaAPI(ids[0])+"#preview") {
		t.Error("the page should offer a preview and not open one")
	}
	resp, body := getBody(t, page+"?preview="+itoaAPI(ids[0]))
	if strings.Count(body, `id="preview"`) != 1 || !strings.Contains(body, "00:00:33  line 3") {
		t.Errorf("sibling preview missing or not retimed:\n%s", body)
	}
	if got := resp.Header.Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
		t.Errorf("an open preview is indexable: %q", got)
	}
	if _, body := getBody(t, page+"?preview=999999"); strings.Contains(body, `id="preview"`) {
		t.Error("previewed a track the page does not list")
	}

	track, err := st.GetSubtitleTrack(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if track.Downloads != 0 {
		t.Errorf("previews counted as %d downloads", track.Downloads)
	}

	if resp, _ := getBody(t, ts.URL+"/api/v1/subtitles/999999/preview"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown track = %d", resp.StatusCode)
	}
	if err := st.WithdrawTrack(ctx, ids[0], "test"); err != nil {
		t.Fatal(err)
	}
	if resp, _ := getBody(t, url); resp.StatusCode != http.StatusGone {
		t.Errorf("withdrawn track = %d", resp.StatusCode)
	}
}

func TestPreview_SharesTheDownloadBudget(t *testing.T) {
	ts, st := webServer(t, true)
	rel := mkTitledRelease(t, st, "9fb6be9c13df176c", 2206920, "Preview Scene")
	id, err := st.CreateSubtitleTrack(context.Background(), store.SubtitleTrack{ReleaseID: rel.ID, Lang: "en", Body: previewBody(3)})
	if err != nil {
		t.Fatal(err)
	}
	page := ts.URL + "/release/" + itoaAPI(rel.ID) + "?preview=" + itoaAPI(id)
	for range DownloadRateLimitPerMinute + 5 {
		if resp, _ := getBody(t, ts.URL+"/api/v1/subtitles/"+itoaAPI(id)+"/preview"); resp.StatusCode == http.StatusTooManyRequests {
			_, body := getBody(t, page)
			if !strings.Contains(body, "Too many previews") {
				t.Error("the page previewed past the limit")
			}
			return
		}
	}
	t.Error("previews are not rate limited")
}
