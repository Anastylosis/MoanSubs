package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	stash "github.com/Anastylosis/stash-go"
)

// A field missing from an older Stash fails the whole query, so any name
// added here must exist in the oldest Stash the plugin should run on.
func TestSceneQueriesNameOnlyWhatThePluginReads(t *testing.T) {
	known := map[string]bool{}
	for _, f := range []string{"id", "title", "date", "files", "path", "duration", "fingerprints", "type", "value",
		"performers", "name", "studio", "stash_ids", "endpoint", "stash_id"} {
		known[f] = true
	}
	for _, f := range regexp.MustCompile(`\w+`).FindAllString(sceneSelection, -1) {
		if !known[f] {
			t.Errorf("sceneSelection asks for %q: check that older Stash versions have it, then list it here", f)
		}
	}

	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		_, _ = io.WriteString(w, `{"data":{"findScene":null,"findScenes":{"count":0,"scenes":[]}}}`)
	}))
	defer srv.Close()
	a := &app{stash: stash.NewClient(srv.URL)}
	if _, found, err := a.findScene(context.Background(), "1"); found || err != nil {
		t.Errorf("findScene on a missing scene: %v, %v", found, err)
	}
	if _, _, err := a.findScenes(context.Background(), 1, 10); err != nil {
		t.Error(err)
	}
	for _, b := range bodies {
		if regexp.MustCompile(`production_date|custom_fields|captions`).MatchString(b) {
			t.Errorf("sent %s", b)
		}
	}
}

// The server refuses an upload whose date is only a year or a month, so
// neither query hands one on.
func TestScenesKeepOnlyFullDates(t *testing.T) {
	for in, want := range map[string]string{"2014": "", "2014-05": "", "": "", "2014-05-06": "2014-05-06"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			sc := `{"id":"1","date":"` + in + `"}`
			_, _ = io.WriteString(w, `{"data":{"findScene":`+sc+`,"findScenes":{"count":1,"scenes":[`+sc+`]}}}`)
		}))
		a := &app{stash: stash.NewClient(srv.URL)}
		one, _, err := a.findScene(context.Background(), "1")
		if err != nil || one.Date != want {
			t.Errorf("findScene with date %q: %+v %v", in, one, err)
		}
		all, _, err := a.findScenes(context.Background(), 1, 10)
		if err != nil || len(all) != 1 || all[0].Date != want {
			t.Errorf("findScenes with date %q: %+v %v", in, all, err)
		}
		srv.Close()
	}
}
