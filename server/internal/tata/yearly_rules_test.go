package tata

import (
	"encoding/json"
	"strings"
	"testing"

	"tata/server/internal/readingflow"
)

func yearlyFixture() (houses, seasons []drawnCard) {
	for i, pos := range yearlyHousePositions {
		def, ok := cardByID(i)
		if !ok {
			panic("house card")
		}
		houses = append(houses, drawnCard{
			Position: pos.Index, PositionName: pos.Name,
			CardID: def.ID, Name: def.Name, Orientation: "upright",
		})
	}
	for i, pos := range yearlySeasonPositions {
		def, ok := cardByID(20 + i)
		if !ok {
			panic("season card")
		}
		ori := "reversed"
		if i%2 == 0 {
			ori = "upright"
		}
		seasons = append(seasons, drawnCard{
			Position: pos.Index, PositionName: pos.Name,
			CardID: def.ID, Name: def.Name, Orientation: ori,
		})
	}
	return houses, seasons
}

func TestValidateYearlyCards(t *testing.T) {
	houses, seasons := yearlyFixture()
	if err := validateYearlyCards(mustJSON(houses), mustJSON(seasons)); err != nil {
		t.Fatal(err)
	}
	short := houses[:11]
	if err := validateYearlyCards(mustJSON(short), mustJSON(seasons)); err == nil || !strings.Contains(err.Error(), "不完整") {
		t.Fatalf("short houses: %v", err)
	}
	bad := append([]drawnCard(nil), houses...)
	bad[0].Name = "魔术师"
	if err := validateYearlyCards(mustJSON(bad), mustJSON(seasons)); err == nil || !strings.Contains(err.Error(), "异常") {
		t.Fatalf("name mismatch: %v", err)
	}
	bad = append([]drawnCard(nil), houses...)
	bad[3].Orientation = ""
	if err := validateYearlyCards(mustJSON(bad), mustJSON(seasons)); err == nil || !strings.Contains(err.Error(), "正逆位") {
		t.Fatalf("orientation: %v", err)
	}
	bad = append([]drawnCard(nil), houses...)
	bad[1].PositionName = "自我"
	if err := validateYearlyCards(mustJSON(bad), mustJSON(seasons)); err == nil || !strings.Contains(err.Error(), "牌位") {
		t.Fatalf("binding: %v", err)
	}
	shared := append([]drawnCard(nil), seasons...)
	shared[0].CardID = houses[0].CardID
	shared[0].Name = houses[0].Name
	if err := validateYearlyCards(mustJSON(houses), mustJSON(shared)); err != nil {
		t.Fatalf("same card in both spreads: %v", err)
	}
	dup := append([]drawnCard(nil), seasons...)
	dup[1].CardID = dup[0].CardID
	dup[1].Name = dup[0].Name
	if err := validateYearlyCards(mustJSON(houses), mustJSON(dup)); err == nil || !strings.Contains(err.Error(), "异常") {
		t.Fatalf("duplicate inside seasons: %v", err)
	}
}

func TestParseYearlyModelMatchesDraw(t *testing.T) {
	houses, seasons := yearlyFixture()
	raw, ok := demoYearlyReply(buildYearlyPrompt(2026, mustJSON(houses), mustJSON(seasons)))
	if !ok {
		t.Fatal("demo reply")
	}
	detail, err := parseYearlyModel(raw, houses, seasons)
	if err != nil {
		t.Fatal(err)
	}
	if detail.ThemeTitle != "在变化中，找到平衡" || detail.OverviewTitle != "" || len(detail.Keywords) != 3 || len(detail.Letter) != 2 || detail.LetterTitle != "写给这一年的你" {
		t.Fatalf("%#v", detail)
	}
	if detail.Houses[9].ThemeTitle != "深耕积累，稳步成长" || detail.Houses[9].Opportunity == "" || detail.Houses[9].SecondReading != "" || detail.Houses[0].Opportunity != "" {
		t.Fatalf("palace: %#v %#v", detail.Houses[9], detail.Houses[0])
	}
	if detail.Seasons[0].ActionAdvice == "" || len(detail.Seasons[0].Related) != 1 || detail.Seasons[0].Related[0] != 10 || len(detail.Advice) != 0 {
		t.Fatalf("season: %#v advice=%#v", detail.Seasons[0], detail.Advice)
	}
	if _, err := parseYearlyModel(raw, houses[:11], seasons); err == nil {
		t.Fatal("short houses should fail")
	}
}

func TestParseYearlyAcceptsStringLetterAndTrimsLongLine(t *testing.T) {
	houses, seasons := yearlyFixture()
	raw, ok := demoYearlyReply(buildYearlyPrompt(2026, mustJSON(houses), mustJSON(seasons)))
	if !ok {
		t.Fatal("demo reply")
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	rows := doc["palaces"].([]any)
	rows[1].(map[string]any)["main_reading"] = exactRunes(20) + "物质安全感可能波动。宜把观念和实际投入分开看。" + exactRunes(42)
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := parseYearlyModel(string(body), houses, seasons)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Letter) != 2 || strings.Contains(detail.Letter[0], "\n") || strings.Contains(detail.Letter[1], "\n") {
		t.Fatalf("letter: %#v", detail.Letter)
	}
	if got := detail.Houses[1].MainReading; !strings.Contains(got, "物质安全感可能波动") || !strings.Contains(got, "分开看") {
		t.Fatalf("reading: %q", got)
	}
}

func TestBuildYearlyPromptUsesCardsNotBirth(t *testing.T) {
	houses, seasons := yearlyFixture()
	prompt := buildYearlyPrompt(2026, mustJSON(houses), mustJSON(seasons))
	for _, want := range []string{"年份：2026", "十二宫", "四季", "自我", "不得写成疾病诊断", "1–3月", "潜意识", "冬", "card_id=0", "愚者"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q\n%s", want, prompt)
		}
	}
	for _, banned := range []string{"出生日期", "出生时间", "出生地点", "性别"} {
		if strings.Contains(prompt, banned) {
			t.Fatalf("prompt includes %q", banned)
		}
	}
	system := readingflow.YearlySystem()
	if strings.Contains(system, "整体叙事式解读") {
		t.Fatalf("yearly system still uses short narrative form")
	}
	if !strings.Contains(system, "不以字数作为生成目标") || !strings.Contains(system, "opportunity_challenge") || !strings.Contains(system, "letter_content") || !strings.Contains(system, "不要输出 overview_title") {
		t.Fatal("yearly system missing 1.3 rules")
	}
	if strings.Contains(system, "8–14 个汉字为宜") || strings.Contains(system, "建议 150–220 字") {
		t.Fatal("yearly system still sets a length band")
	}
	if strings.Contains(system, "必须正好两段") || strings.Contains(system, "不能多也不能少") {
		t.Fatal("yearly system still rejects length as a hard rule")
	}
}

func TestYearlyAcceptsSuggestedLengthMiss(t *testing.T) {
	houses, seasons := yearlyFixture()
	raw, ok := demoYearlyReply(buildYearlyPrompt(2026, mustJSON(houses), mustJSON(seasons)))
	if !ok {
		t.Fatal("demo reply")
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	doc["annual_theme_title"] = "沉淀中重塑秩序"
	doc["annual_overview"] = "这一年先看清已经松动的部分，再决定把力气放在哪里。"
	doc["letter_content"] = "这一年不必急着推倒重来。"
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := parseYearlyModel(string(body), houses, seasons)
	if err != nil {
		t.Fatal(err)
	}
	if detail.ThemeTitle != "沉淀中重塑秩序" || strings.Contains(detail.ThemeBody, "\n") || len(detail.Letter) != 1 {
		t.Fatalf("%#v", detail)
	}
	if len(yearlyDeliveryIssues(detail)) == 0 {
		t.Fatal("one-paragraph overview should be split")
	}
}
