package cognitive

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCognitiveEmbeddingProtocols(t *testing.T) {
	t.Setenv("PICOCLAW_TEST_EMBED_KEY", "sample-token")
	for _, tc := range []struct{ provider, base, path, body string }{
		{"openai-compatible", "/v1/", "/v1/embeddings", `{"data":[{"embedding":[1,2]}]}`},
		{"ollama", "", "/api/embed", `{"embeddings":[[1,2]]}`},
		{"local-http", "/local", "/local", `{"embedding":[1,2]}`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer sample-token" {
					t.Error("unexpected embedding request")
				}
				var req struct{ Model, Input string }
				if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "sample" || req.Input != "回声消除" {
					t.Error("unexpected model/input")
				}
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			cfg := Defaults("balanced")
			cfg.Embedding = ProviderConfig{Provider: tc.provider, BaseURL: server.URL + tc.base, Enabled: true, Model: "sample", TimeoutMS: 1000, KeyEnv: "PICOCLAW_TEST_EMBED_KEY"}
			m := &Manager{cfg: cfg}
			got, err := m.Embed(t.Context(), "回声消除")
			if err != nil || !slices.Equal(got, []float32{1, 2}) {
				t.Fatalf("embedding: %v %v", got, err)
			}
		})
	}
}

func TestCognitiveEmbeddingPrivacy(t *testing.T) {
	cfg := Defaults("balanced")
	m := &Manager{cfg: cfg}
	if _, err := m.Embed(t.Context(), "跳舞"); !errors.Is(err, ErrEmbedding) {
		t.Fatal("embedding must be off by default")
	}
	for _, tc := range []struct {
		url         string
		cloud, want bool
	}{
		{"http://localhost:9090", false, true}, {"http://[::1]:9999", false, true},
		{"http://10.0.0.1:9090", false, false}, {"https://example.invalid", false, false},
		{"http://example.invalid", true, false}, {"https://example.invalid", true, true},
		{"http://name:pass@127.0.0.1", false, false}, {"http://localhost.example.invalid", false, false},
	} {
		cfg.Embedding.BaseURL = tc.url
		if _, err := embeddingEndpoint(cfg.Embedding, tc.cloud); (err == nil) != tc.want {
			t.Errorf("bad routing policy for %s", tc.url)
		}
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/embeddings" {
			t.Error("redirect followed")
		}
		http.Redirect(w, r, "/blocked", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	cfg.Embedding = ProviderConfig{Enabled: true, Provider: "openai-compatible", BaseURL: server.URL, Model: "test", TimeoutMS: 1000}
	m.cfg = cfg
	for _, s := range []string{"密码是示例", "不要记录这条内容", "我今天很难过"} {
		if _, err := m.Embed(t.Context(), s); !errors.Is(err, ErrSensitive) {
			t.Errorf("privacy filter: %v", err)
		}
	}
	if _, err := m.Embed(t.Context(), "书房"); !errors.Is(err, ErrEmbedding) || calls.Load() != 1 {
		t.Fatalf("redirect guard: calls=%d err=%v", calls.Load(), err)
	}
	for _, v := range [][]float32{nil, {0, 0}, {float32(math.NaN())}, {float32(math.Inf(1))}, make([]float32, 4097)} {
		if usableVector(v) {
			t.Error("invalid embedding accepted")
		}
	}
}

func TestCognitiveEmbeddingFallback(t *testing.T) {
	var called atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		called.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer server.Close()
	cfg := Defaults("balanced")
	cfg.MaxDailyCalls = 1
	cfg.Embedding = ProviderConfig{Provider: "ollama", Model: "sample", Enabled: true, BaseURL: server.URL, TimeoutMS: 100}
	m, s := recallFixture(t, cfg)
	if _, err := m.Save(t.Context(), s, Item{Type: Semantic, Content: "茶杯在书房", Importance: .8, Confidence: 1}); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	for range 2 {
		got, err := m.Search(t.Context(), s, Query{Text: "书房"})
		if err != nil || len(got) != 1 {
			t.Fatalf("fallback failed: %v %v", got, err)
		}
	}
	if elapsed := time.Since(started); elapsed > 900*time.Millisecond || called.Load() != 1 {
		t.Fatalf("deadline or budget ineffective: %v calls=%d", elapsed, called.Load())
	}
}

func TestCognitiveLiteOffline(t *testing.T) {
	for _, profile := range []string{"lite", "balanced", "full"} {
		cfg := Defaults(profile)
		if cfg.Embedding.Enabled || cfg.AllowCloud || cfg.Extraction.Enabled {
			t.Fatalf("profile %s unexpectedly enables network calls", profile)
		}
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()
	cfg := Defaults("lite")
	cfg.Embedding.BaseURL = server.URL
	cfg.Embedding.Model = "example"
	cfg.Extraction.BaseURL = server.URL
	cfg.Extraction.Model = "example"
	m, s := recallFixture(t, cfg)
	ctx := t.Context()
	if err := m.Observe(Turn{Scope: s, User: "我喜欢桂花茶", Source: "sample-1"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	m.SetEmbedder(localTestEmbedder(func(context.Context, string) ([]float32, error) {
		t.Fatal("lite should not request vectors in the search path")
		return nil, nil
	}))
	got, err := m.Search(ctx, s, Query{Text: "桂花茶"})
	if err != nil || len(got) == 0 || calls.Load() != 0 {
		t.Fatalf("lite search returned %d records, HTTP calls=%d, err=%v", len(got), calls.Load(), err)
	}
}

func TestCognitiveEmbeddingInvalidResponse(t *testing.T) {
	for _, body := range []string{"not-json", `{"embeddings":[[0,0]]}`, strings.Repeat(" ", 257<<10)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
		m := &Manager{cfg: Config{Embedding: ProviderConfig{Provider: "ollama", Model: "test", Enabled: true, BaseURL: server.URL, TimeoutMS: 1000}}}
		_, err := m.Embed(t.Context(), "example")
		server.Close()
		if !errors.Is(err, ErrEmbedding) {
			t.Fatalf("unexpected embedding error %v", err)
		}
	}
}

type localTestEmbedder func(context.Context, string) ([]float32, error)

func (f localTestEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return f(ctx, text)
}
