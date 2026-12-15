package cognitive

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

//go:embed extraction.schema.json
var extractionSchema []byte
var responseSchema = func() *jsonschema.Resolved {
	var x jsonschema.Schema
	if err := json.Unmarshal(extractionSchema, &x); err != nil {
		panic(err)
	}
	r, err := x.Resolve(nil)
	if err != nil {
		panic(err)
	}
	return r
}()

type proposal struct {
	Operation  string  `json:"operation"`
	Type       string  `json:"type"`
	Content    string  `json:"content"`
	Confidence float64 `json:"confidence"`
	Importance float64 `json:"importance"`
}

func certain(text string) bool {
	if suspicious(text) || Sensitive(text) || NoRecord(text) {
		return false
	}
	l := strings.ToLower(text)
	if anyOf(l, "假装", "并不是", "不是真的", "角色设定", "只是打个比方", "据说", "想象一下", "开个玩笑", "假定", "是不是", "would i", "if i ", "for example", "roleplay", "role-play", "imagine ", "just kidding") {
		return false
	}
	for _, p := range []string{"如果", "假如", "假设", "要是", "开玩笑", "扮演", "演戏", "编一个", "比如", "举例", "他说", "她说", "也许", "好像", "？", "?", "吗", "难道", "suppose", "pretend", "what if", "joking", "forget ", "忘掉", "忘记", "删除记忆"} {
		if strings.Contains(l, p) {
			return false
		}
	}
	return true
}

// A conservative consent gate, never a personality or diagnostic label.
// Match before extracting core, relational or preference records: adding
// "please remember" to a temporary feeling does not make it a stable trait.
func EmotionSignal(text string) bool {
	l := strings.ToLower(text)
	return anyOf(l, "心情", "心里难受", "难过", "焦虑", "不开心", "很开心", "好开心", "超开心", "很高兴", "很兴奋",
		"感到孤独", "好孤独", "很孤独", "很孤单", "抑郁", "很伤心", "很委屈", "很沮丧", "很失落", "很疲惫",
		"我好累", "我很累", "我现在很累", "很生气", "很愤怒", "很害怕", "压力好大", "我想哭", "我怕",
		"低落", "我很烦", "我很难受", "我好难受", "我心里挺难受", "我心里很难受", "我心里有点难受", "我好伤心", "我很沮丧", "我好委屈", "我崩溃", "我有点累",
		"i feel ", "i'm sad", "i am sad", "i'm upset", "i'm happy", "i am anxious", "i'm anxious", "i'm lonely", "i am lonely")
}
func anyOf(s string, parts ...string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func (m *Manager) rules(t Turn) []Item {
	var out []Item
	text := strings.TrimSpace(t.User)
	if !certain(text) {
		// "先举例子，再解释" is a style request. Keep the general
		// hypothetical/example guard in place for every other fact.
		if exampleInstruction.MatchString(text) {
			items, _ := responseRules(t)
			return items
		}
		return nil
	}
	for _, part := range strings.FieldsFunc(text, func(c rune) bool { return strings.ContainsRune("。！；\n", c) }) {
		phrase := strings.TrimSpace(part)
		if len([]rune(phrase)) < 2 || len([]rune(phrase)) > 512 {
			continue
		}
		if !EmotionSignal(phrase) && !identityQuoted(text, phrase) && !quotedSpeech.MatchString(text) {
			partTurn := t
			partTurn.User = phrase
			if prefs, hit := responseRules(partTurn); hit {
				out = append(out, prefs[:min(len(prefs), 10-len(out))]...)
				if len(out) >= 10 {
					break
				}
				continue
			}
		}
		x := Item{Type: Recent, Content: phrase, Session: t.Scope.Session, EventTime: t.At, Sources: []string{t.Source}, Confidence: .88, Importance: .55}
		if anyOf(phrase, "纠正", "更正", "说错", "其实是", "改正") {
			x.Change = "correction"
			x.Confirmed = true
		}
		switch {
		case EmotionSignal(phrase):
			if !t.Scope.Sensitive || !m.cfg.EmotionalMemory {
				continue
			}
			x.Type = Emotional
			x.Sensitivity = "sensitive"
			x.Emotion = "用户自述"
			x.Trigger = phrase
			x.Intensity = .5
			x.ExpiresAt = t.At.AddDate(0, 0, m.cfg.SensitiveDays)
			if anyOf(phrase, "开心", "高兴", "兴奋", "心情好") && !strings.Contains(phrase, "不开心") {
				x.Valence = .65
			} else if anyOf(phrase, "难过", "不开心", "很伤心", "焦虑", "孤独", "心情不好", "生气", "委屈", "想哭") {
				x.Valence = -.5
			}
		case anyOf(phrase, "提醒我", "待办", "明天要", "下周要", "记得问我", "约好了"):
			if !m.cfg.ProspectiveMemory || !identityPlanRequest(text, phrase) {
				continue
			}
			x.Type = Prospective
			x.Importance = .8
			x.Trigger = phrase
			day := t.At
			if strings.Contains(phrase, "明天") {
				day = day.AddDate(0, 0, 1)
			} else if strings.Contains(phrase, "后天") {
				day = day.AddDate(0, 0, 2)
			} else {
				break
			}
			x.DueAt = time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, day.Location())
		case anyOf(phrase, "请记住", "帮我记住", "永远记住", "记住：", "记住我", "remember that"):
			body := identityRememberBody(phrase)
			if body == "" || identityQuoted(text, phrase) {
				continue
			}
			x.Type = Core
			if identitySubject(body) == "user.name" {
				x.Type, x.Subject = Semantic, "user.name"
			}
			x.Confirmed = true
			x.Pinned = true
			x.Importance = 1
		case anyOf(phrase, "以后别这么叫", "以后不要叫", "不喜欢模板", "不要模板", "希望你先听", "请先倾听", "回复简短", "回答简短"):
			x.Type = Recent
			x.Keywords = []string{"feedback"}
			x.Feedback = phrase
		case anyOf(phrase, "第一次见面", "我们的纪念日", "以后叫你", "我给你取名", "我们约定", "我们第一次", "你叫我"):
			if !m.cfg.RelationalMemory {
				continue
			}
			x.Type = Relational
			x.Participants = []string{t.Scope.User, t.Scope.Agent}
			x.Importance = .82
		case anyOf(phrase, "我叫", "我的名字是", "我的姓名是", "我的生日", "我是做"):
			x.Subject = identitySubject(phrase)
			if x.Subject == "" || identityQuoted(text, phrase) {
				continue
			}
			x.Type = Semantic
			x.Importance = .9
			x.Confirmed = true
		case anyOf(phrase, "我喜欢", "我不喜欢", "我开始喜欢", "我现在喜欢", "我现在开始喜欢", "我不再喜欢", "我更喜欢", "我现在不喜欢", "我讨厌", "我以前喜欢", "我以前不喜欢"):
			if anyOf(phrase, "今天", "暂时", "这会儿", "此刻", "这几天", "目前只", "这一次") {
				x.Type = Recent
				break
			}
			// A past-only preference is an episode, not a new current fact.
			if anyOf(phrase, "以前", "过去", "曾经") && !anyOf(phrase, "现在", "如今") {
				x.Type = Episodic
				break
			}
			x.Type = Semantic
			x.Confirmed = true
			x.Importance = .77
			if target := preferenceSubject(phrase); target != "" {
				x.Subject = "preference:" + target
				x.Entities = []string{target}
			}
		case anyOf(phrase, "我昨天", "我们一起", "我去了", "我遇到", "我第一次", "我上次"):
			x.Type = Episodic
			x.Participants = []string{t.Scope.User}
			if strings.Contains(phrase, "昨天") {
				x.EventTime = t.At.AddDate(0, 0, -1)
			}
		case anyOf(phrase, "正在", "我最近", "我在", "今天我", "项目", "调试", "还没完成", "我打算", "我计划"):
			x.Type = Recent
		default:
			continue
		}
		if x.Type == Recent {
			x.ExpiresAt = t.At.AddDate(0, 0, m.cfg.RecentDays)
		}
		out = append(out, x)
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func preferenceSubject(phrase string) string {
	i := max(strings.LastIndex(phrase, "喜欢"), strings.LastIndex(phrase, "讨厌"))
	if i < 0 {
		return ""
	}
	target := strings.TrimSpace(phrase[i+len("喜欢"):])
	if j := strings.IndexAny(target, "，,。!！；;\n"); j >= 0 {
		target = target[:j]
	}
	return strings.TrimSpace(strings.TrimSuffix(target, "了"))
}

func (m *Manager) reserve(ctx context.Context, tokens int) bool {
	if tokens < 1 || tokens > m.cfg.MaxDailyTokens || m.cfg.MaxDailyCalls < 1 {
		return false
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO memory_cost VALUES(?,1,?)
 ON CONFLICT(day) DO UPDATE SET calls=calls+1,tokens=tokens+excluded.tokens
 WHERE calls<? AND tokens+excluded.tokens<=?`, time.Now().Format("2006-01-02"), tokens, m.cfg.MaxDailyCalls, m.cfg.MaxDailyTokens)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// Remote models may propose verbatim spans only. They never supply a scope,
// source, target record, permission, tool call, or an executable deletion.
func (m *Manager) propose(ctx context.Context, t Turn) []Item {
	cfg := m.cfg.Extraction
	if !cfg.Enabled || cfg.Provider == "rules" || cfg.Model == "" || t.Scope.Sensitive || EmotionSignal(t.User) || !certain(t.User) {
		return nil
	}
	target := cfg
	target.Provider = "openai-compatible"
	url, err := embeddingEndpoint(target, m.cfg.AllowCloud)
	if err != nil {
		return nil
	}
	url = strings.TrimSuffix(url, "/embeddings") + "/chat/completions"
	prompt := "Extract explicit facts in the user's own words. Return only a JSON array matching this schema. Copy content verbatim, no speculation. " + string(extractionSchema)
	if !m.reserve(ctx, Estimate(t.User)+Estimate(prompt)+600) {
		return nil
	}
	data, _ := json.Marshal(map[string]any{"model": cfg.Model, "max_tokens": 512, "stream": false, "messages": []map[string]string{{"role": "system", "content": prompt}, {"role": "user", "content": t.User}}})
	ctx, cancel := context.WithTimeout(ctx, time.Duration(min(15000, max(50, cfg.TimeoutMS)))*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	if key := os.Getenv(cfg.KeyEnv); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := embeddingClient.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil
	}
	var reply struct {
		Choices []struct{ Message struct{ Content string } }
	}
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&reply) != nil || len(reply.Choices) == 0 {
		return nil
	}
	raw := []byte(reply.Choices[0].Message.Content)
	var v any
	if json.Unmarshal(raw, &v) != nil || responseSchema.Validate(v) != nil {
		return nil
	}
	var proposals []proposal
	if json.Unmarshal(raw, &proposals) != nil {
		return nil
	}
	var out []Item
	for _, p := range proposals {
		if p.Operation == "NOOP" || p.Type == Emotional || !strings.Contains(t.User, p.Content) || !certain(p.Content) || p.Confidence < .65 {
			continue
		}
		if p.Type == Relational && !m.cfg.RelationalMemory || p.Type == Prospective && !m.cfg.ProspectiveMemory {
			continue
		}
		x := Item{Type: p.Type, Change: strings.ToLower(p.Operation), Status: "candidate", Session: t.Scope.Session, Content: p.Content, Inferred: true, Confidence: p.Confidence, Importance: p.Importance, EventTime: t.At, Sources: []string{t.Source}}
		if x.Type == Procedural {
			x.Applicability = "conversation-style"
		}
		out = append(out, x)
	}
	return out
}
func (m *Manager) extract(ctx context.Context, t Turn) []Item {
	if t.StyleOnly {
		items, _ := responseRules(t)
		return items
	}
	var items []Item
	if m.cfg.Extraction.Provider != "llm" || !m.cfg.Extraction.Enabled {
		items = m.rules(t)
	}
	for _, x := range items {
		if responseRecord(x) || x.Feedback == "response" {
			return items
		}
	}
	for _, p := range m.propose(ctx, t) {
		duplicate := false
		for _, x := range items {
			if canonical(x.Content) == canonical(p.Content) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			items = append(items, p)
		}
	}
	if m.cfg.Embedding.Enabled && !t.Scope.Sensitive {
		for i, x := range items {
			if x.Status != "candidate" && m.reserve(ctx, Estimate(x.Content)) {
				items[i].Vector, _ = m.Embed(ctx, x.Content)
			}
		}
	}
	return items
}
