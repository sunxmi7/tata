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
	if detail.ThemeTitle != "在变化中，找到平衡" || len(detail.Keywords) != 3 || len(detail.Letter) != 2 {
		t.Fatalf("%#v", detail)
	}
	if detail.Energy.CardID != houses[0].CardID || detail.Energy.Name != houses[0].Name || detail.Energy.Orientation != houses[0].Orientation {
		t.Fatalf("energy: %#v", detail.Energy)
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
	doc["letter"] = "这一年不必急着推倒重来，更值得留意已经不再有益的僵持。\n信任感不是一次建立的，从一件可验证的小事开始。"
	rows := doc["houses"].([]any)
	rows[1].(map[string]any)["summary"] = "对金钱与资源的管理易受情绪牵动，物质安全感可能波动，需把观念与投入分开审视。"
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := parseYearlyModel(string(body), houses, seasons)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Letter) != 2 || strings.Contains(detail.Letter[0], "\n") {
		t.Fatalf("letter: %#v", detail.Letter)
	}
	if got := detail.Houses[1].Summary; runeLen(got) > 36 || !strings.Contains(got, "物质安全感可能波动") || strings.Contains(got, "分开审视") {
		t.Fatalf("summary: %q (%d)", got, runeLen(got))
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
}
