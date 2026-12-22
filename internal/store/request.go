package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Anastylosis/MoanSubs/hash"
)

// SubtitleRequest is one wanted subtitle: a video by fingerprint and a
// language, with how many accounts asked.
type SubtitleRequest struct {
	ID         int64
	OSHash     string
	PHash      *int64
	DurationMs int64
	Lang       string
	Title      *string
	CreatedAt  time.Time
	People     int
	// Mine is whether the asking account is one of People.
	Mine bool
	// AnswerID is a release that now has such a subtitle, 0 while there is
	// none. AnswerListed is whether that release has a page.
	AnswerID     int64
	AnswerListed bool
}

// ErrRequestRemoved refuses a request a moderator took down.
var ErrRequestRemoved = errors.New("store: request was removed by a moderator")

// ErrTooManyRequests refuses an account over MaxOpenRequests.
var ErrTooManyRequests = errors.New("store: too many open requests")

const (
	// MaxOpenRequests bounds what one account can have on the list.
	MaxOpenRequests = 200
	// RequestPageSize is one page of /requests.
	RequestPageSize = 50
	// requestPHashDistance is the same-video tolerance lookups use by default.
	requestPHashDistance = 4
	// requestMaxDrift is the runtime difference, in milliseconds, within
	// which two files are taken for the same cut (the clients' own gate).
	requestMaxDrift = "1000"
)

// requestAnswer finds a release holding a subtitle the request q asked for:
// the same file, a re-encode of it by phash, or another member of either's
// work. A request for "pt" is answered by "pt-BR", not the other way round.
var requestAnswer = `LEFT JOIN LATERAL (
		SELECT rel.id, rel.name_tokens IS NOT NULL AS listed
		FROM releases m
		JOIN releases rel ON rel.id = m.id OR rel.work_id = m.work_id
		JOIN subtitle_tracks t ON t.release_id = rel.id
		WHERE (m.oshash = q.oshash
		       OR ((m.phash_b0 = q.phash_b0 OR m.phash_b1 = q.phash_b1 OR m.phash_b2 = q.phash_b2
		            OR m.phash_b3 = q.phash_b3 OR m.phash_b4 = q.phash_b4)
		           AND bit_count(m.phash::bit(64) # q.phash::bit(64)) <= ` + fmt.Sprint(requestPHashDistance) + `
		           AND abs(m.duration_ms - q.duration_ms) <= ` + requestMaxDrift + `))
		  AND m.withdrawn_at IS NULL AND rel.withdrawn_at IS NULL
		  AND (t.lang = q.lang OR split_part(t.lang, '-', 1) = q.lang)
		  AND ` + trackIsHead("t") + `
		ORDER BY (rel.name_tokens IS NOT NULL) DESC, (rel.oshash = q.oshash) DESC, rel.id
		LIMIT 1
	) answer ON true`

// requestQuery's $1 is the viewing account, 0 for nobody.
var requestQuery = `
	SELECT q.id, q.oshash, q.phash, q.duration_ms, q.lang, q.title, q.created_at,
	       n.people, n.mine, COALESCE(answer.id, 0), COALESCE(answer.listed, false)
	FROM subtitle_requests q
	JOIN LATERAL (
		SELECT COUNT(*) AS people, COALESCE(bool_or(account_id = $1), false) AS mine
		FROM subtitle_request_people WHERE request_id = q.id
	) n ON n.people > 0
	` + requestAnswer + `
	WHERE q.removed_at IS NULL `

func (s *Store) requests(ctx context.Context, tail string, args ...any) ([]SubtitleRequest, error) {
	rows, err := s.pool.Query(ctx, requestQuery+tail, args...)
	if err != nil {
		return nil, fmt.Errorf("store: requests: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[SubtitleRequest])
	if err != nil {
		return nil, fmt.Errorf("store: requests: %w", err)
	}
	return out, nil
}

// OpenRequests lists unanswered requests, most wanted first, optionally in
// one language.
func (s *Store) OpenRequests(ctx context.Context, viewer int64, lang string, page int) ([]SubtitleRequest, error) {
	return s.requests(ctx, `AND answer.id IS NULL AND ($2 = '' OR q.lang = $2)
		ORDER BY n.people DESC, q.id DESC LIMIT $3 OFFSET $4`, viewer, lang, RequestPageSize, page*RequestPageSize)
}

// RequestsByAccount lists everything accountID asked for, answered first.
func (s *Store) RequestsByAccount(ctx context.Context, accountID int64) ([]SubtitleRequest, error) {
	return s.requests(ctx, `AND n.mine ORDER BY (answer.id IS NULL), q.id DESC`, accountID)
}

// RequestByID returns one request, or ErrNotFound when it is gone or removed.
func (s *Store) RequestByID(ctx context.Context, id, viewer int64) (*SubtitleRequest, error) {
	got, err := s.requests(ctx, `AND q.id = $2`, viewer, id)
	if err != nil {
		return nil, err
	}
	if len(got) == 0 {
		return nil, ErrNotFound
	}
	return &got[0], nil
}

// NewRequest is what an account asks for.
type NewRequest struct {
	OSHash     hash.OSHash
	PHash      *hash.PHash
	DurationMs int64
	Lang       string
	Title      *string
}

// AddRequest records that accountID wants r, joining an existing request for
// the same video and language. A subtitle that already answers it comes back
// in the result with nothing recorded (ID 0).
func (s *Store) AddRequest(ctx context.Context, accountID int64, r NewRequest) (*SubtitleRequest, error) {
	big, b0, b1, b2, b3, b4 := phashColumns(Release{PHash: r.PHash})

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("store: AddRequest: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serializes one account's requests, so the cap below holds.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM accounts WHERE id = $1 FOR UPDATE`, accountID); err != nil {
		return nil, fmt.Errorf("store: AddRequest: locking account: %w", err)
	}

	var answerID int64
	var listed bool
	err = tx.QueryRow(ctx, `
		SELECT answer.id, answer.listed
		FROM (SELECT $1::char(16) AS oshash, $2::bigint AS phash, $3::smallint AS phash_b0, $4::smallint AS phash_b1,
		             $5::smallint AS phash_b2, $6::smallint AS phash_b3, $7::smallint AS phash_b4,
		             $8::bigint AS duration_ms, $9::text AS lang) q
		`+requestAnswer+` WHERE answer.id IS NOT NULL`,
		string(r.OSHash), big, b0, b1, b2, b3, b4, r.DurationMs, r.Lang).Scan(&answerID, &listed)
	if err == nil {
		return &SubtitleRequest{Lang: r.Lang, AnswerID: answerID, AnswerListed: listed}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("store: AddRequest: looking for an answer: %w", err)
	}

	var id int64
	var removed bool
	err = tx.QueryRow(ctx, `
		SELECT id, removed_at IS NOT NULL FROM subtitle_requests
		WHERE lang = $1 AND (oshash = $2 OR (abs(duration_ms - $3) <= `+requestMaxDrift+`
		      AND bit_count(phash::bit(64) # $4::int8::bit(64)) <= $5))
		ORDER BY (oshash = $2) DESC, id LIMIT 1`,
		r.Lang, string(r.OSHash), r.DurationMs, big, requestPHashDistance).Scan(&id, &removed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// The conflict clause covers a second account filing it right now.
		err = tx.QueryRow(ctx, `
			INSERT INTO subtitle_requests (oshash, phash, phash_b0, phash_b1, phash_b2, phash_b3, phash_b4, duration_ms, lang, title)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (oshash, lang) DO UPDATE SET lang = EXCLUDED.lang
			RETURNING id`, string(r.OSHash), big, b0, b1, b2, b3, b4, r.DurationMs, r.Lang, r.Title).Scan(&id)
		if err != nil {
			return nil, fmt.Errorf("store: AddRequest: %w", err)
		}
	case err != nil:
		return nil, fmt.Errorf("store: AddRequest: finding a request to join: %w", err)
	case removed:
		return nil, ErrRequestRemoved
	}
	if err := joinRequest(ctx, tx, id, accountID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("store: AddRequest: %w", err)
	}
	return s.RequestByID(ctx, id, accountID)
}

// JoinRequest adds accountID to an existing request.
func (s *Store) JoinRequest(ctx context.Context, id, accountID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: JoinRequest: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM accounts WHERE id = $1 FOR UPDATE`, accountID); err != nil {
		return fmt.Errorf("store: JoinRequest: locking account: %w", err)
	}
	var one int
	err = tx.QueryRow(ctx, `SELECT 1 FROM subtitle_requests WHERE id = $1 AND removed_at IS NULL FOR UPDATE`, id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: JoinRequest: %w", err)
	}
	if err := joinRequest(ctx, tx, id, accountID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func joinRequest(ctx context.Context, tx pgx.Tx, id, accountID int64) error {
	var open int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM subtitle_request_people WHERE account_id = $1 AND request_id <> $2`,
		accountID, id).Scan(&open); err != nil {
		return fmt.Errorf("store: joining request: %w", err)
	}
	if open >= MaxOpenRequests {
		return ErrTooManyRequests
	}
	if _, err := tx.Exec(ctx, `INSERT INTO subtitle_request_people (request_id, account_id) VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, id, accountID); err != nil {
		return fmt.Errorf("store: joining request: %w", err)
	}
	return nil
}

// LeaveRequest takes accountID off a request, deleting it with the last one.
func (s *Store) LeaveRequest(ctx context.Context, id, accountID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Held so nobody can join between the delete and the emptiness check.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM subtitle_requests WHERE id = $1 FOR UPDATE`, id); err != nil {
			return fmt.Errorf("store: LeaveRequest: %w", err)
		}
		tag, err := tx.Exec(ctx, `DELETE FROM subtitle_request_people WHERE request_id = $1 AND account_id = $2`, id, accountID)
		if err != nil {
			return fmt.Errorf("store: LeaveRequest: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return deleteAbandonedRequests(ctx, tx)
	})
}

// deleteAbandonedRequests drops requests nobody is behind any more; removed
// ones stay, so they can't be filed again.
func deleteAbandonedRequests(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `
		DELETE FROM subtitle_requests q WHERE q.removed_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM subtitle_request_people p WHERE p.request_id = q.id)`); err != nil {
		return fmt.Errorf("store: deleting abandoned requests: %w", err)
	}
	return nil
}

// RemoveRequest is a moderator's takedown; the title goes with it.
func (s *Store) RemoveRequest(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE subtitle_requests SET removed_at = now(), title = NULL WHERE id = $1 AND removed_at IS NULL`, id)
	if err != nil {
		return fmt.Errorf("store: RemoveRequest: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
