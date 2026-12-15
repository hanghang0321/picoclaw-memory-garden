package cognitive

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaV2 string

// Each connection needs its own pragmas. In particular, foreign keys and
// secure_delete must not depend on which pooled connection handles a write.
func openDB(path string, cfg Config) (*sql.DB, error) {
	if path == "" || cfg.MaxMB < 0 || cfg.MaxMB > 1<<22 {
		return nil, ErrInvalid
	}
	q := url.Values{"_txlock": {"immediate"}}
	for _, p := range []string{"busy_timeout(3000)", "foreign_keys(ON)", "synchronous(FULL)",
		"secure_delete(ON)", "cache_size(-1024)", "wal_autocheckpoint(128)", "journal_size_limit(524288)"} {
		q.Add("_pragma", p)
	}
	if cfg.MaxMB > 0 {
		q.Add("_pragma", fmt.Sprintf("max_page_count(%d)", int64(cfg.MaxMB)*256))
	}
	name, conns := path, 4
	if path == ":memory:" {
		conns = 1
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		slash := filepath.ToSlash(abs)
		if !strings.HasPrefix(slash, "/") {
			slash = "/" + slash
		}
		name = (&url.URL{Scheme: "file", Path: slash}).String()
	}
	db, err := sql.Open("sqlite", name+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(conns)
	db.SetMaxIdleConns(min(2, conns))
	if err = initSchema(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("memory schema: %w", err)
	}
	// Install the optional partial index on first enablement, including
	// existing schema-v2 databases. Lite/offline deployments avoid its cost.
	if cfg.Embedding.Enabled {
		if _, err = db.Exec("CREATE INDEX IF NOT EXISTS memory_vector_pending ON memories(scope,rowid) WHERE " + needsVector); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return db, nil
}

func initSchema(db *sql.DB) error {
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version, size int
	if err = tx.QueryRow("PRAGMA page_size").Scan(&size); err != nil {
		return err
	}
	if size != 4096 {
		return fmt.Errorf("unsupported page size %d", size)
	}
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0, 1:
		if version == 1 {
			if err = upgradeSources(tx); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(schemaV2); err != nil {
			return err
		}
	case 2:
		// Refuse to adopt an unrelated SQLite file with the same version.
		if _, err = tx.Exec("SELECT scope,id,body FROM memories LIMIT 0"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported version %d", version)
	}
	return tx.Commit()
}

// v1 did not distinguish source messages from references to other records.
// Backfill the flag using the indexed digests; no message text is needed.
func upgradeSources(tx *sql.Tx) error {
	var present bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('memory_sources') WHERE name='derived')").Scan(&present); err != nil {
		return err
	}
	if present {
		return nil
	}
	if _, err := tx.Exec("ALTER TABLE memory_sources ADD COLUMN derived INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	rows, err := tx.Query("SELECT scope,id FROM memories")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var scope, id string
		if err = rows.Scan(&scope, &id); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE memory_sources SET derived=1 WHERE digest=?", sourceHash(scope, "memory:"+id)); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (m *Manager) Doctor(ctx context.Context) error {
	var result string
	if err := m.db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("memory: database integrity check failed")
	}
	var n int
	if err := m.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)
        OR EXISTS(SELECT 1 FROM memories m LEFT JOIN memory_fts f ON m.rowid=f.rowid WHERE f.rowid IS NULL)
        OR EXISTS(SELECT 1 FROM memory_fts f LEFT JOIN memories m ON m.rowid=f.rowid WHERE m.rowid IS NULL)`).Scan(&n); err != nil {
		return err
	}
	if n != 0 {
		return errors.New("memory: dangling index or foreign key")
	}
	_, err := m.db.ExecContext(ctx, "INSERT INTO memory_fts(memory_fts) VALUES ('integrity-check')")
	return err
}

// Tokens keeps Latin words intact. CJK unigrams allow single-character
// searches, and overlapping bigrams preserve order without a dictionary.
func Tokens(text string) []string {
	var out []string
	var word strings.Builder
	var prev rune
	flush := func() {
		if word.Len() > 0 {
			out = append(out, word.String())
			word.Reset()
		}
	}
	for _, r := range text {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			flush()
			out = append(out, string(r))
			if prev != 0 {
				out = append(out, string([]rune{prev, r}))
			}
			prev = r
		} else {
			prev = 0
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				word.WriteRune(unicode.ToLower(r))
			} else {
				flush()
			}
		}
	}
	flush()
	return out
}

func searchTerms(text string) string {
	tokens := Tokens(text)
	seen := make(map[string]bool)
	terms := make([]string, 0, 32)
	// Best terms first: when the query contains words or bigrams avoid ORing
	// their individual characters into a high-frequency posting list.
	for _, tok := range tokens {
		if utf8.RuneCountInString(tok) == 1 && tok[0] >= utf8.RuneSelf {
			continue
		}
		if !seen[tok] {
			seen[tok] = true
			terms = append(terms, `"`+tok+`"`)
		}
		if len(terms) == 32 {
			break
		}
	}
	if len(terms) == 0 {
		for _, tok := range tokens[:min(32, len(tokens))] {
			terms = append(terms, `"`+tok+`"`)
		}
	}
	return strings.Join(terms, " OR ")
}

func canonical(v string) string { return strings.ToLower(strings.Join(strings.Fields(v), " ")) }
func sourceHash(scope, source string) []byte {
	h := sha256.Sum256([]byte(scope + source))
	return h[:]
}

func contentHash(x Item) []byte {
	return sourceHash(canonical(x.Subject)+"\x00", canonical(x.Content))
}

func stamp(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

type memoryReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func isBlocked(ctx context.Context, db memoryReader, key, source string) (bool, error) {
	var blocked bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM memory_tombstones WHERE scope=? AND digest=?)", key, sourceHash(key, source)).Scan(&blocked)
	return blocked, err
}

func (m *Manager) blocked(ctx context.Context, s Scope, source string) (bool, error) {
	key, err := s.key()
	if err != nil {
		return false, err
	}
	return isBlocked(ctx, m.db, key, source)
}

func uniqueStrings(xs ...[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, group := range xs {
		for _, v := range group {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

func privateItem(x Item) bool {
	return x.Type == Emotional || (x.Sensitivity != "" && x.Sensitivity != "normal")
}

func (m *Manager) validateItem(s Scope, x Item) error {
	if m.cfg.Temporary {
		return ErrScope
	}
	if containsCredential(x.Content) {
		return ErrSensitive
	}
	switch x.Type {
	case Core, Recent, Semantic, Episodic, Relational, Prospective:
	case Procedural:
		if strings.TrimSpace(x.Applicability) == "" || len(x.Sources) == 0 {
			return ErrInvalid
		}
	case Emotional:
		if !m.cfg.EmotionalMemory {
			return ErrSensitive
		}
	default:
		return ErrInvalid
	}
	if privateItem(x) && !s.Sensitive {
		return ErrSensitive
	}
	if x.Inferred && (x.Confidence <= 0 || x.Confirmed) {
		return ErrInvalid
	}
	for _, v := range []float64{x.Importance, x.Confidence, x.Intensity, x.Arousal, math.Abs(x.Valence)} {
		if math.IsNaN(v) || v < 0 || v > 1 {
			return ErrInvalid
		}
	}
	if strings.TrimSpace(x.Content) == "" || len(x.Content) > 65536 || len(x.ID) > 128 || (len(x.Vector) > 0 && !usableVector(x.Vector)) ||
		x.Version < 0 || x.Recalls < 0 || x.Reinforcements < 0 || len(x.Sources) > 4096 {
		return ErrInvalid
	}
	for _, a := range [][]string{x.Sources, x.Related, x.Entities, x.Keywords, x.Participants} {
		if len(a) > 4096 {
			return ErrInvalid
		}
		for _, v := range a {
			if strings.TrimSpace(v) == "" || len(v) > 1024 || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
				return ErrInvalid
			}
			if containsCredential(v) {
				return ErrSensitive
			}
		}
	}
	if !utf8.ValidString(x.Content) || strings.ContainsRune(x.Content, 0) {
		return ErrInvalid
	}
	for _, v := range []string{x.ID, x.Subject, x.Session, x.Location, x.Applicability, x.Trigger, x.Emotion,
		x.Feedback, x.Change, x.Supersedes, x.Sensitivity, x.Status} {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) || len(v) > 4096 {
			return ErrInvalid
		}
		if containsCredential(v) {
			return ErrSensitive
		}
	}
	return nil
}

// Projection signs are deterministic and require no matrix to be stored.
// Four 8-bit locality-sensitive hashes supply candidates for cosine ranking.
func vectorBands(v []float32) [4]int {
	var sums [32]float64
	for i, x := range v {
		b := uint32(i+1) * 0x9e3779b9
		b = (b ^ (b >> 16)) * 0x7feb352d
		b = (b ^ (b >> 15)) * 0x846ca68b
		b ^= b >> 16
		for j := range sums {
			if b&(1<<j) != 0 {
				sums[j] += float64(x)
			} else {
				sums[j] -= float64(x)
			}
		}
	}
	var bands [4]int
	for i, x := range sums {
		if x > 0 {
			bands[i/8] |= 1 << (i % 8)
		}
	}
	for i := range bands {
		bands[i] += i * 256
	}
	return bands
}

func encodeVector(v []float32) []byte {
	if len(v) == 0 {
		return nil
	}
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

const itemColumns = "m.body,m.vector,m.recalls,m.last_access"

func scanMemory(row interface{ Scan(...any) error }) (Item, error) {
	var x Item
	var body, vector []byte
	var recalls int
	var access int64
	if err := row.Scan(&body, &vector, &recalls, &access); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return x, ErrNotFound
		}
		return x, err
	}
	if err := json.Unmarshal(body, &x); err != nil {
		return Item{}, err
	}
	if len(vector)%4 != 0 {
		return Item{}, ErrInvalid
	}
	if len(vector) > 0 {
		x.Vector = make([]float32, len(vector)/4)
		for i := range x.Vector {
			x.Vector[i] = math.Float32frombits(binary.LittleEndian.Uint32(vector[4*i:]))
		}
	}
	x.Recalls = recalls
	if access != 0 {
		x.LastAccess = time.Unix(access, 0).UTC()
	}
	return x, nil
}

func (m *Manager) visible(s Scope, key string) (string, []any) {
	clause := "m.scope=?"
	if !s.Sensitive {
		clause += " AND m.sensitive=0"
	} else if !m.cfg.EmotionalMemory {
		clause += " AND m.kind<>'emotional'"
	}
	return clause, []any{key}
}

func (m *Manager) getTx(ctx context.Context, db memoryReader, s Scope, id string) (Item, error) {
	if m.cfg.Temporary {
		return Item{}, ErrScope
	}
	key, err := s.key()
	if err != nil {
		return Item{}, err
	}
	clause, args := m.visible(s, key)
	return scanMemory(db.QueryRowContext(ctx, "SELECT "+itemColumns+" FROM memories m WHERE "+clause+" AND m.id=?", append(args, id)...))
}

func (m *Manager) Get(ctx context.Context, s Scope, id string) (Item, error) {
	return m.getTx(ctx, m.db, s, id)
}

func (m *Manager) Count(ctx context.Context, s Scope) (int, error) {
	if m.cfg.Temporary {
		return 0, ErrScope
	}
	key, err := s.key()
	if err != nil {
		return 0, err
	}
	clause, args := m.visible(s, key)
	var n int
	err = m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM memories m WHERE "+clause, args...).Scan(&n)
	return n, err
}

func (m *Manager) filter(s Scope, q Query) (string, []any, error) {
	if m.cfg.Temporary {
		return "", nil, ErrScope
	}
	key, err := s.key()
	if err != nil {
		return "", nil, err
	}
	if len(q.Text) > 65536 || (len(q.Vector) > 0 && !usableVector(q.Vector)) || q.Offset < 0 || q.Limit < 0 {
		return "", nil, ErrInvalid
	}
	clause, args := m.visible(s, key)
	add := func(condition string, v ...any) { clause += " AND " + condition; args = append(args, v...) }
	if q.Status == "" || q.Status == "active" {
		now := time.Now().Unix()
		add("m.status='active' AND (m.expires=0 OR m.expires>?) AND (m.valid_until=0 OR m.valid_until>?)", now, now)
	} else if q.Status != "all" {
		add("m.status=?", q.Status)
	}
	if q.Session != "" {
		add("m.session=?", q.Session)
	}
	if q.Type != "" {
		add("m.kind=?", q.Type)
	}
	if q.Subject != "" {
		add("m.subject=?", canonical(q.Subject))
	}
	if q.Entity != "" {
		add("m.rowid IN (SELECT owner FROM memory_entities WHERE entity=?)", canonical(q.Entity))
	}
	if q.Related != "" {
		add("m.rowid IN (SELECT owner FROM memory_relations WHERE related=?)", q.Related)
	}
	if q.Location != "" {
		add("json_extract(m.body,'$.location')=? COLLATE NOCASE", q.Location)
	}
	if !q.From.IsZero() {
		add("m.at>=?", stamp(q.From))
	}
	if !q.To.IsZero() {
		add("m.at<=?", stamp(q.To))
	}
	return clause, args, nil
}

func (m *Manager) fetch(ctx context.Context, sqlText string, args ...any) ([]Item, error) {
	rows, err := m.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		x, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// List returns a time-ordered page. Status "all" includes expired, archived
// and superseded items for the owner. Authorization still applies.
func (m *Manager) List(ctx context.Context, s Scope, q Query) ([]Item, error) {
	where, args, err := m.filter(s, q)
	if err != nil {
		return nil, err
	}
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Text != "" {
		terms := searchTerms(q.Text)
		if terms == "" {
			return []Item{}, nil
		}
		where += " AND m.rowid IN (SELECT rowid FROM memory_fts WHERE memory_fts MATCH ?)"
		args = append(args, terms)
	}
	return m.fetch(ctx, "SELECT "+itemColumns+" FROM memories m WHERE "+where+" ORDER BY m.at DESC,m.rowid DESC LIMIT ? OFFSET ?",
		append(args, min(1024, q.Limit), q.Offset)...)
}

func indexText(x Item) string {
	return strings.Join([]string{x.Content, x.Subject, x.Location, x.Emotion, x.Trigger, strings.Join(x.Participants, " "),
		strings.Join(x.Entities, " "), strings.Join(x.Keywords, " ")}, " ")
}

// Compute Okapi BM25 inside the authorized candidate set. Global FTS5 bm25()
// otherwise counts every posting for common grams on each request and can
// reveal other users' document frequencies through changes in ranking.
func rankLexical(xs []Item, terms string) {
	if len(xs) == 0 {
		return
	}
	query := strings.Split(terms, " OR ")
	index := make(map[string]int, len(query))
	for i, w := range query {
		index[strings.Trim(w, `"`)] = i
	}
	df := make([]int, len(query))
	freq := make([]int, len(query)*len(xs))
	lengths := make([]int, len(xs))
	total := 0
	for i, x := range xs {
		words := Tokens(indexText(x))
		lengths[i] = len(words)
		total += len(words)
		for _, word := range words {
			if j, ok := index[word]; ok {
				at := i*len(query) + j
				if freq[at] == 0 {
					df[j]++
				}
				freq[at]++
			}
		}
	}
	if total == 0 {
		return
	}
	avg := float64(total) / float64(len(xs))
	for i := range xs {
		k := 1.2 * (0.25 + 0.75*float64(lengths[i])/avg)
		for j, n := range df {
			tf := float64(freq[i*len(query)+j])
			if tf == 0 {
				continue
			}
			idf := math.Log1p((float64(len(xs)-n) + 0.5) / (float64(n) + 0.5))
			xs[i].Score += idf * tf * 2.2 / (tf + k)
		}
	}
	slices.SortStableFunc(xs, func(a, b Item) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return 0
	})
}

func (m *Manager) candidates(ctx context.Context, s Scope, q Query) ([]Item, error) {
	where, args, err := m.filter(s, q)
	if err != nil {
		return nil, err
	}
	terms := searchTerms(q.Text)
	if terms == "" && len(q.Vector) == 0 {
		if q.Text != "" {
			return []Item{}, nil
		}
		q.Limit, q.Offset = 256, 0
		return m.List(ctx, s, q)
	}
	var out []Item
	seen := map[string]bool{}
	add := func(xs []Item) {
		for _, x := range xs {
			if !seen[x.ID] && len(out) < 256 {
				seen[x.ID] = true
				out = append(out, x)
			}
		}
	}
	if terms != "" {
		// Drive point lookups from the FTS index, never the whole timeline.
		window := 64
		switch m.cfg.Profile {
		case "lite":
			window = 24
		case "full":
			window = 96
		}
		sqlText := `SELECT ` + itemColumns + ` FROM memory_fts CROSS JOIN memories m
          WHERE m.rowid=memory_fts.rowid AND memory_fts MATCH ? AND ` + where + `
          ORDER BY memory_fts.rowid DESC LIMIT ?`
		xs, err := m.fetch(ctx, sqlText, append(append([]any{terms}, args...), window)...)
		if err != nil {
			return nil, err
		}
		rankLexical(xs, terms)
		add(xs)
	}
	if len(q.Vector) > 0 {
		key := args[0]
		b := vectorBands(q.Vector)
		// Exact shortlist on small collections; include recent records even
		// if a projection bucket is missed. Final scoring uses full vectors.
		sqlText := `WITH ids(owner) AS (
            SELECT owner FROM memory_bands WHERE scope=? AND bucket IN (?,?,?,?)
            ORDER BY owner DESC LIMIT 512)
            SELECT ` + itemColumns + ` FROM memories m WHERE ` + where + ` AND length(m.vector)=? AND m.rowid IN (
            SELECT owner FROM ids UNION SELECT owner FROM (
              SELECT owner FROM memory_bands WHERE scope=? AND bucket BETWEEN 0 AND 255 ORDER BY owner DESC LIMIT 128
            )) LIMIT 512`
		vArgs := append([]any{key, b[0], b[1], b[2], b[3]}, args...)
		xs, err := m.fetch(ctx, sqlText, append(vArgs, len(q.Vector)*4, key)...)
		if err != nil {
			return nil, err
		}
		type hit struct {
			idx        int
			similarity float64
		}
		hits := make([]hit, 0, len(xs))
		for i, x := range xs {
			var dot, norm float64
			for j, v := range x.Vector {
				dot += float64(v) * float64(q.Vector[j])
				norm += float64(v) * float64(v)
			}
			if norm > 0 && dot > 0 {
				hits = append(hits, hit{i, dot / math.Sqrt(norm)})
			}
		}
		slices.SortStableFunc(hits, func(a, b hit) int {
			if a.similarity > b.similarity {
				return -1
			}
			if a.similarity < b.similarity {
				return 1
			}
			return 0
		})
		for _, h := range hits[:min(len(hits), 128)] {
			add(xs[h.idx : h.idx+1])
		}
	}
	return out, nil
}

func (m *Manager) markRecalled(ctx context.Context, s Scope, ids []string) error {
	key, err := s.key()
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > 1024 {
		return ErrInvalid
	}
	clause, args := m.visible(s, key)
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, "UPDATE memories AS m SET recalls=recalls+1,last_access=unixepoch() WHERE "+clause+
		" AND m.id IN (SELECT value FROM json_each(?))", append(args, string(b))...)
	return err
}

// put stores the current projection and all secondary indexes atomically.
// Old source hashes remain available to block re-extraction after forgetting.
func put(ctx context.Context, tx *sql.Tx, key string, x Item) error {
	vector := x.Vector
	x.Vector = nil
	x.Score = 0
	body, err := json.Marshal(x)
	if err != nil {
		return err
	}
	if len(body) > 512<<10 {
		return ErrInvalid
	}
	var owner int64
	err = tx.QueryRowContext(ctx, `INSERT INTO memories(scope,id,session,kind,subject,digest,status,sensitive,pinned,
        at,updated,expires,valid_until,supersedes,version,body,vector,recalls,last_access)
        VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
        ON CONFLICT(scope,id) DO UPDATE SET session=excluded.session,kind=excluded.kind,
        subject=excluded.subject,digest=excluded.digest,status=excluded.status,sensitive=excluded.sensitive,
        pinned=excluded.pinned,at=excluded.at,updated=excluded.updated,expires=excluded.expires,
        valid_until=excluded.valid_until,supersedes=excluded.supersedes,version=excluded.version,
        body=excluded.body,vector=excluded.vector,recalls=excluded.recalls,last_access=excluded.last_access
        RETURNING rowid`, key, x.ID, x.Session, x.Type, canonical(x.Subject), contentHash(x), x.Status, privateItem(x), x.Pinned,
		stamp(x.EventTime), stamp(x.UpdatedAt), stamp(x.ExpiresAt), stamp(x.ValidUntil), x.Supersedes, x.Version,
		string(body), encodeVector(vector), x.Recalls, stamp(x.LastAccess)).Scan(&owner)
	if err != nil {
		return err
	}
	if x.Version > 1 {
		for _, query := range []string{"DELETE FROM memory_fts WHERE rowid=?", "DELETE FROM memory_entities WHERE owner=?",
			"DELETE FROM memory_relations WHERE owner=?", "DELETE FROM memory_bands WHERE owner=?"} {
			if _, err = tx.ExecContext(ctx, query, owner); err != nil {
				return err
			}
		}
	}
	text := indexText(x)
	if _, err = tx.ExecContext(ctx, "INSERT INTO memory_fts(rowid,terms) VALUES(?,?)", owner, strings.Join(Tokens(text), " ")); err != nil {
		return err
	}
	if len(vector) > 0 {
		if err = addBands(ctx, tx, key, owner, vector); err != nil {
			return err
		}
	}
	for _, v := range uniqueStrings(x.Entities, x.Participants) {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO memory_entities VALUES(?,?)", owner, canonical(v)); err != nil {
			return err
		}
	}
	for _, v := range x.Related {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO memory_relations VALUES(?,?)", owner, v); err != nil {
			return err
		}
	}
	return indexSources(ctx, tx, key, owner, x.Sources)
}

func addBands(ctx context.Context, tx *sql.Tx, key string, owner int64, vector []float32) error {
	bands := vectorBands(vector)
	_, err := tx.ExecContext(ctx, `INSERT INTO memory_bands(owner,scope,bucket) VALUES(?,?,?),(?,?,?),(?,?,?),(?,?,?)`,
		owner, key, bands[0], owner, key, bands[1], owner, key, bands[2], owner, key, bands[3])
	return err
}

func indexSources(ctx context.Context, tx *sql.Tx, key string, owner int64, sources []string) error {
	for _, v := range sources {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO memory_sources(owner,digest,derived) VALUES(?,?,?)", owner, sourceHash(key, v), strings.HasPrefix(v, "memory:")); err != nil {
			return err
		}
	}
	return nil
}

func versionTx(ctx context.Context, tx *sql.Tx, key string, old Item) error {
	data, err := json.Marshal(old)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO memory_versions(owner,version,body)
        SELECT rowid,?,? FROM memories WHERE scope=? AND id=?`, old.Version, string(data), key, old.ID)
	return err
}

func (m *Manager) Save(ctx context.Context, s Scope, x Item) (Item, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()
	result, err := m.saveTx(ctx, tx, s, x)
	if err != nil {
		return Item{}, err
	}
	if err = tx.Commit(); err != nil {
		return Item{}, err
	}
	return result, nil
}

func (m *Manager) SaveBatch(ctx context.Context, s Scope, xs []Item) (int, error) {
	if len(xs) > 10000 {
		return 0, ErrInvalid
	}
	return m.saveBatch(ctx, s, xs)
}

func (m *Manager) saveBatch(ctx context.Context, s Scope, xs []Item) (int, error) {
	if _, err := s.key(); err != nil {
		return 0, err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, x := range xs {
		if _, err = m.saveTx(ctx, tx, s, x); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(xs), nil
}

var ErrVersion = errors.New("memory: stale version")

func (m *Manager) saveTx(ctx context.Context, tx *sql.Tx, s Scope, x Item) (Item, error) {
	key, err := s.key()
	if err != nil {
		return Item{}, err
	}
	x.Content = strings.TrimSpace(x.Content)
	x.Subject = strings.TrimSpace(x.Subject)
	x.Score = 0
	x.Sources = uniqueStrings(x.Sources)
	x.Related = uniqueStrings(x.Related)
	if err = m.validateItem(s, x); err != nil {
		return Item{}, err
	}
	for _, source := range x.Sources {
		blocked, err := isBlocked(ctx, tx, key, source)
		if err != nil {
			return Item{}, err
		}
		if blocked {
			return Item{}, ErrDeleted
		}
		if id, ok := strings.CutPrefix(source, "memory:"); ok {
			if blocked, err := isBlocked(ctx, tx, key, derivationKey(x, source)); err != nil {
				return Item{}, err
			} else if blocked {
				return Item{}, ErrDeleted
			}
			parent, err := m.getTx(ctx, tx, s, id)
			if err != nil {
				return Item{}, err
			}
			if privateItem(parent) && !privateItem(x) {
				return Item{}, ErrSensitive
			}
		}
	}
	for _, id := range x.Related {
		other, err := m.getTx(ctx, tx, s, id)
		if err != nil {
			return Item{}, err
		}
		if privateItem(other) && !privateItem(x) {
			return Item{}, ErrSensitive
		}
	}
	now := time.Now().UTC()
	if x.Status == "" {
		x.Status = "active"
	}
	if x.Sensitivity == "" {
		x.Sensitivity = "normal"
	}
	// Once the user gives a direct preference, old suggestions for that
	// dimension may no longer be approved over it by an out-of-date client.
	if x.ID == "" && responseRecord(x) && x.Status == "active" && x.Confirmed {
		old, e := scanMemory(tx.QueryRowContext(ctx, "SELECT "+itemColumns+" FROM memories m WHERE m.scope=? AND m.kind=? AND m.sensitive=? AND m.subject=? AND m.status='candidate' LIMIT 1", key, Procedural, privateItem(x), canonical(x.Subject)))
		if e == nil {
			old.Status = "rejected"
			if _, err = m.saveTx(ctx, tx, s, old); err != nil {
				return Item{}, err
			}
		} else if !errors.Is(e, ErrNotFound) {
			return Item{}, e
		}
	}
	if x.Type == Emotional {
		x.Sensitivity = "sensitive"
	}
	if x.ID != "" {
		old, err := m.getTx(ctx, tx, s, x.ID)
		if err != nil {
			return Item{}, err
		}
		if x.Version != 0 && x.Version != old.Version {
			return Item{}, ErrVersion
		}
		if old.Type != x.Type || old.Supersedes != x.Supersedes {
			return Item{}, ErrInvalid
		}
		if privateItem(old) && !privateItem(x) {
			return Item{}, ErrSensitive
		}
		if x.Inferred && old.Confirmed && x.Content != old.Content {
			return old, nil
		}
		if x.Session == "" {
			x.Session = old.Session
		}
		if x.EventTime.IsZero() {
			x.EventTime = old.EventTime
		}
		if x.Content != old.Content && slices.Equal(x.Vector, old.Vector) {
			x.Vector = nil
		}
		x.CreatedAt = old.CreatedAt
		x.Recalls, x.LastAccess = old.Recalls, old.LastAccess
		x.Version = old.Version + 1
		if err = versionTx(ctx, tx, key, old); err != nil {
			return Item{}, err
		}
	} else {
		if x.Session == "" {
			x.Session = s.Session
		}
		if x.EventTime.IsZero() {
			x.EventTime = now
		}
		x.CreatedAt = now
		x.Version = 1
		x.Recalls, x.LastAccess = 0, time.Time{}
		x.ID = uuid.NewString()
		if x.Status == "active" || x.Status == "candidate" {
			sqlText := "SELECT " + itemColumns + " FROM memories m WHERE m.scope=? AND m.kind=? AND m.sensitive=? AND m.status=? AND "
			args := []any{key, x.Type, privateItem(x), x.Status}
			switch {
			case x.Supersedes != "":
				sqlText += "m.id=?"
				args = append(args, x.Supersedes)
			case x.Subject != "":
				sqlText += "m.subject=?"
				args = append(args, canonical(x.Subject))
			default:
				sqlText += "m.digest=?"
				args = append(args, contentHash(x))
			}
			old, e := scanMemory(tx.QueryRowContext(ctx, sqlText+" LIMIT 1", args...))
			if e != nil && !errors.Is(e, ErrNotFound) {
				return Item{}, e
			}
			if e != nil && x.Supersedes != "" {
				return Item{}, ErrNotFound
			}
			if e == nil {
				if canonical(old.Content) == canonical(x.Content) {
					merged := old
					merged.Sources = uniqueStrings(old.Sources, x.Sources)
					merged.Entities = uniqueStrings(old.Entities, x.Entities)
					merged.Keywords = uniqueStrings(old.Keywords, x.Keywords)
					merged.Related = uniqueStrings(old.Related, x.Related)
					merged.Confirmed = old.Confirmed || x.Confirmed
					merged.Inferred = old.Inferred && x.Inferred
					merged.Pinned = old.Pinned || x.Pinned
					merged.Importance = max(old.Importance, x.Importance)
					merged.Confidence = max(old.Confidence, x.Confidence)
					if len(x.Vector) > 0 {
						merged.Vector = x.Vector
					}
					if len(merged.Sources) == len(old.Sources) && merged.Confirmed == old.Confirmed &&
						merged.Pinned == old.Pinned && len(merged.Entities) == len(old.Entities) &&
						len(merged.Keywords) == len(old.Keywords) && len(merged.Related) == len(old.Related) &&
						old.Importance == merged.Importance && old.Confidence == merged.Confidence &&
						old.Inferred == merged.Inferred && slices.Equal(merged.Vector, old.Vector) {
						return old, nil
					}
					if len(merged.Sources) > len(old.Sources) {
						merged.Reinforcements++
						if merged.Type == Recent && x.EventTime.After(old.EventTime) {
							merged.Session = x.Session
							merged.EventTime = x.EventTime
							merged.ExpiresAt = x.ExpiresAt
							if merged.ExpiresAt.IsZero() && m.cfg.RecentDays > 0 {
								merged.ExpiresAt = x.EventTime.AddDate(0, 0, m.cfg.RecentDays)
							}
						}
					}
					merged.Change = "merge"
					merged.Version++
					if err = versionTx(ctx, tx, key, old); err != nil {
						return Item{}, err
					}
					x = merged
				} else {
					// An inferred or stale statement must not replace a fact
					// explicitly confirmed or corrected by the user.
					correction := x.Confirmed && x.Change == "correction"
					if !correction && (x.EventTime.Before(old.EventTime) ||
						(old.Confirmed && !x.Confirmed) || (x.Inferred && (!old.Inferred || old.Confidence > x.Confidence))) {
						return old, nil
					}
					if err = versionTx(ctx, tx, key, old); err != nil {
						return Item{}, err
					}
					x.Supersedes = old.ID
					x.Pinned = x.Pinned || old.Pinned
					if x.Change == "" {
						x.Change = "change"
					}
					old.Status = "superseded"
					old.ValidUntil = x.EventTime
					old.UpdatedAt = now
					old.Version++
					if err = put(ctx, tx, key, old); err != nil {
						return Item{}, err
					}
				}
			}
		} else if x.Supersedes != "" {
			return Item{}, ErrInvalid
		}
	}
	x.UpdatedAt = now
	if x.Type == Recent && x.ExpiresAt.IsZero() && m.cfg.RecentDays > 0 {
		x.ExpiresAt = x.EventTime.AddDate(0, 0, m.cfg.RecentDays)
	}
	if privateItem(x) && m.cfg.SensitiveDays > 0 {
		limit := x.CreatedAt.AddDate(0, 0, m.cfg.SensitiveDays)
		if x.ExpiresAt.IsZero() || x.ExpiresAt.After(limit) {
			x.ExpiresAt = limit
		}
	}
	if err = m.validateItem(s, x); err != nil {
		return Item{}, err
	}
	if err = put(ctx, tx, key, x); err != nil {
		return Item{}, err
	}
	return x, nil
}

func (m *Manager) Pin(ctx context.Context, s Scope, id string, on bool) (Item, error) {
	x, err := m.Get(ctx, s, id)
	if err != nil {
		return Item{}, err
	}
	if x.Pinned == on {
		return x, nil
	}
	x.Pinned = on
	return m.Save(ctx, s, x)
}

func (m *Manager) Versions(ctx context.Context, s Scope, id string) ([]Item, error) {
	current, err := m.Get(ctx, s, id)
	if err != nil {
		return nil, err
	}
	key, _ := s.key()
	rows, err := m.db.QueryContext(ctx, `SELECT v.body FROM memory_versions v JOIN memories m ON m.rowid=v.owner
        WHERE m.scope=? AND m.id=? ORDER BY v.version DESC`, key, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{current}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var x Item
		if err = json.Unmarshal(raw, &x); err != nil {
			return nil, err
		}
		if privateItem(x) && !s.Sensitive {
			return nil, ErrSensitive
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Undo appends a new version instead of rewriting audit history.
func (m *Manager) Undo(ctx context.Context, s Scope, id string) (Item, error) {
	xs, err := m.Versions(ctx, s, id)
	if err != nil {
		return Item{}, err
	}
	if len(xs) < 2 {
		return Item{}, ErrNotFound
	}
	old := xs[1]
	old.Version = xs[0].Version
	old.Change = "undo"
	return m.Save(ctx, s, old)
}

// KnownSource is the migration preflight. It never reveals another owner's
// records, and treats a forgotten input as already processed.
func (m *Manager) KnownSource(ctx context.Context, s Scope, source string) (bool, error) {
	key, err := s.key()
	if err != nil {
		return false, err
	}
	where, args := m.visible(s, key)
	digest := sourceHash(key, source)
	var seen bool
	err = m.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM memory_tombstones WHERE scope=? AND digest=?)
        OR EXISTS(SELECT 1 FROM memory_sources src JOIN memories m ON m.rowid=src.owner WHERE src.digest=? AND `+where+")",
		append([]any{key, digest, digest}, args...)...).Scan(&seen)
	return seen, err
}

// Forget removes a fact's full change history and its transitive derivatives.
// Related memories are independent; remove just their links. Tombstones keep
// only scope-bound digests, not the original source IDs or message text.
func (m *Manager) Forget(ctx context.Context, s Scope, id string) error {
	key, err := s.key()
	if err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = m.getTx(ctx, tx, s, id); err != nil {
		return err
	}
	if err = eraseTx(ctx, tx, key, id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Working state can contain verbatim source text in another session.
	// Invalidate this owner's RAM partitions without affecting other users.
	m.mu.Lock()
	for k, v := range m.active {
		if owner, e := v.scope.key(); e == nil && owner == key {
			delete(m.active, k)
		}
	}
	m.mu.Unlock()
	// Never report a committed deletion as rolled back if another reader
	// holds the WAL. SQLite will retry checkpointing when that reader ends.
	_, _ = m.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return m.RetryErasures(ctx, s)
}

// Suppress the exact forgotten derivation, not other uses of a parent
// record. A shared daily digest can contain unrelated surviving memories.
func derivationKey(x Item, source string) string {
	return "derivation:" + x.Type + ":" + source + ":" + string(contentHash(x))
}

func eraseTx(ctx context.Context, tx *sql.Tx, key, id string) error {
	var body []byte
	if err := tx.QueryRowContext(ctx, "SELECT body FROM memories WHERE scope=? AND id=?", key, id).Scan(&body); err != nil {
		return err
	}
	var root Item
	if err := json.Unmarshal(body, &root); err != nil {
		return err
	}
	for _, source := range root.Sources {
		if strings.HasPrefix(source, "memory:") {
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO memory_tombstones VALUES(?,?)", key, sourceHash(key, derivationKey(root, source))); err != nil {
				return err
			}
		}
	}
	queue := []string{id}
	seen := map[string]bool{id: true}
	for i := 0; i < len(queue); i++ {
		cur := queue[i]
		digest := sourceHash(key, "memory:"+cur)
		rows, err := tx.QueryContext(ctx, `SELECT supersedes FROM memories WHERE scope=? AND id=? AND supersedes<>''
            UNION SELECT id FROM memories WHERE scope=? AND supersedes=? AND supersedes<>''
            UNION SELECT m.id FROM memory_sources src JOIN memories m ON m.rowid=src.owner
              WHERE src.digest=? AND m.scope=?`, key, cur, key, cur, digest, key)
		if err != nil {
			return err
		}
		for rows.Next() {
			var child string
			if err = rows.Scan(&child); err != nil {
				rows.Close()
				return err
			}
			if !seen[child] {
				seen[child] = true
				queue = append(queue, child)
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO memory_tombstones(scope,digest)
            SELECT ?,? UNION SELECT ?,src.digest FROM memory_sources src JOIN memories m ON m.rowid=src.owner
            WHERE m.scope=? AND m.id=? AND src.derived=0`, key, digest, key, key, cur); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE memory_turn_refs SET pending=1 WHERE scope=? AND source IN (
			    SELECT lower(hex(src.digest)) FROM memory_sources src JOIN memories m ON m.rowid=src.owner
			    WHERE m.scope=? AND m.id=?)`, key, key, cur); err != nil {
			return err
		}
		for _, table := range []string{"memory_jobs", "memory_turns"} {
			if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE scope=? AND source IN (
			    SELECT lower(hex(src.digest)) FROM memory_sources src JOIN memories m ON m.rowid=src.owner
			    WHERE m.scope=? AND m.id=?)`, key, key, cur); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM memories WHERE scope=? AND id=?", key, cur); err != nil {
			return err
		}
	}
	ids, err := json.Marshal(queue)
	if err != nil {
		return err
	}
	for _, query := range []string{
		`UPDATE memories SET body=json_set(body,'$.related',
            (SELECT json_group_array(value) FROM json_each(body,'$.related') WHERE value NOT IN (SELECT value FROM json_each(?))))
            WHERE scope=? AND rowid IN (SELECT owner FROM memory_relations WHERE related IN (SELECT value FROM json_each(?)))`,
		`UPDATE memory_versions SET body=json_set(body,'$.related',
            (SELECT json_group_array(value) FROM json_each(body,'$.related') WHERE value NOT IN (SELECT value FROM json_each(?))))
            WHERE owner IN (SELECT rowid FROM memories WHERE scope=?) AND EXISTS
            (SELECT 1 FROM json_each(body,'$.related') WHERE value IN (SELECT value FROM json_each(?)))`,
	} {
		if _, err = tx.ExecContext(ctx, query, string(ids), key, string(ids)); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM memory_relations WHERE owner IN (SELECT rowid FROM memories WHERE scope=?)
        AND related IN (SELECT value FROM json_each(?))`, key, string(ids))
	return err
}

var credentialPattern = regexp.MustCompile(`(?i)(?:-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:sk-[a-z0-9_-]{16,}|gh[pousr]_[a-z0-9]{20,}|AKIA[A-Z0-9]{16})\b|(?:password|passphrase|api[_ -]?key|access[_ -]?token|secret[_ -]?key|密码|密钥|口令)\s*["']?\s*(?:[:=：]|是|为)\s*["']?\S+|authorization\s*:\s*bearer\s+\S+)`)

func containsCredential(text string) bool { return credentialPattern.MatchString(text) }
