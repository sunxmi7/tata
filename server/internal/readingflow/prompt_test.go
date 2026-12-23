package readingflow

import (
	"strings"
	"testing"
)

func TestInterpretSystemModes(t *testing.T) {
	normal := InterpretSystem(ModeNormal)
	today := InterpretSystem(ModeDailyToday)
	tomorrow := InterpretSystem(ModeDailyTomorrow)
	explore := InterpretSystem(ModeExplore)
	for _, text := range []string{normal, today, tomorrow, explore} {
		if !strings.Contains(text, "问题导向") || !strings.Contains(text, "整体解读") || !strings.Contains(text, InterpretRulesVersion) {
			t.Fatalf("missing common rules: %s", text[:min(80, len(text))])
		}
		if strings.Contains(text, "逐张解释后给总评") {
			t.Fatalf("old per-card summary instruction still present")
		}
		if strings.Contains(text, "P0") || strings.Contains(text, "单牌六项深度") {
			t.Fatalf("1.0.6 priority framing should be gone")
		}
	}
	if !strings.Contains(normal, "普通占卜") || !strings.Contains(normal, "整体叙事") || !strings.Contains(normal, "整体判断") {
		t.Fatalf("normal mode: %s", normal[len(normal)-200:])
	}
	if !strings.Contains(normal, "牌位优先") || !strings.Contains(normal, "不设固定字数") || !strings.Contains(normal, "结果牌") {
		t.Fatalf("normal missing 1.0.7 depth rules")
	}
	if !strings.Contains(normal, "按牌阵顺序") {
		t.Fatalf("normal should write in spread order")
	}
	if strings.Contains(normal, "感情与关系") || strings.Contains(normal, "可按主题或牌位功能组织") {
		t.Fatalf("1.0.6 question-type / theme-org framing should be gone")
	}
	if strings.Contains(normal, "2300") || strings.Contains(today, "180–300") || strings.Contains(explore, "250–400") {
		t.Fatalf("fixed length bands should be gone")
	}
	if !strings.Contains(normal, "不要每张牌都用") || !strings.Contains(tomorrow, "不写具体日期") || !strings.Contains(tomorrow, "当日") {
		t.Fatalf("missing 1.0.7 voice or tomorrow wording")
	}
	if !strings.Contains(tomorrow, "今天") || !strings.Contains(tomorrow, "明日") {
		// ban list must mention these relative words
		t.Fatalf("tomorrow missing relative-word ban list")
	}
	if !strings.Contains(today, "不套用普通占卜的多牌分析") || !strings.Contains(tomorrow, "不套用普通占卜的多牌分析") {
		t.Fatalf("daily modes missing the scope limit")
	}
	if !strings.Contains(explore, "单张牌探索") || !strings.Contains(explore, "不要套用常见牌阵的默认位置") {
		t.Fatalf("explore missing basic scope")
	}
	if !strings.Contains(explore, "不套用普通占卜第十五章") {
		t.Fatalf("explore should exclude chapter 15 multi-card depth")
	}
	if strings.Contains(explore, "才使用共用规则里的牌位优先、单牌深度和多牌关联") {
		t.Fatalf("explore should not apply normal multi-card depth pack")
	}
	if !strings.Contains(today, "今日运势") || !strings.Contains(tomorrow, "明日运势") {
		t.Fatalf("daily modes missing")
	}
	if !strings.Contains(today, "时间就是今天") || !strings.Contains(today, "不得编造用户没有提供的具体事件、人物、地点或时间") {
		t.Fatalf("today mode missing the document time boundary: %s", today[len(today)-400:])
	}
	if !strings.Contains(tomorrow, "前瞻") && !strings.Contains(tomorrow, "不得把明日运势写成今日") {
		t.Fatalf("tomorrow mode weak: %s", tomorrow[len(tomorrow)-240:])
	}
	if !strings.Contains(explore, "探索") {
		t.Fatalf("explore mode: %s", explore[len(explore)-200:])
	}
	if InterpretSystem(ModeTarotist) != tarotistSystem {
		t.Fatalf("tarotist should stay persona system")
	}
}

func TestYearlySystemIndependent(t *testing.T) {
	text := YearlySystem()
	for _, want := range []string{"十二宫", "四季", "核心", "不得建议补抽", "annual_theme_title", "opportunity_challenge", "letter_content", "不以字数作为生成目标", "正好五个自然段", "正好七个自然段", "只写一个短自然段", "写给这一年的你", "season_core", "17 张", YearlyRulesVersion} {
		if !strings.Contains(text, want) {
			t.Fatalf("yearly system missing %q", want)
		}
	}
	if strings.Contains(text, InterpretRulesVersion) || strings.Contains(text, "不得把「整体解读」和「逐张解读」拆成两个重复模块") {
		t.Fatalf("yearly system reused short-reading rules")
	}
	if strings.Contains(InterpretSystem(ModeNormal), "年度整体概览") {
		t.Fatalf("normal system picked up yearly rules")
	}
}

func TestFollowupSystemIndependent(t *testing.T) {
	text := FollowupSystem()
	for _, want := range []string{"追问", "聊天气泡", "不重新抽牌", "重新占卜", "不沿用原牌面", "一条完整的 assistant 消息", FollowupRulesVersion} {
		if !strings.Contains(text, want) {
			t.Fatalf("followup system missing %q", want)
		}
	}
	if strings.Contains(text, "[[补抽]]") {
		t.Fatalf("followup system still suggests redraw")
	}
	if strings.Contains(text, InterpretRulesVersion) || strings.Contains(text, "年度整体概览") {
		t.Fatalf("followup system reused another pack")
	}
	if strings.Contains(InterpretSystem(ModeNormal), "[[补抽]]") {
		t.Fatalf("normal system picked up followup marker")
	}
}

func TestMonthlyQuoteSystemIndependent(t *testing.T) {
	text := MonthlyQuoteSystem()
	for _, want := range []string{"月度寄语", "20 到 50 个汉字", "英、日、韩写一到两句", MonthlyQuoteRulesVersion} {
		if !strings.Contains(text, want) {
			t.Fatalf("monthly quote system missing %q", want)
		}
	}
	if strings.Contains(text, InterpretRulesVersion) || strings.Contains(text, "[[补抽]]") || strings.Contains(text, "年度整体概览") {
		t.Fatalf("monthly quote system reused another pack")
	}
}

func TestInterpretationLeakReason(t *testing.T) {
	if got := InterpretationLeakReason("今天整体偏稳，适合把精力放在具体事务上。"); got != "" {
		t.Fatalf("clean text flagged: %s", got)
	}
	if got := InterpretationLeakReason("以下仅根据给定牌面、排位与正逆位进行解读。\n今天…"); got != "internal_instruction_leak" {
		t.Fatalf("leak missed: %s", got)
	}
	if got := InterpretationLeakReason(""); got != "empty" {
		t.Fatalf("empty: %s", got)
	}
}

func TestStripInterpretationLeak(t *testing.T) {
	cleaned, ok := StripInterpretationLeak("以下仅根据给定牌面、排位与正逆位进行解读。\n今天整体偏稳，适合把精力放在具体事务上。")
	if !ok || !strings.Contains(cleaned, "今天整体偏稳") || strings.Contains(cleaned, "以下仅根据") {
		t.Fatalf("strip: ok=%v text=%q", ok, cleaned)
	}
	if reason := InterpretationLeakReason(cleaned); reason != "" {
		t.Fatalf("cleaned still leak: %s", reason)
	}
}

func TestEchoedLengthHintIsDropped(t *testing.T) {
	echoed := "篇幅参考（不要写进正文）：本次 3 张牌，约 900–1300 字。\n过去的你带着好奇上路，现在更愿意先看清脚下。"
	if got := InterpretationLeakReason(echoed); got != "internal_instruction_leak" {
		t.Fatalf("echoed length hint not flagged: %q", got)
	}
	cleaned, ok := StripInterpretationLeak(echoed)
	if !ok || strings.Contains(cleaned, "篇幅参考") || !strings.Contains(cleaned, "过去的你带着好奇上路") {
		t.Fatalf("length hint line not dropped: ok=%v text=%q", ok, cleaned)
	}
	if reason := InterpretationLeakReason(cleaned); reason != "" {
		t.Fatalf("cleaned still leak: %s", reason)
	}
	midText := "过去的你带着好奇上路。\n篇幅参考（不要写进正文）：约 180–300 字。\n现在更愿意先看清脚下。"
	cleaned, ok = StripInterpretationLeak(midText)
	if !ok || strings.Contains(cleaned, "篇幅参考") || !strings.Contains(cleaned, "现在更愿意先看清脚下") {
		t.Fatalf("mid-text length hint not dropped: ok=%v text=%q", ok, cleaned)
	}
}
