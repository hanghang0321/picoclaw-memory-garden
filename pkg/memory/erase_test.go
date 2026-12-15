package memory

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/providers"
)

func TestJSONLEraseTurnWithTools(t *testing.T) {
	ctx := t.Context()
	store, err := NewJSONLStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const key = "agent:friend:private"
	stamp := time.Now().UTC()
	later := stamp.Add(17 * time.Microsecond)
	messages := []providers.Message{
		{Role: "user", Content: "同一提醒", CreatedAt: &stamp},
		{Role: "assistant", ToolCalls: []providers.ToolCall{{ID: "callA"}}},
		{Role: "tool", Content: "removed result", ToolCallID: "callA"},
		{Role: "assistant", Content: "removed answer"},
		{Role: "user", Content: "同一提醒", CreatedAt: &later},
		{Role: "assistant", Content: "keep answer"},
	}
	for _, msg := range messages {
		if err = store.AddFullMessage(ctx, key, msg); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.SetSummary(ctx, key, "derived private data"); err != nil {
		t.Fatal(err)
	}
	if err = store.TruncateHistory(ctx, key, 2); err != nil {
		t.Fatal(err)
	}
	hash := eraseHash([]byte("同一提醒"))
	if err = store.EraseTurn(ctx, key, hash, stamp); err != nil {
		t.Fatal(err)
	}
	if err = store.EraseTurn(ctx, key, hash, stamp); err != nil {
		t.Fatal(err)
	}
	active, err := store.GetHistory(ctx, key)
	if err != nil || len(active) != 2 || active[1].Content != "keep answer" || !active[0].CreatedAt.Equal(later) {
		t.Fatal(active, err)
	}
	meta, err := store.GetSessionMeta(ctx, key)
	if err != nil || meta.Skip != 0 || meta.Count != 2 || meta.Summary != "" || meta.PendingErase != nil {
		t.Fatal(meta, err)
	}
	raw, err := os.ReadFile(store.jsonlPath(key))
	if err != nil || bytes.Contains(raw, []byte("removed")) || bytes.Contains(raw, []byte("callA")) {
		t.Fatal("tool round retained", err)
	}
	if err = store.EraseTurn(ctx, key, eraseHash([]byte("wrong")), later); err != nil {
		t.Fatal(err)
	}
	if err = store.EraseTurn(ctx, key, hash, later.Add(time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	if err = store.EraseTurn(ctx, "agent_friend_private", hash, later); err == nil {
		t.Fatal("accepted colliding metadata key")
	}
	if b, e := os.ReadFile(store.jsonlPath(key)); e != nil || !bytes.Equal(raw, b) {
		t.Fatal("unmatched locator changed content", e)
	}
}

func TestJSONLEraseCheckpointAndMalformedFile(t *testing.T) {
	ctx := t.Context()
	store, err := NewJSONLStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := "session"
	if err = store.AddMessage(ctx, key, "user", "kept"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.jsonlPath(key))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate interruption between JSONL rename and metadata completion.
	meta := SessionMeta{Key: key, Skip: 2, Count: 3, PendingErase: &eraseCheckpoint{Hash: eraseHash(data), Count: 1}}
	if err = store.writeMeta(key, meta); err != nil {
		t.Fatal(err)
	}
	if xs, e := store.GetHistory(ctx, key); e != nil || len(xs) != 1 || xs[0].Content != "kept" {
		t.Fatal(xs, e)
	}
	if err = store.AddMessage(ctx, key, "assistant", "reply"); err != nil {
		t.Fatal(err)
	}
	meta, err = store.GetSessionMeta(ctx, key)
	if err != nil || meta.Count != 2 || meta.Skip != 0 || meta.PendingErase != nil {
		t.Fatal(meta, err)
	}
	broken := append(data, []byte("{")...)
	if err = os.WriteFile(store.jsonlPath(key), broken, 0600); err != nil {
		t.Fatal(err)
	}
	if err = store.EraseTurn(ctx, key, eraseHash([]byte("kept")), time.Now()); err == nil {
		t.Fatal("trusted malformed file")
	}
	if b, e := os.ReadFile(store.jsonlPath(key)); e != nil || !bytes.Equal(b, broken) {
		t.Fatal("malformed history rewritten")
	}
}
