package cognitive

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Style is a scoped kind of procedural memory. The unique active subject
// index makes a correction supersede just one dimension in one context.
const responsePrefix = "response/"

type styleRule struct {
	key     string
	pattern *regexp.Regexp
}

func rule(key, pattern string) styleRule { return styleRule{key, regexp.MustCompile("(?i)" + pattern)} }

// Order matters: an explicit request for comfort wins over the topic of the
// upsetting incident. A technical request wins over generic everyday chat.
var situations = []styleRule{
	rule("support", "安慰|诉诉?苦|倾诉|倾听|哄哄|哄我|听我说|抱抱|陪陪我|心情|低落|心烦|烦心|难过|难受|委屈|崩溃|想哭|压力很大|沮丧|焦虑|伤心|不开心|好累|很累|失落|情绪|吐槽|不想说话"),
	rule("bedtime", "睡前|睡不着|晚安|要睡了|睡觉前|哄睡"),
	rule("translation", "翻译|译成|译为|中译英|英译中"),
	rule("writing", "写作|润色|作文|文案|改写|写一?(篇|封)|草拟"),
	rule("technical", "技术|代码|编程|程序|开发|软件|硬件|报错|调试|排查|故障|错误|算法|函数|编译|部署|服务器|接口|内存|线程|数据库|电路|电脑|笔记本|网页|无线网|系统崩溃|死机|蓝屏|驱动|单片机|固件|网络|路由器|变量|递归|并发|bug|python|golang|javascript|rust|linux|docker|esp32|http|tcp|sql|git|\\bgo\\b|api\\b|c\\+\\+"),
	rule("travel", "出行|旅游|行程|旅行|自驾|攻略|行李|出游"),
	rule("continuation", "后续问题|接着上次|接着上回|继续刚才|接着刚才|继续上次|接着说"),
	rule("reading", "读书|书单|小说|阅读|读物|推荐.{0,4}书"),
	rule("study", "新概念|概念|什么是|是什么意思|怎么理解|定义|学习|做题|数学|物理|英语|背单词|考试|作业|复习|讲题|知识点|讲课"),
	rule("work", "工作|汇报|周报|开会|会议|职场|办公|同事|领导|上班|任务规划"),
	rule("casual", "闲聊|闲谈|日常|平时聊|随便聊|聊天时|聊聊天|聊会儿|聊聊今天|早安|你好呀|吃什么|吃点什么"),
}

func classify(text string, rules []styleRule) string {
	for _, r := range rules {
		if r.pattern.MatchString(text) {
			return r.key
		}
	}
	return ""
}

func situation(text string) string {
	if s := classify(text, situations); s != "" {
		return s
	}
	return "general"
}

// Recognize the dimension independently from the desired value. In particular
// both "少追问" and "多追问" compete for the same slot, unlike a banned phrase.
var dimensions = []styleRule{
	rule("address", "叫我|称呼我|喊我|称我为|叫我的|用.{1,8}称呼|对我的称呼|称呼用"),
	rule("avoid", "(禁止|不要|不许|别再?|不喜欢你?|避免|不准).{0,6}(说|用|提|出现|讲|喊).{0,3}[「『‘“\"']|禁用词|禁用语"),
	rule("repeat", "重复|复读|每次都说|老一套|套话|模板|固定开场|陈词滥调|千篇一律|口头禅|省去|已.{0,4}(讲|说|解释)过|不要复述|不用复述"),
	rule("followup", "追问|反问|连环问|问问题|问我问题|一直问|少问|多问|问太多|结尾.{0,5}问|问句|问号|问一个|不停地?问|总是问|连续问|问原因|急着问|问为什么|别问|不要问|问个不停"),
	rule("advice", "建议|出主意|支招|给.{0,4}方案|备选|替代方案|主动补充|解决方案|讲道理|说教|指导我|教我做|分析对错"),
	rule("pace", "情绪停留|安静一会|让我静一静|慢慢消化|允许我|给我空间"),
	rule("support", "复述|想听你说|希望听到|安慰我|先安慰|先陪|陪着我|陪陪我|哄哄|哄一哄|哄我|抱抱|倾听|先听|听我说|听完|听着|陪着就好|共情|接住.{0,3}情绪|安抚|让我说完|默默陪"),
	rule("tone", "语气|口吻|温柔|柔和|活泼|幽默|俏皮|轻松|可爱|严肃|直白|委婉|亲切|正式一点|冷冰冰|自然一点|平和|撒娇|客气点|耐心点|温和|像朋友|表情包|emoji|表情符号"),
	rule("structure", "先.{1,30}，再|先讲|先说.{1,8}再|先介绍|先交代|先解释|先概括|先描述|用途|先总结"),
	rule("example", "举例|示例|例子|举个例|案例|样例|举一个例"),
	rule("depth", "基本概念|基础概念|逐行|逐句|一步一步|拆解|循序渐进|原理|底层|推导|深入|通俗|浅显|专业术语|大白话|小白|类比|解释.{0,5}深度|从基础|照顾新手"),
	rule("length", "简短|简洁|简明|精简|简练|精炼|详细|详尽|细致|详解|具体点|短一?点|短一些|长一?点|长一些|简单一?点|说重点|只说结论|只给结论|直接说结论|精简点|简略点|少讲一点|长篇|太长|太短|啰嗦|废话|展开|多讲|少说|多说|[一二两三四五六十百0-9]+(个字|字|句话|句|行|段)"),
	rule("format", "请只说|只介绍|只推荐|只列出|只讲|分点|分条|分步|步骤|列点|先说结论|先给结论|结论先|要点|列表|表格|流程图|条列|小标题|markdown|代码块"),
}

var (
	exampleInstruction = regexp.MustCompile("(?:先|再|多|请|少|要|后|并|用)举例子?")
	styleSplit         = regexp.MustCompile("[，,；;。！!\n]+|(?:但是|不过|而在|但)(?:在)?")
	lasting            = regexp.MustCompile("以后|今后|往后|从今|从现在|一直都|每次|永远|平时|通常|一般都|默认|始终|记住|记一下|我希望|我最想听|我想让你|我更?喜欢|我不喜欢|我偏好|我习惯|我更习惯|我讨厌|我不想你|我不希望|我需要你|更正|改成|改为|别再|不要再|不许|不准|千万别")
	oneShot            = regexp.MustCompile("这次|这一次|这回|这条|这一条|这一轮|本次|本轮|今天|今晚|暂时|临时|仅限|就这|只限|当前|现在先|这会儿|这道题|这篇|这个问题|刚才|这份|这封|本条")
	quotedSpeech       = regexp.MustCompile("别人|[他她它]们?(说|希望|喜欢|觉得|要求|让我)|朋友说|同事说|朋友喜欢|家人说|同事希望|希望[他她]的|[他她]的助手|别人家的助手|别人希望|原文|台词|(?:请|帮我|替我|麻烦你?)(?:润色|改写|翻译|转发|转告)|(?:同事|朋友|家人|室友|同学|妈妈|哥哥|姐姐|弟弟|妹妹|老师|他|她)(?:告诉我|跟我说|对我说|让我|要求我|觉得|希望|说)|举个例子|假设|转述|引用|模仿|写个故事|剧本|修改这句|翻译这句|(?:^|[:：])\\s*[「『“\"](?:请|以后|我|别|你|不要|希望)")
	addressCue         = regexp.MustCompile("^(?:麻烦|请|你|就|可以|平时|往后|平常|从此|以后都|往后都|改成|能不能|直接|还是|都|别|别再|不要|不要再|不许|改|记得|再|以后|今后|从现在起|我希望你|我喜欢你|我想让你|请你|请记住|记住|称呼方面|聊天时|日常|更正|[:：\\s])*(?:叫我|喊我|称呼我|称我为)")
	contextCue         = regexp.MustCompile("技术问题|技术类|聊技术|日常聊天|平时聊|(?:场景|方面|的时候|时)(?:[，,：: ]|请|先|要|我|别|多|少|想|不|给|希望|喜欢|尽量|简|详细|回答|温柔|说)")
	styleObject        = regexp.MustCompile("回答|回复|答复|回话|说话|聊天|长度|字数|讲解|解释|措辞|语气|表达|和我说|跟我说|跟我聊|和我聊|称呼|讲得|说得|答得|结尾|开头|开场|说重点")
	// A conditional way to respond is not a claim that the user feels this way now.
	supportCondition = regexp.MustCompile("^(?:当|在|每当|遇到|碰到|每逢)?我?(?:感到|很|有点)?(?:情绪低落|心里难受|心情低落|心情不好|心情差|不开心|难过|伤心|沮丧|委屈|焦虑|压力大|难受|失落|烦躁|想哭|低落|心烦|很累|好累)(?:的时候|时|了的时候|那会儿)")
)

// Separate unambiguous feedback from standing instructions. Different
// phrasings with the same direction share evidence, opposite ones never do.
var feedbackRules = []styleRule{
	rule("回答短一些", "^(你|你的|你刚才的|刚才的|刚才|这次的|这条|上一条|这段|这个)?(回答|回复|解释|讲得|说得|写得|答得|答案)?(还是|实在|有点|真的|说得|写得|太过|有些|也)?(太长|太啰嗦|太冗长|太多废话|啰嗦|太啰唆)(了|啦|啊)?$"),
	rule("回答详细一些", "^(你|你的|刚才的|刚才|这次的|这条|这段|这个)?(回答|回复|解释|讲得|说得|写得|答得|答案)?(还是|有点|说得|真的)?(太短|太简略|太笼统|不够详细|太简单)(了|啦|啊)?$"),
	rule("少一些追问", "^(你|你这次|刚才)?(追问太多|问得太多|问题太多|一直在追问)(了|啦|啊)?$"),
	rule("少给建议", "^(你|刚才)?(给的建议太多|建议太多|又在说教)(了|啦|啊)?$"),
	rule("语气温柔一点", "^(你|你的|刚才的)?(语气|口吻)(太凶|太生硬|太冷漠|太冷冰冰)(了|啦|啊)?$"),
}

func responseRecord(x Item) bool {
	return x.Type == Procedural && strings.HasPrefix(x.Subject, responsePrefix)
}

func styleItem(t Turn, scene, dimension, part string) Item {
	subject := responsePrefix + scene + "/" + dimension
	if dimension == "avoid" {
		// Keep separately banned expressions rather than replacing the first one.
		_, word, ok := strings.Cut(strings.TrimRight(part, "”’」』\"'"), "“")
		if !ok {
			word = part
		}
		subject += "/" + digest(word)[:16]
	}
	return Item{Type: Procedural, Subject: subject, Applicability: scene, Content: part,
		Session: t.Scope.Session, EventTime: t.At, Sources: []string{t.Source},
		Confirmed: true, Confidence: 1, Importance: .9}
}

// A comma inside a form of address or an explicitly quoted phrase is data.
// Do not silently truncate the phrase or interpret its tail as a new rule.
func styleParts(text string) []string {
	var parts []string
	start := 0
	for _, loc := range styleSplit.FindAllStringIndex(text, 48) {
		before := text[start:loc[0]]
		if strings.Count(before, "“") != strings.Count(before, "”") || strings.Count(before, "「") != strings.Count(before, "」") || strings.Count(before, "\"")%2 != 0 {
			continue
		}
		parts = append(parts, before)
		if len(parts) == 24 {
			return nil
		}
		start = loc[1]
	}
	parts = append(parts, text[start:])
	// Keep an ordered explanation as one preference. Reversing the order
	// then replaces the previous instruction atomically.
	joined := parts[:0]
	for _, p := range parts {
		n := len(joined)
		if n > 0 && strings.HasPrefix(strings.TrimSpace(p), "再") && anyOf(joined[n-1], "先讲", "先举例", "先解释", "先说", "先给", "先介绍", "先列") && anyOf(p, "讲", "说", "解释", "举例", "介绍", "说明", "补充", "展开", "分析", "推导") {
			joined[n-1] += "，" + p
			continue
		}
		joined = append(joined, p)
	}
	return joined
}

// Only bounded style clauses may become enduring preferences. The ordinary
// extractor still handles personal facts such as "我喜欢温柔的猫".
func responseRules(t Turn) ([]Item, bool) {
	text := strings.TrimSpace(t.User)
	if len(text) > 4096 || !certain(exampleInstruction.ReplaceAllString(text, "给个例子")) || quotedSpeech.MatchString(text) || strings.ContainsAny(text, "<>\x00`") {
		return nil, false
	}
	var out []Item
	scene := "general"
	persist, temporary, directed := false, false, false
	var condition string
	recognized := false
	for _, part := range styleParts(text) {
		part = strings.TrimSpace(part)
		if part == "" || utf8.RuneCountInString(part) > 80 {
			continue
		}
		if normalized := classify(part, feedbackRules); normalized != "" {
			if temporary || oneShot.MatchString(text) {
				recognized = true
				continue
			}
			out = append(out, Item{Type: Recent, Content: normalized, Feedback: "response", Applicability: scene, Keywords: []string{"feedback"}, Session: t.Scope.Session,
				EventTime: t.At, Sources: []string{t.Source}, Subject: "feedback/" + scene + "/" + classify(normalized, dimensions) + "/" + digest(normalized)[:12], Importance: .45, Confidence: .85})
			recognized = true
			continue
		}
		if oneShot.MatchString(part) {
			temporary = true
		}
		if styleObject.MatchString(part) {
			directed = true
		}
		if lasting.MatchString(part) {
			persist = true
		}
		// Identify a scenario from its cue, not from the action ("先听我说").
		if next := situation(part); next != "general" && (scene == "general" || anyOf(part, "时", "方面", "问题", "场景", "如果", "关于", "的时候")) {
			scene = next
		}
		if anyOf(part, "平时", "平常", "其他时候", "一般情况下", "无论什么") && !anyOf(part, "聊天", "闲聊") {
			scene = "general"
		}
		if strings.HasSuffix(part, "时") {
			condition = part
			continue
		}
		dim := classify(part, dimensions)
		if dim == "" {
			continue
		}
		if dim == "address" && !addressCue.MatchString(part) && !anyOf(part, "称呼我", "称我为", "称呼用", "叫我的") {
			continue
		}
		direct := directed || dim == "address" || dim == "avoid" || dim == "followup" || dim == "repeat" ||
			dim == "advice" || dim == "support" || anyOf(part, "请你", "希望你", "喜欢你", "你能", "你要", "你说", "你先", "你讲", "你用", "跟我", "对我", "和我", "少用", "不要用", "别用")
		conditional := scene != "general" && (condition != "" || contextCue.MatchString(text))
		if scene == "support" && anyOf(part, "安慰时", "倾诉时") {
			conditional = true
		}
		if dim == "advice" && anyOf(part, "给我建议", "给我出主意") && !persist && condition == "" && !anyOf(part, "不要", "别", "少", "多", "只", "不想", "不用") {
			continue
		}
		if dim == "support" && condition != "" {
			scene = "support"
		}
		if !direct && !conditional && !(persist && anyOf(part, "不要", "少用", "多用", "别再", "不准", "先给", "先说", "你能", "请用", "请说", "请多", "请少")) {
			continue
		}
		if anyOf(part, "我以前", "我曾经", "帮我叫", "让我喊", "叫我起来", "叫我起", "叫我帮", "帮我转告", "请帮我转达", "发给我", "我的工作", "过去我", "我朋友", "我同事", "让他", "让她", "让我叫", "他叫我", "她叫我", "别人叫我", "叫我起床", "叫我吃饭", "叫我去", "提醒我", "帮我写", "给我写", "帮我翻译", "翻译成", "这句话", "你觉得", "我的猫", "我的狗") {
			continue
		}
		recognized = true
		if temporary || (!persist && !conditional && !addressCue.MatchString(part) && !anyOf(part, "请不要", "不要总", "别总", "尽量", "别一直", "不喜欢", "不要每次", "不要主动", "禁止")) {
			continue
		}
		if len(out) < 10 {
			if condition != "" && anyOf(condition, "只有", "除非", "仅在", "只在", "仅当", "直到", "问你", "主动要求", "需要建议") && utf8.RuneCountInString(condition+part) < 80 {
				part = condition + "，" + part
			}
			out = append(out, styleItem(t, scene, dim, part))
		}
	}
	return out, recognized
}

// Only a general conditional ("我难过时...") can describe a response style.
// A report of an actual feeling, even after "请记住", stays out of the queue.
func neutralStyle(text string) (string, bool) {
	if len(text) > 4096 || !certain(text) || oneShot.MatchString(text) || quotedSpeech.MatchString(text) {
		return "", false
	}
	parts := styleParts(text)
	replaced := false
	for i, v := range parts {
		if !EmotionSignal(v) {
			continue
		}
		v = strings.TrimSpace(v)
		for _, prefix := range []string{"请记住", "以后", "今后"} {
			v = strings.TrimLeft(strings.TrimPrefix(v, prefix), " ：:")
		}
		if !supportCondition.MatchString(v) {
			return "", false
		}
		parts[i] = supportCondition.ReplaceAllString(v, "安慰时")
		replaced = true
	}
	clean := strings.Join(parts, "，")
	if !replaced || EmotionSignal(clean) {
		return "", false
	}
	items, _ := responseRules(Turn{User: clean})
	for _, x := range items {
		if responseRecord(x) && x.Applicability == "support" {
			return clean, true
		}
	}
	return "", false
}
