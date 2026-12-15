package cognitive

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixture was written separately from the extractor. Score only what
// reaches the prompt on a new session, not internal database matches.
func TestResponsePreferenceQuality(t *testing.T) {
	measureStyle(t, "testdata/response_zh.json", 20)
}
func TestResponseAdditionalCases(t *testing.T) {
	measureStyle(t, "testdata/response_blind_zh.json", 16)
}
func TestResponseFinalEvaluation(t *testing.T) {
	measureStyle(t, "testdata/response_final_zh.json", 12)
}
func measureStyle(t *testing.T, file string, minimum int) {
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Probe         string
		Turns, Want, Reject []string
		Other               bool `json:"other_user"`
	}
	if err = json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatal("invalid fixture", err)
	}
	c := Defaults("balanced")
	c.Enabled = true
	m, err := Open(filepath.Join(t.TempDir(), "quality.db"), c)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx := t.Context()
	positives, hit, clean, passed := 0, 0, 0, 0
	for i, tc := range cases {
		s := Scope{Workspace: "garden", Agent: "main", User: fmt.Sprint(i)}
		if tc.Probe == "" || len(tc.Turns) == 0 || len(tc.Want)+len(tc.Reject) == 0 {
			t.Fatal("empty case", i)
		}
		for j, msg := range tc.Turns {
			s.Session = fmt.Sprint(j)
			if err = m.Observe(Turn{Scope: s, User: msg, Source: fmt.Sprintf("%d/%d", i, j)}); err != nil {
				t.Fatal(err)
			}
		}
		if err = m.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		s.Session = "probe"
		if tc.Other {
			s.User = "visitor"
		}
		got, err := m.Assemble(ctx, s, tc.Probe, 1800)
		if err != nil {
			t.Fatal(err)
		}
		ok, clear := true, true
		for _, w := range tc.Want {
			if !strings.Contains(got, w) {
				ok = false
			}
		}
		for _, w := range tc.Reject {
			if strings.Contains(got, w) {
				clear = false
			}
		}
		if len(tc.Want) > 0 {
			positives++
			if ok {
				hit++
			}
		}
		if clear {
			clean++
		}
		if ok && clear {
			passed++
		} else {
			t.Logf("case %d: wanted=%t no disallowed fragment=%t", i+1, ok, clear)
		}
	}
	if passed < minimum || clean != len(cases) {
		t.Errorf("expected at least %d correct cases, got %d", minimum, passed)
	}
	t.Logf("cases=%d/%d positive=%d/%d no disallowed fragment=%d/%d", passed, len(cases), hit, positives, clean, len(cases))
}
