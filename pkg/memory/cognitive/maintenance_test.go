package cognitive

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestMemoryJobRecoveryAndPoisonedQueue(t *testing.T) {
	cfg := Defaults("balanced")
	cfg.Enabled = true
	path := filepath.Join(t.TempDir(), "restart.db")
	admin, err := OpenAdmin(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	s := Scope{Workspace: "work", Agent: "agent", User: "user", Session: "one"}
	if _, err = admin.db.Exec("INSERT INTO memory_jobs VALUES('malformed','wrong',X'7B',0)"); err != nil {
		t.Fatal(err)
	}
	x := Turn{Scope: s, User: "我喜欢吃松饼", Reply: "<think>do not keep</think>", Source: "a", At: time.Now()}
	if err = admin.enqueue(x); err != nil {
		t.Fatal(err)
	}
	if err = admin.Close(); err != nil {
		t.Fatal(err)
	}
	m, err := Open(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Flush(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatal("corrupt job not reported", err)
	}
	if err = m.Observe(x); err != nil {
		t.Fatal(err)
	}
	if err = m.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	xs, err := m.List(ctx, s, Query{})
	if err != nil || len(xs) != 1 || xs[0].Content != x.User || xs[0].Version != 1 {
		t.Fatal(xs, err)
	}
	turns, err := m.History(ctx, s, 10, 0)
	if err != nil || len(turns) != 1 || turns[0].Reply != "" {
		t.Fatal(turns, err)
	}
	if err = m.Forget(ctx, s, xs[0].ID); err != nil {
		t.Fatal(err)
	}
	if err = m.Observe(x); err != nil {
		t.Fatal(err)
	}
	if err = m.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n, e := m.Count(ctx, s); e != nil || n != 0 {
		t.Fatal("forgotten source reappeared", n, e)
	}
	if turns, e := m.History(ctx, s, 10, 0); e != nil || len(turns) != 0 {
		t.Fatal("forgotten turn reappeared", turns, e)
	}
}

func TestExplicitToolTurnLinksToSource(t *testing.T) {
	cfg := Defaults("balanced")
	cfg.Enabled = true
	m, err := Open(filepath.Join(t.TempDir(), "manual.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := Scope{Agent: "a", Workspace: "w", User: "u", Session: "s"}
	e := &historyEraseProbe{}
	m.SetTurnEraser(e)
	x := saveFixture(t, m, s, Item{Type: Core, Content: "手动保存", Sources: []string{"explicit"}})
	if Sensitive("确认忘掉 "+x.ID) || !Sensitive("api key: "+x.ID) {
		t.Fatal("UUID and credential labels confused")
	}
	turn := Turn{Scope: s, User: "请记住手动保存", Source: "explicit", At: time.Now()}
	if err = m.Observe(turn); err != nil {
		t.Fatal(err)
	}
	if err = m.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n, e := m.Count(ctx, s); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if err = m.Forget(ctx, s, x.ID); err != nil || e.calls != 1 || e.hash != digest(turn.User) {
		t.Fatal(err, e)
	}
}

func TestMaintenanceReflectionAndSharedSourceErasure(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	var x Item
	for i := range 3 {
		x = saveFixture(t, m, s, Item{Type: Recent, Content: "我不喜欢模板化安慰", Feedback: "安慰方式", Confidence: .92, Sources: []string{fmt.Sprint(i)}})
	}
	y := saveFixture(t, m, s, Item{Type: Recent, Content: "正在调整电路板", Sources: []string{"other"}, Importance: .85, Confidence: .95})
	for _, action := range []string{"consolidate", "sleep", "reflect", "sleep"} {
		if _, err := m.Maintain(ctx, s, action); err != nil {
			t.Fatal(err)
		}
	}
	xs, err := m.List(ctx, s, Query{Type: Procedural, Status: "candidate"})
	if err != nil || len(xs) != 1 || xs[0].Version != 1 || !xs[0].Inferred || xs[0].Applicability == "" || len(xs[0].Sources) != 1 {
		t.Fatal(xs, err)
	}
	xReview := xs[0]
	xReview.Status = "rejected"
	saveFixture(t, m, s, xReview)
	if _, err = m.Maintain(ctx, s, "reflect"); err != nil {
		t.Fatal(err)
	}
	if xs, e := m.List(ctx, s, Query{Type: Procedural, Status: "candidate"}); e != nil || len(xs) > 0 {
		t.Fatal(xs, e)
	}
	if xs, e := m.List(ctx, s, Query{Type: Episodic}); e != nil || len(xs) != 3 {
		t.Fatal("day, week and promoted item expected", xs, e)
	}
	if err = m.Forget(ctx, s, x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Maintain(ctx, s, "sleep"); err != nil {
		t.Fatal(err)
	}
	if xs, e := m.List(ctx, s, Query{Text: "安慰", Status: "all"}); e != nil || len(xs) > 0 {
		t.Fatal(xs, e)
	}
	if blocked, e := m.blocked(ctx, s, "memory:"+y.ID); e != nil || blocked {
		t.Fatal("shared parent incorrectly tombstoned", blocked, e)
	}
	saveFixture(t, m, s, Item{Type: Episodic, Content: "另一项合法提炼", Sources: []string{"memory:" + y.ID}})
}

func TestMaintenanceAgingIsReversible(t *testing.T) {
	m, s := storageFixture(t)
	now := time.Now()
	old := now.AddDate(0, 0, -200)
	ctx := t.Context()
	cold := saveFixture(t, m, s, Item{Type: Episodic, Content: "旧记录", EventTime: old})
	pinned := saveFixture(t, m, s, Item{Type: Episodic, Content: "固定记录", Pinned: true, EventTime: old})
	core := saveFixture(t, m, s, Item{Type: Core, Content: "核心记录", EventTime: old})
	archived := saveFixture(t, m, s, Item{Type: Recent, Content: "过期的短期进度", EventTime: old})
	task := saveFixture(t, m, s, Item{Type: Prospective, Content: "计划", DueAt: old})
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := m.Maintain(canceled, s, "sleep"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if n, e := m.Count(ctx, s); e != nil || n != 5 {
		t.Fatal(n, e)
	}
	if err := m.BeforeSleep(ctx, s); err != nil {
		t.Fatal(err)
	}
	for id, status := range map[string]string{cold.ID: "cold", core.ID: "active", pinned.ID: "active", archived.ID: "archived", task.ID: "expired"} {
		if x, e := m.Get(ctx, s, id); e != nil || x.Status != status {
			t.Fatal(x, status, e)
		}
	}
	if x, e := m.Undo(ctx, s, cold.ID); e != nil || x.Status != "active" {
		t.Fatal(x, e)
	}
	if x, e := m.Plan(ctx, s, task.ID, "postpone", now.Add(time.Hour)); e != nil || x.Status != "active" {
		t.Fatal(x, e)
	}
}

func TestExtractionChangesAndEmotionConsent(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	stamp := time.Now()
	for i, user := range []string{"我不喜欢粉色", "我现在开始喜欢粉色了", "更正，我不喜欢粉色"} {
		x := m.rules(Turn{Scope: s, User: user, At: stamp.Add(time.Duration(i) * time.Minute), Source: fmt.Sprint(i)})
		if len(x) != 1 || x[0].Subject != "preference:粉色" {
			t.Fatal(x)
		}
		saveFixture(t, m, s, x[0])
	}
	xs, err := m.List(ctx, s, Query{Type: Semantic})
	if err != nil || len(xs) != 1 || xs[0].Change != "correction" {
		t.Fatal(xs, err)
	}
	for _, user := range []string{"请记住我今天有点难过", "我现在心情很差", "我是做设计的，今天我很焦虑"} {
		if m.permitted(Turn{Scope: s, User: user}) {
			t.Fatal("unauthorized sentiment entered queue")
		}
	}
	for _, user := range []string{"假装我喜欢粉色", "假如我喜欢粉色", "我的名字是小明吗？", "我喜欢蓝色，只是开个玩笑"} {
		if xs := m.rules(Turn{Scope: s, User: user}); len(xs) > 0 {
			t.Fatal(xs)
		}
	}
	s.Sensitive = true
	t1 := Turn{Scope: s, User: "请记住我今天有点难过", At: stamp, Source: "mood"}
	x := m.rules(t1)
	if len(x) != 1 || x[0].Type != Emotional || x[0].Pinned || x[0].ExpiresAt.IsZero() {
		t.Fatal(x)
	}
	m.cfg.EmotionalMemory = false
	if m.permitted(t1) {
		t.Fatal("disabled emotional memory accepted")
	}
}

func TestVolatileScopeLifecycle(t *testing.T) {
	m, s := storageFixture(t)
	now := time.Now()
	for i := range 34 {
		if err := m.Signal(s, Event{Kind: "touch", At: now, Value: fmt.Sprint(i), TTL: time.Second}); err != nil {
			t.Fatal(err)
		}
	}
	if xs := m.Events(s); len(xs) != 32 || xs[0].Value != "2" {
		t.Fatal(len(xs))
	}
	m.expireEvents(now.Add(time.Second))
	if len(m.Events(s)) != 0 {
		t.Fatal("expired events retained")
	}
	s.Sensitive = true
	w := Working{Task: "29ce8719-0973-42e0-8b61-7cf281c11111", Intent: "继续上一轮", Entities: map[string]string{"甲": "乙"}}
	if err := m.SetWorking(s, w, 200); err != nil {
		t.Fatal(err)
	}
	w.Entities["甲"] = "changed"
	if got := m.Working(s); got.Entities["甲"] != "乙" {
		t.Fatal(got)
	}
	other := s
	other.Sensitive = false
	if m.Working(other).Intent != "" {
		t.Fatal("volatile state crossed permission boundary")
	}
	m.EndTask(s)
	if m.Working(s).Intent != "" {
		t.Fatal("working state not cleared")
	}
	if err := m.SetWorking(s, Working{ToolResult: "<think>private</think>"}, 100); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	x := saveFixture(t, m, s, Item{Type: Core, Content: "清除这条"})
	s.Session = "another"
	other = s
	other.User = "someone else"
	for _, owner := range []Scope{s, other} {
		if err := m.SetWorking(owner, Working{Intent: x.Content}, 100); err != nil {
			t.Fatal(err)
		}
		if err := m.Signal(owner, Event{Kind: "interaction", Value: "touch"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Forget(t.Context(), s, x.ID); err != nil {
		t.Fatal(err)
	}
	if m.Working(s).Intent != "" || len(m.Events(s)) != 0 {
		t.Fatal("owner RAM retained")
	}
	if m.Working(other).Intent != x.Content || len(m.Events(other)) != 1 {
		t.Fatal("another owner's RAM cleared")
	}
}

func TestStorageSchemaMigrationAndCap(t *testing.T) {
	c := Defaults("lite")
	c.MaxMB = 4
	path := filepath.Join(t.TempDir(), "schema.sqlite")
	m, err := OpenAdmin(path, c)
	if err != nil {
		t.Fatal(err)
	}
	s := Scope{Workspace: "lab", Agent: "a", User: "b"}
	x := saveFixture(t, m, s, Item{Type: Semantic, Content: "升级前的数据"})
	saveFixture(t, m, s, Item{Type: Episodic, Content: "已提炼", Sources: []string{"memory:" + x.ID}})
	_, err = m.db.Exec("ALTER TABLE memory_sources DROP COLUMN derived; PRAGMA user_version=1")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	m, err = OpenAdmin(path, c)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if x2, e := m.Get(t.Context(), s, x.ID); e != nil || x2.Content != x.Content {
		t.Fatal(x2, e)
	}
	for stmt, want := range map[string]int{"PRAGMA user_version": 2, "PRAGMA max_page_count": 1024, "SELECT COUNT(*) FROM memory_sources WHERE derived=1": 1} {
		var got int
		if e := m.db.QueryRow(stmt).Scan(&got); e != nil || got != want {
			t.Fatal(stmt, got, want, e)
		}
	}
	if err = m.Doctor(t.Context()); err != nil {
		t.Fatal(err)
	}
}
