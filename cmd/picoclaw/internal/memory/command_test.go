package memory

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func setupCLI(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	workspace := filepath.Join(home, "workspace")
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv("PICOCLAW_AGENTS_DEFAULTS_WORKSPACE", "")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	return workspace
}
func runCLI(t *testing.T, wantErr bool, args ...string) []byte {
	t.Helper()
	c := NewMemoryCommand()
	c.SilenceErrors = true
	c.SilenceUsage = true
	c.SetArgs(append([]string{"--json"}, args...))
	c.SetIn(strings.NewReader("从标准输入读取的事实"))
	var out bytes.Buffer
	c.SetOut(&out)
	err := c.ExecuteContext(t.Context())
	if (err != nil) != wantErr {
		t.Fatalf("command %s: expected error %t, got %v", args[0], wantErr, err)
	}
	if !wantErr && (!json.Valid(out.Bytes()) || bytes.Count(out.Bytes(), []byte{'\n'}) != 1) {
		t.Fatalf("invalid machine output for %s", args[0])
	}
	return out.Bytes()
}
func decodeCLI[T any](t *testing.T, args ...string) T {
	t.Helper()
	var x T
	if err := json.Unmarshal(runCLI(t, false, args...), &x); err != nil {
		t.Fatal(err)
	}
	return x
}

func TestMemoryCLIStateAndIdentity(t *testing.T) {
	workspace := setupCLI(t)
	status := decodeCLI[map[string]any](t, "status")
	if status["exists"] != false {
		t.Fatal("unexpected database")
	}
	if _, err := os.Stat(cognitive.DBPath(workspace)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("status created file")
	}
	x := decodeCLI[cognitive.Item](t, "add", "喜欢茶叶和古琴", "--session", "one", "--type", "episodic")
	if x.ID == "" || x.Session != "one" || !x.Confirmed {
		t.Fatal("bad created item")
	}
	for _, args := range [][]string{
		{"--user", "other"}, {"--group", "room"}, {"--agent", "secondary", "--workspace", workspace}, {"--session", "two"},
	} {
		rows := decodeCLI[[]cognitive.Item](t, append([]string{"list"}, args...)...)
		if len(rows) != 0 {
			t.Fatal("scope leak")
		}
		runCLI(t, true, append([]string{"inspect", x.ID}, args...)...)
	}
	if xs := decodeCLI[[]cognitive.Item](t, "list"); len(xs) != 1 || xs[0].ID != x.ID {
		t.Fatal("list filters")
	}
	if xs := decodeCLI[[]cognitive.Item](t, "search", "古琴", "--min-score", "0.01"); len(xs) != 1 {
		t.Fatal("search failed")
	}
	changed := decodeCLI[cognitive.Item](t, "update", x.ID, "-")
	if changed.Content != "从标准输入读取的事实" || changed.Version != 2 {
		t.Fatal("update missing")
	}
	if vs := decodeCLI[[]cognitive.Item](t, "versions", x.ID); len(vs) != 2 {
		t.Fatal("version history")
	}
	if old := decodeCLI[cognitive.Item](t, "undo", x.ID); old.Content != x.Content {
		t.Fatal("undo failed")
	}
	if !decodeCLI[cognitive.Item](t, "pin", x.ID).Pinned || decodeCLI[cognitive.Item](t, "unpin", x.ID).Pinned {
		t.Fatal("pin/unpin")
	}
	runCLI(t, true, "reject", x.ID)
	for _, name := range []string{"reflect", "consolidate", "sleep", "doctor", "benchmark"} {
		runCLI(t, false, name)
	}
	runCLI(t, false, "forget", x.ID)
	runCLI(t, true, "inspect", x.ID)
	runCLI(t, true, "list", "--agent", "  ")
	runCLI(t, true, "list", "--user", "")
	runCLI(t, true, "search", "x", "--from", "bad")
	runCLI(t, true, "sleep", "--session", "one")
	runCLI(t, true, "add", "敏感备注", "--private")
	y := decodeCLI[cognitive.Item](t, "add", "敏感备注", "--sensitive", "--private")
	runCLI(t, true, "inspect", y.ID)
	runCLI(t, false, "inspect", y.ID, "--sensitive")
}
func TestMemoryCLIMigrationAndApproval(t *testing.T) {
	workspace := setupCLI(t)
	original := []byte(`{"agents":{"defaults":{"workspace":"~/example"}},"memory":{"enabled":true,"profile":"lite"}}`)
	cfg := os.Getenv(config.EnvConfig)
	if err := os.WriteFile(cfg, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "USER.md"), []byte("第一条\n第二条\n"), 0600); err != nil {
		t.Fatal(err)
	}
	preview := decodeCLI[cognitive.LegacyReport](t, "migrate", "--dry-run", "--workspace", workspace)
	if !preview.DryRun || preview.Candidates != 2 {
		t.Fatal("unexpected migration preview")
	}
	after, err := os.ReadFile(cfg)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("dry run rewrote config")
	}
	if _, err = os.Stat(filepath.Dir(cognitive.DBPath(workspace))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dry-run created memory directory")
	}
	t.Setenv("PICOCLAW_AGENTS_DEFAULTS_WORKSPACE", workspace)
	result := decodeCLI[cognitive.LegacyReport](t, "migrate")
	if result.Imported != 2 || result.Backup == "" {
		t.Fatal("import failed")
	}
	candidates := decodeCLI[[]cognitive.Item](t, "list", "--status", "candidate")
	if len(candidates) != 2 {
		t.Fatal("missing review queue")
	}
	a := decodeCLI[cognitive.Item](t, "approve", candidates[0].ID)
	if !a.Confirmed || a.Status != "active" || a.Inferred {
		t.Fatal("approval failed")
	}
	runCLI(t, false, "reject", candidates[1].ID)
	if x := decodeCLI[cognitive.Item](t, "inspect", candidates[1].ID); x.Status != "rejected" {
		t.Fatal("reject should retain a review record without erasing the original conversation")
	}
	runCLI(t, true, "approve", candidates[1].ID)
	runCLI(t, true, "retry-erasures", "--session", "unrelated")
	if err := os.Mkdir(filepath.Join(workspace, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	runCLI(t, false, "retry-erasures")
	if decodeCLI[cognitive.LegacyReport](t, "migrate").Imported != 0 {
		t.Fatal("candidate came back")
	}
}
func TestMemoryCLIArchive(t *testing.T) {
	workspace := setupCLI(t)
	prefix := filepath.Dir(workspace)
	file := filepath.Join(prefix, "backup.bin")
	const passEnv = "PICOCLAW_MEMORY_PASSPHRASE"
	t.Setenv(passEnv, "")
	runCLI(t, false, "add", "我的最爱是小熊")
	runCLI(t, true, "export", file, "--encrypted")
	t.Setenv(passEnv, "test fixture only")
	runCLI(t, false, "export", file, "--encrypted")
	runCLI(t, true, "export", file)
	data, err := os.ReadFile(file)
	if err != nil || bytes.Contains(data, []byte("我的最爱")) || len(data) == 0 {
		t.Fatal("plaintext leaked")
	}
	runCLI(t, false, "import", file, "--encrypted")
	runCLI(t, true, "import", file, "--encrypted", "--user", "wrong")
	t.Setenv(passEnv, "wrong")
	runCLI(t, true, "import", file, "--encrypted")
	runCLI(t, false, "export", file+".plain")
	runCLI(t, false, "import", file+".plain")
}

func TestMemoryCLIPlanAndHistory(t *testing.T) {
	setupCLI(t)
	runCLI(t, false, "history", "--session", "sample")
	item := decodeCLI[cognitive.Item](t, "add", "整理实验记录", "--type", "prospective")
	runCLI(t, true, "plan", item.ID, "postpone")
	date := time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	x := decodeCLI[cognitive.Item](t, "plan", item.ID, "postpone", "--due", date)
	if x.DueAt.IsZero() {
		t.Fatal("due time was not saved")
	}
	if decodeCLI[cognitive.Item](t, "plan", item.ID, "complete").Status != "completed" {
		t.Fatal("completion failed")
	}
	if decodeCLI[cognitive.Item](t, "plan", item.ID, "cancel").Status != "cancelled" {
		t.Fatal("cancellation failed")
	}
	runCLI(t, false, "prune-backups")
	runCLI(t, true, "prune-backups", "--days", "0", "--apply")
}

func TestMemoryCLIForgetErasesMatchingJSONLTurn(t *testing.T) {
	ctx := t.Context()
	workspace := setupCLI(t)
	s := cognitive.Scope{Workspace: workspace, Agent: "main", User: "local", Session: "cli:test"}
	store, err := memory.NewJSONLStore(filepath.Join(workspace, "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	stamp := time.Now().UTC()
	later := stamp.Add(time.Second)
	const text = "请记住我喜欢喝茶"
	for _, message := range []providers.Message{
		{Role: "user", Content: text, CreatedAt: &stamp},
		{Role: "assistant", Content: "好的"},
		{Role: "user", Content: text, CreatedAt: &later},
		{Role: "assistant", Content: "保留此轮"},
	} {
		if err = store.AddFullMessage(ctx, s.Session, message); err != nil {
			t.Fatal(err)
		}
	}
	cfg := cognitive.Defaults("lite")
	cfg.Enabled = true
	m, err := cognitive.Open(cognitive.DBPath(workspace), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Observe(cognitive.Turn{Scope: s, At: stamp, User: text, Reply: "好的"}); err == nil {
		err = m.Flush(ctx)
	}
	if err = errors.Join(err, m.Close()); err != nil {
		t.Fatal(err)
	}
	turns := decodeCLI[[]map[string]string](t, "history", "--session", s.Session)
	if len(turns) != 1 || turns[0]["reply"] != "好的" || turns[0]["user"] != text || turns[0]["session"] != s.Session {
		t.Fatal("incorrect recall of user and assistant history")
	}
	items := decodeCLI[[]cognitive.Item](t, "list", "--session", s.Session)
	if len(items) != 1 {
		t.Fatal("missing observed memory")
	}
	runCLI(t, false, "forget", items[0].ID, "--session", s.Session)
	runCLI(t, false, "retry-erasures")
	if len(decodeCLI[[]map[string]string](t, "history")) != 0 {
		t.Fatal("retained erased conversation")
	}
	left, err := store.GetHistory(ctx, s.Session)
	if err != nil || len(left) != 2 || left[1].Content != "保留此轮" || !left[0].CreatedAt.Equal(later) {
		t.Fatal("did not precisely erase matching session turn")
	}
}
