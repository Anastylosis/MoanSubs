package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanSubs/client"
	"github.com/Anastylosis/MoanSubs/hash"
	"github.com/Anastylosis/MoanSubs/internal/subtitle"
)

// TestSharedVectors runs the cases the Cove extension has to pass too; see
// testdata/matching.
func TestSharedVectors(t *testing.T) {
	raw, err := os.ReadFile("../testdata/matching/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		OSHash []struct {
			In     string
			Prefix *string
		}
		PHash []struct {
			In     string
			Full   *string
			Blocks []string
		}
		Endpoint []struct {
			In         string
			Normalized *string
			Hash       *string
		}
		Language []struct {
			In   string
			Base *string
		}
		Rank struct {
			OSHash     string
			PHash      string
			DurationMs int64 `json:"duration_ms"`
			Releases   []client.Release
			Bucketed   []string
			ExactMode  []string `json:"exact_mode"`
			NoPHash    []string `json:"no_phash"`
		}
		Sidecar struct {
			Video string
			Files []string
			Found []string
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	check := func(what, in string, got string, err error, want *string) {
		t.Helper()
		if want == nil {
			if err == nil {
				t.Errorf("%s(%q) = %q, want an error", what, in, got)
			}
		} else if err != nil || got != *want {
			t.Errorf("%s(%q) = %q, %v, want %q", what, in, got, err, *want)
		}
	}

	dir := t.TempDir()
	for _, name := range v.Sidecar.Files {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sidecars, err := discoverSidecars(filepath.Join(dir, v.Sidecar.Video))
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, sc := range sidecars {
		suffix := strings.TrimPrefix(filepath.Base(sc.Path), strings.TrimSuffix(v.Sidecar.Video, "mp4"))
		found = append(found, fmt.Sprintf("%s %s %s", suffix, sc.Lang, sc.Kind))
	}
	if !slices.Equal(found, v.Sidecar.Found) {
		t.Errorf("sidecars = %q, want %q", found, v.Sidecar.Found)
	}

	for _, c := range v.OSHash {
		h, err := hash.ParseOSHash(c.In)
		got := ""
		if err == nil {
			got = h.BucketPrefix()
		}
		check("oshash", c.In, got, err, c.Prefix)
	}
	for _, c := range v.PHash {
		h, err := hash.ParsePHash(c.In)
		check("phash", c.In, h.String(), err, c.Full)
		if err != nil {
			continue
		}
		var blocks []string
		for _, b := range h.Blocks() {
			blocks = append(blocks, fmt.Sprintf("%x", b))
		}
		if !slices.Equal(blocks, c.Blocks) {
			t.Errorf("blocks(%q) = %q, want %q", c.In, blocks, c.Blocks)
		}
	}
	for _, c := range v.Endpoint {
		n, err := hash.NormalizeStashEndpoint(c.In)
		check("endpoint", c.In, n, err, c.Normalized)
		if err == nil {
			check("endpoint hash", c.In, hash.EndpointHash(n), nil, c.Hash)
		}
	}
	for _, c := range v.Language {
		b, err := subtitle.BaseLang(c.In)
		check("language", c.In, b, err, c.Base)
	}

	ph, err := hash.ParsePHash(v.Rank.PHash)
	if err != nil {
		t.Fatal(err)
	}
	rank := func(ph *hash.PHash, exact bool) []string {
		var out []string
		for _, c := range rankCandidates(v.Rank.Releases, mustOSHash(t, v.Rank.OSHash), ph, v.Rank.DurationMs, exact) {
			s := fmt.Sprintf("%d %s %d", c.Release.ID, c.Confidence, c.HammingDistance)
			if c.SiblingOf != 0 {
				shift := "unknown"
				if c.SiblingSyncKnown {
					shift = fmt.Sprint(c.SiblingOffsetMs)
				}
				s += fmt.Sprintf(" sibling %d shift %s", c.SiblingOf, shift)
			}
			out = append(out, s)
		}
		return out
	}
	for name, c := range map[string]struct{ got, want []string }{
		"bucketed":   {rank(&ph, false), v.Rank.Bucketed},
		"exact mode": {rank(&ph, true), v.Rank.ExactMode},
		"no phash":   {rank(nil, false), v.Rank.NoPHash},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, c.got, c.want)
		}
	}
}
