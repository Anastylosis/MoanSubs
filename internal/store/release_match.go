package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// nameCandidateLimit caps how many releases one name-match query can pull
// back for scoring. match.go's in-memory Index used a per-token document-
// frequency cap (tokenDFCap) for the same reason – junk tokens with huge
// postings lists dominate the cost without adding discrimination. A flat
// LIMIT is the SQL-shaped equivalent at this database's scale; revisit
// with a real DF-stats table only if candidate sets start saturating it.
const nameCandidateLimit = 2000

// LookupByNameCandidates returns the releases whose precomputed
// name_tokens overlap rare or whose name_codes overlap codes – the
// candidate-retrieval half of the v2 token scorer (PLAN.md "Matching"
// level 5). This is the Index's byToken/byCode postings lookup moved into
// Postgres (GIN array-overlap instead of in-memory maps); scoring the
// returned candidates still happens in Go via subs.NewIndex over exactly
// this slice, so the ported scorer runs unchanged.
//
// rare are the tokens to search by, tokens all of the name's. Those that share
// most come first, then the shortest names: one that is the query and no more
// must not fall behind the limit.
func (s *Store) LookupByNameCandidates(ctx context.Context, rare, tokens, codes []string) ([]Release, error) {
	if len(rare) == 0 && len(codes) == 0 {
		return nil, nil
	}
	// Empty slices are passed as-is: `col && '{}'` is simply false, which
	// is the wanted no-op for an absent signal.
	rows, err := s.pool.Query(ctx, `
		SELECT `+releaseColumns+`
		FROM releases
		WHERE (name_tokens && $4 OR name_codes && $2) AND withdrawn_at IS NULL
		ORDER BY
			(cardinality(ARRAY(SELECT unnest(name_tokens) INTERSECT SELECT unnest($1::text[]))) +
			 cardinality(ARRAY(SELECT unnest(name_codes) INTERSECT SELECT unnest($2::text[])))) DESC,
			cardinality(name_tokens), id
		LIMIT $3`,
		tokens, codes, nameCandidateLimit, rare)
	if err != nil {
		return nil, fmt.Errorf("store: LookupByNameCandidates: %w", err)
	}
	defer rows.Close()
	return scanReleases(rows)
}

// CountNamed returns how many releases can be matched by name.
func (s *Store) CountNamed(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM releases WHERE name_tokens IS NOT NULL AND withdrawn_at IS NULL`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: CountNamed: %w", err)
	}
	return n, nil
}

// NameWordCounts returns how many releases have each of these name tokens, up to
// limit. The scorer needs it to tell two rare words from two that any title has.
func (s *Store) NameWordCounts(ctx context.Context, tokens []string, limit int) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t, (SELECT count(*) FROM (
			SELECT 1 FROM releases WHERE name_tokens && ARRAY[t] AND withdrawn_at IS NULL LIMIT $2) found)
		FROM unnest($1::text[]) t`, tokens, limit)
	if err != nil {
		return nil, fmt.Errorf("store: NameWordCounts: %w", err)
	}
	with := map[string]int{}
	var token string
	var n int
	if _, err := pgx.ForEachRow(rows, []any{&token, &n}, func() error {
		with[token] = n
		return nil
	}); err != nil {
		return nil, fmt.Errorf("store: NameWordCounts: %w", err)
	}
	return with, nil
}

// CreatorNames returns every distinct studio and performer name recorded
// across releases – the server-side source for subs.NewVocab, replacing
// StashJanitor's live-library performer/studio query. Queried per match
// request for now: at this database's scale the DISTINCT scan is
// negligible, and a stale cached vocabulary mis-splitting a brand-new
// creator's name would be a subtler failure than the query cost. Cache
// with a TTL if profiling ever says otherwise.
func (s *Store) CreatorNames(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT studio FROM releases WHERE studio IS NOT NULL
		UNION
		SELECT DISTINCT unnest(performers) FROM releases WHERE performers IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("store: CreatorNames: %w", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("store: CreatorNames: %w", err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: CreatorNames: %w", err)
	}
	return names, nil
}
