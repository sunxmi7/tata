package tata

import (
	"context"
	"strings"
	"testing"
)

func TestOutputLanguageInstruction(t *testing.T) {
	en := outputLanguageInstruction("en")
	if !strings.Contains(en, "输出语言：en") || !strings.Contains(en, "Write the user-visible text in English.") {
		t.Fatalf("en instruction: %s", en)
	}
	hant := outputLanguageInstruction("zh-Hant")
	if !strings.Contains(hant, "模型书写语言：zh-Hans") || !strings.Contains(hant, "你先写规范简体") {
		t.Fatalf("hant instruction: %s", hant)
	}
	sys := withOutputLanguage("规则", "ja")
	if !strings.Contains(sys, "ユーザーに見せる本文は日本語で書く。") {
		t.Fatalf("ja system: %s", sys)
	}
	if withOutputLanguage(sys, "en") != sys {
		t.Fatal("language instruction must not be appended twice")
	}
}

func TestParseOutputLang(t *testing.T) {
	prompt := "SYSTEM:\n规则" + outputLanguageInstruction("ko") + "\nUSER:\n问题"
	if got := parseOutputLang(prompt); got != "ko" {
		t.Fatalf("parse lang=%s", got)
	}
	if got := parseOutputLang("没有语言标记"); got != defaultAppLanguage {
		t.Fatalf("default lang=%s", got)
	}
}

func TestTraditionalGeneratedText(t *testing.T) {
	if got := toTraditional("关系与选择"); got != "關係與選擇" {
		t.Fatalf("traditional=%s", got)
	}
	if got := finalizeGeneratedText("zh-Hant", "这个月还没有抽过牌"); !strings.Contains(got, "這") {
		t.Fatalf("hant finalize=%s", got)
	}
	if got := finalizeGeneratedText("en", "Keep the original."); got != "Keep the original." {
		t.Fatalf("en finalize=%s", got)
	}
}

func TestMonthlyQuoteBoundsByLang(t *testing.T) {
	min, max := monthlyQuoteBounds("zh-Hans")
	if min != 18 || max != 55 {
		t.Fatalf("zh bounds %d %d", min, max)
	}
	min, max = monthlyQuoteBounds("en")
	if min != 40 || max != 280 {
		t.Fatalf("en bounds %d %d", min, max)
	}
	if _, ok := acceptMonthlyQuote("Say what you need clearly, then decide the next step.", "", nil, "en"); !ok {
		t.Fatal("english demo quote should pass")
	}
	if _, ok := acceptMonthlyQuote("把需要说清楚，再决定下一步该怎么走。", "", nil, "zh-Hans"); !ok {
		t.Fatal("chinese demo quote should pass")
	}
}

func TestSeasonCitesPalaceByLanguage(t *testing.T) {
	if !seasonCitesPalace("See house 10 before acting.") {
		t.Fatal("english house citation")
	}
	if !seasonCitesPalace("第10ハウスの流れを見る。") {
		t.Fatal("japanese house citation")
	}
	if !seasonCitesPalace("10하우스의 흐름을 본다.") {
		t.Fatal("korean house citation")
	}
	if seasonCitesPalace("This season is for finishing what already started.") {
		t.Fatal("plain english season text")
	}
}

func TestDemoYearlyFollowsLanguage(t *testing.T) {
	raw, ok := demoYearlyDocument()
	if !ok {
		t.Fatal("demo yearly document")
	}
	en := demoYearlyForLang(raw, "en")
	if strings.Contains(en, "在变化中") || !strings.Contains(en, `"season":"春"`) {
		t.Fatalf("english demo yearly: %s", en[:min(240, len(en))])
	}
	stripped := en
	for _, season := range []string{"春", "夏", "秋", "冬"} {
		stripped = strings.ReplaceAll(stripped, `"season":"`+season+`"`, `"season":"S"`)
	}
	if hasHan(stripped) {
		t.Fatalf("english demo yearly still has Chinese: %s", stripped[:min(400, len(stripped))])
	}
	hant := demoYearlyForLang(raw, "zh-Hant")
	if !strings.Contains(hant, "變化") && !strings.Contains(hant, "這一年") {
		t.Fatalf("traditional demo yearly: %s", hant[:min(240, len(hant))])
	}
}

func TestDemoInterpretFollowsLanguage(t *testing.T) {
	prompt := "问题：最近的感情运势怎么样？\n牌面：愚者"
	en := demoInterpretReply("en", prompt)
	if strings.Contains(en, "感情") || strings.Contains(en, "愚者") || !strings.Contains(en, "Demo reading") {
		t.Fatalf("english demo interpret: %s", en)
	}
	ja := demoInterpretReply("ja", prompt)
	if strings.Contains(ja, "感情") || !strings.Contains(ja, "デモ解読") {
		t.Fatalf("japanese demo interpret: %s", ja)
	}
	hans := demoInterpretReply("zh-Hans", prompt)
	if !strings.Contains(hans, "演示解读") || !strings.Contains(hans, prompt) {
		t.Fatalf("chinese demo interpret: %s", hans)
	}
}

func TestCardGlossaryIncludesPositions(t *testing.T) {
	raw := `[{"name":"愚者","position_name":"过去"},{"name":"魔术师","position_name":"现在"}]`
	en := (*App)(nil).cardGlossaryBlock(context.Background(), "en", raw)
	if !strings.Contains(en, "愚者 → The Fool") {
		t.Fatalf("english card glossary: %s", en)
	}
	if !strings.Contains(en, "过去 → Past") || !strings.Contains(en, "现在 → Present") {
		t.Fatalf("english position glossary: %s", en)
	}
	if got := (*App)(nil).cardGlossaryBlock(context.Background(), "zh-Hans", raw); got != "" {
		t.Fatalf("hans glossary should stay empty: %s", got)
	}
}

func TestPresetsForLanguageSkipMissingCatalog(t *testing.T) {
	ctx := ctxWithAppLanguage(context.Background(), "en")
	kept := presetsForLanguage(ctx, []presetRow{
		{body: "最近的我，最需要关注什么？"},
		{body: "这句没有进词表的预设"},
	})
	if len(kept) != 1 || kept[0].body != "最近的我，最需要关注什么？" {
		t.Fatalf("kept=%#v", kept)
	}
}
