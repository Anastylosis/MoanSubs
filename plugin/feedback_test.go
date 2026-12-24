package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Anastylosis/MoanSubs/client"
	stash "github.com/Anastylosis/stash-go"
)

func TestWithRetry_PanelDoesNotKeepSomebodyWaiting(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer ts.Close()
	a := &app{ms: client.New(ts.URL, "tok"), panel: true}
	start := time.Now()
	_, err := a.preview(context.Background(), 5, 0)
	if err == nil || !strings.Contains(err.Error(), "try again in 2m0s") || time.Since(start) > 5*time.Second {
		t.Errorf("err = %v after %s, want to be told the wait at once", err, time.Since(start))
	}
}

func TestStopsTask_RefusedToken(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()
	a := &app{ms: client.New(ts.URL, "tok")}
	st := &contributeStats{}
	err := a.sendMetadata(context.Background(), []client.MetadataEntry{{OSHash: "0123456789abcdef"}}, st)
	if err == nil || !stopsTask(err) {
		t.Errorf("err = %v, want one that ends the task", err)
	}
	if stopsTask(errors.New("other")) || stopsTask(nil) {
		t.Error("an ordinary failure must not end the task")
	}
}

func TestContribute_WaitsForTheLimit(t *testing.T) {
	setDownloadTuning(t, 25, time.Microsecond)
	var hits atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) <= 8 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"known":true,"recorded":true}]}`))
	}))
	defer ts.Close()
	a := &app{ms: client.New(ts.URL, "tok")}
	st := &contributeStats{}
	if err := a.sendMetadata(context.Background(), []client.MetadataEntry{{OSHash: "0123456789abcdef"}}, st); err != nil || st.Recorded != 1 || st.Errors != 0 {
		t.Errorf("err = %v, stats %+v; want it recorded", err, st)
	}
}

func TestRequest(t *testing.T) {
	scans := 0
	st := downloadStash(t, "1", sceneFile(t, "clip.mp4"), &scans)
	defer st.Close()
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/requests" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("got %s with %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		got = nil
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"id":1,"lang":"de","people":3,"available":true,"release_id":7}`))
	}))
	defer ts.Close()

	a := &app{stash: stash.NewClient(st.URL), ms: client.New(ts.URL, "tok"), panel: true}
	res, err := a.request(context.Background(), "1", " de ", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := (requestResult{Lang: "de", People: 3, Available: true, URL: ts.URL + "/release/7"}); res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if _, sent := got["title"]; sent || got["lang"] != "de" {
		t.Errorf("sent %v; want the language, and no title nobody agreed to publish", got)
	}
	if _, err := (&app{ms: client.New(ts.URL, "")}).request(context.Background(), "1", "de", false); err == nil {
		t.Error("no error without a token")
	}
}

func TestFit(t *testing.T) {
	var calls []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ReleaseID int64 `json:"release_id"`
			Fits      bool  `json:"fits"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if body.ReleaseID != 7 || body.Fits {
			t.Errorf("body = %+v, want release 7 and no fit", body)
		}
		_, _ = w.Write([]byte(`{"fits":1,"misfits":2}`))
	}))
	defer ts.Close()
	a := &app{ms: client.New(ts.URL, "tok")}
	res, err := a.fit(context.Background(), 5, 7, -1)
	if err != nil || res != (fitResult{Fits: 1, Misfits: 2}) {
		t.Errorf("fit = %+v, %v", res, err)
	}
	if _, err := a.fit(context.Background(), 5, 7, 0); err != nil {
		t.Error(err)
	}
	if len(calls) != 2 || calls[1] != "DELETE /api/v1/subtitles/5/fit?release_id=7" {
		t.Errorf("calls = %q", calls)
	}
	if _, err := a.fit(context.Background(), 5, 7, 2); err == nil {
		t.Error("a value of 2 was accepted")
	}
}

func TestWithRetry_Outage(t *testing.T) {
	setDownloadTuning(t, 25, time.Millisecond)
	orig := maxOutageWait
	maxOutageWait = 10 * time.Millisecond
	t.Cleanup(func() { maxOutageWait = orig })
	ts := httptest.NewServer(http.NotFoundHandler())
	ts.Close() // nobody listens there any more

	for _, reached := range []bool{false, true} {
		a := &app{ms: client.New(ts.URL, ""), reached: reached}
		calls := 0
		err := a.withRetry(context.Background(), func() error {
			calls++
			_, err := a.ms.Version(context.Background())
			return err
		})
		if !stopsTask(err) || (calls > 1) != reached {
			t.Errorf("reached=%v: %d calls, err = %v; want the task ended, after waiting only for a server that was there", reached, calls, err)
		}
	}
}
