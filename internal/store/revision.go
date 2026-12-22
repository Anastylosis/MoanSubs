package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ChainRevision is one row of a revision chain, without its body.
type ChainRevision struct {
	ID           int64
	RootID       int64
	Revision     int
	SupersedesID *int64
	CreatedAt    time.Time
	Withdrawn    bool
	Locked       bool
	Generated    bool // detection OR declaration
	Authorship   string
	UploaderName *string
}

// ChainsByRoot returns every revision of the given chains, newest first,
// withdrawn rows included; callers decide what a reader may see.
func (s *Store) ChainsByRoot(ctx context.Context, rootIDs []int64) (map[int64][]ChainRevision, error) {
	out := make(map[int64][]ChainRevision, len(rootIDs))
	if len(rootIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.root_id, t.revision, t.supersedes_id, t.created_at, t.withdrawn_at IS NOT NULL,
		       t.revision_locked, t.generated OR t.declared_generated, t.authorship, a.name
		FROM subtitle_tracks t
		LEFT JOIN accounts a ON a.id = t.uploader_id
		WHERE t.root_id = ANY($1)
		ORDER BY t.root_id, t.revision DESC, t.id DESC`, rootIDs)
	if err != nil {
		return nil, fmt.Errorf("store: ChainsByRoot: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c ChainRevision
		if err := rows.Scan(&c.ID, &c.RootID, &c.Revision, &c.SupersedesID, &c.CreatedAt, &c.Withdrawn,
			&c.Locked, &c.Generated, &c.Authorship, &c.UploaderName); err != nil {
			return nil, fmt.Errorf("store: ChainsByRoot: scanning: %w", err)
		}
		out[c.RootID] = append(out[c.RootID], c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: ChainsByRoot: %w", err)
	}
	return out, nil
}

// SetRevisionLock freezes or unfreezes the whole chain trackID belongs to.
// Every row carries the flag, so withdrawing a locked head cannot hand the
// chain to an unlocked one.
func (s *Store) SetRevisionLock(ctx context.Context, trackID int64, locked bool) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE subtitle_tracks SET revision_locked = $2
		WHERE root_id = (SELECT root_id FROM subtitle_tracks WHERE id = $1)`, trackID, locked)
	if err != nil {
		return fmt.Errorf("store: SetRevisionLock: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RevisedTrack is one of an account's uploads whose chain now ends in
// someone else's revision.
type RevisedTrack struct {
	TrackID        int64
	ReleaseID      int64
	Lang           string
	ReleaseTitle   *string
	ReleaseStem    *string
	HeadID         int64
	HeadRevision   int
	HeadCreatedAt  time.Time
	HeadAuthorship string
	HeadUploader   *string
}

// RevisedByOthers lists the chains accountID contributed to whose current
// version was made by a different account, most recent change first.
func (s *Store) RevisedByOthers(ctx context.Context, accountID int64) ([]RevisedTrack, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT * FROM (
			SELECT DISTINCT ON (mine.root_id) mine.id, mine.release_id, mine.lang, r.title, r.stem,
			       h.id, h.revision, h.created_at AS changed, h.authorship, a.name
			FROM subtitle_tracks mine
			JOIN subtitle_tracks h ON h.root_id = mine.root_id AND h.revision > mine.revision
			JOIN releases r ON r.id = mine.release_id
			LEFT JOIN accounts a ON a.id = h.uploader_id
			WHERE mine.uploader_id = $1 AND mine.withdrawn_at IS NULL AND r.withdrawn_at IS NULL
			  AND h.uploader_id IS DISTINCT FROM $1 AND `+trackIsHead("h")+`
			ORDER BY mine.root_id, mine.revision DESC
		) x ORDER BY changed DESC`, accountID)
	if err != nil {
		return nil, fmt.Errorf("store: RevisedByOthers: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RevisedTrack])
	if err != nil {
		return nil, fmt.Errorf("store: RevisedByOthers: %w", err)
	}
	return out, nil
}

// OwnTrack is one upload as its uploader manages it on /me.
type OwnTrack struct {
	SubtitleTrack
	SelfWithdrawn    bool
	ReleaseWithdrawn bool
	ReleaseTitle     *string
	ReleaseStem      *string
}

// OwnTrackByID returns track id only if accountID uploaded it, else
// ErrNotFound: whose track it is must not leak.
func (s *Store) OwnTrackByID(ctx context.Context, id, accountID int64) (*OwnTrack, error) {
	t, err := s.GetSubtitleTrack(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.UploaderID == nil || *t.UploaderID != accountID {
		return nil, ErrNotFound
	}
	own := OwnTrack{SubtitleTrack: *t}
	if err := s.pool.QueryRow(ctx, `
		SELECT t.self_withdrawn, r.withdrawn_at IS NOT NULL, r.title, r.stem
		FROM subtitle_tracks t JOIN releases r ON r.id = t.release_id WHERE t.id = $1`, id,
	).Scan(&own.SelfWithdrawn, &own.ReleaseWithdrawn, &own.ReleaseTitle, &own.ReleaseStem); err != nil {
		return nil, fmt.Errorf("store: OwnTrackByID: %w", err)
	}
	return &own, nil
}

// WithdrawOwnTrack takes down accountID's own live track. ErrNotFound when
// it is not theirs or is already withdrawn.
func (s *Store) WithdrawOwnTrack(ctx context.Context, id, accountID int64) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE subtitle_tracks
		SET withdrawn_at = now(), withdrawn_reason = 'withdrawn by its uploader', self_withdrawn = true
		WHERE id = $1 AND uploader_id = $2 AND withdrawn_at IS NULL`, id, accountID)
	if err != nil {
		return fmt.Errorf("store: WithdrawOwnTrack: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RestoreOwnTrack undoes WithdrawOwnTrack, and only that: a moderator's
// takedown is ErrNotFound here. ErrNotHead means someone else has revised
// the same parent since, so there is no slot to return to.
func (s *Store) RestoreOwnTrack(ctx context.Context, id, accountID int64) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE subtitle_tracks SET withdrawn_at = NULL, withdrawn_reason = NULL, self_withdrawn = false
		WHERE id = $1 AND uploader_id = $2 AND self_withdrawn AND withdrawn_at IS NOT NULL
		  AND EXISTS (SELECT 1 FROM releases r WHERE r.id = release_id AND r.withdrawn_at IS NULL)`, id, accountID)
	if isSuccessorConflict(err) {
		return ErrNotHead
	}
	if err != nil {
		return fmt.Errorf("store: RestoreOwnTrack: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// isSuccessorConflict reports a clash with the "one live successor per
// track" index (migration 0024).
func isSuccessorConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "subtitle_tracks_supersedes_id_uidx"
}
