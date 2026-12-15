package cognitive

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCognitiveRetrievalIsolationAndFilters(t *testing.T) {
	m, s := recallFixture(t, Defaults("balanced"))
	ctx := t.Context()
	then := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	subject, err := m.Save(ctx, s, Item{Type: Semantic, Content: "同学小陶", Confidence: .9})
	if err != nil {
		t.Fatal(err)
	}
	item := Item{Type: Episodic, Subject: "meeting", Content: "小陶和我去看了摄影展", EventTime: then,
		Participants: []string{"小陶"}, Location: "博物馆", Related: []string{subject.ID}, Vector: []float32{1, 0}, Importance: .8, Confidence: 1}
	saved, err := m.Save(ctx, s, item)
	if err != nil {
		t.Fatal(err)
	}
	query := Query{Text: "摄影展", Type: Episodic, Entity: "小陶", Location: "博物馆", Related: subject.ID, Subject: "meeting",
		Session: s.Session, From: then.Add(-time.Hour), To: then.Add(time.Hour)}
	other := s
	other.Session = "another-day"
	results, err := m.Search(ctx, other, query)
	if err != nil || len(results) != 1 || results[0].ID != saved.ID || results[0].Vector != nil {
		t.Fatalf("filtered cross-session search: %v %v", results, err)
	}
	for _, q := range []Query{{Session: other.Session}, {To: then.Add(-time.Hour)}, {From: time.Now()}, {Entity: "小张"}, {Related: "unknown"}, {Location: "公园"}} {
		q.Text = "摄影展"
		if got, err := m.Search(ctx, s, q); err != nil || len(got) != 0 {
			t.Fatalf("ignored filter %+v: %v %v", q, got, err)
		}
	}
	for i := range 4 {
		private := s
		*([]*string{&private.Workspace, &private.User, &private.Agent, &private.Group}[i]) = "elsewhere"
		if got, err := m.Search(ctx, private, Query{Text: "摄影展", Vector: []float32{1, 0}}); err != nil || len(got) > 0 {
			t.Fatalf("crossed scope axis %d: %v %v", i, got, err)
		}
	}
	authorized := s
	authorized.Sensitive = true
	if _, err = m.Save(ctx, authorized, Item{Type: Semantic, Content: "隐私样例文本", Sensitivity: "sensitive", Vector: []float32{0, 1}, Importance: .7, Confidence: 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Search(ctx, s, Query{Text: "隐私", Vector: []float32{0, 1}}); err != nil || len(got) > 0 {
		t.Fatalf("returned private item: %v %v", got, err)
	}
	if got, err := m.Search(ctx, authorized, Query{Text: "隐私"}); err != nil || len(got) != 1 {
		t.Fatalf("missing private item: %v %v", got, err)
	}
}

func TestCognitiveSemanticRetrievalAndBenchmark(t *testing.T) {
	m, s := recallFixture(t, Defaults("balanced"))
	ctx := t.Context()
	x, err := m.Save(ctx, s, Item{Type: Semantic, Content: "我在练小提琴", Confidence: .9, Vector: []float32{0, 1}})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	m.SetEmbedder(localTestEmbedder(func(ctx context.Context, text string) ([]float32, error) {
		calls.Add(1)
		return []float32{0, 1}, nil
	}))
	got, err := m.Search(ctx, s, Query{Text: "演奏乐器"})
	if err != nil || len(got) != 1 || got[0].ID != x.ID {
		t.Fatalf("vector-only hit: %v %v", got, err)
	}
	if got, err := m.Search(ctx, s, Query{Vector: []float32{1, 0}}); err != nil || len(got) > 0 {
		t.Fatalf("unrelated vector: %v %v", got, err)
	}
	stats, err := m.Benchmark(ctx, s, "小提琴", 4)
	if err != nil || stats["count"] != 4 || stats["mean_hits"] != 1.0 || stats["p95_ms"].(float64) < stats["p50_ms"].(float64) {
		t.Fatalf("benchmark: %+v %v", stats, err)
	}
	saved, err := m.Get(ctx, s, x.ID)
	if err != nil || saved.Recalls != 1 || len(saved.Vector) != 2 {
		t.Fatalf("read-only benchmark changed the record: %+v %v", saved, err)
	}
	temporary := s
	temporary.Temporary = true
	if _, err = m.Search(ctx, temporary, Query{Text: "演奏乐器"}); !errors.Is(err, ErrScope) {
		t.Fatalf("temporary search: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = m.Search(cancelled, s, Query{Text: "演奏乐器"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled search: %v", err)
	}
	for _, q := range []Query{{Limit: 101}, {Offset: -1}, {MinScore: math.NaN()}, {Budget: -1}, {Vector: []float32{0, 0}}, {Text: strings.Repeat("x", 16385)}} {
		if _, err = m.Search(ctx, s, q); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid query: %v", err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("unexpected embeddings: %d", calls.Load())
	}
}

func TestCognitiveRelevanceAndRetention(t *testing.T) {
	if got := relevance(nil, [7]float64{1, 0, 1, 0, 1, 0, 1}); math.Abs(got-.65) > 1e-9 {
		t.Fatalf("default weights: %f", got)
	}
	if got := relevance(nil, [7]float64{-1, 1, 0, -1, -1, -1, -1}); math.Abs(got-.5) > 1e-9 {
		t.Fatalf("offline weights: %f", got)
	}
	if got := relevance([]float64{0, 0, 0, 0, 0, 1, 0}, [7]float64{0, 1, 1, 1, 1, .4, 1}); got != .4 {
		t.Fatalf("custom weights: %f", got)
	}
	now := time.Now()
	old := Item{Type: Recent, EventTime: now.Add(-14 * 24 * time.Hour)}
	if got := Retention(old, now); math.Abs(got-math.Exp(-2)) > 1e-8 {
		t.Fatalf("unexpected retention %.6f", got)
	}
	trusted := old
	trusted.Confirmed = true
	trusted.Recalls = 5
	trusted.Reinforcements = 2
	if Retention(old, now) >= Retention(trusted, now) {
		t.Fatal("reinforcement should increase stability")
	}
	old.Type = Core
	trusted.Pinned = true
	if Retention(old, now) != 1 || Retention(trusted, now) != 1 {
		t.Fatal("core or pinned item decayed")
	}
}

func TestCognitiveMMRAndBudget(t *testing.T) {
	cfg := Defaults("full")
	cfg.Retrieval.Weights = []float64{0, 1, 0, 0, 0, 0, 0}
	candidates := []Item{
		{Content: "项目甲的电路板调试", Score: 1},
		{Content: "项目甲的电路板调试！", Score: .99},
		{Content: "项目甲的电路板装配", Score: .96},
		{Content: "项目乙的吉他练习", Score: .9},
	}
	q := Query{Text: "项目", Limit: 2, Budget: 40, MinScore: .6}
	get := func() []Item {
		got, err := rank(t.Context(), cfg, q, append([]Item(nil), candidates...))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := get(); len(got) != 2 || got[1].Content != candidates[3].Content {
		t.Fatalf("MMR failed: %v", got)
	}
	q.Budget = Estimate(candidates[0].Content)
	if got := get(); len(got) != 1 || got[0].Content != candidates[0].Content {
		t.Fatalf("budget overflow: %v", got)
	}
	q.Budget = 1
	if got := get(); len(got) > 0 {
		t.Fatalf("oversized hit: %v", got)
	}
	q.Budget, q.MinScore = 40, .995
	if got := get(); len(got) != 1 {
		t.Fatalf("minimum score ignored: %v", got)
	}
	cfg.Retrieval.MMR = false
	q.MinScore = .6
	if got := get(); len(got) != 2 || got[1].Content != candidates[1].Content {
		t.Fatalf("MMR off: %v", got)
	}
}
