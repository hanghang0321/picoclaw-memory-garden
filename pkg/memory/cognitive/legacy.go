package cognitive

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A report is safe to print without dumping any session or note contents.
type LegacyReport struct {
	DryRun     bool   `json:"dry_run"`
	Files      int    `json:"files"`
	Candidates int    `json:"candidates"`
	Imported   int    `json:"imported"`
	Known      int    `json:"known_or_deleted"`
	Ignored    int    `json:"ignored"`
	Unowned    int    `json:"unowned_sessions"`
	Backup     string `json:"backup,omitempty"`
}

type legacySource struct {
	name string
	hash [32]byte
}

type legacyScan struct {
	m      *Manager
	s      Scope
	root   *os.Root
	report LegacyReport
	files  []legacySource
	seen   map[string]bool
	items  []Item
	size   int
}

// PreviewLegacy doesn't open SQLite, start background work, or write files.
// The preview counts all eligible sources, including ones already migrated.
func PreviewLegacy(ctx context.Context, s Scope) (LegacyReport, error) {
	return scanLegacy(ctx, nil, s)
}

// MigrateLegacy never edits a source. Backup completion and fsync precede
// the only transaction. The storage layer rolls the entire batch back on error.
func (m *Manager) MigrateLegacy(ctx context.Context, s Scope) (LegacyReport, error) {
	return scanLegacy(ctx, m, s)
}

func scanLegacy(ctx context.Context, m *Manager, s Scope) (LegacyReport, error) {
	p := legacyScan{m: m, s: s, seen: make(map[string]bool)}
	p.report.DryRun = m == nil
	if _, err := s.key(); err != nil {
		return p.report, err
	}
	root, err := os.OpenRoot(s.Workspace)
	if err != nil {
		return p.report, err
	}
	defer root.Close()
	p.root = root
	if err = p.scan(ctx); err != nil {
		return p.report, err
	}
	if m == nil || len(p.items) == 0 {
		return p.report, nil
	}
	if p.report.Backup, err = p.backup(ctx); err != nil {
		return p.report, err
	}
	p.report.Imported, err = m.saveBatch(ctx, s, p.items)
	return p.report, err
}

func (p *legacyScan) offer(ctx context.Context, kind, origin, session, text string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 65536 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) ||
		Sensitive(text) || containsCredential(text) || EmotionSignal(text) || NoRecord(text) || suspicious(text) {
		p.report.Ignored++
		return nil
	}
	source := "legacy:" + origin + ":" + digest(session+"\x00"+text)
	if p.seen[source] {
		p.report.Known++
		return nil
	}
	p.seen[source] = true
	if p.m != nil {
		known, err := p.m.KnownSource(ctx, p.s, source)
		if err != nil {
			return err
		}
		if known {
			p.report.Known++
			return nil
		}
	}
	// Do not promote a legacy summary, agent-authored note or even a user's
	// hypothetical statement into an established fact. Every row needs review.
	x := Item{Type: kind, Session: session, Content: text, EventTime: at, Status: "candidate",
		Sources: []string{source}, Inferred: origin != "user", Importance: .35, Confidence: .4}
	if p.m != nil {
		if err := p.m.validateItem(p.s, x); err != nil {
			return err
		}
	}
	p.size += len(text)
	p.report.Candidates++
	if p.m == nil {
		return nil
	}
	if p.size > 32<<20 || len(p.items) >= 50000 {
		return errors.New("legacy migration too large; select a single session with --session")
	}
	p.items = append(p.items, x)
	return nil
}

// Only inspect the fixed filenames and one level of month directories.
// Do not traverse arbitrary workspace data, links, devices or named pipes.
func (p *legacyScan) read(name string) ([]byte, error) {
	info, err := p.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return nil, fmt.Errorf("invalid or oversized legacy source %q", name)
	}
	f, err := p.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (32<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 32<<20 || !utf8.Valid(b) {
		return nil, fmt.Errorf("invalid or oversized UTF-8 source %q", name)
	}
	return b, nil
}
func (p *legacyScan) track(name string, b []byte) {
	p.report.Files++
	p.files = append(p.files, legacySource{name, sha256.Sum256(b)})
}
func (p *legacyScan) dir(name string) ([]fs.DirEntry, error) {
	info, err := p.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not a legacy directory: %q", name)
	}
	return fs.ReadDir(p.root.FS(), name)
}
func (p *legacyScan) scan(ctx context.Context) error {
	if p.s.User == "local" && p.s.Group == "" && p.s.Session == "" {
		for _, name := range []string{"USER.md", "MEMORY.md"} {
			if err := p.note(ctx, name, time.Time{}); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if err := p.notes(ctx, "memory", ""); err != nil {
			return err
		}
	}
	entries, err := p.dir("sessions")
	if err != nil {
		return err
	}
	files := map[string]bool{}
	for _, e := range entries {
		files[e.Name()] = true
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".meta.json"):
			stem := strings.TrimSuffix(name, ".meta.json")
			err = p.session(ctx, name, stem+".jsonl", files[stem+".jsonl"])
		case strings.HasSuffix(name, ".jsonl"):
			if !files[strings.TrimSuffix(name, ".jsonl")+".meta.json"] {
				p.report.Unowned++
			}
		case strings.HasSuffix(name, ".json"):
			stem := strings.TrimSuffix(name, ".json")
			// The companion format is authoritative. Never revive a stale
			// snapshot if newer metadata has already truncated its history.
			if !files[stem+".meta.json"] && !files[stem+".jsonl"] {
				err = p.session(ctx, name, "", false)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
func (p *legacyScan) notes(ctx context.Context, dir, month string) error {
	entries, err := p.dir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		full := path.Join(dir, name)
		if _, err := time.Parse("200601", name); month == "" && err == nil {
			if err = p.notes(ctx, full, name); err != nil {
				return err
			}
			continue
		}
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		var at time.Time
		if month != "" || (name != "MEMORY.md" && name != "USER.md") {
			date := strings.TrimSuffix(name, ".md")
			at, err = time.Parse("20060102", date)
			if err != nil {
				at, err = time.Parse("2006-01-02", date)
			}
			if err != nil || (month != "" && at.Format("200601") != month) {
				continue
			}
		}
		if err = p.note(ctx, full, at); err != nil {
			return err
		}
	}
	return nil
}
func (p *legacyScan) note(ctx context.Context, name string, at time.Time) error {
	b, err := p.read(name)
	if err != nil {
		return err
	}
	kind := Semantic
	if !at.IsZero() {
		kind = Episodic
	}
	before := p.report.Candidates
	for line := range bytes.Lines(b) {
		text := strings.TrimSpace(strings.TrimPrefix(string(line), "\ufeff"))
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if err = p.offer(ctx, kind, "markdown", name, text, at); err != nil {
			return err
		}
	}
	if before < p.report.Candidates {
		p.track(name, b)
	}
	return nil
}

type legacyMessage struct {
	Role      string
	Content   string
	CreatedAt time.Time `json:"created_at"`
}
type legacySession struct {
	Key          string
	Messages     []legacyMessage
	Summary      string
	Skip         int
	Updated      time.Time
	UpdatedAt    time.Time        `json:"updated_at"`
	PendingErase *json.RawMessage `json:"pending_erase"`
	Scope        *struct {
		AgentID string `json:"agent_id"`
		Channel string
		Account string
		Values  map[string]string
	}
}

func (p *legacyScan) owns(d legacySession) bool {
	if d.Key == "" || (p.s.Session != "" && d.Key != p.s.Session) {
		return false
	}
	sc := d.Scope
	if sc == nil {
		// Legacy direct CLI sessions are local. Unknown, shared main, and
		// opaque aliases do not prove a sender and must not be guessed.
		return p.s.User == "local" && p.s.Group == "" && strings.HasPrefix(d.Key, "cli:")
	}
	if sc.AgentID != p.s.Agent {
		return false
	}
	kind, id, _ := strings.Cut(sc.Values["chat"], ":")
	if sc.Channel == "cli" {
		return p.s.User == "local" && p.s.Group == "" && (kind == "" || kind == "direct")
	}
	sender := sc.Values["sender"]
	if sender == "" || sc.Channel == "" || sc.Account == "" || sc.Channel+":"+sc.Account+":"+sender != p.s.User {
		return false
	}
	switch kind {
	case "direct":
		return p.s.Group == ""
	case "group", "channel":
		return id != "" && id == p.s.Group
	default:
		return false
	}
}
func (p *legacyScan) session(ctx context.Context, name, history string, paired bool) error {
	name = path.Join("sessions", name)
	b, err := p.read(name)
	if err != nil {
		return err
	}
	var d legacySession
	if json.Unmarshal(b, &d) != nil || d.Skip < 0 {
		return fmt.Errorf("invalid session metadata %q", name)
	}
	if !p.owns(d) {
		p.report.Unowned++
		return nil
	}
	// A crash may have left either the old or the rewritten JSONL file.
	// Only JSONLStore can complete this checkpoint. Do not revive the turn.
	if d.PendingErase != nil {
		p.report.Ignored++
		return nil
	}
	if d.UpdatedAt.IsZero() {
		d.UpdatedAt = d.Updated
	}
	before := p.report.Candidates
	if d.Summary != "" {
		if err = p.offer(ctx, Episodic, "summary", d.Key, d.Summary, d.UpdatedAt); err != nil {
			return err
		}
	}
	add := func(msg legacyMessage) error {
		if msg.Role != "user" {
			p.report.Ignored++
			return nil
		}
		if msg.CreatedAt.IsZero() {
			msg.CreatedAt = d.UpdatedAt
		}
		return p.offer(ctx, Episodic, "user", d.Key, msg.Content, msg.CreatedAt)
	}
	if history == "" {
		for _, msg := range d.Messages {
			if err = add(msg); err != nil {
				return err
			}
		}
	} else if paired {
		history = path.Join("sessions", history)
		raw, err := p.read(history)
		if err != nil {
			return err
		}
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(nil, 10<<20)
		n := 0
		for scanner.Scan() {
			if len(scanner.Bytes()) == 0 {
				continue
			}
			n++
			if n <= d.Skip {
				continue
			}
			var msg legacyMessage
			if json.Unmarshal(scanner.Bytes(), &msg) != nil {
				return fmt.Errorf("invalid JSONL record %d in %q", n, history)
			}
			if err = add(msg); err != nil {
				return err
			}
		}
		if err = scanner.Err(); err != nil {
			return err
		}
		if before < p.report.Candidates {
			p.track(history, raw)
		}
	}
	if before < p.report.Candidates {
		p.track(name, b)
	}
	return nil
}

func (p *legacyScan) backup(ctx context.Context) (name string, err error) {
	dir := filepath.Dir(DBPath(p.s.Workspace))
	key, err := p.s.key()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "legacy-"+key+"-*.zip")
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(f.Name())
			name = ""
		}
	}()
	z := zip.NewWriter(f)
	for _, source := range p.files {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		var data []byte
		if data, err = p.read(source.name); err != nil {
			return "", err
		}
		if sha256.Sum256(data) != source.hash {
			return "", errors.New("legacy files changed during migration; retry when idle")
		}
		var w io.Writer
		if w, err = z.Create(source.name); err != nil {
			return "", err
		}
		if _, err = w.Write(data); err != nil {
			return "", err
		}
	}
	if err = z.Close(); err != nil {
		return "", err
	}
	return f.Name(), f.Sync()
}

// PruneLegacyBackups operates only on source ZIPs produced by this scope.
// It never traverses child directories, follows links or removes user exports.
func PruneLegacyBackups(ctx context.Context, s Scope, days int, apply bool) (int, error) {
	key, err := s.key()
	if err != nil {
		return 0, err
	}
	if days < 1 || days > 36500 || s.Session != "" {
		return 0, ErrInvalid
	}
	dir := filepath.Dir(DBPath(s.Workspace))
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return 0, err
	}
	deadline := time.Now().AddDate(0, 0, -days)
	prefix := "legacy-" + key + "-"
	n := 0
	for _, file := range files {
		if err = ctx.Err(); err != nil {
			return n, err
		}
		id, ok := strings.CutPrefix(file.Name(), prefix)
		if !ok || !strings.HasSuffix(id, ".zip") {
			continue
		}
		if _, err = strconv.ParseUint(strings.TrimSuffix(id, ".zip"), 10, 32); err != nil {
			continue
		}
		st, err := root.Lstat(file.Name())
		if err != nil {
			return n, err
		}
		if !st.Mode().IsRegular() || !st.ModTime().Before(deadline) {
			continue
		}
		if apply {
			if err = root.Remove(file.Name()); err != nil {
				return n, err
			}
		}
		n++
	}
	return n, nil
}
