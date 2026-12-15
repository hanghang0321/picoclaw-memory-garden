package cognitive

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

type retrievalQuestion struct {
	Text   string
	Vector []float32
	Want   []string
}

func TestCognitiveRetrievalQuality(t *testing.T) {
	var corpus struct {
		Records          []Item
		Queries, Holdout []retrievalQuestion
		Changes          []struct{ Subject, Content, Text string }
		Forget           []string
	}
	raw, err := os.ReadFile("testdata/retrieval_zh.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	m, s := recallFixture(t, Defaults("balanced"))
	ctx := t.Context()
	records := make(map[string]Item)
	for _, x := range corpus.Records {
		x.Importance = .65
		x.Confidence = .95
		x.Confirmed = true
		if _, ok := records[x.Subject]; ok {
			t.Fatal("duplicate corpus subject", x.Subject)
		}
		saved, err := m.Save(ctx, s, x)
		if err != nil {
			t.Fatalf("saving %s: %v", x.Subject, err)
		}
		records[x.Subject] = saved
	}
	s.Session = "next-day"
	t.Run("development", func(t *testing.T) { evaluateQueries(t, m, s, records, corpus.Queries) })
	t.Run("holdout", func(t *testing.T) { evaluateQueries(t, m, s, records, corpus.Holdout) })

	changed, removed := 0, 0
	for _, tc := range corpus.Changes {
		old := records[tc.Subject]
		newer, err := m.Save(ctx, s, Item{Type: old.Type, Subject: tc.Subject, Content: tc.Content, Confirmed: true, Change: "correction", Importance: .8, Confidence: 1})
		if err != nil {
			t.Fatal(err)
		}
		records[tc.Subject] = newer
		hits, err := m.Search(ctx, s, Query{Text: tc.Text})
		if err != nil {
			t.Fatal(err)
		}
		if len(hits) == 0 || hits[0].Content != tc.Content || slices.ContainsFunc(hits, func(x Item) bool { return x.ID == old.ID }) {
			t.Errorf("failed correction %s", tc.Subject)
		} else {
			changed++
		}
	}
	for _, key := range corpus.Forget {
		item := records[key]
		if err = m.Forget(ctx, s, item.ID); err != nil {
			t.Fatal(err)
		}
		_, err = m.Get(ctx, s, item.ID)
		hits, searchErr := m.Search(ctx, s, Query{Text: item.Content, Vector: item.Vector})
		if !errors.Is(err, ErrNotFound) || searchErr != nil || slices.ContainsFunc(hits, func(x Item) bool { return x.Subject == key }) {
			t.Errorf("failed erasure %s: get=%v search=%v", key, err, searchErr)
		} else {
			removed++
		}
	}
	t.Logf("updates=%d/%d deletions=%d/%d", changed, len(corpus.Changes), removed, len(corpus.Forget))
}

func evaluateQueries(t *testing.T, m *Manager, s Scope, records map[string]Item, queries []retrievalQuestion) {
	const k = 3
	var recall, precision, mrr float64
	var right, wrong, positives, answered, tokens int
	durations := make([]float64, 0, len(queries))
	for _, tc := range queries {
		for _, want := range tc.Want {
			if _, ok := records[want]; !ok {
				t.Fatalf("missing label %q", want)
			}
		}
		start := time.Now()
		got, err := m.search(t.Context(), s, Query{Text: tc.Text, Vector: tc.Vector, Limit: k}, true)
		durations = append(durations, float64(time.Since(start))/float64(time.Millisecond))
		if err != nil || len(got) > k {
			t.Fatalf("%s: %d hits, %v", tc.Text, len(got), err)
		}
		hits := 0
		matched := false
		for rank, x := range got {
			tokens += Estimate(x.Content)
			if slices.Contains(tc.Want, x.Subject) {
				if hits == 0 {
					mrr += 1 / float64(rank+1)
				}
				hits++
				matched = matched || rank == 0
			}
		}
		if len(tc.Want) > 0 {
			positives++
			recall += float64(hits) / float64(len(tc.Want))
			precision += float64(hits) / k
		}
		if len(got) > 0 {
			answered++
			if !matched {
				wrong++
			}
		}
		if matched || (len(tc.Want) == 0 && len(got) == 0) {
			right++
		} else {
			first := "(none)"
			if len(got) > 0 {
				first = got[0].Subject
			}
			t.Logf("top-1 miss %q: got %s, want %v", tc.Text, first, tc.Want)
		}
	}
	if positives == 0 || answered == 0 {
		t.Fatal("empty quality run")
	}
	recall /= float64(positives)
	precision /= float64(positives)
	mrr /= float64(positives)
	slices.Sort(durations)
	n := len(durations)
	t.Logf("records=%d queries=%d positive=%d Recall@%d=%.4f Precision@%d=%.4f MRR=%.4f top1_correct=%d/%d wrong_answered=%d/%d P95=%.3fms tokens_total=%d",
		len(records), n, positives, k, recall, k, precision, mrr, right, n, wrong, answered, durations[(95*n-1)/100], tokens)
	if recall < .75 || mrr < .70 {
		t.Error("retrieval quality regression")
	}
}
