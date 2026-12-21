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
