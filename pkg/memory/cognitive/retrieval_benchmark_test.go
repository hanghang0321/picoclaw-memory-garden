package cognitive

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func recallFixture(t testing.TB, cfg Config) (*Manager, Scope) {
	t.Helper()
	return openRecallDB(t, filepath.Join(t.TempDir(), "recall.sqlite"), cfg)
}

func openRecallDB(t testing.TB, path string, cfg Config) (*Manager, Scope) {
	t.Helper()
	cfg.Enabled = true
	cfg.SleepCycle.Enabled = false
	m, err := Open(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	return m, Scope{Workspace: "sample", Agent: "companion", User: "speaker", Session: "today"}
}

func seedRecall(t testing.TB, m *Manager, s Scope, n int) {
	t.Helper()
	topics := []string{"电路板", "羽毛球", "橘子树", "天文台", "图书馆", "电钢琴", "医疗展", "音乐节"}
	for base := 0; base < n; base += 500 {
		items := make([]Item, min(500, n-base))
		for i := range items {
			id := base + i
			text := fmt.Sprintf("%s 项目记录 R%06d 专题 T%04d", topics[id%len(topics)], id, id%1000)
			items[i] = Item{Type: Episodic, Content: text, Importance: .6, Confidence: .9}
		}
		if saved, err := m.SaveBatch(t.Context(), s, items); err != nil || saved != len(items) {
			t.Fatalf("seed batch %d: %d %v", base, saved, err)
		}
	}
	if got, err := m.Count(t.Context(), s); err != nil || got != n {
		t.Fatalf("expected %d stored, got %d: %v", n, got, err)
	}
}

func BenchmarkCognitiveSearch(b *testing.B) {
	m, s := recallFixture(b, Defaults("lite"))
	seedRecall(b, m, s, 1000)
	for _, word := range []string{"R000777", "电路板", "无匹配词条"} {
		b.Run(word, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := m.Search(b.Context(), s, Query{Text: word}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Scale tests explicitly opt in to a temporary on-disk corpus. The report
// includes successful accesses (SQLite recall writes), misses, and common
// tokens. Never run a synthetic load against an existing user database.
func TestCognitiveScale100K(t *testing.T) {
	if os.Getenv("PICOCLAW_MEMORY_SCALE") != "1" {
		t.Skip("set PICOCLAW_MEMORY_SCALE=1 to load 100000 synthetic records")
	}
	cfg := Defaults("lite")
	cfg.MaxMB = 512 // Leave space for the 100k corpus and secondary indexes.
	const dbFile = "recall.sqlite"
	// Seed in a separate process so bulk insertion does not inflate the
	// retrieval process's working set. Never reuse a pre-existing database.
	if os.Getenv("PICOCLAW_SCALE_SEED") == "1" {
		f, err := os.OpenFile(dbFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		m, s := openRecallDB(t, dbFile, cfg)
		seedRecall(t, m, s, 100000)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestCognitiveScale100K$", "-test.timeout=10m")
	cmd.Env = append(os.Environ(), "PICOCLAW_SCALE_SEED=1")
	cmd.Dir = t.TempDir()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("seeding: %v, %s", err, output)
	}
	var base, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&base)
	m, s := openRecallDB(t, filepath.Join(cmd.Dir, dbFile), cfg)
	var pages int64
	if err := m.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	t.Logf("seed=100000 profile=lite elapsed=%s sqlite_MiB=%.2f", time.Since(start), float64(pages)/256)
	const n = 100
	for _, tc := range []struct {
		name, format string
		mod, want    int
	}{
		{"unique", "R%06d", 100000, 1}, {"topic", "T%04d", 1000, 4},
		{"common", "项目记录", 0, 4}, {"absent", "无匹配词条", 0, 0},
	} {
		samples := make([]float64, n)
		tokens := 0
		for i := range samples {
			text := tc.format
			if tc.mod > 0 {
				text = fmt.Sprintf(tc.format, (i*997+17)%tc.mod)
			}
			started := time.Now()
			results, err := m.Search(t.Context(), s, Query{Text: text})
			samples[i] = float64(time.Since(started)) / float64(time.Millisecond)
			if err != nil || len(results) != tc.want {
				t.Fatalf("query %s hits=%d wanted=%d err=%v", text, len(results), tc.want, err)
			}
			for j := range results {
				tokens += Estimate(results[j].Content)
			}
		}
		slices.Sort(samples)
		t.Logf("%s n=%d hits=%d p50_ms=%.3f p95_ms=%.3f max_ms=%.3f mean_tokens=%.1f",
			tc.name, n, tc.want, samples[49], samples[94], samples[99], float64(tokens)/n)
	}
	times := make([]float64, n)
	used := 0
	for i := range times {
		begin := time.Now()
		prompt, err := m.Assemble(t.Context(), s, "项目记录", cfg.MaxContextTokens)
		times[i] = float64(time.Since(begin)) / float64(time.Millisecond)
		if err != nil || prompt == "" || Estimate(prompt) > cfg.MaxContextTokens {
			t.Fatalf("context budget or assembly failure: %v", err)
		}
		used += Estimate(prompt)
	}
	slices.Sort(times)
	t.Logf("assemble_common n=%d p50_ms=%.3f p95_ms=%.3f max_ms=%.3f mean_tokens=%.1f",
		n, times[49], times[94], times[99], float64(used)/n)
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("Go heap live change=%.2f MiB, runtime Sys-HeapReleased change=%.2f MiB",
		(float64(after.HeapAlloc)-float64(base.HeapAlloc))/1048576,
		(float64(after.Sys-after.HeapReleased)-float64(base.Sys-base.HeapReleased))/1048576)
}
