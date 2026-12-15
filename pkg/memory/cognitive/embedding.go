package cognitive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// EmbeddingProvider implements trusted in-process inference. Implementations
// must be safe for concurrent use and observe cancellation without spawning
// detached work. A nil provider restores the configured HTTP adapter.
type EmbeddingProvider interface {
	Embed(context.Context, string) ([]float32, error)
}

func (m *Manager) SetEmbedder(p EmbeddingProvider) {
	m.embedMu.Lock()
	defer m.embedMu.Unlock()
	m.embedder = p
}

var ErrEmbedding = errors.New("memory: embedding unavailable")

// No proxy, including environment proxies. Never forward query text or a
// credential to a redirect target. Bound the shared transport's resource use.
var embeddingClient = &http.Client{
	Transport: &http.Transport{
		MaxIdleConns: 4, MaxConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func embeddingEndpoint(cfg ProviderConfig, allowCloud bool) (string, error) {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return "", ErrEmbedding
	}
	// Resolve the literal "localhost" here, not through the system resolver.
	if strings.EqualFold(u.Hostname(), "localhost") {
		port := u.Port()
		u.Host = "127.0.0.1"
		if port != "" {
			u.Host = net.JoinHostPort(u.Host, port)
		}
	}
	if !net.ParseIP(u.Hostname()).IsLoopback() && (!allowCloud || u.Scheme != "https" || cfg.Provider == "local-http") {
		return "", ErrEmbedding
	}
	path := strings.TrimSuffix(u.Path, "/")
	switch cfg.Provider {
	case "openai-compatible":
		if path == "" {
			u = u.JoinPath("v1", "embeddings")
		} else if !strings.HasSuffix(path, "/embeddings") {
			u = u.JoinPath("embeddings")
		}
	case "ollama":
		if strings.HasSuffix(path, "/api") {
			u = u.JoinPath("embed")
		} else if !strings.HasSuffix(path, "/api/embed") {
			u = u.JoinPath("api", "embed")
		}
	case "local-http": // Fully specified loopback endpoint.
	default:
		return "", ErrEmbedding
	}
	return u.String(), nil
}

func requestEmbedding(ctx context.Context, cfg ProviderConfig, allowCloud bool, text string) ([]float32, error) {
	endpoint, err := embeddingEndpoint(cfg, allowCloud)
	if err != nil || (cfg.Model == "" && cfg.Provider != "local-http") {
		return nil, ErrEmbedding
	}
	body, err := json.Marshal(map[string]string{"model": cfg.Model, "input": text})
	if err != nil {
		return nil, ErrEmbedding
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, ErrEmbedding
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.KeyEnv != "" {
		key := os.Getenv(cfg.KeyEnv)
		if key == "" {
			return nil, ErrEmbedding
		}
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := embeddingClient.Do(req)
	if err != nil {
		return nil, ErrEmbedding
	}
	defer resp.Body.Close()
	const limit = 256 << 10
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return nil, ErrEmbedding
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit {
		return nil, ErrEmbedding
	}
	var result struct {
		Data       []struct{ Embedding []float32 }
		Embeddings [][]float32
		Embedding  []float32
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil, ErrEmbedding
	}
	switch {
	case len(result.Data) == 1:
		return result.Data[0].Embedding, nil
	case len(result.Embeddings) == 1:
		return result.Embeddings[0], nil
	case cfg.Provider == "local-http":
		return result.Embedding, nil
	default:
		return nil, ErrEmbedding
	}
}

func usableVector(v []float32) bool {
	if len(v) == 0 || len(v) > 4096 {
		return false
	}
	nonzero := false
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
		nonzero = nonzero || x != 0
	}
	return nonzero
}

// Embed performs one bounded request. The caller owns authorization for the
// supplied text. Never expose provider payloads or private input via errors.
func (m *Manager) Embed(ctx context.Context, text string) ([]float32, error) {
	return m.embed(ctx, text, false)
}

// Workers reserve their model budget before invoking Embed. Searches reserve
// here only for configured HTTP services, never for in-process inference.
func (m *Manager) embed(ctx context.Context, text string, fromSearch bool) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(text) > 16384 || strings.TrimSpace(text) == "" {
		return nil, ErrInvalid
	}
	cfg := m.cfg.Embedding
	m.embedMu.RLock()
	provider := m.embedder
	m.embedMu.RUnlock()
	if provider == nil && !cfg.Enabled {
		return nil, ErrEmbedding
	}
	// Deliberately omit sensitive consent here. Even a locally authorized
	// emotional record is not automatically authorized for model processing.
	if m.cfg.Temporary || !m.permitted(Turn{User: text}) {
		return nil, ErrSensitive
	}
	ms := cfg.TimeoutMS
	if ms < 1 || ms > 2000 {
		return nil, ErrEmbedding
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
	defer cancel()
	if m.life != nil {
		if m.life.Err() != nil {
			return nil, context.Canceled
		}
		stop := context.AfterFunc(m.life, cancel)
		defer stop()
	}
	var result []float32
	var err error
	if provider != nil {
		result, err = provider.Embed(ctx, text)
	} else {
		if fromSearch && !m.reserve(ctx, Estimate(text)) {
			return nil, ErrEmbedding
		}
		result, err = requestEmbedding(ctx, cfg, m.cfg.AllowCloud, text)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || !usableVector(result) {
		return nil, ErrEmbedding
	}
	return result, nil
}
