package cognitive

import (
	"context"
	"math/bits"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// For qualified questions, a modifier alone can be strong lexical evidence
// for the wrong thing (e.g. "演出" when looking for "演出的门票"). Put the
// object in the bounded FTS window first, then check for an answer cue.
var (
	objectQuestion = regexp.MustCompile(`(?:的|把)([\p{Han}]{2,10}?)(?:(?:存放|放置|收纳|放|收|藏|存|寄|摆|搁|留)?(?:在|到)?哪(?:里|儿)?|(?:是|有|要|值)?多少(?:钱|元|个|人)?)[了呢吗呀啊？?！!。]*$`)
	locationCue    = regexp.MustCompile(`[在于里内旁侧底层楼上下]|放进|放回|收进|藏进`)
	amountCue      = regexp.MustCompile(`[\p{N}零一二两三四五六七八九十百千万亿半]`)
	// Keep a negative attribute bound to its object. A shared negation alone
	// does not make two different exclusions interchangeable.
	omitted     = regexp.MustCompile(`(?:不[加放含带掺]|无)([\p{Han}]{1,3})的([\p{Han}]{2,6})$`)
	omissionCue = regexp.MustCompile(`(?:不[加放含带掺]|无)([\p{Han}]{1,3})`)
)

type lexicalEvidence struct {
	object, head, excluded, topic string
	location                      bool
}

func parseEvidence(text string) lexicalEvidence {
	if !strings.ContainsAny(text, "的把") {
		return lexicalEvidence{}
	}
	if sub := objectQuestion.FindStringSubmatch(text); sub != nil {
		// In a noun compound keep the final bigram, so a shared adjective
		// such as "备用" on its own does not count as the object.
		runes := []rune(sub[1])
		return lexicalEvidence{object: sub[1], head: string(runes[len(runes)-2:]), location: strings.Contains(sub[0], "哪")}
	}
	if sub := omitted.FindStringSubmatch(strings.TrimRight(text, "？?！!。")); sub != nil {
		return lexicalEvidence{excluded: sub[1], topic: sub[2]}
	}
	return lexicalEvidence{}
}

func (e lexicalEvidence) supports(x Item) bool {
	if e == (lexicalEvidence{}) {
		return true
	}
	if e.location && x.Location != "" && strings.Contains(indexText(x), e.head) {
		return true
	}
	// Don't take a location, quantity or negative attribute from a separate
	// sentence in the same memory.
	for clause := range strings.FieldsFuncSeq(x.Content, func(r rune) bool {
		return strings.ContainsRune("。！？；!?;\n.", r)
	}) {
		if e.object != "" {
			if strings.Contains(clause, e.head) && ((e.location && locationCue.MatchString(clause)) ||
				(!e.location && amountCue.MatchString(clause))) {
				return true
			}
			continue
		}
		if !strings.ContainsAny(clause, e.topic) {
			continue
		}
		for _, match := range omissionCue.FindAllStringSubmatch(clause, -1) {
			if strings.HasPrefix(match[1], e.excluded) {
				return true
			}
		}
	}
	return false
}

const maxFallbackChars = 10

// Character-level fallback for short, Chinese-only phrases. Spaces request
// unigrams from the existing FTS index. Do not probe mixed identifiers, broad
// prompts, repetitive strings or long messages.
func fallbackChars(text string) []rune {
	if len(text) > 96 {
		return nil
	}
	core := questionWords.Replace(framing.Replace(intentWords.Replace(text)))
	var chars []rune
	for _, r := range core {
		if unicode.IsPunct(r) || unicode.IsSpace(r) {
			continue
		}
		if !unicode.Is(unicode.Han, r) || len(chars) >= maxFallbackChars {
			return nil
		}
		if !slices.Contains(chars, r) {
			chars = append(chars, r)
		}
	}
	if len(chars) < 4 {
		return nil
	}
	return chars
}

// Recognize a local cluster of distinct characters, not scattered overlap
// across a long story. An extra occurrence of one character earns no credit.
func localCoverage(content string, chars []rune) int {
	var window [2*maxFallbackChars + 2]uint16
	width := 2*len(chars) + 2
	best, cursor := 0, 0
	for _, r := range content {
		if !unicode.Is(unicode.Han, r) {
			clear(window[:width])
			continue
		}
		var mask uint16
		for i, c := range chars {
			if r == c {
				mask = 1 << i
				break
			}
		}
		window[cursor] = mask
		cursor = (cursor + 1) % width
		if mask != 0 {
			for _, v := range window[:width] {
				mask |= v
			}
			best = max(best, bits.OnesCount16(mask))
			if best == len(chars) {
				break
			}
		}
	}
	return best
}

// Both passes use the same storage filters. Never spend an extra model call or
// use approximate characters to replace an explicit object or vector search.
func (m *Manager) retrievalCandidates(ctx context.Context, s Scope, q Query) ([]Item, error) {
	if q.Text == "" || q.Text[0] < utf8.RuneSelf {
		return m.candidates(ctx, s, q)
	}
	evidence := parseEvidence(q.Text)
	lookup := q
	if evidence.object != "" {
		lookup.Text = evidence.object
	}
	rows, err := m.candidates(ctx, s, lookup)
	if err != nil {
		return nil, err
	}
	if evidence != (lexicalEvidence{}) {
		rows = slices.DeleteFunc(rows, func(x Item) bool { return !evidence.supports(x) })
	}
	if len(rows) > 0 || evidence.object != "" || len(q.Vector) > 0 {
		return rows, nil
	}
	chars := fallbackChars(q.Text)
	if len(chars) == 0 {
		return rows, nil
	}
	var buf strings.Builder
	for _, r := range chars {
		buf.WriteRune(r)
		buf.WriteByte(' ')
	}
	lookup.Text = buf.String()
	rows, err = m.candidates(ctx, s, lookup)
	if err != nil {
		return nil, err
	}
	hits := rows[:0]
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count := localCoverage(row.Content, chars)
		if count >= 3 && count*5 >= len(chars)*3 && evidence.supports(row) {
			row.Score *= float64(count) / float64(len(chars))
			hits = append(hits, row)
		}
	}
	return hits, nil
}
