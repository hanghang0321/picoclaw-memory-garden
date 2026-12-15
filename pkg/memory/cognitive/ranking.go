package cognitive

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

func unit(x float64) float64 {
	if math.IsNaN(x) {
		return 0
	}
	return max(0, min(1, x))
}

// Retention is a recall signal, never a deletion rule. Time starts at the
// event (or creation for timeless facts) and resets on successful recall.
func Retention(x Item, now time.Time) float64 {
	if x.Pinned || x.Type == Core {
		return 1
	}
	at := x.EventTime
	if at.IsZero() {
		at = x.CreatedAt
	}
	if x.LastAccess.After(at) {
		at = x.LastAccess
	}
	if at.IsZero() || !now.After(at) {
		return 1
	}

	days := 30.0
	switch x.Type {
	case Recent:
		days = 7
	case Emotional:
		days = 14
	case Episodic:
		days = 45
	case Procedural, Semantic:
		days = 120
	case Relational:
		days = 180
	}
	stability := 1 + 2*unit(x.Importance) + unit(x.Intensity)*unit(x.Confidence)
	stability += math.Log1p(float64(max(x.Recalls, 0))) + math.Log1p(float64(max(x.Reinforcements, 0)))
	if x.Confirmed {
		stability += 1
	}
	return math.Exp(-now.Sub(at).Hours() / (24 * days * stability))
}

// Negative cosine similarity isn't evidence of a match. Zero-norm and
// dimension-mismatched pairs are unavailable, not meaningful zero scores.
func cosine(a, b []float32) (float64, bool) {
	if len(a) == 0 || len(a) != len(b) {
		return 0, false
	}
	var dot, aa, bb float64
	for i, x := range a {
		u, v := float64(x), float64(b[i])
		aa += u * u
		bb += v * v
		dot += u * v
	}
	if aa == 0 || bb == 0 || math.IsInf(aa+bb, 0) || math.IsNaN(aa+bb) {
		return 0, false
	}
	return unit(dot / math.Sqrt(aa*bb)), true
}

var defaultWeights = [...]float64{.35, .15, .15, .10, .10, .10, .05}

// Negative values indicate unavailable signals. Renormalize over the remaining
// weights so an offline keyword search can still meet the same threshold.
func relevance(weights []float64, signals [7]float64) float64 {
	if len(weights) != len(signals) {
		weights = defaultWeights[:]
	}
	total, norm := 0.0, 0.0
	for i, v := range signals {
		if v >= 0 && weights[i] > 0 {
			total += unit(v) * weights[i]
			norm += weights[i]
		}
	}
	if norm == 0 {
		return 0
	}
	return unit(total / norm)
}

// A shared intent ("likes", "habits") alone is weak evidence. For a
// specific question require at least one additional term or a semantic hit.
// Broad questions such as "我喜欢什么" deliberately keep the original hits.
var intentWords = strings.NewReplacer("喜欢", " ", "爱好", " ", "偏好", " ", "习惯", " ", "讨厌", " ")
var questionWords = strings.NewReplacer("什么", " ", "哪些", " ", "哪个", " ", "怎么", " ", "哪", " ", "的", " ", "我", " ", "你", " ")

// A time or pronoun by itself can answer an open-ended timeline question.
// For a more specific question, require some evidence about its subject too.
var framing = strings.NewReplacer(
	"上周", " ", "上次", " ", "上回", " ", "昨天", " ", "今天", " ", "前天", " ", "最近", " ",
	"之前", " ", "以前", " ", "我们", " ", "我的", " ", "你的", " ", "记得", " ", "还记", " ",
	"发生了", " ", "在做", " ", "聊了", " ", "聊过", " ", "做过", " ", "说过", " ", "做了", " ",
)

func focusTerms(text string) []string {
	rest := framing.Replace(intentWords.Replace(text))
	if rest == text {
		return nil
	}
	var terms []string
	for _, term := range Tokens(questionWords.Replace(rest)) {
		if utf8.RuneCountInString(term) >= 2 {
			terms = append(terms, term)
		}
	}
	return terms
}

func matchesFocus(x *Item, terms []string) bool {
	value := strings.ToLower(indexText(*x))
	return slices.ContainsFunc(terms, func(term string) bool { return strings.Contains(value, term) })
}

func scoreItem(cfg Config, q Query, x Item, peak float64, now time.Time) float64 {
	semantic, ok := cosine(q.Vector, x.Vector)
	if !ok {
		semantic = -1
	}
	keyword := -1.0
	if q.Text != "" && peak > 0 {
		keyword = x.Score / peak
	}
	// Importance, recency and confirmation must not by themselves turn an
	// unrelated record into an answer to a text or vector search.
	if (q.Text != "" || len(q.Vector) > 0) && keyword <= 0 && semantic < max(.2, q.MinScore) {
		return 0
	}

	recency, emotion, relation := -1.0, -1.0, -1.0
	if cfg.DynamicForgetting {
		recency = Retention(x, now)
	}
	if cfg.EmotionalMemory && q.Text != "" && x.Emotion != "" && strings.Contains(q.Text, x.Emotion) {
		emotion = unit(x.Intensity)
		if x.Inferred {
			emotion *= unit(x.Confidence)
		}
	}
	if q.Related != "" || q.Entity != "" {
		relation = 1
	} else if cfg.RelationalMemory && q.Text != "" {
		for _, entity := range x.Entities {
			if entity != "" && strings.Contains(q.Text, entity) {
				relation = 1
				break
			}
		}
	}
	return relevance(cfg.Retrieval.Weights, [7]float64{semantic, keyword, x.Importance, recency, emotion, x.Confidence, relation})
}

type rankedItem struct {
	item    *Item
	terms   []string
	cost    int
	overlap float64
}

func (r *rankedItem) tokens() []string {
	if r.terms == nil {
		words := Tokens(r.item.Content)
		slices.Sort(words)
		r.terms = slices.Compact(words)
	}
	return r.terms
}

// Lexical overlap is Jaccard similarity. When both items have embeddings,
// penalize semantic redundancy too, without merging distinct similar facts.
func overlap(a, b *rankedItem) float64 {
	x, y := a.tokens(), b.tokens()
	shared := 0
	for i, j := 0, 0; i < len(x) && j < len(y); {
		switch {
		case x[i] == y[j]:
			shared++
			i++
			j++
		case x[i] < y[j]:
			i++
		default:
			j++
		}
	}
	lexical := float64(shared) / float64(max(1, len(x)+len(y)-shared))
	if semantic, ok := cosine(a.item.Vector, b.item.Vector); ok {
		return max(lexical, (lexical+semantic)/2)
	}
	return lexical
}

// MMR keeps only the largest redundancy penalty per candidate, avoiding an
// O(n²) similarity matrix. Scores exposed to callers remain the raw relevance.
func rank(ctx context.Context, cfg Config, q Query, items []Item) ([]Item, error) {
	peak := 0.0
	focus := focusTerms(q.Text)
	for i := range items {
		if len(focus) > 0 && items[i].Score > 0 && !matchesFocus(&items[i], focus) {
			items[i].Score = 0
		}
		peak = max(peak, items[i].Score)
	}
	now := time.Now()
	pool := make([]rankedItem, 0, len(items))
	for i := range items {
		x := &items[i]
		x.Score = scoreItem(cfg, q, *x, peak, now)
		if x.Score <= 0 || x.Score < q.MinScore {
			continue
		}
		cost := Estimate(x.Content)
		if cost <= q.Budget {
			pool = append(pool, rankedItem{item: x, cost: cost})
		}
	}

	out := make([]Item, 0, min(len(pool), q.Limit))
	for len(pool) > 0 && len(out) < q.Limit && q.Budget > 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		best := -1
		highest := math.Inf(-1)
		for i, r := range pool {
			if r.cost > q.Budget {
				continue
			}
			adjusted := .75*r.item.Score - .25*r.overlap
			if adjusted > highest || (adjusted == highest && r.item.Confirmed && !pool[best].item.Confirmed) {
				highest, best = adjusted, i
			}
		}
		if best < 0 {
			break
		}
		chosen := pool[best]
		pool = slices.Delete(pool, best, best+1)
		if q.Offset > 0 {
			q.Offset--
		} else {
			x := *chosen.item
			x.Vector = nil
			out = append(out, x)
			q.Budget -= chosen.cost
		}
		if !cfg.Retrieval.MMR || len(out) == q.Limit {
			continue
		}
		keep := pool[:0]
		for i := range pool {
			r := &pool[i]
			if strings.EqualFold(r.item.Content, chosen.item.Content) {
				continue
			}
			r.overlap = max(r.overlap, overlap(&chosen, r))
			if r.overlap < .95 {
				keep = append(keep, *r)
			}
		}
		pool = keep
	}
	return out, nil
}
