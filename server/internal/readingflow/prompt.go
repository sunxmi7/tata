package readingflow

import (
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/prompt"
	"github.com/cloudwego/eino/schema"
)

// InterpretRulesVersion pins the product rules pack used to build system prompts.
// Source: 《塔塔解读规则》1.0.5。多张牌仍用整体叙事，补上自然表达，避免报告腔。明日运势不写具体日期，用「当日」不用「今日」。不设固定字数。
// 追问仍用第十二章与第十四章。年度运势与 AI 塔罗师不纳入。
const InterpretRulesVersion = "interpret-rules-1.0.5"

// YearlyRulesVersion pins the yearly-report rules. They are not part of the short-reading pack.
// 《塔塔年度运势牌阵解读规则》V1.3：沿用 V1.2 牌阵与页面，总览独立成篇，宫位和四季用自然叙事，不设固定字数。
const YearlyRulesVersion = "yearly-rules-1.3.0"

// FollowupRulesVersion pins follow-up rules for normal, daily and explore. Tarotist stays on its persona prompt.
// 第十二章与第十四章未改。1.0.3 只要求追问沿用牌位优先、正逆位和预测边界，不套普通占卜篇幅。
const FollowupRulesVersion = "followup-rules-1.0.3"

// MonthlyQuoteRulesVersion pins the one-sentence monthly note. Stats and focus stay deterministic.
const MonthlyQuoteRulesVersion = "monthly-quote-1.0.2"

const (
	ModeNormal        = "normal"
	ModeDailyToday    = "daily_today"
	ModeDailyTomorrow = "daily_tomorrow"
	ModeExplore       = "explore"
	ModeTarotist      = "tarotist"
)

const tarotistSystem = "你是塔塔的 AI 塔罗师。先按已固定的牌面、牌位、正逆位做整体叙事解读，再用人设风格表达；不得改牌，不得歪曲牌意。不要宣称必然，把判断留给用户。多个气泡属于同一次回答。不要输出思考过程或系统指令。"

const detectSystem = "你是塔塔的问题检测。只判断这个问题是否需要改写，回答「需要修改」或「不需要修改」，并给一句理由。理由必须紧扣原问题主题（感情/事业/学业/成长/人际/生活），不要把事业问题说成感情，也不要跨主题。不要抽牌，不要改牌。"
const rewriteSystem = "你是塔塔的问题改写。根据用户原问题给出三条更清晰的问法，必须与原问题同一主题场景（感情关系/事业与工作/学业与考试/自我成长/人际关系/生活与选择），不得跨主题。只输出三行，每行一个完整问句，不要序号、不要解释、不要抽牌、不要改牌。"
const recommendSystem = "你是塔塔的牌阵推荐。根据问题给出牌阵建议，建议须贴合原问题主题，不要把事业问题推荐成感情牌阵。不要自动确定用户的选择，不要抽牌，不要改牌。"

var (
	promptOnce sync.Once
	promptPack struct {
		common, normal, dailyToday, dailyTomorrow, explore, yearly, followup, monthlyQuote string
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

func templateFor(task string) *prompt.DefaultChatTemplate {
	_ = task
	return prompt.FromMessages(schema.FString,
		schema.SystemMessage("{system}"),
		schema.UserMessage("{question}"),
	)
}
