package cognitive

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"
)

// Search runs bounded, scoped retrieval. A caller-provided vector needs no
// service. Embedding failures are optional, caller cancellation is not.
func (m *Manager) Search(ctx context.Context, s Scope, q Query) ([]Item, error) {
	return m.search(ctx, s, q, false)
}

func (m *Manager) search(ctx context.Context, s Scope, q Query, localReadOnly bool) ([]Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := s.key(); err != nil || m.cfg.Temporary {
		return nil, ErrScope
	}
	if q.Limit < 0 || q.Limit > 100 || q.Offset < 0 || q.Offset > 256 || q.Budget < 0 ||
		q.MinScore < 0 || q.MinScore > 1 || math.IsNaN(q.MinScore) || len(q.Text) > 16384 ||
		(!q.To.IsZero() && q.From.After(q.To)) || (len(q.Vector) > 0 && !usableVector(q.Vector)) {
		return nil, ErrInvalid
	}
	q.Text = strings.TrimSpace(q.Text)
	if q.Limit == 0 {
		q.Limit = m.cfg.Retrieval.TopK
	}
	if q.MinScore == 0 {
		q.MinScore = m.cfg.Retrieval.MinScore
	}
	if q.Budget == 0 || q.Budget > m.cfg.MaxContextTokens {
		q.Budget = m.cfg.MaxContextTokens
	}

	if !localReadOnly && !s.Sensitive && q.Text != "" && len(q.Vector) == 0 && m.cfg.Retrieval.HybridSearch {
		// Keep enough of the caller's deadline for the offline search.
		timeout := time.Duration(m.cfg.Embedding.TimeoutMS) * time.Millisecond
		if deadline, ok := ctx.Deadline(); ok {
			timeout = min(timeout, time.Until(deadline)/2)
		}
		if timeout > 0 {
			embCtx, cancel := context.WithTimeout(ctx, timeout)
			q.Vector, _ = m.embed(embCtx, q.Text, true)
			cancel()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	rows, err := m.retrievalCandidates(ctx, s, q)
	if err != nil {
		return nil, err
	}
	results, err := rank(ctx, m.cfg, q, rows)
	if err != nil {
		return nil, err
	}
	if !localReadOnly && len(results) > 0 {
		ids := make([]string, len(results))
		for i := range results {
			ids[i] = results[i].ID
		}
		if err = m.markRecalled(ctx, s, ids); err != nil {
			return nil, err
		}
	}
	return results, ctx.Err()
}

// Benchmark measures local search and ranking only. It neither calls a model
// nor updates recall counters, and the result contains no text or identifiers.
func (m *Manager) Benchmark(ctx context.Context, s Scope, text string, n int) (map[string]any, error) {
	if n < 1 || n > 10000 {
		return nil, ErrInvalid
	}
	latencies := make([]float64, n)
	var elapsed float64
	var hits, tokens int
	for i := range n {
		start := time.Now()
		items, err := m.search(ctx, s, Query{Text: text}, true)
		if err != nil {
			return nil, err
		}
		latencies[i] = float64(time.Since(start)) / float64(time.Millisecond)
		elapsed += latencies[i]
		hits += len(items)
		for j := range items {
			tokens += Estimate(items[j].Content)
		}
	}
	slices.Sort(latencies)
	return map[string]any{
		"count": n, "min_ms": latencies[0], "max_ms": latencies[n-1], "mean_ms": elapsed / float64(n),
		"p50_ms": latencies[(n-1)/2], "p95_ms": latencies[(95*n-1)/100],
		"mean_hits": float64(hits) / float64(n), "mean_tokens": float64(tokens) / float64(n),
	}, nil
}
