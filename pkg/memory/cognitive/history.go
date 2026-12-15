package cognitive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const historySize = 512

// Keep only visible user and final response text. In particular, raw model
// responses, hidden reasoning, tool payloads and capabilities have no field.
type recordedTurn struct {
	Session   string
	Source    string
	User      string
	Reply     string
	Sensitive bool
}

func (m *Manager) recordTurn(ctx context.Context, tx *sql.Tx, t Turn) error {
	key, err := t.Scope.key()
	if err != nil {
		return err
	}
	if m.cfg.Temporary || t.Source == "" || t.At.IsZero() || !m.permitted(t) {
		return nil
	}
	if denied, err := isBlocked(ctx, tx, key, t.Source); err != nil || denied {
		return err
	}
	t.Reply = safeReply(t.Reply)
	source := digest(key + t.Source)
	var linked, private bool
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*)>0,COALESCE(MAX(m.sensitive),0)
 FROM memory_sources src JOIN memories m ON m.rowid=src.owner WHERE src.digest=? AND m.scope=?`,
		sourceHash(key, t.Source), key).Scan(&linked, &private); err != nil {
		return err
	}
	if EmotionSignal(t.User) {
		private = true
	}
	if linked && t.Scope.Session != "" {
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO memory_turn_refs(scope,source,session,content_hash,at)
  VALUES(?,?,?,?,?)`, key, source, t.Scope.Session, digest(t.User), t.At.UnixNano()); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(recordedTurn{t.Scope.Session, t.Source, t.User, t.Reply, private})
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO memory_turns(scope,source,payload,at) VALUES(?,?,?,?)`, key, source, payload, t.At.UnixNano()); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM memory_turns WHERE rowid IN (
 SELECT rowid FROM memory_turns WHERE scope=? ORDER BY at DESC,rowid DESC LIMIT -1 OFFSET ?)`, key, historySize)
	return err
}

// History pages newest first, within the authenticated owner. Passing a
// session narrows the result to just that conversation.
func (m *Manager) History(ctx context.Context, s Scope, limit, offset int) ([]Turn, error) {
	key, err := s.key()
	if err != nil || m.cfg.Temporary {
		return nil, ErrScope
	}
	if limit < 0 || offset < 0 || limit > historySize {
		return nil, ErrInvalid
	}
	if limit == 0 {
		limit = 50
	}
	query := "SELECT payload,at FROM memory_turns WHERE scope=?"
	args := []any{key}
	if s.Session != "" {
		query += " AND json_extract(CAST(payload AS TEXT),'$.Session')=?"
		args = append(args, s.Session)
	}
	if !s.Sensitive || !m.cfg.EmotionalMemory {
		query += " AND json_extract(CAST(payload AS TEXT),'$.Sensitive')=0"
	}
	rows, err := m.db.QueryContext(ctx, query+" ORDER BY at DESC,rowid DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Turn{}
	for rows.Next() {
		var b []byte
		var ns int64
		if err = rows.Scan(&b, &ns); err != nil {
			return nil, err
		}
		var p recordedTurn
		if err = json.Unmarshal(b, &p); err != nil {
			return nil, err
		}
		scope := s
		scope.Session = p.Session
		out = append(out, Turn{Scope: scope, Source: p.Source, User: p.User, Reply: p.Reply, At: time.Unix(0, ns).UTC()})
	}
	return out, rows.Err()
}

func (m *Manager) SetTurnEraser(e TurnEraser) {
	m.mu.Lock()
	m.eraser = e
	m.mu.Unlock()
}

// RetryErasures drains durable, scoped requests after the SQLite commit.
// The file adapter must be idempotent: a power loss can leave an erased
// record in the pending queue until this method runs again.
func (m *Manager) RetryErasures(ctx context.Context, s Scope) error {
	key, err := s.key()
	if err != nil {
		return err
	}
	m.mu.Lock()
	e := m.eraser
	m.mu.Unlock()
	if e == nil {
		return nil
	}
	for {
		var source, session, hash string
		var at int64
		err = m.db.QueryRowContext(ctx, `SELECT source,session,content_hash,at FROM memory_turn_refs WHERE scope=? AND pending=1 LIMIT 1`, key).Scan(&source, &session, &hash, &at)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = e.EraseTurn(ctx, session, hash, time.Unix(0, at).UTC()); err != nil {
			return fmt.Errorf("memory: SQLite erased, session cleanup pending: %w", err)
		}
		if _, err = m.db.ExecContext(ctx, "DELETE FROM memory_turn_refs WHERE scope=? AND source=? AND pending=1", key, source); err != nil {
			return err
		}
	}
}
