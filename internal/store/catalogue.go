package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// catalogueBrowsePageSize and catalogueSearchCap are the two size limits
// WP-C2's spec names explicitly: /browse pages 50 releases at a time,
// /search retrieves up to 200 name-token candidates before the API layer
// truncates to the first 50 it actually renders.
const (
	CatalogueBrowsePageSize = 50
	CatalogueSearchCap      = 200
)

// hasVisibleTrack is the EXISTS clause every catalogue query shares: a
// release only belongs on a public page when at least one of its tracks is
// currently the live head of its chain (trackIsHead) – the release's own
// withdrawn_at is checked separately, since WithdrawRelease cascades onto
// every track but a track can also be withdrawn on its own. $N is the
// placeholder position for the optional lang filter; leave lang empty to
// skip it. humanOnly leaves out machine-made tracks.
func hasVisibleTrack(langPlaceholder string, humanOnly bool) string {
	clause := `EXISTS (SELECT 1 FROM subtitle_tracks t WHERE t.release_id = r.id AND ` + trackIsHead("t")
	if langPlaceholder != "" {
		clause += ` AND t.lang = ` + langPlaceholder
	}
	if humanOnly {
		clause += ` AND NOT (t.generated OR t.declared_generated)`
	}
	return clause + `)`
}

// Sort orders for BrowseFilter. SortNew pages by AfterID, the others by Page:
// their keys move with every download, so a cursor on them would skip rows.
const (
	SortNew       = "new"
	SortDownloads = "downloads"
	SortRating    = "rating"
	SortDate      = "date"
)

// MaxBrowsePage bounds the offset a Page-sorted listing can be asked for.
const MaxBrowsePage = 200

// BrowseFilter narrows and orders /browse. The zero value is everything,
// newest first.
type BrowseFilter struct {
	AfterID   int64 // SortNew only: ids lower than this
	Page      int   // the other sorts: 0-based
	Lang      string
	Studio    string // whole name, any case
	Performer string // whole name, any case
	HumanOnly bool   // at least one subtitle that isn't machine-made
	Sort      string
}

// BrowseReleases returns up to CatalogueBrowsePageSize releases that carry
// name metadata (name_tokens IS NOT NULL – GetOrCreateRelease's own notion
// of "has name metadata") and have at least one visible track. A release
// with no name metadata at all is never returned – WP-C2: "nothing to show
// but a hash". Lang and HumanOnly must hold for one and the same track.
func (s *Store) BrowseReleases(ctx context.Context, f BrowseFilter) ([]Release, error) {
	conds := []string{`r.name_tokens IS NOT NULL`, `r.withdrawn_at IS NULL`}
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}

	langPlaceholder := ""
	if f.Lang != "" {
		langPlaceholder = arg(f.Lang)
	}
	conds = append(conds, hasVisibleTrack(langPlaceholder, f.HumanOnly))
	if f.Studio != "" {
		conds = append(conds, `lower(r.studio) = lower(`+arg(f.Studio)+`)`)
	}
	if f.Performer != "" {
		conds = append(conds, `EXISTS (SELECT 1 FROM unnest(r.performers) p WHERE lower(p) = lower(`+arg(f.Performer)+`))`)
	}

	order, offset := `r.id DESC`, ""
	liveSum := func(expr string) string {
		return `(SELECT COALESCE(SUM(` + expr + `), 0) FROM subtitle_tracks s WHERE s.release_id = r.id AND s.withdrawn_at IS NULL) DESC, r.id DESC`
	}
	switch f.Sort {
	case SortDownloads:
		order = liveSum("s.downloads")
	case SortRating:
		order = liveSum("s.up - s.down")
	case SortDate:
		order = `r.release_date DESC NULLS LAST, r.id DESC`
	default:
		if f.AfterID > 0 {
			conds = append(conds, `r.id < `+arg(f.AfterID))
		}
	}
	if f.Sort != "" && f.Sort != SortNew && f.Page > 0 {
		offset = ` OFFSET ` + arg(min(f.Page, MaxBrowsePage)*CatalogueBrowsePageSize)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT `+releaseColumns+`
		FROM releases r
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY `+order+`
		LIMIT `+arg(CatalogueBrowsePageSize)+offset, args...)
	if err != nil {
		return nil, fmt.Errorf("store: BrowseReleases: %w", err)
	}
	defer rows.Close()
	return scanReleases(rows)
}

// NameCount is one studio or performer with how many listed releases carry it.
type NameCount struct {
	Name     string
	Releases int
}

// NameListCap bounds the studio and performer lists.
const NameListCap = 1000

// StudioCounts and PerformerCounts list the names on releases /browse would
// show, most releases first. Spellings differing only in case are one entry.
func (s *Store) StudioCounts(ctx context.Context) ([]NameCount, error) {
	return s.nameCounts(ctx, `r.studio`, ``)
}

// PerformerCounts: see StudioCounts.
func (s *Store) PerformerCounts(ctx context.Context) ([]NameCount, error) {
	return s.nameCounts(ctx, `p.name`, `CROSS JOIN LATERAL unnest(r.performers) AS p(name)`)
}

func (s *Store) nameCounts(ctx context.Context, col, join string) ([]NameCount, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT MIN(btrim(`+col+`)), COUNT(DISTINCT r.id)
		FROM releases r `+join+`
		WHERE btrim(`+col+`) <> '' AND r.name_tokens IS NOT NULL AND r.withdrawn_at IS NULL
		  AND `+hasVisibleTrack("", false)+`
		GROUP BY lower(btrim(`+col+`))
		ORDER BY 2 DESC, 1
		LIMIT $1`, NameListCap)
	if err != nil {
		return nil, fmt.Errorf("store: nameCounts: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[NameCount])
	if err != nil {
		return nil, fmt.Errorf("store: nameCounts: %w", err)
	}
	return out, nil
}

// SearchReleases retrieves up to CatalogueSearchCap releases whose
// precomputed name_tokens or name_codes overlap tokens/codes – the same
// retrieval shape as LookupByNameCandidates – restricted to releases with
// at least one visible track, ordered by overlap count (highest first) then
// id. lang, if non-empty, is the same exact-tag filter BrowseReleases
// applies.
//
// The overlap count is computed with a set-intersection subquery rather
// than a second round trip: Postgres has no built-in array-intersect
// operator, so `ARRAY(SELECT unnest(...) INTERSECT SELECT unnest(...))` is
// the SQL-shaped equivalent of counting a token-set overlap in Go.
func (s *Store) SearchReleases(ctx context.Context, tokens, codes []string, lang string, humanOnly bool) ([]Release, error) {
	if len(tokens) == 0 && len(codes) == 0 {
		return nil, nil
	}

	args := []any{tokens, codes}
	conds := []string{
		`(r.name_tokens && $1 OR r.name_codes && $2)`,
		`r.withdrawn_at IS NULL`,
	}

	langPlaceholder := ""
	if lang != "" {
		args = append(args, lang)
		langPlaceholder = fmt.Sprintf("$%d", len(args))
	}
	conds = append(conds, hasVisibleTrack(langPlaceholder, humanOnly))

	args = append(args, CatalogueSearchCap)
	query := `
		SELECT ` + releaseColumns + `
		FROM releases r
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY
			(cardinality(ARRAY(SELECT unnest(r.name_tokens) INTERSECT SELECT unnest($1::text[]))) +
			 cardinality(ARRAY(SELECT unnest(r.name_codes) INTERSECT SELECT unnest($2::text[])))) DESC,
			r.id ASC
		LIMIT $` + strconv.Itoa(len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: SearchReleases: %w", err)
	}
	defer rows.Close()
	return scanReleases(rows)
}

// CatalogueRelease returns release id, but only when it belongs on the
// public catalogue: it carries name metadata and has at least one visible
// track. A withdrawn release, one with no name metadata, or one whose only
// tracks are all withdrawn is ErrNotFound here – the release page has
// nothing to show for any of those (WP-C2).
func (s *Store) CatalogueRelease(ctx context.Context, id int64) (*Release, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+releaseColumns+`
		FROM releases r
		WHERE r.id = $1 AND r.name_tokens IS NOT NULL AND r.withdrawn_at IS NULL
		  AND `+hasVisibleTrack("", false)+``, id)
	r, err := scanRelease(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: CatalogueRelease: %w", err)
	}
	return r, nil
}

// AccountTrackSummary is one visible track on the /u/{name} uploader page:
// enough to link back to its release and show what was contributed, without
// the track body.
type AccountTrackSummary struct {
	ID        int64
	ReleaseID int64
	Lang      string
	Generated bool
	Downloads int64
	CreatedAt time.Time
	// DeclaredGenerated: migration 0026 (WP-authorship), OR'd into Generated
	// by the caller for display – see SubtitleTrackSummary's own comment.
	DeclaredGenerated bool
	ReleaseTitle      *string
	ReleaseStem       *string
}

// VisibleTracksByAccount returns up to CatalogueBrowsePageSize tracks
// accountID uploaded that are still visible – neither the track nor its
// release withdrawn – newest first. Deliberately visible-only: this is the
// public uploader page, not the account's own "my uploads" view (that one,
// WP-C1's TracksByAccount, includes withdrawn rows so a person can see what
// happened to their own work).
//
// Keyset-paginated exactly like BrowseReleases: afterID <= 0 starts from
// the top; afterID > 0 continues the same newest-first walk with "ids
// lower than afterID". Before this (WP-P10), a heavy uploader's page was
// every track they had ever made in one response – a multi-MB page per
// anonymous hit for a seed account with tens of thousands of uploads.
func (s *Store) VisibleTracksByAccount(ctx context.Context, accountID, afterID int64) ([]AccountTrackSummary, error) {
	// authorship <> 'uncredited' (migration 0026, WP-authorship): this is
	// the public /u/{name} page. An uncredited track must not appear here
	// – that's exactly the credit its uploader declined – while a shared
	// one still does, since sharing a file is not an authorship claim.
	conds := []string{`t.uploader_id = $1`, trackIsHead("t"), `r.withdrawn_at IS NULL`, `t.authorship <> 'uncredited'`}
	args := []any{accountID}

	if afterID > 0 {
		args = append(args, afterID)
		conds = append(conds, fmt.Sprintf(`t.id < $%d`, len(args)))
	}

	args = append(args, CatalogueBrowsePageSize)
	query := `
		SELECT t.id, t.release_id, t.lang, t.generated, t.downloads, t.created_at, t.declared_generated, r.title, r.stem
		FROM subtitle_tracks t
		JOIN releases r ON r.id = t.release_id
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY t.id DESC
		LIMIT $` + strconv.Itoa(len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: VisibleTracksByAccount: %w", err)
	}
	defer rows.Close()

	var out []AccountTrackSummary
	for rows.Next() {
		var t AccountTrackSummary
		if err := rows.Scan(&t.ID, &t.ReleaseID, &t.Lang, &t.Generated, &t.Downloads, &t.CreatedAt, &t.DeclaredGenerated, &t.ReleaseTitle, &t.ReleaseStem); err != nil {
			return nil, fmt.Errorf("store: VisibleTracksByAccount: scanning: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: VisibleTracksByAccount: %w", err)
	}
	return out, nil
}

// VisibleTrackCountByAccount is the total visible-track count behind the
// paginated /u/{name} page's "N subtitles contributed" header – a plain
// indexed COUNT(*) (subtitle_tracks_uploader_id_idx, migration 0013) is
// cheap regardless of how many pages that total spans, unlike fetching
// every row just to count them.
func (s *Store) VisibleTrackCountByAccount(ctx context.Context, accountID int64) (int, error) {
	var n int
	// authorship <> 'uncredited': matches VisibleTracksByAccount's own
	// filter above, or "N subtitles contributed" would count a track the
	// page then doesn't list.
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM subtitle_tracks t
		JOIN releases r ON r.id = t.release_id
		WHERE t.uploader_id = $1 AND `+trackIsHead("t")+` AND r.withdrawn_at IS NULL AND t.authorship <> 'uncredited'`, accountID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: VisibleTrackCountByAccount: %w", err)
	}
	return n, nil
}

// SitemapEntry is one indexable release, with the timestamp a crawler uses
// to decide whether to refetch.
type SitemapEntry struct {
	ReleaseID int64
	LastMod   time.Time
}

// IndexableReleases returns the releases a crawler may be pointed at, in
// id order, up to limit.
//
// The predicate is deliberately the strict one and must stay in step with
// the API layer's releaseIsIndexable: a curated title (never a filename)
// AND a moderator's pin. A sitemap is an invitation, so anything listed
// here is a page this node is actively asking a crawler to cache – the one
// place where being more generous than the page's own X-Robots-Tag would
// silently undo the whole rule.
//
// LastMod is the confirmation's timestamp rather than the release's: it is
// the moderator's pin that decides what the page says, so re-confirming
// after a correction is exactly the event a crawler should notice.
func (s *Store) IndexableReleases(ctx context.Context, limit int) ([]SitemapEntry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, c.confirmed_at
		FROM releases r
		JOIN release_metadata_confirmed c ON c.release_id = r.id
		WHERE r.withdrawn_at IS NULL
		  AND r.title IS NOT NULL AND btrim(r.title) <> ''
		  AND `+hasVisibleTrack("", false)+`
		ORDER BY r.id
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: IndexableReleases: %w", err)
	}
	defer rows.Close()

	var out []SitemapEntry
	for rows.Next() {
		var e SitemapEntry
		if err := rows.Scan(&e.ReleaseID, &e.LastMod); err != nil {
			return nil, fmt.Errorf("store: IndexableReleases: scanning: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: IndexableReleases: %w", err)
	}
	return out, nil
}
