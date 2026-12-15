package cognitive

import (
	"regexp"
	"strings"
)

// Keep an introducer separate from what the user actually wants remembered.
// In particular, a quoted or negated request is not a direct instruction.
func identityRememberBody(phrase string) string {
	for _, prefix := range []string{"请帮我记住", "请永远记住", "请记住", "帮我记住", "永远记住", "记住：", "remember that "} {
		if body, ok := strings.CutPrefix(phrase, prefix); ok {
			return strings.TrimLeft(body, " \t，,：:")
		}
	}
	if strings.HasPrefix(phrase, "记住我") {
		return strings.TrimPrefix(phrase, "记住")
	}
	return ""
}

// Splitting a turn at punctuation can otherwise promote the middle sentence
// of a quotation to a first-person claim by the speaker.
func identityQuoted(text, phrase string) bool {
	before, _, _ := strings.Cut(text, phrase)
	for _, pair := range [][2]string{{"“", "”"}, {"「", "」"}, {"『", "』"}, {"‘", "’"}} {
		if strings.LastIndex(before, pair[0]) > strings.LastIndex(before, pair[1]) {
			return true
		}
	}
	return strings.Count(before, `"`)%2 != 0 || strings.HasSuffix(strings.TrimSpace(before), "：") ||
		strings.HasSuffix(strings.TrimSpace(before), ":")
}

var (
	identityLead = regexp.MustCompile(`^(?:你好|大家好|更正一下|纠正一下|更正|纠正|我说错了|刚才说错了)[，,：: ]+`)
	identityName = regexp.MustCompile(`^(?:[\p{Han}]{1,4}|[\p{Han}]{1,8}(?:·[\p{Han}]{1,8}){1,3}|[A-Za-z][A-Za-z' -]{0,39})$`)
	// "叫" also means to summon, order or instruct. Favor missing a name
	// over superseding a confirmed profile with an object of that verb.
	identityAction   = regexp.MustCompile(`^(?:[了着过我你他她它您辆车]|[一两][辆份位个台]|人来|朋友|同事|大家|外卖|滴滴|出租车|网约车|司机|快递|代驾|救护车|爸爸|妈妈)|(?:来|去|回来|帮忙|了)$`)
	identityReported = regexp.MustCompile(`(?:朋友|同事|老师|同学|家人|有人|别人|他们?|她们?)(?:刚才?|总是|在|又|会|曾经|之前|说|跟我说)*[，,：: ]*$`)
)

func identitySubject(phrase string) string {
	body := identityLead.ReplaceAllString(phrase, "")
	switch {
	case strings.HasPrefix(body, "我的生日"):
		return "user.birthday"
	case strings.HasPrefix(body, "我是做"):
		return "user.work"
	}
	for _, prefix := range []string{"我的名字是", "我的姓名是", "我叫"} {
		name, ok := strings.CutPrefix(body, prefix)
		if !ok {
			continue
		}
		name = strings.TrimSpace(strings.TrimSuffix(name, "."))
		if !identityName.MatchString(name) || anyOf(name, "什么", "啥", "假的", "错的", "不是") {
			return ""
		}
		if prefix == "我叫" && identityAction.MatchString(name) {
			return ""
		}
		return "user.name"
	}
	return ""
}

func identityPlanRequest(text, phrase string) bool {
	// A negative or quoted *task* (提醒我不要迟到) is still a positive
	// request. Only evaluate the part that introduces the reminder.
	before := phrase
	for _, marker := range []string{"提醒我", "待办", "明天要", "下周要", "记得问我", "约好了"} {
		before, _, _ = strings.Cut(before, marker)
	}
	if identityQuoted(text, phrase) || strings.ContainsAny(before, "“「『\"") {
		return false
	}
	return !identityReported.MatchString(before) &&
		!anyOf(before, "别", "不必", "不用", "不要", "不需要", "无需", "取消", "不想", "禁止")
}
