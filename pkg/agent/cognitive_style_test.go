package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
)

func TestCognitiveResponseStyleAtProvider(t *testing.T) {
	cfg := newConfiguredStreamingTestConfig(t, false, false, nil)
	root := filepath.Join(t.TempDir(), "workspace")
	cfg.Agents.Defaults.Workspace = root
	cfg.Agents.Defaults.ContextWindow = 32768
	c := cognitive.Defaults("balanced")
	c.Enabled = true
	cfg.Memory = &c
	p := &cognitiveProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), p)
	defer al.Close()
	a := al.registry.GetDefaultAgent()
	ctx := t.Context()
	run := func(key, user string) string {
		t.Helper()
		p.prompt = ""
		if _, err := al.ProcessDirect(ctx, user, "cli:"+key); err != nil {
			t.Fatal(err)
		}
		if err := a.Memory.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		if p.prompt == "" {
			t.Fatal("provider was not reached")
		}
		return p.prompt
	}
	run("origin", "请记住我的猫叫棉团。")
	run("origin", "以后技术问题请详细解答。")
	run("origin", "以后聊天时回答简短一些。")
	run("origin", "我难过时请先听我说，不要急着给建议。")
	tech := run("new", "为什么会有编译错误？")
	if !strings.Contains(tech, "详细解答") || strings.Contains(tech, "先听我说") || strings.Contains(tech, "简短一些") {
		t.Errorf("wrong technical context detail=%v support=%v casual=%v", strings.Contains(tech, "详细解答"), strings.Contains(tech, "先听我说"), strings.Contains(tech, "简短一些"))
	}
	casual := run("casual", "早安，有什么新鲜事？")
	if !strings.Contains(casual, "简短一些") || strings.Contains(casual, "详细解答") {
		t.Error("wrong casual context")
	}
	mood := run("origin", "我今天很难过，事情没办好。")
	if !strings.Contains(mood, "先听我说") || !strings.Contains(mood, "不要急着给建议") || strings.Contains(mood, "棉团") || strings.Contains(mood, "详细解答") {
		t.Errorf("style-only emotional context listen=%t advice=%t evidence=%t", strings.Contains(mood, "先听我说"), strings.Contains(mood, "不要急着给建议"), strings.Contains(mood, "棉团"))
	}
	for _, u := range []string{"不要记录，我有点难过。", "临时对话，为什么编译报错？", "密码是演示，请解释编译报错。"} {
		got := run("temp", u)
		if strings.Contains(got, "先听我说") || strings.Contains(got, "棉团") || strings.Contains(got, "详细解答") {
			t.Fatal("private query received memory")
		}
	}
	if strings.Contains(run("origin", "我们继续聊聊"), "事情没办好") {
		t.Fatal("mood appeared in native history")
	}
	scope := cognitive.Scope{Agent: a.ID, Workspace: root, User: "local"}
	turns, err := a.Memory.History(ctx, scope, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range turns {
		if strings.Contains(r.User, "难过") || strings.Contains(r.User, "密码是") {
			t.Fatal("private input persisted to SQLite")
		}
	}
	// Explicitly disabled history always wins, including a matching mood cue.
	opts := processOptions{NoHistory: true, Dispatch: DispatchRequest{SessionKey: "tmp", UserMessage: "今天我好难过", InboundContext: &bus.InboundContext{Channel: "cli"}}}
	if partitionMemory(a, &opts) != nil {
		t.Fatal("read style via temporary session")
	}
}

func TestCognitiveDeletionConfirmation(t *testing.T) {
	for text, want := range map[string]bool{"确认删除 abc": true, "确认忘掉：abc。": true, "confirm delete abc": true, "还没确认删除 abc": false, "确认删除 xyz，保留 abc": false, "确认忘掉 abc 吗": false, "确认删除 abc 还有 xyz": false, "请翻译“确认删除 abc”": false, "确认删除 abcdef": false} {
		if confirmsMemoryDeletion(text, "abc") != want {
			t.Error(text)
		}
	}
}
