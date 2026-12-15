package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type cognitiveProvider struct {
	configuredStreamingChatOnlyProvider
	prompt string
}

func (p *cognitiveProvider) Chat(_ context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.prompt = ""
	for _, x := range msgs {
		p.prompt += x.Content
		p.prompt += x.ReasoningContent
	}
	return &providers.LLMResponse{Content: "我叫助手小鱼", ReasoningContent: "LEAK_hidden_reasoning"}, nil
}

func TestCognitiveAgentRecallAndPrivacy(t *testing.T) {
	cfg := newConfiguredStreamingTestConfig(t, false, false, nil)
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(root, "memory"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"USER.md", "memory/MEMORY.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("LEAK_private_shared_note"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Agents.Defaults.Workspace = root
	cfg.Agents.Defaults.ContextWindow = 32768
	opts := cognitive.Defaults("balanced")
	opts.Enabled = true
	cfg.Memory = &opts
	p := &cognitiveProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), p)
	defer al.Close()
	a := al.registry.GetDefaultAgent()
	if a.Memory == nil {
		t.Fatal("memory not opened")
	}
	for _, op := range memoryOperations {
		if !a.Tools.HasRegistered("memory_" + op) {
			t.Fatal(op)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	turn := func(user, key string) {
		t.Helper()
		if _, err := al.ProcessDirect(ctx, user, key); err != nil {
			t.Fatal(err)
		}
		if err := a.Memory.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(p.prompt, "LEAK_") {
			t.Fatal("private Markdown or previous reasoning in prompt")
		}
	}
	turn("请记住我的猫叫雪球", "cli:a")
	turn("接着聊聊", "cli:a")
	turn("我的猫叫什么", "cli:b")
	if !strings.Contains(p.prompt, "雪球") {
		t.Fatal("no cross-session recall")
	}
	turn("不要记录，我叫临时名字", "cli:b")
	turn("随便聊聊", "cli:b")
	if strings.Contains(p.prompt, "临时名字") {
		t.Fatal("temporary message was retained")
	}
	if !memoryScope(a, processOptions{Dispatch: DispatchRequest{InboundContext: &bus.InboundContext{Channel: "voice", ChatType: "direct", SenderID: "unknown"}}}).Disabled {
		t.Fatal("unidentified speaker received private scope")
	}
	rows, err := a.Memory.List(ctx, cognitive.Scope{Agent: a.ID, Workspace: root, User: "local"}, cognitive.Query{})
	if err != nil || len(rows) != 1 || rows[0].Type != cognitive.Core {
		t.Fatalf("unexpected extracted items %d: %v", len(rows), err)
	}
	if strings.Contains(rows[0].Content, "助手小鱼") {
		t.Fatal("model claim became user fact")
	}
	if err = a.Memory.Forget(ctx, cognitive.Scope{Agent: a.ID, Workspace: root, User: "local"}, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	turn("我的猫叫什么", "cli:a")
	if strings.Contains(p.prompt, "雪球") {
		t.Fatal("erased turn still present")
	}
}
func TestCognitiveToolsRequireBoundIdentity(t *testing.T) {
	cfg := cognitive.Defaults("lite")
	cfg.Enabled = true
	m, err := cognitive.Open(filepath.Join(t.TempDir(), "store.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := &AgentInstance{ID: "main", Workspace: "test", Memory: m, ContextBuilder: &ContextBuilder{scopedMemory: true}}
	o := processOptions{Dispatch: DispatchRequest{SessionKey: "shared", InboundContext: &bus.InboundContext{Channel: "test", SenderID: "one", ChatType: "direct"}}}
	partitionMemory(a, &o)
	other := processOptions{Dispatch: DispatchRequest{SessionKey: "shared", InboundContext: &bus.InboundContext{Channel: "test", SenderID: "one", ChatID: "room", ChatType: "group"}}}
	partitionMemory(a, &other)
	if other.SessionKey == o.SessionKey {
		t.Fatal("group shared a direct session")
	}
	tool := &memoryTool{name: "memory_save", manager: m}
	body := map[string]any{"content": "蓝色"}
	if !tool.Execute(t.Context(), body).IsError {
		t.Fatal("write without identity")
	}
	ts := &turnState{opts: o, agent: a, userMessage: "蓝色", turnID: "user1", startedAt: time.Now()}
	ctx := withTurnState(t.Context(), ts)
	if !tool.Execute(ctx, body).IsError {
		t.Fatal("write without consent")
	}
	ts.userMessage = "如果我要求你记住蓝色，会怎样？"
	if !tool.Execute(ctx, body).IsError {
		t.Fatal("hypothetical request counted as consent")
	}
	ts.userMessage = "请记住蓝色"
	if tool.Execute(ctx, body).IsError {
		t.Fatal("valid write failed")
	}
	if !tool.Execute(ctx, map[string]any{"content": "蓝色", "user": "another"}).IsError {
		t.Fatal("scope injection accepted")
	}
	if rows, _ := m.List(ctx, memoryScope(a, other), cognitive.Query{}); len(rows) != 0 {
		t.Fatal("leaked to group")
	}
}
