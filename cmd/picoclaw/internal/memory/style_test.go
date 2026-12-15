package memory

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
)

func TestMemoryStyleCLI(t *testing.T) {
	workspace := setupCLI(t)
	cfg := cognitive.Defaults("balanced")
	cfg.Enabled = true
	data, err := json.Marshal(map[string]any{"memory": cfg})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(os.Getenv(config.EnvConfig), data, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := func(fail bool, args ...string) string {
		return string(runCLI(t, fail, append([]string{"--workspace", workspace}, args...)...))
	}
	if cmd(false, "style", "编译报错") != "[]\n" {
		t.Fatal("style must be empty")
	}
	if _, err = os.Stat(cognitive.DBPath(workspace)); !os.IsNotExist(err) {
		t.Fatal("created database for empty preview")
	}
	cmd(false, "prefer", "以后技术问题请详细解答")
	cmd(false, "prefer", "我难过时请先听我说，不要急着给建议")
	cmd(true, "prefer", "今天我很难过")
	cmd(true, "prefer", "只限这一次，回答短一点")
	cmd(true, "prefer", "不要记录，以后叫我乐乐")
	cmd(false, "prefer", "以后聊天时回答简短一些")
	prior := cmd(false, "list", "--type", "procedural")
	for probe, n := range map[string]int{"怎么排查编译报错？": 1, "我心情不好": 2, "这次只说结论，如何解决编译问题？": 0, "今天聊聊天": 1} {
		var got []cognitive.ResponsePreference
		if err = json.Unmarshal([]byte(cmd(false, "style", probe)), &got); err != nil || len(got) != n {
			t.Fatal(probe, err, got)
		}
	}
	if prior != cmd(false, "list", "--type", "procedural") {
		t.Error("style preview changed records")
	}
	if cmd(false, "style", "编译报错", "--user", "visitor") != "[]\n" {
		t.Fatal("other user received preferences")
	}
}
