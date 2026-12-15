package cognitive

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const needsVector = "vector IS NULL AND status='active' AND sensitive=0 AND kind<>'emotional'"
const eligibleVector = needsVector + ` AND (expires=0 OR expires>unixepoch()) AND (valid_until=0 OR valid_until>unixepoch())
 AND NOT EXISTS(SELECT 1 FROM memory_sources src JOIN memory_tombstones t
 ON t.scope=memories.scope AND t.digest=src.digest WHERE src.owner=memories.rowid)`

// fillVectors runs only after the sleep transaction commits. A short lease
// keeps concurrent workers from spending the same budget; a crash expires it.
func (m *Manager) fillVectors(ctx context.Context, key string, counts map[string]int) error {
	m.embedMu.RLock()
	local := m.embedder != nil
	m.embedMu.RUnlock()
	if !local {
		if _, err := embeddingEndpoint(m.cfg.Embedding, m.cfg.AllowCloud); err != nil {
			return nil
		}
	}
	lease := time.Now().Add(20 * time.Second).UnixNano()
	res, err := m.db.ExecContext(ctx, `INSERT INTO memory_checkpoints(scope,action,marker) VALUES(?,'embedding-lease',?)
 ON CONFLICT(scope,action) DO UPDATE SET marker=excluded.marker WHERE marker<?`, key, lease, time.Now().UnixNano())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 200*time.Millisecond)
		defer cancel()
		_, _ = m.db.ExecContext(cleanup, "DELETE FROM memory_checkpoints WHERE scope=? AND action='embedding-lease' AND marker=?", key, lease)
	}()

	var after int64
	if err = m.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT marker FROM memory_checkpoints WHERE scope=? AND action='embedding'),0)", key).Scan(&after); err != nil {
		return err
	}
	// Read bounded IDs first. Fetch each text afresh just before inference so
	// a concurrent erasure of the next record cannot send a stale copy.
	var ids []int64
	for {
		rows, err := m.db.QueryContext(ctx, "SELECT rowid FROM memories INDEXED BY memory_vector_pending WHERE scope=? AND rowid>? AND "+needsVector+" ORDER BY rowid LIMIT 4", key, after)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		if len(ids) > 0 || after == 0 {
			break
		}
		after = 0
	}
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return err
		}
		var text string
		var version int
		err = m.db.QueryRowContext(ctx, `SELECT json_extract(body,'$.content'),version FROM memories WHERE scope=? AND rowid=? AND `+eligibleVector, key, id).Scan(&text, &version)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err != nil || !m.permitted(Turn{User: text}) || suspicious(text) {
			continue
		}
		if !m.reserve(ctx, Estimate(text)) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// A record larger than the daily allowance must not permanently
			// starve shorter records behind it.
			counts["vector_budget_skipped"]++
			continue
		}
		v, err := m.Embed(ctx, text)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			counts["vector_failed"]++
			continue
		}
		saved, err := m.installVector(ctx, key, id, version, v)
		if err != nil {
			return err
		}
		if saved {
			counts["vectors"]++
		}
	}
	if len(ids) > 0 {
		_, err = m.db.ExecContext(ctx, "INSERT OR REPLACE INTO memory_checkpoints(scope,action,marker) VALUES(?,'embedding',?)", key, ids[len(ids)-1])
	}
	return err
}

// No UPSERT: a deleted, expired or edited record must stay untouched. Vector
// maintenance updates neither the fact's version nor its modification time.
func (m *Manager) installVector(ctx context.Context, key string, id int64, version int, v []float32) (bool, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE memories SET vector=? WHERE scope=? AND rowid=? AND version=? AND "+eligibleVector, encodeVector(v), key, id, version)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if err = addBands(ctx, tx, key, id, v); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
