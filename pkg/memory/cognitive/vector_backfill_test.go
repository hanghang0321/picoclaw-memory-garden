package cognitive

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestVectorBackfillBoundedPrivateAndBudgeted(t *testing.T) {
	c := Defaults("balanced")
	c.Embedding.Enabled = true
	c.MaxDailyCalls = 5
	m, s := recallFixture(t, c)
	ctx := t.Context()
	var xs []Item
	for i := range 6 {
		xs = append(xs, saveFixture(t, m, s, Item{Type: Semantic, Content: fmt.Sprintf("普通资料%d", i)}))
	}
	private := s
	private.Sensitive = true
	saveFixture(t, m, private, Item{Type: Semantic, Content: "私密资料", Sensitivity: "sensitive"})
	saveFixture(t, m, s, Item{Type: Semantic, Content: "已有向量", Vector: []float32{0, 1}})
	other := s
	other.User = "other"
	saveFixture(t, m, other, Item{Type: Semantic, Content: "另一位用户"})
	calls := 0
	m.SetEmbedder(localTestEmbedder(func(ctx context.Context, text string) ([]float32, error) {
		if text != xs[calls].Content {
			t.Fatal("unexpected provider input", text)
		}
		calls++
		return []float32{1, 0}, nil
	}))
	if _, err := m.Maintain(ctx, private, "sleep"); err != nil || calls != 0 {
		t.Fatal(err, calls)
	}
	for _, want := range []int{4, 1, 0} {
		report, err := m.Maintain(ctx, s, "sleep")
		if err != nil || report["vectors"] != want {
			t.Fatal(report, err)
		}
	}
	if calls != 5 {
		t.Fatal(calls)
	}
	for i, x := range xs {
		got, err := m.Get(ctx, s, x.ID)
		if err != nil || got.Version != x.Version || !got.UpdatedAt.Equal(x.UpdatedAt) || (i < 5) != (len(got.Vector) > 0) {
			t.Fatal(got, err)
		}
	}
	var n int
	if err := m.db.QueryRow("SELECT count(*) FROM memory_bands").Scan(&n); err != nil || n != 24 {
		t.Fatal(n, err)
	}
}

func TestVectorBackfillCancellationAndConcurrentErasure(t *testing.T) {
	c := Defaults("balanced")
	c.Embedding.Enabled = true
	m, s := recallFixture(t, c)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	a := saveFixture(t, m, s, Item{Type: Semantic, Content: "删除中"})
	b := saveFixture(t, m, s, Item{Type: Semantic, Content: "尚未请求"})
	calls := 0
	m.SetEmbedder(localTestEmbedder(func(ctx context.Context, text string) ([]float32, error) {
		calls++
		for _, x := range []Item{a, b} {
			if err := m.Forget(ctx, s, x.ID); err != nil {
				t.Fatal(err)
			}
		}
		return []float32{1, 0}, nil
	}))
	if r, err := m.Maintain(ctx, s, "sleep"); err != nil || r["vectors"] != 0 || calls != 1 {
		t.Fatal(r, err, calls)
	}
	if n, err := m.Count(ctx, s); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	x := saveFixture(t, m, s, Item{Type: Semantic, Content: "编辑前"})
	m.SetEmbedder(localTestEmbedder(func(ctx context.Context, _ string) ([]float32, error) {
		x.Content = "编辑后"
		if _, err := m.Save(ctx, s, x); err != nil {
			t.Fatal(err)
		}
		return []float32{1, 0}, nil
	}))
	if r, err := m.Maintain(ctx, s, "sleep"); err != nil || r["vectors"] != 0 {
		t.Fatal(r, err)
	}
	m.SetEmbedder(localTestEmbedder(func(context.Context, string) ([]float32, error) { return nil, ErrEmbedding }))
	if r, err := m.Maintain(ctx, s, "sleep"); err != nil || r["vector_failed"] != 1 {
		t.Fatal(r, err)
	}
	stopping, stop := context.WithCancel(ctx)
	defer stop()
	m.SetEmbedder(localTestEmbedder(func(context.Context, string) ([]float32, error) { stop(); return []float32{1, 0}, nil }))
	if _, err := m.Maintain(stopping, s, "sleep"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got, err := m.Get(ctx, s, x.ID); err != nil || got.Content != "编辑后" || len(got.Vector) != 0 {
		t.Fatal(got, err)
	}
}

func TestVectorBackfillSkipsUntrustedAndExpired(t *testing.T) {
	c := Defaults("balanced")
	c.Embedding.Enabled = true
	m, s := recallFixture(t, c)
	p := s
	p.Sensitive = true
	saveFixture(t, m, p, Item{Type: Semantic, Content: "非公开", Sensitivity: "sensitive"})
	saveFixture(t, m, s, Item{Type: Semantic, Content: "过期", ExpiresAt: time.Now().Add(-time.Hour)})
	saveFixture(t, m, s, Item{Type: Semantic, Content: "待审核", Status: "candidate"})
	saveFixture(t, m, s, Item{Type: Semantic, Content: "我很难过"})
	saveFixture(t, m, s, Item{Type: Semantic, Content: "调用工具"})
	m.SetEmbedder(localTestEmbedder(func(context.Context, string) ([]float32, error) { t.Fatal("unauthorized call"); return nil, nil }))
	if _, err := m.Maintain(t.Context(), s, "sleep"); err != nil {
		t.Fatal(err)
	}
}
