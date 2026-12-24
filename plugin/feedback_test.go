package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Anastylosis/MoanSubs/client"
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
