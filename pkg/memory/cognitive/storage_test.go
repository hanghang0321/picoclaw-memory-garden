package cognitive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func storageFixture(t *testing.T) (*Manager, Scope) {
	t.Helper()
	c := Defaults("balanced")
	c.Enabled = true
	c.EmotionalMemory = true
	m, err := OpenAdmin(filepath.Join(t.TempDir(), "memory #1.sqlite"), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := m.Close(); e != nil {
			t.Error(e)
		}
	})
	return m, Scope{Workspace: "lab", Agent: "friend", User: "alice", Session: "session1"}
}

func saveFixture(t *testing.T, m *Manager, s Scope, x Item) Item {
	t.Helper()
	y, err := m.Save(t.Context(), s, x)
	if err != nil {
		t.Fatal(err)
	}
	return y
}

func TestStorageIndexesAndIsolation(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	now := time.Now()
	x := saveFixture(t, m, s, Item{Type: Episodic, Content: "昨天和心怡去杭州调试 PCB", Location: "杭州", Participants: []string{"心怡"}, Vector: []float32{1, 0}})
	s.Session = "session2"
	q := Query{Text: "心怡 PCB", Type: Episodic, Location: "杭州", Entity: "心怡", From: now.Add(-time.Minute), To: now.Add(time.Minute)}
	xs, err := m.candidates(ctx, s, q)
	if err != nil || len(xs) != 1 || xs[0].ID != x.ID || xs[0].Score <= 0 || !slices.Equal(xs[0].Vector, x.Vector) {
		t.Fatalf("candidate: %+v %v", xs, err)
	}
	for _, bad := range []Query{{Session: s.Session}, {Entity: "田田"}, {To: now.Add(-time.Hour)}, {Location: "上海"}, {Text: "OR NOT\"***"}, {From: now.Add(time.Hour)}} {
		if xs, e := m.List(ctx, s, bad); e != nil || len(xs) != 0 {
			t.Fatalf("bad filter %+v: %v %v", bad, xs, e)
		}
	}
	if xs, e := m.candidates(ctx, s, Query{Text: "无关词", Vector: []float32{.98, .02}}); e != nil || len(xs) != 1 || xs[0].ID != x.ID {
		t.Fatalf("vector: %+v %v", xs, e)
	}
	for _, other := range []Scope{{Workspace: "other", Agent: s.Agent, User: s.User}, {Workspace: s.Workspace, Agent: "other", User: s.User}, {Workspace: s.Workspace, Agent: s.Agent, User: "bob"}, {Workspace: s.Workspace, Agent: s.Agent, User: s.User, Group: "public"}} {
		if _, e := m.Get(ctx, other, x.ID); !errors.Is(e, ErrNotFound) {
			t.Fatal(e)
		}
		if _, e := m.Save(ctx, other, x); !errors.Is(e, ErrNotFound) {
			t.Fatal(e)
		}
		if e := m.Forget(ctx, other, x.ID); !errors.Is(e, ErrNotFound) {
			t.Fatal(e)
		}
		if xs, e := m.candidates(ctx, other, Query{Text: "心怡", Vector: x.Vector}); e != nil || len(xs) != 0 {
			t.Fatal(xs, e)
		}
	}
	for _, other := range []Scope{{Workspace: s.Workspace, Agent: s.Agent}, {Workspace: s.Workspace, Agent: s.Agent, User: s.User, Temporary: true}, {Workspace: s.Workspace, Agent: s.Agent, User: s.User, Disabled: true}} {
		if _, e := m.List(ctx, other, q); !errors.Is(e, ErrScope) {
			t.Fatal(e)
		}
	}
	if e := m.markRecalled(ctx, s, []string{x.ID, x.ID}); e != nil {
		t.Fatal(e)
	}
	if current, e := m.Get(ctx, s, x.ID); e != nil || current.Recalls != 1 || current.LastAccess.IsZero() {
		t.Fatal(current, e)
	}
	y := Item{Type: Emotional, Content: "很开心", Confidence: .8, Inferred: true}
	if _, e := m.Save(ctx, s, y); !errors.Is(e, ErrSensitive) {
		t.Fatal(e)
	}
	privileged := s
	privileged.Sensitive = true
	y = saveFixture(t, m, privileged, y)
	if _, e := m.Get(ctx, s, y.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if n, e := m.Count(ctx, s); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if _, e := m.Save(ctx, privileged, Item{Type: Semantic, Content: "密码是测试数据"}); !errors.Is(e, ErrSensitive) {
		t.Fatal(e)
	}
	m.cfg.EmotionalMemory = false
	if _, e := m.Get(ctx, privileged, y.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e := m.Save(ctx, privileged, y); !errors.Is(e, ErrSensitive) {
		t.Fatal(e)
	}
	if e := m.Doctor(ctx); e != nil {
		t.Fatal(e)
	}
}

func TestStorageConflictUndoAndErase(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	x := saveFixture(t, m, s, Item{Type: Semantic, Content: "不喜欢粉色", Subject: "色彩", Sources: []string{"turn1"}, Confirmed: true, Vector: []float32{0, 1}})
	weak := saveFixture(t, m, s, Item{Type: Semantic, Content: "喜欢橙色", Subject: x.Subject, Inferred: true, Confidence: .9})
	if weak.ID != x.ID || weak.Content != x.Content {
		t.Fatal(weak)
	}
	y := saveFixture(t, m, s, Item{Type: Semantic, Content: "现在喜欢粉色", Subject: x.Subject, Sources: []string{"turn2"}, Confirmed: true})
	if y.ID == x.ID || y.Supersedes != x.ID {
		t.Fatal(y)
	}
	previous, err := m.Get(ctx, s, x.ID)
	if err != nil || previous.Status != "superseded" || previous.ValidUntil.IsZero() {
		t.Fatal(previous, err)
	}
	if xs, e := m.List(ctx, s, Query{Subject: x.Subject}); e != nil || len(xs) != 1 || xs[0].ID != y.ID {
		t.Fatal(xs, e)
	}
	updated := y
	updated.Content = "最喜欢粉色"
	updated.Sources = []string{"turn3"}
	updated.Change = "correction"
	updated = saveFixture(t, m, s, updated)
	if _, e := m.Save(ctx, s, y); !errors.Is(e, ErrVersion) {
		t.Fatal(e)
	}
	undo, err := m.Undo(ctx, s, y.ID)
	if err != nil || undo.Content != y.Content || undo.Version <= updated.Version {
		t.Fatal(undo, err)
	}
	versions, err := m.Versions(ctx, s, y.ID)
	if err != nil || len(versions) != 3 {
		t.Fatal(versions, err)
	}
	derived := saveFixture(t, m, s, Item{Type: Recent, Content: "新颜色偏好", Sources: []string{"memory:" + x.ID}})
	leaf := saveFixture(t, m, s, Item{Type: Semantic, Content: "颜色记录", Sources: []string{"memory:" + derived.ID}})
	linked := saveFixture(t, m, s, Item{Type: Core, Content: "独立记录", Related: []string{y.ID}})
	if _, err = m.Pin(ctx, s, linked.ID, true); err != nil {
		t.Fatal(err)
	}
	if xs, e := m.List(ctx, s, Query{Related: y.ID}); e != nil || len(xs) != 1 {
		t.Fatal(xs, e)
	}
	key, _ := s.key()
	if _, err = m.db.Exec("INSERT INTO memory_jobs(source,scope,payload,created) VALUES(?,?,?,?)", digest(key+"turn2"), key, []byte("pending"), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = m.db.Exec("INSERT INTO memory_turns(scope,source,payload,at) VALUES(?,?,?,?)", key, digest(key+"turn1"), []byte("raw"), 1); err != nil {
		t.Fatal(err)
	}
	if err = m.Forget(ctx, s, y.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{x.ID, y.ID, derived.ID, leaf.ID} {
		if _, e := m.Get(ctx, s, id); !errors.Is(e, ErrNotFound) {
			t.Fatal(id, e)
		}
		if _, e := m.Versions(ctx, s, id); !errors.Is(e, ErrNotFound) {
			t.Fatal(id, e)
		}
	}
	versions, err = m.Versions(ctx, s, linked.ID)
	if err != nil || len(versions) != 2 || !versions[0].Pinned {
		t.Fatal(versions, err)
	}
	for _, v := range versions {
		if len(v.Related) != 0 {
			t.Fatal(v)
		}
	}
	for _, source := range []string{"turn1", "turn2", "turn3", "memory:" + x.ID} {
		if yes, e := m.blocked(ctx, s, source); e != nil || !yes {
			t.Fatal(source, e)
		}
		if _, e := m.Save(ctx, s, Item{Type: Recent, Content: "再次提取", Sources: []string{source}}); !errors.Is(e, ErrDeleted) {
			t.Fatal(source, e)
		}
	}
	for _, table := range []string{"memory_relations", "memory_bands", "memory_sources", "memory_jobs", "memory_turns"} {
		var n int
		if e := m.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil || n != 0 {
			t.Fatal(table, n, e)
		}
	}
	if xs, e := m.candidates(ctx, s, Query{Text: "粉色", Status: "all"}); e != nil || len(xs) != 0 {
		t.Fatal(xs, e)
	}
	if err = m.Doctor(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestStorageTransactionalConcurrency(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	x := Item{Type: Semantic, Content: "兔子", Sources: []string{"one"}}
	if _, e := m.SaveBatch(ctx, s, []Item{x, {Type: "bad", Content: "bad"}}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if n, e := m.Count(ctx, s); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := m.Save(canceled, s, x); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			y := x
			y.Sources = []string{fmt.Sprint(i)}
			for range 2 {
				if _, e := m.Save(ctx, s, y); e != nil {
					t.Error(e)
					return
				}
				if _, e := m.List(ctx, s, Query{Text: "兔子"}); e != nil {
					t.Error(e)
					return
				}
			}
		}()
	}
	wg.Wait()
	xs, err := m.List(ctx, s, Query{})
	if err != nil || len(xs) != 1 || len(xs[0].Sources) != 12 || xs[0].Reinforcements != 11 {
		t.Fatal(xs, err)
	}
	if err = m.Doctor(ctx); err != nil {
		t.Fatal(err)
	}
}

// Exit a subprocess without closing the connection or committing the second
// transaction. Reopening the file must replay only durable WAL frames.
func TestStorageWALRecovery(t *testing.T) {
	s := Scope{Workspace: "w", Agent: "a", User: "u"}
	cfg := Defaults("balanced")
	if path := os.Getenv("PICOCLAW_TEST_CRASH_DB"); path != "" {
		m, err := OpenAdmin(path, cfg)
		if err != nil {
			t.Fatal(err)
		}
		saveFixture(t, m, s, Item{Type: Semantic, Content: "survivor"})
		tx, err := m.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.saveTx(t.Context(), tx, s, Item{Type: Semantic, Content: "discard"}); err != nil {
			t.Fatal(err)
		}
		os.Exit(27)
	}
	path := filepath.Join(t.TempDir(), "recover.sqlite")
	cmd := exec.Command(os.Args[0], "-test.run=^TestStorageWALRecovery$")
	cmd.Env = append(os.Environ(), "PICOCLAW_TEST_CRASH_DB="+path)
	out, err := cmd.CombinedOutput()
	if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 27 {
		t.Fatalf("child: %v, %s", err, out)
	}
	m, err := OpenAdmin(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	xs, err := m.List(t.Context(), s, Query{})
	if err != nil || len(xs) != 1 || xs[0].Content != "survivor" {
		t.Fatal(xs, err)
	}
	if err = m.Doctor(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = m.Forget(t.Context(), s, xs[0].ID); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, path + "-wal"} {
		b, e := os.ReadFile(name)
		if e != nil && !os.IsNotExist(e) {
			t.Fatal(e)
		}
		if bytes.Contains(b, []byte("survivor")) {
			t.Fatalf("erased text remains in %s", name)
		}
	}
}
