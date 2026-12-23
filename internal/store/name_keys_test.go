package store

import (
	"context"
	"reflect"
	"testing"

	subs "github.com/Anastylosis/subtitlematch"
)

func TestMigrate_RefreshesNameKeysOnce(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	title, stem := "Quiet Harbor (transcribed on 25-Jul-2024)", "QZX-123 Quiet.Harbor"
	id, err := s.CreateRelease(ctx, Release{OSHash: "00000000000000aa", DurationMs: 60000, Title: &title, Stem: &stem})
	if err != nil {
		t.Fatalf("CreateRelease: %v", err)
	}
	bare, err := s.CreateRelease(ctx, Release{OSHash: "00000000000000ab", DurationMs: 60000})
	if err != nil {
		t.Fatalf("CreateRelease: %v", err)
	}
	keys := func(id int64) (tokens, codes []string) {
		t.Helper()
		if err := s.pool.QueryRow(ctx, `SELECT name_tokens, name_codes FROM releases WHERE id = $1`, id).Scan(&tokens, &codes); err != nil {
			t.Fatalf("reading keys: %v", err)
		}
		return tokens, codes
	}
	wantTokens, wantCodes := keys(id)
	spoil := func() {
		t.Helper()
		if _, err := s.pool.Exec(ctx, `UPDATE releases SET name_tokens = '{old}', name_codes = '{JUL-2024}' WHERE id = $1`, id); err != nil {
			t.Fatalf("spoiling keys: %v", err)
		}
	}

	spoil()
	if _, err := s.pool.Exec(ctx, `UPDATE name_key_version SET version = 1`); err != nil {
		t.Fatalf("ageing the version: %v", err)
	}
	if err := Migrate(ctx, s.pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if tokens, codes := keys(id); !reflect.DeepEqual(tokens, wantTokens) || !reflect.DeepEqual(codes, wantCodes) {
		t.Errorf("keys = %v %v, want %v %v", tokens, codes, wantTokens, wantCodes)
	}
	if tokens, _ := keys(bare); tokens != nil {
		t.Errorf("a release without a name got keys %v and would be listed", tokens)
	}
	var version int
	if err := s.pool.QueryRow(ctx, `SELECT version FROM name_key_version`).Scan(&version); err != nil || version != subs.KeyVersion {
		t.Errorf("version = %d (%v), want %d", version, err, subs.KeyVersion)
	}

	spoil()
	if err := Migrate(ctx, s.pool); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if tokens, _ := keys(id); !reflect.DeepEqual(tokens, []string{"old"}) {
		t.Errorf("keys were computed again although the version matched: %v", tokens)
	}
}
