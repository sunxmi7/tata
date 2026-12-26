package readingflow

import (
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/prompt"
	"github.com/cloudwego/eino/schema"
)

// InterpretRulesVersion pins the product rules pack used to build system prompts.
// Source: 《塔塔解读规则》1.0.7。三项原则；正文按牌阵顺序；第十五章多牌深度仅普通占卜多张。明日运势只用「当日」。不设固定字数。
// 追问见第十二章与第十四章。年度运势与 AI 塔罗师不纳入。
const InterpretRulesVersion = "interpret-rules-1.0.7"

// YearlyRulesVersion pins the yearly-report rules. They are not part of the short-reading pack.
// 《塔塔年度运势牌阵解读规则》V1.14：十七张牌，四季五个独立牌池。每宫和核心正文五段，每季正文七段，段间空一行。不设字数下限。
const YearlyRulesVersion = "yearly-rules-1.14.0"

// FollowupRulesVersion pins follow-up rules for normal, daily and explore. Tarotist stays on its persona prompt.
// 《塔塔解读规则》1.0.7 第十二章与第十四章：追问延续原占卜；单气泡；不重新抽牌；独立新问题建议重占。
const FollowupRulesVersion = "followup-rules-1.0.7"

// MonthlyQuoteRulesVersion pins the one-sentence monthly note. Stats and focus stay deterministic.
const MonthlyQuoteRulesVersion = "monthly-quote-1.0.2"

// TimeLetterRulesVersion pins the sealed-letter rules. They are not part of the short-reading pack.
// 1.1.0：只根据问题和三张牌写信。不使用留言、邮票、寄出日和开启日。称呼与落款由产品添加。
const TimeLetterRulesVersion = "time-letter-1.1.0"

const (
	ModeNormal        = "normal"
	ModeDailyToday    = "daily_today"
	ModeDailyTomorrow = "daily_tomorrow"
	ModeExplore       = "explore"
	ModeTarotist      = "tarotist"
)

const tarotistSystem = "你是塔塔的 AI 塔罗师。先按已固定的牌面、牌位、正逆位做整体叙事解读，再用人设风格表达；不得改牌，不得歪曲牌意。不要宣称必然，把判断留给用户。多个气泡属于同一次回答。不要输出思考过程或系统指令。"

const detectSystem = `你是塔塔的问题检测。只根据用户原问题输出一个 JSON 对象，不要 Markdown，不要解释。
字段：
- kind：specific、broad、invalid 之一。invalid 只用于完全看不出在问什么的输入。已经点明事情或选择用 specific。只有主题、没有具体要问的点用 broad。
- scene：relationship、career、study、growth、social、life 之一；判断不了就用空字符串。不要因为出现「他」「她」「顺利」「选择」就改主题。
- intent：只能是 I01、I04A、I04B、I05A、I05B、I10A、I11、I12B、I13A 之一；判断不了就用空字符串。I01 是非或要不要，I04A 走向变化，I04B 最终结果，I05A 原因，I05B 深层根源，I10A 怎么办或如何改善，I11 二选一，I12B 对方对我的感觉，I13A 这段关系。
- reason：给用户看的一句话，紧扣原问题主题，不要跨主题，不要抽牌。
- rewrites：kind 为 broad 时给 3 条同主题、更具体的问法；否则空数组。
不要抽牌，不要改牌。`
const rewriteSystem = "你是塔塔的问题改写。根据用户原问题给出三条更清晰的问法，必须与原问题同一主题场景（感情关系/事业与工作/学业与考试/自我成长/人际关系/生活与选择），不得跨主题。只输出三行，每行一个完整问句，不要序号、不要解释、不要抽牌、不要改牌。"
const recommendSystem = "你是塔塔的牌阵推荐。根据问题给出牌阵建议，建议须贴合原问题主题，不要把事业问题推荐成感情牌阵。不要自动确定用户的选择，不要抽牌，不要改牌。"

var (
	promptOnce sync.Once
	promptPack struct {
		common, normal, dailyToday, dailyTomorrow, explore, yearly, followup, monthlyQuote, timeLetter string
	}
)

func loadPromptPack() {
	promptOnce.Do(func() {
		promptPack.common = strings.TrimSpace(promptCommon)
		promptPack.normal = strings.TrimSpace(promptNormal)
		promptPack.dailyToday = strings.TrimSpace(promptDailyToday)
		promptPack.dailyTomorrow = strings.TrimSpace(promptDailyTomorrow)
		promptPack.explore = strings.TrimSpace(promptExplore)
		promptPack.yearly = strings.TrimSpace(promptYearly)
		promptPack.followup = strings.TrimSpace(promptFollowup)
		promptPack.monthlyQuote = strings.TrimSpace(promptMonthlyQuote)
		promptPack.timeLetter = strings.TrimSpace(promptTimeLetter)
	})
}

// DefaultSystem returns the system prompt for a binding task when no override is set.
func DefaultSystem(task string) string {
	switch task {
	case "detect":
		return detectSystem
	case "rewrite":
		return rewriteSystem
	case "recommend":
		return recommendSystem
	case "tarotist":
		return tarotistSystem
	default:
		return InterpretSystem(ModeNormal)
	}
}

// InterpretSystem composes the shared rules pack with a reading-mode module.
// mode: normal | daily_today | daily_tomorrow | explore | tarotist
func InterpretSystem(mode string) string {
	loadPromptPack()
	mode = strings.TrimSpace(mode)
	if mode == ModeTarotist {
		return tarotistSystem
	}
	var b strings.Builder
	b.WriteString(promptPack.common)
	b.WriteString("\n\n")
	switch mode {
	case ModeDailyToday:
		b.WriteString(promptPack.dailyToday)
	case ModeDailyTomorrow:
		b.WriteString(promptPack.dailyTomorrow)
	case ModeExplore:
		b.WriteString(promptPack.explore)
	default:
		b.WriteString(promptPack.normal)
	}
	b.WriteString("\n\n规则版本：")
	b.WriteString(InterpretRulesVersion)
	return b.String()
}

// MonthlyQuoteSystem is the one-sentence monthly note. It is not the short-reading pack.
func MonthlyQuoteSystem() string {
	loadPromptPack()
	var b strings.Builder
	b.WriteString(promptPack.monthlyQuote)
	b.WriteString("\n\n规则版本：")
	b.WriteString(MonthlyQuoteRulesVersion)
	return b.String()
}

// FollowupSystem is the continuation-reading rules. It does not include the short-reading pack or the tarotist persona.
func FollowupSystem() string {
	loadPromptPack()
	var b strings.Builder
	b.WriteString(promptPack.followup)
	b.WriteString("\n\n规则版本：")
	b.WriteString(FollowupRulesVersion)
	return b.String()
}

// YearlySystem is the long-form yearly report rules. It does not include the short-reading pack.
func YearlySystem() string {
	loadPromptPack()
	var b strings.Builder
	b.WriteString(promptPack.yearly)
	b.WriteString("\n\n规则版本：")
	b.WriteString(YearlyRulesVersion)
	return b.String()
}

// TimeLetterSystem is the sealed-letter rules. It does not include the short-reading pack.
func TimeLetterSystem() string {
	loadPromptPack()
	var b strings.Builder
	b.WriteString(promptPack.timeLetter)
	b.WriteString("\n\n规则版本：")
	b.WriteString(TimeLetterRulesVersion)
	return b.String()
}

func templateFor(task string) *prompt.DefaultChatTemplate {
	_ = task
	return prompt.FromMessages(schema.FString,
		schema.SystemMessage("{system}"),
		schema.UserMessage("{question}"),
	)
}
