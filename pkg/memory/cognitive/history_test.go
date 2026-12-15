package cognitive

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

type historyEraseProbe struct {
	key, hash string
	at        time.Time
	calls     int
	fail      bool
}

func (e *historyEraseProbe) EraseTurn(_ context.Context, key, hash string, at time.Time) error {
	e.key, e.hash, e.at = key, hash, at
	e.calls++
	if e.fail {
		return errors.New("temporarily unavailable")
	}
	return nil
}

func TestHistoryRecoveryAndDeletion(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	e := &historyEraseProbe{fail: true}
	m.SetTurnEraser(e)
	start := time.Now().UTC()
	first := Turn{Scope: s, User: "喜欢吃面", Reply: "好呀", Source: "u1", At: start}
	second := Turn{Scope: s, User: first.User, Reply: "<think>不该存的推理</think>答复", Source: "u2", At: start.Add(25 * time.Microsecond)}
	x := saveFixture(t, m, s, Item{Type: Semantic, Content: "面条", Sources: []string{first.Source}})
	other := s
	other.Session = "second"
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, turn := range []Turn{first, second, second,
		{Scope: other, User: "你好", Source: "u3", At: start.Add(time.Second)},
		{Scope: s, User: "密码是测试", Source: "u4", At: start.Add(time.Minute)},
		{Scope: s, User: "别记录这次", Source: "u5", At: start.Add(time.Hour)}} {
		if err = m.recordTurn(ctx, tx, turn); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	xs, err := m.History(ctx, s, 10, 0)
	if err != nil || len(xs) != 2 || xs[0].Reply != "" || !xs[0].At.Equal(second.At) || xs[1].Reply != first.Reply {
		t.Fatal(xs, err)
	}
	all := s
	all.Session = ""
	xs, err = m.History(ctx, all, 1, 1)
	if err != nil || len(xs) != 1 || xs[0].Source != second.Source || xs[0].Scope.Session != s.Session {
		t.Fatal(xs, err)
	}
	all.User = "user2"
	if xs, err = m.History(ctx, all, 10, 0); err != nil || len(xs) != 0 {
		t.Fatal(xs, err)
	}
	if err = m.Forget(ctx, s, x.ID); err == nil {
		t.Fatal("hidden erasure adapter failure")
	}
	if xs, err = m.History(ctx, s, 10, 0); err != nil || len(xs) != 1 || xs[0].Source != second.Source {
		t.Fatal(xs, err)
	}
	if e.calls != 1 || e.key != s.Session || e.hash != digest(first.User) || !e.at.Equal(first.At) {
		t.Fatal(e)
	}
	e.fail = false
	if err = m.RetryErasures(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err = m.RetryErasures(ctx, s); err != nil || e.calls != 2 {
		t.Fatal(e, err)
	}
}

func TestHistoryBounded(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range historySize + 3 {
		x := Turn{Scope: s, User: "hello", At: time.Unix(1700000000, int64(i)), Source: fmt.Sprint(i)}
		if err = m.recordTurn(ctx, tx, x); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if xs, e := m.History(ctx, s, historySize, 0); e != nil || len(xs) != historySize || xs[len(xs)-1].Source != "3" {
		t.Fatal(len(xs), e)
	}
}
