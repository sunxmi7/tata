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
	seasonIDs := []int{22, 36, 50, 64, 21}
	for i, pos := range yearlySeasonPositions {
		def, ok := cardByID(seasonIDs[i])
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
	sharedHouses := append([]drawnCard(nil), houses...)
	wand, _ := cardByID(22)
	sharedHouses[0].CardID = wand.ID
	sharedHouses[0].Name = wand.Name
	shared := append([]drawnCard(nil), seasons...)
	if err := validateYearlyCards(mustJSON(sharedHouses), mustJSON(shared)); err != nil {
		t.Fatalf("same card in both spreads: %v", err)
	}
	crossed := append([]drawnCard(nil), seasons...)
	fool, _ := cardByID(0)
	crossed[0].CardID = fool.ID
	crossed[0].Name = fool.Name
	if err := validateYearlyCards(mustJSON(houses), mustJSON(crossed)); err == nil || !strings.Contains(err.Error(), "权杖") {
		t.Fatalf("cross pool: %v", err)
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
	if detail.ThemeTitle != "在变化中，找到平衡" || detail.OverviewTitle == "" || detail.MainlineQuote == "" || len(detail.Keywords) != 3 || len(detail.Letter) != 1 || detail.LetterTitle != "写给这一年的你" {
		t.Fatalf("%#v", detail)
	}
	if !yearlyPalaceKeywordsOK(detail.Houses[0].PalaceKeywords) || detail.SeasonCore.CoreKeyword != "定调" || len(detail.Seasons) != 4 || detail.Seasons[0].PhaseKeyword != "试探" {
		t.Fatalf("v1.12 fields: %#v %#v %#v", detail.Houses[0], detail.SeasonCore, detail.Seasons[0])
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
	if len(detail.Letter) != 1 || strings.Contains(detail.Letter[0], "\n") {
		t.Fatalf("letter: %#v", detail.Letter)
	}
	if got := detail.Houses[1].MainReading; !strings.Contains(got, "物质安全感可能波动") || !strings.Contains(got, "分开看") {
		t.Fatalf("reading: %q", got)
	}
}

func TestBuildYearlyPromptUsesCardsNotBirth(t *testing.T) {
	houses, seasons := yearlyFixture()
	prompt := buildYearlyPrompt(2026, mustJSON(houses), mustJSON(seasons))
	for _, want := range []string{"年份：2026", "十二宫", "四季", "自我", "不得写成疾病诊断", "1–3月", "潜意识", "冬", "核心", "全年主轴", "card_id=0", "愚者", "card_pool=wands_14", "card_pool=major_22"} {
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
	if !strings.Contains(system, "不以字数作为生成目标") || !strings.Contains(system, "正好五个自然段") || !strings.Contains(system, "正好七个自然段") || !strings.Contains(system, "只写一个短自然段") || !strings.Contains(system, "overview_title") || !strings.Contains(system, "season_core") || !strings.Contains(system, "17 张") || !strings.Contains(system, "V1.14") || !strings.Contains(system, "权杖") {
		t.Fatal("yearly system missing 1.14 rules")
	}
	if strings.Contains(system, "8–14 个汉字为宜") || strings.Contains(system, "建议 150–220 字") {
		t.Fatal("yearly system still sets a length band")
	}
	if strings.Contains(system, "必须正好两段") || strings.Contains(system, "不能多也不能少") {
		t.Fatal("yearly system still rejects length as a hard rule")
	}
}

func TestYearlyPalaceKeywordsNeedThreeOrFourChars(t *testing.T) {
	if yearlyPalaceKeywordsOK([]string{"静观", "自持"}) {
		t.Fatal("two-character palace keywords should fail")
	}
	if yearlyPalaceKeywordsOK([]string{"根基已稳", "自我确认", "多余"}) {
		t.Fatal("three palace keywords should fail")
	}
	if !yearlyPalaceKeywordsOK([]string{"稳住节奏", "看下一步"}) {
		t.Fatal("3 to 4 character palace keywords should pass")
	}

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
	rows[1].(map[string]any)["palace_keywords"] = []string{"静观", "自持"}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseYearlyModel(string(body), houses, seasons); err == nil {
		t.Fatal("short palace keywords should fail parse")
	}

	palace := yearlyPalaceDoc{
		Number: 1, Title: "先看清自己再出发", Main: blankParas(5),
		PalaceKeywords: []string{"静观", "自持"},
	}
	rawPalace, err := json.Marshal(map[string]any{"palaces": []yearlyPalaceDoc{palace}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := onePalace(string(rawPalace), 1); err == nil || !strings.Contains(err.Error(), "3 到 4 字") {
		t.Fatalf("onePalace short keywords: %v", err)
	}
	palace.PalaceKeywords = []string{"稳住节奏", "看下一步"}
	rawPalace, err = json.Marshal(map[string]any{"palaces": []yearlyPalaceDoc{palace}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := onePalace(string(rawPalace), 1); err != nil {
		t.Fatal(err)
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

func TestAcceptYearlyClientCards(t *testing.T) {
	raw := mustJSON([]yearlyClientCard{
		{Number: 68, Position: 4, Orientation: "reversed"},
		{Number: 37, Position: 2, Orientation: "reversed"},
		{Number: 23, Position: 1, Orientation: "upright"},
		{Number: 51, Position: 3, Orientation: "upright"},
		{Number: 22, Position: 5, Orientation: "upright"},
	})
	got, err := acceptYearlyClientCards(json.RawMessage(raw), yearlySeasonPositions)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[0].Name != "权杖王牌" || got[0].Orientation != "upright" || got[0].PositionName != "春" || got[0].Number != 23 {
		t.Fatalf("spring: %#v", got[0])
	}
	if got[1].Name != "圣杯王牌" || got[1].CardID != 36 || got[1].Orientation != "reversed" || got[1].PositionName != "夏" {
		t.Fatalf("summer: %#v", got[1])
	}
	if got[2].Name != "宝剑王牌" || got[2].Orientation != "upright" || got[2].PositionName != "秋" {
		t.Fatalf("autumn: %#v", got[2])
	}
	if got[3].Name != "星币四" || got[3].Orientation != "reversed" || got[3].PositionName != "冬" {
		t.Fatalf("winter: %#v", got[3])
	}
	if got[4].Name != "世界" || got[4].Orientation != "upright" || got[4].PositionName != "核心" {
		t.Fatalf("core: %#v", got[4])
	}
	prompt := buildYearlyPrompt(2026, mustJSON(yearlyFixtureHouses()), mustJSON(got))
	if !strings.Contains(prompt, "圣杯王牌 逆位") || !strings.Contains(prompt, "星币四 逆位") || !strings.Contains(prompt, "权杖王牌 正位") {
		t.Fatalf("prompt dropped orientation: %s", prompt)
	}

	cases := []struct {
		name string
		raw  string
		code string
	}{
		{"count", `[{"number":1,"position":1,"orientation":"upright"}]`, "yearly_cards_count"},
		{"number", `[{"number":0,"position":1,"orientation":"upright"},{"number":2,"position":2,"orientation":"upright"},{"number":3,"position":3,"orientation":"upright"},{"number":4,"position":4,"orientation":"upright"},{"number":5,"position":5,"orientation":"upright"}]`, "yearly_cards_number"},
		{"duplicate", `[{"number":1,"position":1,"orientation":"upright"},{"number":1,"position":2,"orientation":"reversed"},{"number":3,"position":3,"orientation":"upright"},{"number":4,"position":4,"orientation":"upright"},{"number":5,"position":5,"orientation":"upright"}]`, "yearly_cards_duplicate"},
		{"position", `[{"number":1,"position":1,"orientation":"upright"},{"number":2,"position":2,"orientation":"upright"},{"number":3,"position":2,"orientation":"upright"},{"number":4,"position":4,"orientation":"upright"},{"number":5,"position":5,"orientation":"upright"}]`, "yearly_cards_position"},
		{"orientation", `[{"number":1,"position":1,"orientation":"sideways"},{"number":2,"position":2,"orientation":"upright"},{"number":3,"position":3,"orientation":"upright"},{"number":4,"position":4,"orientation":"upright"},{"number":5,"position":5,"orientation":"upright"}]`, "yearly_cards_orientation"},
		{"json", `{"number":1}`, "yearly_cards_invalid"},
		{"pool", `[{"number":1,"position":1,"orientation":"upright"},{"number":37,"position":2,"orientation":"upright"},{"number":51,"position":3,"orientation":"upright"},{"number":65,"position":4,"orientation":"upright"},{"number":22,"position":5,"orientation":"upright"}]`, "yearly_cards_pool"},
	}
	for _, tc := range cases {
		_, err := acceptYearlyClientCards(json.RawMessage(tc.raw), yearlySeasonPositions)
		be, ok := err.(*bizError)
		if !ok || be.code != tc.code {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
}

func yearlyFixtureHouses() []drawnCard {
	houses, _ := yearlyFixture()
	return houses
}

func TestDecideYearlyClientCards(t *testing.T) {
	submitted, err := acceptYearlyClientCards(json.RawMessage(mustJSON([]yearlyClientCard{
		{Number: 23, Position: 1, Orientation: "upright"},
		{Number: 37, Position: 2, Orientation: "reversed"},
		{Number: 51, Position: 3, Orientation: "upright"},
		{Number: 68, Position: 4, Orientation: "reversed"},
		{Number: 22, Position: 5, Orientation: "upright"},
	})), yearlySeasonPositions)
	if err != nil {
		t.Fatal(err)
	}
	save, err := decideYearlyClientCards("domains", nil, submitted)
	if err != nil || !save {
		t.Fatalf("empty: save=%v %v", save, err)
	}
	save, err = decideYearlyClientCards("domains", submitted, submitted)
	if err != nil || save {
		t.Fatalf("same: save=%v %v", save, err)
	}
	other := append([]drawnCard(nil), submitted...)
	other[3].Orientation = "upright"
	save, err = decideYearlyClientCards("domains", submitted, other)
	be, ok := err.(*bizError)
	if save || !ok || be.code != "yearly_cards_fixed" {
		t.Fatalf("fixed: save=%v %v", save, err)
	}
	partial := submitted[:2]
	save, err = decideYearlyClientCards("domains", partial, submitted)
	if err != nil || !save {
		t.Fatalf("continue: save=%v %v", save, err)
	}
	conflict := append([]drawnCard(nil), partial...)
	conflict[0].Orientation = "reversed"
	_, err = decideYearlyClientCards("domains", conflict, submitted)
	be, ok = err.(*bizError)
	if !ok || be.code != "yearly_cards_partial" {
		t.Fatalf("partial: %v", err)
	}
}
