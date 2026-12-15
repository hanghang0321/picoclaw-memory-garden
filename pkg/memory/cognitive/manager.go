package cognitive

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Keep the database out of the sandboxed workspace used by read_file/write_file.
func DBPath(workspace string) string {
	w, _ := filepath.Abs(workspace)
	return filepath.Join(filepath.Dir(w), ".picoclaw-memory", digest(filepath.Clean(w))+".sqlite")
}
func digest(text string) string { h := sha256.Sum256([]byte(text)); return hex.EncodeToString(h[:]) }

func Open(path string, c Config) (*Manager, error) {
	m, err := OpenAdmin(path, c)
	if err != nil {
		return nil, err
	}
	m.wg.Add(1)
	m.background = true
	go m.worker()
	return m, nil
}
func OpenAdmin(path string, c Config) (*Manager, error) {
	if c.Profile == "" {
		enabled := c.Enabled
		c = Defaults("balanced")
		c.Enabled = enabled
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if w := c.Retrieval.Weights; len(w) != 0 {
		var sum float64
		for _, n := range w {
			if n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, ErrInvalid
			}
			sum += n
		}
		if len(w) != 7 || sum == 0 {
			return nil, ErrInvalid
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := openDB(path, c)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{life: ctx, cancel: cancel, db: db, cfg: c, active: make(map[string]*volatile), pending: make(chan Turn, 64), awake: make(chan struct{}, 1), last: time.Now()}
	return m, nil
}
func (m *Manager) Close() error {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	return errors.Join(m.takeWorkerError(), m.db.Close())
}

func (m *Manager) rememberFailure(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	m.mu.Lock()
	if m.workerErr == nil {
		m.workerErr = err
	}
	m.mu.Unlock()
}

func (m *Manager) takeWorkerError() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.workerErr
	m.workerErr = nil
	return err
}

func (m *Manager) Temporary() bool { return m.cfg.Temporary }

var credential = regexp.MustCompile(`(?i)(?:\b(?:password|passwd|api[_ -]?key|bearer|access[_ -]?token|private[_ -]?key|secret)\b|密码|口令|密钥|验证码|令牌|sk-[a-zA-Z0-9_-]{8,}|-----BEGIN|[a-z0-9_+/=-]{36,})`)

// A memory ID is a public locator, not an opaque bearer token. Credential
// labels ("password", "api key", etc.) still match around such a locator.
var recordID = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\b`)

func Sensitive(text string) bool {
	if strings.Count(text, "-") >= 4 {
		text = recordID.ReplaceAllString(text, "[record]")
	}
	return credential.MatchString(text) || containsCredential(text)
}
func NoRecord(text string) bool {
	text = strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	for _, v := range []string{"不要记录", "别记录", "不要记住", "不许记", "不要保存", "别记住", "临时对话", "别存", "别保存", "不要记下", "别记下", "不要存", "不保存", "别记到", "不要写入记忆", "不记入", "不记录", "不许保存", "不准记录", "不准保存", "do not remember", "don't remember", "do not save", "don't save", "don't store", "do not store", "off the record"} {
		if strings.Contains(text, v) {
			return true
		}
	}
	return false
}

// Estimate deliberately rounds up short runs and counts CJK symbols separately.
func Estimate(text string) int {
	n, ascii := 0, 0
	for _, r := range text {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			ascii++
			continue
		}
		n += (ascii + 2) / 3
		ascii = 0
		if r > 0xffff {
			n += 2
		} else {
			n++
		}
	}
	return n + (ascii+2)/3
}

type Turn struct {
	// StyleOnly is set internally for neutral conditional preferences. Never
	// retain the user's emotional state or the reply for these observations.
	StyleOnly bool `json:",omitempty"`
	Reply     string
	barrier   chan struct{}
	Scope     Scope
	User      string
	Source    string
	At        time.Time
}

// Apply the same policy to newly observed turns and jobs recovered from an
// older binary. Raw model reasoning must never enter the durable queue.
func (m *Manager) permitted(t Turn) bool {
	return t.User != "" && utf8.ValidString(t.User) && len(t.User) <= 16384 &&
		!NoRecord(t.User) && !Sensitive(t.User) &&
		(!EmotionSignal(t.User) || (t.Scope.Sensitive && m.cfg.EmotionalMemory))
}

func safeReply(reply string) string {
	if len(reply) > 65536 || !utf8.ValidString(reply) || Sensitive(reply) || NoRecord(reply) || containsCredential(reply) ||
		anyOf(strings.ToLower(reply), "<think", "</think", "<analysis", "<reasoning") {
		return ""
	}
	return reply
}

func (m *Manager) Observe(t Turn) error {
	if !m.cfg.Enabled || m.cfg.Temporary {
		return nil
	}
	if _, err := t.Scope.key(); err != nil {
		return err
	}
	t.StyleOnly = false
	if EmotionSignal(t.User) && !(t.Scope.Sensitive && m.cfg.EmotionalMemory) {
		if !m.cfg.AutoExtract {
			return nil
		}
		clean, ok := neutralStyle(t.User)
		if !ok {
			return nil
		}
		t.User, t.Reply, t.StyleOnly = clean, "", true
	}
	if !m.permitted(t) {
		return nil
	}
	if len(t.Source) > 1024 || !utf8.ValidString(t.Source) || strings.ContainsRune(t.Source, 0) {
		return ErrInvalid
	}
	if t.At.IsZero() {
		t.At = time.Now()
	}
	t.Reply = safeReply(t.Reply)
	if t.Source == "" {
		t.Source = digest(fmt.Sprintf("%s/%d/%s", t.Scope.Session, t.At.UnixNano(), t.User))
	}
	if !m.background {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.life.Err() != nil {
		return m.life.Err()
	}
	select {
	case m.pending <- t:
		return nil
	default:
		return errors.New("memory extraction queue full")
	}
}

func (m *Manager) enqueue(t Turn) error {
	if t.barrier != nil {
		// A restored queue may span several worker batches. Do not signal
		// completion while earlier durable records still await processing.
		for m.life.Err() == nil && m.runNext(m.life) {
		}
		close(t.barrier)
		return nil
	}
	key, err := t.Scope.key()
	if err != nil {
		return err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	tx, err := m.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if blocked, err := isBlocked(context.Background(), tx, key, t.Source); err != nil || blocked {
		return err
	}
	// A redelivered upstream event must not spend model budget twice.
	id := digest(key + t.Source)
	_, err = tx.Exec(`INSERT OR IGNORE INTO memory_jobs(source,scope,payload,created)
        SELECT ?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM memory_turns WHERE scope=? AND source=?)`, id, key, b, time.Now().Unix(), key, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) runNext(ctx context.Context) bool {
	if m.cfg.Temporary || !m.cfg.Enabled {
		return false
	}
	var id, key string
	var b []byte
	if err := m.db.QueryRowContext(ctx, "SELECT source,scope,payload FROM memory_jobs ORDER BY rowid LIMIT 1").Scan(&id, &key, &b); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			m.rememberFailure(err)
		}
		return false
	}
	var t Turn
	decodeErr := json.Unmarshal(b, &t)
	owner, scopeErr := t.Scope.key()
	if decodeErr != nil || scopeErr != nil || owner != key || t.Source == "" || t.At.IsZero() || id != digest(key+t.Source) || !m.permitted(t) {
		// Do not let a malformed or no-longer-authorized job starve the queue.
		_, err := m.db.ExecContext(ctx, "DELETE FROM memory_jobs WHERE source=? AND scope=?", id, key)
		if err != nil {
			m.rememberFailure(err)
			return false
		}
		if decodeErr != nil || scopeErr != nil || owner != key || id != digest(key+t.Source) {
			m.rememberFailure(ErrInvalid)
		}
		return true
	}
	denied, err := m.blocked(ctx, t.Scope, t.Source)
	if err != nil {
		m.rememberFailure(err)
		return false
	}
	var items []Item
	if !denied && m.cfg.AutoExtract && !m.cfg.Temporary {
		// memory_save/update can have already recorded a user-approved fact
		// before the final response arrives. Link its source and L2 turn
		// without extracting the same text again or paying for another call.
		known, err := m.KnownSource(ctx, t.Scope, t.Source)
		if err != nil {
			m.rememberFailure(err)
			return false
		}
		if !known {
			items = m.extract(ctx, t)
		}
	}
	if ctx.Err() != nil {
		return false
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.rememberFailure(err)
		return false
	}
	defer tx.Rollback()
	// DELETE takes the write lock. Only the owner of this job can commit its effects.
	res, err := tx.ExecContext(ctx, "DELETE FROM memory_jobs WHERE source=?", id)
	if err != nil {
		m.rememberFailure(err)
		return false
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false
	}
	for _, x := range items {
		if _, err = m.saveTx(ctx, tx, t.Scope, x); err != nil && !errors.Is(err, ErrDeleted) && !errors.Is(err, ErrSensitive) && !errors.Is(err, ErrInvalid) {
			m.rememberFailure(err)
			return false
		}
	}
	if !denied && !m.cfg.Temporary && m.cfg.Enabled && !t.StyleOnly {
		if err := m.recordTurn(ctx, tx, t); err != nil {
			m.rememberFailure(err)
			return false
		}
	}
	if err = tx.Commit(); err != nil {
		m.rememberFailure(err)
		return false
	}
	m.rememberScope(t.Scope)
	if !denied && !t.StyleOnly && !t.Scope.Sensitive {
		m.trackReply(t.Scope, safeReply(t.Reply))
	}
	return true
}

func (m *Manager) worker() {
	defer m.wg.Done()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	expire := time.NewTicker(time.Second)
	defer expire.Stop()
	defer func() {
		// Graceful shutdown keeps unsent jobs in SQLite. Do not wait on a remote model.
		for {
			select {
			case t := <-m.pending:
				m.rememberFailure(m.enqueue(t))
			default:
				return
			}
		}
	}()
	for {
		processed := 0
		for ; processed < 64 && m.life.Err() == nil; processed++ {
			if !m.runNext(m.life) {
				break
			}
		}
		if processed == 64 {
			select {
			case <-m.life.Done():
				return
			case t := <-m.pending:
				m.rememberFailure(m.enqueue(t))
			default:
			}
			continue
		}
		select {
		case <-m.life.Done():
			return
		case t := <-m.pending:
			m.rememberFailure(m.enqueue(t))
		case <-tick.C:
			m.idle(m.life, time.Now())
		case now := <-expire.C:
			m.expireEvents(now)
		case <-m.awake:
			m.idle(m.life, time.Now())
		}
	}
}

// Flush is for explicit power-management hooks and deterministic imports/tests.
func (m *Manager) Flush(ctx context.Context) error {
	if !m.background {
		return m.takeWorkerError()
	}
	// A barrier is processed after every earlier observation on this channel.
	done := make(chan struct{})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.life.Done():
		return m.life.Err()
	case m.pending <- Turn{barrier: done}:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.life.Done():
		return m.life.Err()
	case <-done:
	}
	if err := m.takeWorkerError(); err != nil {
		return fmt.Errorf("memory background operation: %w", err)
	}
	var n int
	if err := m.db.QueryRowContext(ctx, "SELECT count(*) FROM memory_jobs").Scan(&n); err != nil {
		return err
	}
	if n != 0 {
		return fmt.Errorf("%d memory jobs pending", n)
	}
	return nil
}
