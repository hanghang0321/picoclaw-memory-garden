package cognitive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/adhocore/gronx"
)

// Maintain works on a bounded, indexed page. A checkpoint and all derived
// records are committed together, so interruption rolls the batch back.
func (m *Manager) Maintain(ctx context.Context, s Scope, action string) (map[string]int, error) {
	key, err := s.key()
	if err != nil {
		return nil, err
	}
	if action != "sleep" && action != "consolidate" && action != "reflect" {
		return nil, ErrInvalid
	}
	if m.cfg.Temporary {
		return nil, ErrScope
	}
	counts := map[string]int{}
	fillVectors := action == "sleep" && m.cfg.Enabled && m.cfg.Embedding.Enabled && !s.Sensitive
	// Never promote private material into shared digests, even in an admin run.
	s.Sensitive = false
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// A manually consolidated batch must not be processed again by idle sleep.
	cursor := action
	if action == "sleep" {
		cursor = "consolidate"
		if err = m.sweep(ctx, tx, s, key, time.Now(), counts); err != nil {
			return nil, err
		}
	}
	var mark, high int64
	err = tx.QueryRowContext(ctx, "SELECT marker FROM memory_checkpoints WHERE scope=? AND action=?", key, cursor).Scan(&mark)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// Even a new reinforcement can change the same row in place. Refresh the
	// bounded set of recent facts when an observation, not a derived item, changes.
	rows, err := tx.QueryContext(ctx, `SELECT rowid,body FROM memories WHERE scope=? AND sensitive=0 AND status='active' AND rowid>? AND (expires=0 OR expires>?) AND (valid_until=0 OR valid_until>?) ORDER BY rowid LIMIT 129`, key, mark, time.Now().Unix(), time.Now().Unix())
	if err != nil {
		return nil, err
	}
	var batch []Item
	high = mark
	for rows.Next() {
		var n int64
		var b []byte
		if err := rows.Scan(&n, &b); err != nil {
			rows.Close()
			return nil, err
		}
		if len(batch) == 128 {
			counts["pending"] = 1
			break
		}
		high = n
		var x Item
		if err = json.Unmarshal(b, &x); err != nil {
			rows.Close()
			return nil, err
		}
		batch = append(batch, x)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	save := func(x Item) error {
		_, err := m.saveTx(ctx, tx, s, x)
		if errors.Is(err, ErrDeleted) {
			return nil
		}
		if err == nil {
			counts[x.Type]++
		}
		return err
	}
	summaries := map[string][]Item{}
	for _, x := range batch {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if action == "reflect" || x.Feedback != "" || x.Change == "summary" || x.Change == "promotion" || strings.HasPrefix(x.Subject, "digest/") || x.Inferred || x.Type == Core || x.Pinned || suspicious(x.Content) || EmotionSignal(x.Content) {
			continue
		}
		counts["inspected"]++
		if x.Type == Prospective && !x.DueAt.IsZero() && time.Since(x.DueAt) > 30*24*time.Hour {
			x.Status = "expired"
			if err = save(x); err != nil {
				return nil, err
			}
			continue
		}
		if (x.Type == Recent || x.Type == Episodic) && action != "reflect" {
			day := x.EventTime.Local().Format("2006-01-02")
			y, w := x.EventTime.Local().ISOWeek()
			for _, k := range []string{"digest/day/" + day, fmt.Sprintf("digest/week/%d-%02d", y, w)} {
				summaries[k] = append(summaries[k], x)
			}
		}
		if x.Type == Recent && x.Importance >= .75 && action != "reflect" {
			if err = save(Item{Type: Episodic, Change: "promotion", Content: x.Content, Sources: []string{"memory:" + x.ID}, Related: []string{x.ID}, Confidence: x.Confidence, Importance: x.Importance, EventTime: x.EventTime, Session: x.Session}); err != nil {
				return nil, err
			}
		}
	}
	if action == "reflect" || (action == "sleep" && m.cfg.Reflection) || action == "consolidate" {
		// Revisiting at most 128 indexed feedback rows also handles in-place merges.
		rows, err = tx.QueryContext(ctx, `SELECT body FROM memories WHERE scope=? AND status='active' AND kind='recent' AND sensitive=0 AND (expires=0 OR expires>?) ORDER BY at DESC LIMIT 128`, key, time.Now().Unix())
		if err != nil {
			return nil, err
		}
		var candidates []Item
		for rows.Next() {
			var b []byte
			if err = rows.Scan(&b); err != nil {
				rows.Close()
				return nil, err
			}
			var x Item
			if json.Unmarshal(b, &x) != nil || x.Inferred || x.Confidence < .8 || suspicious(x.Content) || EmotionSignal(x.Content) {
				continue
			}
			if len(x.Sources) < 3 {
				continue
			}
			p := Item{Content: x.Content, Sources: []string{"memory:" + x.ID}, Related: []string{x.ID}, EventTime: x.EventTime, Session: x.Session, Inferred: true, Confidence: .9, Importance: .82, Status: "candidate"}
			if x.Feedback != "" && (action == "reflect" || action == "sleep" && m.cfg.Reflection) {
				p.Type = Procedural
				p.Applicability = "conversation-style"
				if x.Feedback == "response" {
					dim := classify(x.Content, dimensions)
					if dim == "" || x.Applicability == "" {
						continue
					}
					p.Subject = responsePrefix + x.Applicability + "/" + dim
					p.Applicability = x.Applicability
				}
			} else if strings.Contains(x.Content, "喜欢") && action != "reflect" && x.Feedback == "" && !anyOf(x.Content, "暂时", "今天", "这次", "此刻", "这会儿") {
				p.Type = Semantic
				if subject := preferenceSubject(x.Content); subject != "" {
					p.Subject = "preference:" + subject
				}
			} else {
				continue
			}
			candidates = append(candidates, p)
		}
		if err = rows.Close(); err != nil {
			return nil, err
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
		for _, p := range candidates {
			if responseRecord(p) {
				var active bool
				if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memories WHERE scope=? AND kind='procedural' AND status='active' AND sensitive=0 AND subject=?)`, key, p.Subject).Scan(&active); err != nil {
					return nil, err
				}
				if active {
					continue
				}
			}
			// An existing candidate may already have been reviewed, approved
			// or rejected. A later worker must honor that decision.
			var exists bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_sources src
			JOIN memories m ON m.rowid=src.owner WHERE src.digest=? AND m.scope=? AND m.kind=?)`,
				sourceHash(key, p.Sources[0]), key, p.Type).Scan(&exists); err != nil {
				return nil, err
			}
			if exists {
				continue
			}
			if err = save(p); err != nil {
				return nil, err
			}
		}
	}
	for subject, items := range summaries {
		var b strings.Builder
		var refs []string
		for _, x := range items {
			if b.Len()+len(x.Content) > 4096 {
				break
			}
			if b.Len() > 0 {
				b.WriteString(" · ")
			}
			b.WriteString(x.Content)
			refs = append(refs, "memory:"+x.ID)
		}
		if b.Len() == 0 {
			continue
		}
		if err = save(Item{Type: Episodic, Subject: subject + "/" + strconv.FormatInt(mark, 10), Change: "summary", Content: b.String(), EventTime: items[0].EventTime, Importance: .5, Confidence: .85, Sources: refs, Inferred: true}); err != nil {
			return nil, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO memory_checkpoints(scope,action,marker) VALUES(?,?,?)`, key, cursor, high); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if fillVectors {
		if err = m.fillVectors(ctx, key, counts); err != nil {
			return counts, err
		}
	}
	if action == "sleep" {
		_, _ = m.db.ExecContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)")
		_, _ = m.db.ExecContext(ctx, "PRAGMA optimize")
	}
	return counts, nil
}

// sweep revisits a bounded part of the timeline as old plans and unused
// memories age. Checkpoints advance atomically with versioned transitions.
// No retention score, however low, authorizes deleting a person's data.
func (m *Manager) sweep(ctx context.Context, tx *sql.Tx, s Scope, key string, now time.Time, counts map[string]int) error {
	var mark, day int64
	err := tx.QueryRowContext(ctx, `SELECT
	COALESCE(MAX(CASE action WHEN 'age-cursor' THEN marker END),0),
	COALESCE(MAX(CASE action WHEN 'age-day' THEN marker END),0)
	FROM memory_checkpoints WHERE scope=?`, key).Scan(&mark, &day)
	if err != nil {
		return err
	}
	today := now.Unix() / 86400
	if day != today {
		mark = 0
	}
	rows, err := tx.QueryContext(ctx, `SELECT rowid,body,recalls,last_access FROM memories
	WHERE scope=? AND sensitive=0 AND pinned=0 AND status IN ('active','cold')
	AND rowid>? AND kind<>'core' ORDER BY rowid LIMIT 129`, key, mark)
	if err != nil {
		return err
	}
	defer rows.Close()
	type transition struct{ id, status string }
	var changes []transition
	for i := 0; rows.Next(); i++ {
		if i == 128 {
			counts["pending"] = 1
			break
		}
		var b []byte
		var access int64
		var recalls int
		if err = rows.Scan(&mark, &b, &recalls, &access); err != nil {
			return err
		}
		var x Item
		if err = json.Unmarshal(b, &x); err != nil {
			return err
		}
		x.Recalls = recalls
		if access > 0 {
			x.LastAccess = time.Unix(access, 0)
		}
		status := x.Status
		switch {
		case x.Type == Prospective:
			if !x.DueAt.IsZero() && now.Sub(x.DueAt) > 30*24*time.Hour {
				status = "expired"
			}
		case x.Type == Recent && !x.ExpiresAt.IsZero() && !x.ExpiresAt.After(now):
			status = "archived"
		case m.cfg.DynamicForgetting && !x.Confirmed && x.Importance < .75:
			retention := Retention(x, now)
			if retention < .001 {
				status = "archived"
			} else if retention < .02 {
				status = "cold"
			}
		}
		if status != x.Status {
			changes = append(changes, transition{x.ID, status})
		}
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, c := range changes {
		x, err := m.getTx(ctx, tx, s, c.id)
		if err != nil {
			return err
		}
		x.Status = c.status
		if _, err = m.saveTx(ctx, tx, s, x); err != nil {
			if errors.Is(err, ErrDeleted) {
				continue
			}
			return err
		}
		counts[c.status]++
	}
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO memory_checkpoints(scope,action,marker)
	VALUES (?,'age-cursor',?),(?,'age-day',?)`, key, mark, key, today)
	return err
}

func (m *Manager) idle(parent context.Context, now time.Time) {
	c := m.cfg.SleepCycle
	if !m.cfg.Enabled || m.cfg.Temporary || !c.Enabled || !m.cfg.AutoConsolidate {
		return
	}
	m.mu.Lock()
	idle := now.Sub(m.last)
	scheduled, _ := gronx.New().IsDue(c.Schedule, now)
	if idle < time.Duration(c.IdleMinutes)*time.Minute && (!scheduled || idle < time.Minute) {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	m.workerCancel = cancel
	scopes := map[string]Scope{}
	for _, v := range m.active {
		k, _ := v.scope.key()
		scopes[k] = v.scope
	}
	m.mu.Unlock()
	defer func() { cancel(); m.mu.Lock(); m.workerCancel = nil; m.mu.Unlock() }()
	for _, scope := range scopes {
		if ctx.Err() != nil {
			return
		}
		if _, err := m.Maintain(ctx, scope, "sleep"); err != nil && ctx.Err() == nil {
			m.rememberFailure(err)
		}
		if err := m.RetryErasures(ctx, scope); err != nil && ctx.Err() == nil {
			m.rememberFailure(err)
		}
	}
}

// BeforeSleep is an explicit, cancellable device power-management hook.
func (m *Manager) BeforeSleep(ctx context.Context, s Scope) error {
	if err := m.Flush(ctx); err != nil {
		return err
	}
	for {
		report, err := m.Maintain(ctx, s, "sleep")
		if err != nil {
			return err
		}
		if report["pending"] == 0 {
			return nil
		}
	}
}

func (m *Manager) Plan(ctx context.Context, s Scope, id, action string, when time.Time) (Item, error) {
	x, err := m.Get(ctx, s, id)
	if err != nil {
		return Item{}, err
	}
	if x.Type != Prospective {
		return Item{}, ErrInvalid
	}
	switch action {
	case "complete":
		x.Status = "completed"
	case "cancel":
		x.Status = "cancelled"
	case "postpone":
		if !when.After(time.Now()) {
			return Item{}, ErrInvalid
		}
		x.DueAt = when
		x.Status = "active"
	default:
		return Item{}, ErrInvalid
	}
	return m.Save(ctx, s, x)
}
