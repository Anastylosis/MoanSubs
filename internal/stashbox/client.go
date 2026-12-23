// Package stashbox looks scenes up on a stash-box instance (stashdb.org and
// its siblings) through stashbox-go, flattening
// its scenes and refusing to dial private addresses.
package stashbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"

	sbox "github.com/Anastylosis/stashbox-go"
)

// DefaultTimeout bounds one request to a stash-box: a stranger's
// third-party service, on the other end of an action a moansubs visitor is
// waiting on synchronously. Callers with their own deadline should set
// Client.HTTPClient's Timeout to 0 and rely on the context instead.
const DefaultTimeout = 15 * time.Second

// ErrUnauthorized is returned when the endpoint answers 401 -- the
// account's stored key is wrong, revoked, or never valid. Never retried:
// a fresh key is the only fix.
var ErrUnauthorized = fmt.Errorf("stashbox: unauthorized (401): the api key was rejected")

// ErrRateLimited is returned when the endpoint answers 429 -- the box is
// asking this key to slow down. Never retried in a loop; the caller's own
// per-account rate limit is the backstop against hammering it anyway.
var ErrRateLimited = fmt.Errorf("stashbox: rate limited (429): slow down")

// ErrRedirected: a redirect is never followed, since net/http would carry
// the custom ApiKey header to the new host.
var ErrRedirected = fmt.Errorf("stashbox: endpoint answered with a redirect")

// ErrPrivateAddress: the endpoint resolved to non-public address space and
// AllowPrivate is unset.
var ErrPrivateAddress = fmt.Errorf("stashbox: refusing to dial a private or internal address")

// Client talks GraphQL to one stash-box endpoint on behalf of one api key.
// Fields are set once at construction; a Client is safe for concurrent
// use precisely because none are mutated afterward.
type Client struct {
	Endpoint string
	APIKey   string
	// HTTPClient defaults to a private client with DefaultTimeout, dial-time
	// private-address checking, and no redirect-following when nil.
	HTTPClient *http.Client
	// AllowPrivate permits loopback, link-local and RFC1918/ULA
	// destinations. Off by default: only a caller who chose the endpoint
	// themselves (an operator's allow-list entry or CLI sweep) sets it.
	AllowPrivate bool
}

// New returns a Client for endpoint (already normalized -- see
// hash.NormalizeStashEndpoint) authenticating as apiKey.
func New(endpoint, apiKey string) *Client {
	return &Client{Endpoint: endpoint, APIKey: apiKey}
}

// Scene is the subset of a stash-box scene this package's three queries
// fill in -- enough to prefill moansubs' own title/date/studio/performers
// fields (WP-C9b spec), nothing this codebase has no use for.
type Scene struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Date       string   `json:"date"`
	Studio     string   `json:"studio"`
	Performers []string `json:"performers"`
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = c.dialer().DialContext
	return &http.Client{
		Timeout:       DefaultTimeout,
		Transport:     transport,
		CheckRedirect: refuseRedirects,
	}
}

func refuseRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// dialer checks the resolved address right before connect(2), so DNS
// rebinding cannot slip a private address past a hostname check.
func (c *Client) dialer() *net.Dialer {
	d := &net.Dialer{Timeout: DefaultTimeout}
	if c.AllowPrivate {
		return d
	}
	d.Control = func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrPrivateAddress, err)
		}
		ip := net.ParseIP(host)
		if ip == nil || isPrivateOrLocalAddress(ip) {
			return ErrPrivateAddress
		}
		return nil
	}
	return d
}

// isPrivateOrLocalAddress reports whether ip lies outside public address space.
func isPrivateOrLocalAddress(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsPrivate()
}

// box is the client for one call: the shared library, over httpClient.
func (c *Client) box() *sbox.Client {
	return sbox.NewClient(c.Endpoint, sbox.WithAPIKey(c.APIKey), sbox.WithHTTPClient(c.httpClient()),
		sbox.WithUserAgent("moansubs"), sbox.WithMaxResponseBytes(4<<20), sbox.WithSceneFields(sceneFields))
}

// wireError adds this package's sentinels to the library's.
func wireError(err error) error {
	switch {
	case errors.Is(err, sbox.ErrUnauthorized):
		return ErrUnauthorized
	case errors.Is(err, sbox.ErrRateLimited):
		return ErrRateLimited
	case errors.Is(err, sbox.ErrRedirect):
		return fmt.Errorf("%w: %w", ErrRedirected, err)
	}
	return err
}

// sceneFields asks for no more than Scene holds; ThePornDB has gaps in the rest.
const sceneFields = ` id title release_date studio { name } performers { performer { name } } `

func flatten(w sbox.Scene) Scene {
	s := Scene{ID: w.ID, Title: w.Title, Date: w.ReleaseDate}
	if w.Studio != nil {
		s.Studio = w.Studio.Name
	}
	for _, p := range w.Performers {
		s.Performers = append(s.Performers, p.Performer.Name)
	}
	return s
}

// FindSceneByFingerprint looks up scenes by a single fingerprint;
// algorithm is "OSHASH" or "PHASH". The library sends no duration: ThePornDB
// lacks the field, and a hash hit is strong evidence on its own.
func (c *Client) FindSceneByFingerprint(ctx context.Context, algorithm, hash string, _ int) ([]Scene, error) {
	found, err := c.box().FindScenesByFingerprints(ctx, [][]sbox.Hash{{{Algorithm: sbox.Algorithm(algorithm), Value: hash}}})
	if err != nil {
		return nil, wireError(err)
	}
	var out []Scene
	for _, w := range found[0] {
		out = append(out, flatten(w))
	}
	return out, nil
}

// FindScene looks up one scene by its stash-box id ("I have the UUID",
// WP-C9b spec). Returns (nil, nil) when the id doesn't exist on this
// endpoint -- an unknown id is an empty result, not an error.
func (c *Client) FindScene(ctx context.Context, id string) (*Scene, error) {
	w, found, err := c.box().FindScene(ctx, id)
	if err != nil || !found {
		return nil, wireError(err)
	}
	scene := flatten(*w)
	return &scene, nil
}

// SearchScene runs a free-text title search -- the fallback when neither a
// fingerprint nor a UUID is at hand. It sends the older searchScene itself:
// ThePornDB lacks the searchScenes that the library calls.
func (c *Client) SearchScene(ctx context.Context, term string) ([]Scene, error) {
	data, err := c.box().Execute(ctx, `query($term: String!) { searchScene(term: $term) {`+sceneFields+`} }`, map[string]any{"term": term})
	if err != nil {
		return nil, wireError(err)
	}
	var r struct {
		SearchScene []sbox.Scene `json:"searchScene"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("stashbox: decoding searchScene: %w", err)
	}
	out := make([]Scene, len(r.SearchScene))
	for i, w := range r.SearchScene {
		out[i] = flatten(w)
	}
	return out, nil
}
