package tata

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type questionKind string

const (
	questionInvalid  questionKind = "invalid"
	questionSpecific questionKind = "specific"
	questionBroad    questionKind = "broad"
)

type questionDetectResult struct {
	Kind       questionKind
	Normalized string
	TimeScope  string
	Scenes     []string
	DetectText string
	Locked     bool // true when explore theme_key forced the scene
}

type presetRow struct {
	body, category, scene string
}

var reTimeScope = regexp.MustCompile(`(?i)(\d{1,2}\s*月|今年|明年|本月|这个月|下个月|最近|这几天|这周|本周|下周|这三个月|接下来三个月|接下来\s*\d+\s*个?月|未来一年|半年|年底)`)

// Primary theme words. Matched first; once any primary scene hits, generic words are ignored.
var scenePrimaryKeywords = []struct {
	scene string
	words []string
}{
	{"career", []string{"工作", "事业", "职场", "升职", "加薪", "跳槽", "面试", "老板", "同事", "创业", "项目", "业绩", "裁员", "求职", "职业", "上班", "加班", "绩效", "生意", "客户", "合同"}},
	{"study", []string{"学业", "考试", "学习", "功课", "作业", "考研", "高考", "留学", "成绩", "论文", "学校", "老师", "开学", "学期"}},
	{"relationship", []string{"感情", "恋爱", "分手", "复合", "相亲", "暗恋", "喜欢的人", "男友", "女友", "男朋友", "女朋友", "对象", "伴侣", "结婚", "婚姻", "桃花", "前任", "这段关系", "恋爱关系", "和他", "跟他", "对他", "和她", "跟她", "对她", "和TA", "跟TA", "对TA", "TA对"}},
	{"social", []string{"人际", "朋友", "社交", "同事关系", "家人", "父母", "亲戚", "闺蜜", "兄弟", "室友"}},
	{"growth", []string{"自我成长", "疗愈", "自信", "内耗", "自我价值"}},
	{"life", []string{"买房", "搬家", "理财", "财运", "财富", "金钱", "健康", "出行"}},
}

// Generic words only apply when no primary scene was found.
// 「顺利」归事业；「运势」等泛词在已有明确主题时不再落到 life/growth。
var sceneGenericKeywords = []struct {
	scene string
	words []string
}{
	{"career", []string{"顺利"}},
	{"life", []string{"运势", "生活", "选择", "日常"}},
	{"growth", []string{"自我", "成长", "心态", "情绪", "焦虑", "迷茫", "动力", "习惯"}},
}

func normalizeQuestion(raw string) string {
	q := strings.TrimSpace(raw)
	if q == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(q))
	prevSpace := false
	prevPunct := rune(0)
	for _, r := range q {
		switch {
		case unicode.IsSpace(r):
			if !prevSpace && b.Len() > 0 {
				b.WriteRune(' ')
				prevSpace = true
			}
			prevPunct = 0
		case strings.ContainsRune(`。！？!?；;，,、：:…·~～`, r):
			if prevPunct == r {
				continue
			}
			b.WriteRune(r)
			prevPunct = r
			prevSpace = false
		default:
			b.WriteRune(r)
			prevPunct = 0
			prevSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

func isInvalidQuestion(q string) bool {
	if q == "" {
		return true
	}
	hasLetter := false
	hasDigit := false
	for _, r := range q {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasLetter && !hasDigit {
		return true
	}
	if !hasLetter && hasDigit {
		return true
	}
	compact := strings.ReplaceAll(q, " ", "")
	runes := []rune(compact)
	if len(runes) >= 4 {
		allSame := true
		for i := 1; i < len(runes); i++ {
			if runes[i] != runes[0] {
				allSame = false
				break
			}
		}
		if allSame {
			return true
		}
	}
	return false
}

func isSpecificQuestion(q string) bool {
	specificHints := []string{
		"要不要", "该不该", "应不应该", "能不能", "会不会", "能否", "可不可以", "有没有可能",
		"选a还是b", "选A还是B", "选一还是", "还是选", "选哪个", "哪个更好", "二选一",
		"接受这份", "辞掉", "辞职", "跳槽吗", "分手吗", "复合吗",
		"通过吗", "成功吗", "顺利吗", "适合吗", "联系我吗", "表白吗",
		"对我什么感觉", "对我是什么感觉", "对我的感觉", "对我的态度", "怎么看我", "怎么想我",
		"真实态度", "心里怎么想", "什么感觉",
		"如何提升", "怎么提升", "该如何提升", "如何改善", "怎么改善", "该怎么办", "怎么办",
		"有没有新工作", "会有新的工作机会", "有没有机会",
		"该买吗", "要不要买", "该不该买",
		"过去现在未来", "过去·现在·未来", "发展趋势", "会怎样",
	}
	lower := strings.ToLower(q)
	for _, h := range specificHints {
		if strings.Contains(lower, strings.ToLower(h)) {
			return true
		}
	}
	if strings.Contains(q, "还是") && (strings.Contains(q, "还是选") || strings.Contains(q, "还是去") || strings.Contains(q, "还是留") || strings.Contains(q, "还是继续") || strings.Contains(q, "还是换")) {
		return true
	}
	// Yes/no style: clear ask ending with 吗/麼 and a decision verb.
	trimmed := strings.TrimRight(q, "？?！!。．.、 ")
	if strings.HasSuffix(trimmed, "吗") || strings.HasSuffix(trimmed, "麼") || strings.HasSuffix(trimmed, "么") {
		if containsAny(q, "会", "能", "该", "要", "适合", "应该", "可以", "愿意", "想", "敢", "值得", "联系", "表白", "分手", "复合", "接受", "去", "留", "买", "换", "表白") {
			return true
		}
	}
	return isDirectedAsk(q)
}

// isDirectedAsk treats a question as specific when it already names the ask,
// matching the preset bank and the explore quick-question bank.
// A bare topic or a short fortune phrase stays broad: "工作", "最近事业运势", "最近运势如何".
func isDirectedAsk(q string) bool {
	n := utf8.RuneCountInString(q)
	if n >= 6 && containsAny(q,
		"什么", "哪些", "哪个", "哪种", "哪里", "哪儿", "哪一", "哪方面",
		"为什么", "为何", "是否", "是不是", "有没有",
	) {
		return true
	}
	// 怎么/怎样/如何 also cover 怎么样. Length keeps "最近运势如何" broad.
	// 无论如何 is not an interrogative.
	if n >= 8 && containsAny(strings.ReplaceAll(q, "无论如何", ""), "怎么", "怎样", "如何") {
		return true
	}
	if n >= 8 && strings.Contains(q, "还是") && !strings.Contains(q, "还是不是") {
		return true
	}
	trimmed := strings.TrimRight(q, "？?！!。．.、 ")
	if utf8.RuneCountInString(trimmed) >= 8 && (strings.HasSuffix(trimmed, "吗") || strings.HasSuffix(trimmed, "麼") || strings.HasSuffix(trimmed, "么")) {
		return true
	}
	return false
}

func matchSceneKeywords(q string, table []struct {
	scene string
	words []string
}) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range table {
		for _, w := range item.words {
			if strings.Contains(q, w) {
				if !seen[item.scene] {
					seen[item.scene] = true
					out = append(out, item.scene)
				}
				break
			}
		}
	}
	return out
}

func detectScenes(q string) []string {
	primary := matchSceneKeywords(q, scenePrimaryKeywords)
	if len(primary) > 0 {
		return primary
	}
	return matchSceneKeywords(q, sceneGenericKeywords)
}

func detectTimeScope(q string) string {
	m := reTimeScope.FindString(q)
	return strings.TrimSpace(m)
}

func localizedDetectText(ctx context.Context, det questionDetectResult) string {
	return localizeServerText(ctx, det.DetectText)
}

// presetsForLanguage drops preset rewrites that have no catalog line for this App language.
// A missing translation must not leak the Chinese preset into a non-Chinese screen.
func presetsForLanguage(ctx context.Context, presets []presetRow) []presetRow {
	lang := AppLanguageFromContext(ctx)
	if lang == defaultAppLanguage || len(presets) == 0 {
		return presets
	}
	out := make([]presetRow, 0, len(presets))
	for _, item := range presets {
		if catalogGet(lang, item.body) == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func detectQuestion(raw string) questionDetectResult {
	normalized := normalizeQuestion(raw)
	res := questionDetectResult{Normalized: normalized, TimeScope: detectTimeScope(normalized), Scenes: detectScenes(normalized)}
	if isInvalidQuestion(normalized) {
		res.Kind = questionInvalid
		res.DetectText = "这个问题还看不出你想问什么。请用一句话写出你关心的事情或选择，再试一次。"
		return res
	}
	if isSpecificQuestion(normalized) {
		res.Kind = questionSpecific
		res.DetectText = "你的问题已经足够具体，可以直接进入选阵占卜。"
		return res
	}
	res.Kind = questionBroad
	res.DetectText = broadDetectText(res)
	return res
}

func broadDetectText(res questionDetectResult) string {
	switch {
	case res.TimeScope != "" && len(res.Scenes) > 0:
		return "你的问题偏宽泛。已保留「" + res.TimeScope + "」这个时间范围，建议先明确更具体的方向，解读会更聚焦。"
	case len(res.Scenes) == 1:
		title := sceneTitle(res.Scenes[0])
		return "你的问题偏宽泛，目前主要落在「" + title + "」。明确更具体的子方向，可以帮助解读更聚焦。"
	case len(res.Scenes) > 1:
		return "你的问题同时涉及多个方向。建议先选一个最想问清的主题，解读会更具体。"
	default:
		return "你的问题涉及的范围比较广，明确你最关注的方向，可以帮助解读更聚焦，也更容易获得具体的建议。"
	}
}

func sceneTitle(scene string) string {
	for _, d := range presetSceneDefs {
		if d.scene == scene {
			return d.title
		}
	}
	return scene
}

// acceptExploreQuestion keeps only gibberish and incomprehensible input.
// A readable explore question is not judged as too broad.
func acceptExploreQuestion(det questionDetectResult) questionDetectResult {
	if det.Kind == questionInvalid {
		return det
	}
	det.Kind = questionSpecific
	det.Scenes = nil
	det.TimeScope = ""
	det.Locked = true
	det.DetectText = "这个问题可以用来解读。"
	return det
}

// exploreThemeToScene maps explore theme_key onto preset_questions.scene.
// Moment themes (yes_or_no / either_or) have no 六类 scene lock.
func exploreThemeToScene(themeKey string) string {
	switch strings.TrimSpace(themeKey) {
	case "relationship", "communication":
		return "relationship"
	case "career":
		return "career"
	case "study":
		return "study"
	case "interpersonal":
		return "social"
	case "inner":
		return "growth"
	case "shopping", "outfit", "wellbeing":
		return "life"
	default:
		return ""
	}
}

func applyExploreThemeLock(det questionDetectResult, themeKey string) questionDetectResult {
	scene := exploreThemeToScene(themeKey)
	if scene == "" {
		return det
	}
	det.Scenes = []string{scene}
	det.Locked = true
	if det.Kind == questionBroad {
		det.DetectText = broadDetectText(det)
	}
	return det
}

// questionNeedsModel reports whether the local lexicon is too weak to trust.
// Obvious invalid input and a single clear theme-plus-intent stay local.
func questionNeedsModel(q string, det questionDetectResult, intent string) bool {
	if det.Kind == questionInvalid || det.Locked {
		return false
	}
	if len(det.Scenes) > 1 || intentFromBarePronoun(q, intent) || sceneIsGenericOnly(q, det.Scenes) {
		return true
	}
	if det.Kind == questionSpecific && intent == "" {
		return true
	}
	if det.Kind == questionBroad && len(det.Scenes) == 0 {
		return true
	}
	return false
}

func sceneIsGenericOnly(q string, scenes []string) bool {
	if len(scenes) != 1 {
		return false
	}
	return len(matchSceneKeywords(q, scenePrimaryKeywords)) == 0
}

func intentFromBarePronoun(q, intent string) bool {
	if intent != "I13A" {
		return false
	}
	if len(matchSceneKeywords(q, scenePrimaryKeywords)) > 0 {
		return false
	}
	return containsAny(q, "他", "她")
}

// sceneUncertain reports whether local lexicon could not pin a single theme.
func sceneUncertain(det questionDetectResult) bool {
	if det.Locked {
		return false
	}
	return len(det.Scenes) != 1
}

func refineBroadSuggestions(det questionDetectResult, presets []presetRow) []presetRow {
	const want = 3
	out := make([]presetRow, 0, want)
	seen := map[string]bool{}
	add := func(body, category, scene string) {
		body = strings.TrimSpace(body)
		if body == "" || seen[body] || len(out) >= want {
			return
		}
		seen[body] = true
		if category == "" {
			category = sceneTitle(scene)
		}
		out = append(out, presetRow{body: body, category: category, scene: scene})
	}

	// Stick to detected/locked scenes. Only fall back to a mixed default when the
	// input has no theme keywords at all — never pad a career ask with relationship.
	knownScenes := len(det.Scenes) > 0
	scenes := det.Scenes
	if !knownScenes {
		scenes = []string{"relationship", "career", "life"}
	}
	sceneSet := map[string]bool{}
	for _, s := range scenes {
		sceneSet[s] = true
	}

	if det.TimeScope != "" {
		templates := map[string]string{
			"relationship": det.TimeScope + "的感情运势怎么样？",
			"career":       det.TimeScope + "的工作运势怎么样？",
			"study":        det.TimeScope + "的学业运势怎么样？",
			"growth":       det.TimeScope + "我在自我成长上最该关注什么？",
			"social":       det.TimeScope + "的人际运势怎么样？",
			"life":         det.TimeScope + "的整体运势怎么样？",
		}
		for _, scene := range scenes {
			if t, ok := templates[scene]; ok {
				add(t, sceneTitle(scene), scene)
			}
		}
	}

	for _, p := range presets {
		if len(out) >= want {
			break
		}
		if !sceneSet[p.scene] {
			continue
		}
		add(p.body, p.category, p.scene)
	}
	return out
}
