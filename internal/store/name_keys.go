package store

import (
	"context"
	"fmt"

	subs "github.com/Anastylosis/subtitlematch"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const nameKeyBatch = 1000

// refreshNameKeys computes name_tokens and name_codes again when subtitlematch
// reads names differently than it did for the stored ones. Queries are read with
// the new rules, so old keys would silently stop matching. One transaction: keys
// of two versions never mix. Callers hold the migration lock.
func refreshNameKeys(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: refreshing name keys: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op after a successful Commit

	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0`); err != nil {
		return fmt.Errorf("store: refreshing name keys: %w", err)
	}
	var version int
	if err := tx.QueryRow(ctx, `SELECT version FROM name_key_version FOR UPDATE`).Scan(&version); err != nil {
		return fmt.Errorf("store: reading name key version: %w", err)
	}
	if version == subs.KeyVersion {
		return nil
	}

	for last := int64(0); ; {
		rows, err := tx.Query(ctx, `
			SELECT id, stem, title, studio, performers FROM releases
			WHERE id > $1 ORDER BY id LIMIT $2 FOR UPDATE`, last, nameKeyBatch)
		if err != nil {
			return fmt.Errorf("store: refreshing name keys: %w", err)
		}
		var batch pgx.Batch
		var r Release
		_, err = pgx.ForEachRow(rows, []any{&last, &r.Stem, &r.Title, &r.Studio, &r.Performers}, func() error {
			tokens, codes := nameColumns(r)
			batch.Queue(`UPDATE releases SET name_tokens = $2, name_codes = $3 WHERE id = $1`, last, tokens, codes)
			return nil
		})
		if err != nil {
			return fmt.Errorf("store: refreshing name keys: %w", err)
		}
		if batch.Len() == 0 {
			break
		}
		if err := tx.SendBatch(ctx, &batch).Close(); err != nil {
			return fmt.Errorf("store: refreshing name keys: %w", err)
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE name_key_version SET version = $1`, subs.KeyVersion); err != nil {
		return fmt.Errorf("store: recording name key version: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("store: refreshing name keys: %w", err)
	}
	return nil
}
