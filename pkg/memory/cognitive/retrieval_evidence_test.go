package cognitive

import (
	"strings"
	"testing"
)

// These examples use a separate corpus, no embeddings and a mix of direct,
// paraphrased and unanswerable questions. Check all hits: a misleading second
// result also ends up in the chat context.
func TestCognitiveRetrievalEvidence(t *testing.T) {
	m, s := recallFixture(t, Defaults("lite"))
	ctx := t.Context()
	records := []struct{ id, text string }{
		{"dessert", "甜食不加奶，常吃果冻。"},
		{"juice", "果汁不放冰，通常选橙汁。"},
		{"air", "每天把窗户打开透透风。"},
		{"bike", "前轮要换新胎。"},
		{"garden", "院里的花木剪枝要等到开春。"},
		{"show", "摄影展上遇见了老同学。"},
		{"trip", "露营时在草地上看流星。"},
		{"class", "选修课在周四下午上。"},
		{"move", "搬家前买了工具箱。"},
		{"box", "工具箱收在床底。"},
		{"school", "培训班的学费是八百元。"},
		{"bakery", "蛋糕加奶，烤好要放凉。"},
		{"spare", "备用电池放在左侧抽屉。"},
	}
	for _, r := range records {
		_, err := m.Save(ctx, s, Item{Type: Semantic, Subject: r.id, Content: r.text, Importance: .65, Confidence: .95})
		if err != nil {
			t.Fatal(err)
		}
	}
	s.Session = "other-day"
	cases := []struct{ query, want string }{
		{"不含奶的甜点", "dessert"},
		{"不加冰的果饮", "juice"},
		{"开窗通风", "air"},
		{"更换轮胎", "bike"},
		{"修剪花枝", "garden"},
		{"摄影展的门票放在哪儿", ""},
		{"露营时买的手电筒放在哪里", ""},
		{"选修课的报名费是多少", ""},
		{"搬家前买的备用钥匙收在哪儿", ""},
		{"不加奶的蛋糕", ""},
		{"不放盐的果汁", ""},
		{"搬家前买的工具箱收在哪儿", "box"},
		{"培训班的学费是多少", "school"},
		{"摄影展", "show"},
		{"上周露营时做了什么", "trip"},
		{"备用电池", "spare"},
	}
	correct, first, answered := 0, 0, 0
	for _, tc := range cases {
		hits, err := m.search(ctx, s, Query{Text: tc.query, Limit: 3}, true)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, h := range hits {
			ids = append(ids, h.Subject)
		}
		if len(ids) > 0 {
			answered++
		}
		if (len(ids) == 0 && tc.want == "") || (len(ids) > 0 && ids[0] == tc.want) {
			first++
		}
		if strings.Join(ids, ",") != tc.want {
			t.Errorf("query %q: got %v, want %q", tc.query, ids, tc.want)
		} else {
			correct++
		}
	}
	t.Logf("records=%d queries=%d answered=%d top1_correct=%d exact_sets=%d", len(records), len(cases), answered, first, correct)
}

func TestCognitiveRetrievalFallbackIsolation(t *testing.T) {
	m, s := recallFixture(t, Defaults("balanced"))
	ctx := t.Context()
	private := s
	private.Sensitive = true
	row, err := m.Save(ctx, private, Item{
		Type: Semantic, Sensitivity: "sensitive", Content: "前轮得换新胎。",
		Entities: []string{"自行车"}, Importance: .8, Confidence: .9,
	})
	if err != nil {
		t.Fatal(err)
	}
	query := Query{Text: "更换轮胎", Entity: "自行车", Session: s.Session}
	assertEmpty := func(scope Scope, q Query) {
		t.Helper()
		hits, err := m.Search(ctx, scope, q)
		if err != nil || len(hits) > 0 {
			t.Fatalf("unexpected fallback result: %v %v", hits, err)
		}
	}
	assertEmpty(s, query)
	for i := range 4 {
		other := private
		*[]*string{&other.User, &other.Group, &other.Agent, &other.Workspace}[i] = "unrelated"
		assertEmpty(other, query)
	}
	assertEmpty(private, Query{Text: query.Text, Session: "unrelated"})
	assertEmpty(private, Query{Text: query.Text, Entity: "unrelated"})
	assertEmpty(private, Query{Text: query.Text, Type: Episodic})
	assertEmpty(private, Query{Text: query.Text, Budget: 1})
	if x, err := m.Get(ctx, private, row.ID); err != nil || x.Recalls != 0 {
		t.Fatalf("unreturned record reinforced: %d %v", x.Recalls, err)
	}
	hits, err := m.Search(ctx, private, query)
	if err != nil || len(hits) != 1 || hits[0].ID != row.ID {
		t.Fatalf("missing authorized match: %v %v", hits, err)
	}
	if err = m.Forget(ctx, private, row.ID); err != nil {
		t.Fatal(err)
	}
	assertEmpty(private, query)
}

func TestCognitiveRetrievalEvidenceBoundaries(t *testing.T) {
	for _, text := range []string{"天气", "笑笑笑笑笑", "更换轮胎Y1", "这是一个特别长而且没有上下文的消息"} {
		if len(fallbackChars(text)) != 0 {
			t.Errorf("unexpected character expansion: %s", text)
		}
	}
	for _, text := range []string{"窗。打开。风。", "开开开开窗窗窗窗", "窗边有一张红色桌子和漂亮的椅子慢慢吹风打开灯"} {
		if localCoverage(text, []rune("开窗通风")) >= 3 {
			t.Errorf("unrelated characters: %s", text)
		}
	}
	for query, content := range map[string]string{
		"我的头盔放哪里":  "头盔找不到了。护膝在架子上。",
		"维修的费用是多少": "费用还没核算。负责人有两位。",
		"不加油的面条":   "面条放了香油。蔬菜不加油。",
	} {
		e := parseEvidence(query)
		if e.supports(Item{Content: content}) {
			t.Errorf("weak evidence for %q: %q", query, content)
		}
	}
}
