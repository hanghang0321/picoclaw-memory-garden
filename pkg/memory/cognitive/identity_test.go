package cognitive

import (
	"path/filepath"
	"testing"
	"time"
)

func TestIdentityAmbiguousMessagesCannotReplaceName(t *testing.T) {
	cfg := Defaults("balanced")
	cfg.Enabled = true
	m, err := Open(filepath.Join(t.TempDir(), "profile.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	s := Scope{Workspace: "home", Agent: "main", User: "speaker", Session: "direct"}
	at := time.Now().Add(-time.Hour)
	observe := func(text string) {
		t.Helper()
		at = at.Add(time.Second)
		if err := m.Observe(Turn{Scope: s, User: text, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	current := func(want string) Item {
		t.Helper()
		if err := m.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		items, err := m.List(t.Context(), s, Query{Subject: "user.name"})
		if err != nil || len(items) != 1 || items[0].Type != Semantic ||
			items[0].Content != want || !items[0].Confirmed {
			t.Fatalf("expected one confirmed name from %q, got %+v (%v)", want, items, err)
		}
		return items[0]
	}
	observe("请记住我叫小七")
	first := current("请记住我叫小七")
	if !first.Pinned {
		t.Fatal("explicitly remembered identity must be pinned")
	}
	for _, text := range []string{
		"我叫了辆车", "我叫一辆出租车", "我叫外卖", "我叫同事过来", "我叫你帮忙",
		"朋友说我叫小八", "朋友说：“我叫小九。”", "同事介绍自己：“你好。我叫小鱼。很高兴认识你。”",
		"朋友说：\n我叫小九", "“我的名字是王明”", "我叫小王只是个例子",
		"不要把我的名字是小林当真", "不要记住我叫小安", "别以为我叫阿明", "我的名字是什么",
		"请记住我的猫叫雪球",
	} {
		observe(text)
	}
	if got := current(first.Content); got.ID != first.ID || got.Version != first.Version {
		t.Fatal("non-identity messages changed the existing record")
	}
	observe("更正，我的名字是小雨")
	got := current("更正，我的名字是小雨")
	if got.Supersedes != first.ID || got.Change != "correction" || !got.Pinned {
		t.Fatal("explicit correction did not supersede the previous name")
	}
}

func TestIdentityDirectDeclarations(t *testing.T) {
	m := &Manager{cfg: Defaults("lite")}
	for text, subject := range map[string]string{
		"我叫张三": "user.name", "我的姓名是王小文": "user.name",
		"你好，我叫Ada Lovelace": "user.name", "我的名字是阿依·小雨": "user.name",
		"我是做设计的": "user.work", "我的生日是六月一日": "user.birthday",
	} {
		items := m.rules(Turn{User: text, At: time.Now()})
		if len(items) != 1 || items[0].Subject != subject || !items[0].Confirmed || items[0].Content != text {
			t.Errorf("unexpected interpretation for %q: %+v", text, items)
		}
	}
}

func TestIdentityReminderPrecedesPermanentMemory(t *testing.T) {
	m := &Manager{cfg: Defaults("lite")}
	zone := time.FixedZone("local", 8*60*60)
	now := time.Date(2026, 12, 31, 23, 45, 0, 0, zone)
	for text, days := range map[string]int{
		"请记住明天提醒我": 1, "请记住明天提醒我拿快递": 1, "请帮我记住：后天提醒我不要迟到": 2,
		"提醒我明天测试电源": 1, "请记住明天要开会": 1, "请记住明天要见朋友": 1,
	} {
		turn := Turn{User: text, At: now, Source: "original"}
		got := m.rules(turn)
		want := time.Date(2027, 1, days, 9, 0, 0, 0, zone)
		if len(got) != 1 || got[0].Type != Prospective || got[0].Pinned || !got[0].DueAt.Equal(want) ||
			got[0].Content != text || got[0].Trigger != text {
			t.Errorf("expected a dated reminder for %q, got %+v", text, got)
		}
		m.cfg.ProspectiveMemory = false
		if items := m.rules(turn); len(items) != 0 {
			t.Errorf("disabled reminder leaked into another type: %+v", items)
		}
		m.cfg.ProspectiveMemory = true
	}
	for _, text := range []string{"请记住明天不要提醒我", "别提醒我明天开会", "同事说：“请记住明天提醒我开会。”", "朋友说请记住我叫小林", "朋友提醒我去买菜"} {
		if got := m.rules(Turn{User: text, At: now}); len(got) != 0 {
			t.Errorf("reported or negated request %q became a memory: %+v", text, got)
		}
	}
	const cat = "请记住我的猫叫雪球"
	got := m.rules(Turn{User: cat, At: now})
	if len(got) != 1 || got[0].Type != Core || !got[0].Pinned || !got[0].Confirmed ||
		got[0].Content != cat || got[0].Subject != "" {
		t.Fatalf("pet name must remain a verbatim core memory: %+v", got)
	}
}
