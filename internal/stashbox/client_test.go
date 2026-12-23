package stashbox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// fakeBox is a minimal GraphQL server standing in for a real stash-box:
// enough to exercise Client's request shape, auth header, and the three
// query methods, without a dependency on any live third party.
type fakeBox struct {
	wantAPIKey string
	status     int // 0 means 200
	// body, when set, is written verbatim instead of the query-shaped reply
	// below -- used for the 401/429 cases, which stash-box answers with a
	// plain body rather than a GraphQL error envelope.
	scenes json.RawMessage // canned scene list for fingerprint/searchScene results
	scene  json.RawMessage // canned findScene result ("null" for not-found)
	gqlErr string
}

func (f *fakeBox) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if f.wantAPIKey != "" && r.Header.Get("ApiKey") != f.wantAPIKey {
			t.Errorf("ApiKey header = %q, want %q", r.Header.Get("ApiKey"), f.wantAPIKey)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		var req struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decoding request body: %v", err)
		}

		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		if f.gqlErr != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"message": f.gqlErr}}})
			return
		}

		var field string
		var payload json.RawMessage
		switch {
		case strings.Contains(req.Query, "findScenesBySceneFingerprints"):
			// One inner list per queried fingerprint; the client sends one.
			field, payload = "findScenesBySceneFingerprints", json.RawMessage("["+string(f.scenes)+"]")
		case strings.Contains(req.Query, "findScene("):
			field, payload = "findScene", f.scene
		case strings.Contains(req.Query, "searchScene("):
			field, payload = "searchScene", f.scenes
		default:
			t.Fatalf("unrecognized query: %s", req.Query)
		}
		if payload == nil {
			payload = json.RawMessage("null")
		}
		data, err := json.Marshal(map[string]json.RawMessage{field: payload})
		if err != nil {
			t.Fatalf("marshaling data: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]json.RawMessage{"data": data})
	}
}

const wireScene = `{"id":"c72cba4a-1e2b-4f0e-8f3a-1234567890ab","title":"A Scene","release_date":"2024-01-02",` +
	`"studio":{"name":"A Studio"},"performers":[{"performer":{"name":"Alice"}},{"performer":{"name":"Bob"}}]}`

func wantScene() Scene {
	return Scene{
		ID: "c72cba4a-1e2b-4f0e-8f3a-1234567890ab", Title: "A Scene", Date: "2024-01-02",
		Studio: "A Studio", Performers: []string{"Alice", "Bob"},
	}
}

func TestFindSceneByFingerprint(t *testing.T) {
	f := &fakeBox{wantAPIKey: "secret", scenes: json.RawMessage("[" + wireScene + "]")}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "secret")
	c.AllowPrivate = true
	got, err := c.FindSceneByFingerprint(context.Background(), "OSHASH", "abc123", 1234000)
	if err != nil {
		t.Fatalf("FindSceneByFingerprint: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], wantScene()) {
		t.Errorf("FindSceneByFingerprint = %+v, want [%+v]", got, wantScene())
	}
}

func TestFindSceneByFingerprint_NoMatch(t *testing.T) {
	f := &fakeBox{scenes: json.RawMessage("[]")}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "k")
	c.AllowPrivate = true
	got, err := c.FindSceneByFingerprint(context.Background(), "PHASH", "def456", 0)
	if err != nil {
		t.Fatalf("FindSceneByFingerprint: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("FindSceneByFingerprint (no match) = %+v, want empty", got)
	}
}

func TestFindScene(t *testing.T) {
	f := &fakeBox{scene: json.RawMessage(wireScene)}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "k")
	c.AllowPrivate = true
	got, err := c.FindScene(context.Background(), "c72cba4a-1e2b-4f0e-8f3a-1234567890ab")
	if err != nil {
		t.Fatalf("FindScene: %v", err)
	}
	if got == nil || !reflect.DeepEqual(*got, wantScene()) {
		t.Errorf("FindScene = %+v, want %+v", got, wantScene())
	}
}

func TestFindScene_UnknownIDReturnsNilNil(t *testing.T) {
	f := &fakeBox{scene: json.RawMessage("null")}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "k")
	c.AllowPrivate = true
	got, err := c.FindScene(context.Background(), "00000000-0000-0000-0000-000000000000")
	if err != nil {
		t.Fatalf("FindScene: %v", err)
	}
	if got != nil {
		t.Errorf("FindScene (unknown id) = %+v, want nil", got)
	}
}

func TestSearchScene(t *testing.T) {
	f := &fakeBox{scenes: json.RawMessage("[" + wireScene + "]")}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "k")
	c.AllowPrivate = true
	got, err := c.SearchScene(context.Background(), "a scene")
	if err != nil {
		t.Fatalf("SearchScene: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], wantScene()) {
		t.Errorf("SearchScene = %+v, want [%+v]", got, wantScene())
	}
}

func TestClient_Unauthorized(t *testing.T) {
	f := &fakeBox{status: http.StatusUnauthorized}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "bad-key")
	c.AllowPrivate = true
	if _, err := c.FindScene(context.Background(), "c72cba4a-1e2b-4f0e-8f3a-1234567890ab"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("FindScene with a 401: got %v, want ErrUnauthorized", err)
	}
}

func TestClient_RateLimited(t *testing.T) {
	f := &fakeBox{status: http.StatusTooManyRequests}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "k")
	c.AllowPrivate = true
	if _, err := c.SearchScene(context.Background(), "term"); !errors.Is(err, ErrRateLimited) {
		t.Errorf("SearchScene with a 429: got %v, want ErrRateLimited", err)
	}
}

func TestClient_GraphQLErrorSurfaces(t *testing.T) {
	f := &fakeBox{gqlErr: "malformed fingerprint"}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := New(ts.URL, "k")
	c.AllowPrivate = true
	_, err := c.FindSceneByFingerprint(context.Background(), "OSHASH", "abc123", 0)
	if err == nil || !strings.Contains(err.Error(), "malformed fingerprint") {
		t.Errorf("FindSceneByFingerprint error = %v, want it to mention the GraphQL error", err)
	}
}

// TestClient_RedirectNotFollowed guards against a stash-box (or anything
// on the redirect chain) forwarding the caller's ApiKey header to a host
// of its choosing. Go's http.Client strips only Authorization/Cookie/
// WWW-Authenticate on a cross-host redirect -- ApiKey is a custom header
// and would otherwise be forwarded verbatim.
func TestClient_RedirectNotFollowed(t *testing.T) {
	var sawSecond bool
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawSecond = true
		if got := r.Header.Get("ApiKey"); got != "" {
			t.Errorf("second server saw ApiKey header %q, want it never to receive the request at all", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer second.Close()

	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("ApiKey"); got != "secret" {
			t.Errorf("first server ApiKey header = %q, want %q", got, "secret")
		}
		http.Redirect(w, r, second.URL, http.StatusTemporaryRedirect)
	}))
	defer first.Close()

	c := New(first.URL, "secret")
	c.AllowPrivate = true
	_, err := c.FindScene(context.Background(), "c72cba4a-1e2b-4f0e-8f3a-1234567890ab")
	if !errors.Is(err, ErrRedirected) {
		t.Errorf("FindScene across a 307: got %v, want ErrRedirected", err)
	}
	if sawSecond {
		t.Error("the redirect target received a request; the ApiKey-bearing request must never be forwarded")
	}
}

// TestClient_PrivateAddressRefusedByDefault guards the other half of the
// SSRF surface: a Client built without opting into AllowPrivate (the zero
// value, as internal/api uses for an endpoint the wildcard admitted
// rather than an operator naming it) must never dial the loopback address
// its own test server happens to be listening on.
func TestClient_PrivateAddressRefusedByDefault(t *testing.T) {
	f := &fakeBox{}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := &Client{Endpoint: ts.URL, APIKey: "k"} // zero value: AllowPrivate false
	_, err := c.FindScene(context.Background(), "c72cba4a-1e2b-4f0e-8f3a-1234567890ab")
	if !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("FindScene against a loopback endpoint with AllowPrivate unset: got %v, want ErrPrivateAddress", err)
	}
}

// TestClient_AllowPrivateReachesLoopback is
// TestClient_PrivateAddressRefusedByDefault's converse: the opt-out
// actually opts out, for the case internal/api uses it (an endpoint
// named verbatim in the allow-list, e.g. an operator's own LAN box).
func TestClient_AllowPrivateReachesLoopback(t *testing.T) {
	f := &fakeBox{scene: json.RawMessage(wireScene)}
	ts := httptest.NewServer(f.handler(t))
	defer ts.Close()

	c := &Client{Endpoint: ts.URL, APIKey: "k", AllowPrivate: true}
	got, err := c.FindScene(context.Background(), "c72cba4a-1e2b-4f0e-8f3a-1234567890ab")
	if err != nil {
		t.Fatalf("FindScene with AllowPrivate: %v", err)
	}
	if got == nil || !reflect.DeepEqual(*got, wantScene()) {
		t.Errorf("FindScene with AllowPrivate = %+v, want %+v", got, wantScene())
	}
}
