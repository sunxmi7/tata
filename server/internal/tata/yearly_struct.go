package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// yearlyDetail is the generated report the design screens render.
// Card faces stay on the draw record. This object only adds the words.
type yearlyDetail struct {
	ThemeTitle    string       `json:"theme_title"`
	ThemeSubtitle string       `json:"theme_subtitle,omitempty"`
	OverviewTitle string       `json:"overview_title,omitempty"`
	ThemeBody     string       `json:"theme_body"`
	Keywords      []string     `json:"keywords"`
	MainlineQuote string       `json:"mainline_quote,omitempty"`
	Houses        []yearlyLine `json:"houses"`
	Seasons       []yearlyLine `json:"seasons"`
	SeasonCore    yearlyLine   `json:"season_core,omitempty"`
	Advice        []string     `json:"advice,omitempty"`
	LetterTitle   string       `json:"letter_title,omitempty"`
	Letter        []string     `json:"letter"`
	ShareSummary  string       `json:"share_summary,omitempty"`
	ShareBlessing string       `json:"share_blessing,omitempty"`
	Energy        yearlyEnergy `json:"energy,omitempty"`
}

type yearlyLine struct {
	Position       int      `json:"position"`
	Summary        string   `json:"summary,omitempty"`
	ThemeTitle     string   `json:"theme_title,omitempty"`
	MainReading    string   `json:"main_reading,omitempty"`
	SecondReading  string   `json:"second_reading,omitempty"`
	Opportunity    string   `json:"opportunity_challenge,omitempty"`
	ActionAdvice   string   `json:"action_advice,omitempty"`
	Related        []int    `json:"related_palaces,omitempty"`
	PalaceKeywords []string `json:"palace_keywords,omitempty"`
	PhaseKeyword   string   `json:"phase_keyword,omitempty"`
	CoreKeyword    string   `json:"core_keyword,omitempty"`
}

type yearlyEnergy struct {
	CardID      int      `json:"card_id"`
	Name        string   `json:"name"`
	Orientation string   `json:"orientation"`
	Keywords    []string `json:"keywords"`
}

func parseYearlyModel(raw string, houses, seasons []drawnCard) (yearlyDetail, error) {
	body := extractJSONObject(raw)
	if body == "" {
		return yearlyDetail{}, fmt.Errorf("不是 JSON")
	}
	var in struct {
		ThemeTitle       string              `json:"annual_theme_title"`
		Subtitle         string              `json:"annual_subtitle"`
		Keywords         []string            `json:"annual_keywords"`
		OverviewTitle    string              `json:"overview_title"`
		Overview         string              `json:"annual_overview"`
		MainlineQuote    string              `json:"mainline_quote"`
		Palaces          []yearlyPalaceInput `json:"palaces"`
		Seasons          []yearlySeasonInput `json:"seasons"`
		SeasonCore       yearlyCoreInput     `json:"season_core"`
		LetterTitle      string              `json:"letter_title"`
		LetterContent    string              `json:"letter_content"`
		LetterParagraphs []string            `json:"letter_paragraphs"`
	}
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		return yearlyDetail{}, fmt.Errorf("JSON 无法解析")
	}
	detail := yearlyDetail{
		ThemeTitle:    strings.TrimSpace(in.ThemeTitle),
		ThemeSubtitle: strings.TrimSpace(in.Subtitle),
		OverviewTitle: strings.TrimSpace(in.OverviewTitle),
		ThemeBody:     strings.TrimSpace(in.Overview),
		Keywords:      trimWords(in.Keywords),
		MainlineQuote: strings.TrimSpace(in.MainlineQuote),
		LetterTitle:   "写给这一年的你",
		Letter:        yearlyLetter(in.LetterContent, in.LetterParagraphs),
	}
	if detail.ThemeTitle == "" {
		return yearlyDetail{}, fmt.Errorf("年度主题为空")
	}
	if detail.ThemeSubtitle == "" {
		return yearlyDetail{}, fmt.Errorf("年度副标题为空")
	}
	if detail.ThemeBody == "" {
		return yearlyDetail{}, fmt.Errorf("总览正文为空")
	}
	if len(detail.Keywords) != 3 {
		return yearlyDetail{}, fmt.Errorf("关键词")
	}
	if len(detail.Letter) == 0 {
		return yearlyDetail{}, fmt.Errorf("寄语为空")
	}
	palaces, err := yearlyPalaces(in.Palaces, houses)
	if err != nil {
		return yearlyDetail{}, err
	}
	seasonCards := seasons
	if len(seasons) == yearlySeasonNeed {
		seasonCards = seasons[:yearlySeasonLegacy]
		core, err := yearlyCoreLine(in.SeasonCore, seasons[yearlySeasonNeed-1])
		if err != nil {
			return yearlyDetail{}, err
		}
		detail.SeasonCore = core
	}
	seasonLines, advice, err := yearlySeasons(in.Seasons, seasonCards)
	if err != nil {
		return yearlyDetail{}, err
	}
	detail.Houses = palaces
	detail.Seasons = seasonLines
	detail.Advice = advice
	detail.ShareSummary = detail.ThemeSubtitle
	detail.ShareBlessing = strings.TrimSpace(strings.Join(detail.Letter, ""))
	return detail, nil
}

// yearlyDeliveryIssues reports the V1.14 checks the backend must make.
// Each palace and the core card are five paragraphs. Each season is seven.
func yearlyDeliveryIssues(detail yearlyDetail) []string {
	var issues []string
	if !strings.Contains(detail.ThemeBody, "\n") {
		issues = append(issues, "总览需要按观点自然分段")
	}
	if len(detail.Letter) > 1 {
		issues = append(issues, "寄语只留一个短自然段")
	}
	for _, line := range detail.Houses {
		if n := len(bodyParagraphs(line.MainReading)); n != 5 {
			issues = append(issues, fmt.Sprintf("第%d宫正文是 %d 段，必须正好五段", line.Position, n))
		}
		if detail.SeasonCore.MainReading != "" || len(line.PalaceKeywords) != 0 {
			if !yearlyPalaceKeywordsOK(line.PalaceKeywords) {
				issues = append(issues, fmt.Sprintf("第%d宫关键词必须是两个 3 到 4 字短词", line.Position))
			}
		}
	}
	if detail.SeasonCore.MainReading != "" {
		if n := len(bodyParagraphs(detail.SeasonCore.MainReading)); n != 5 {
			issues = append(issues, fmt.Sprintf("核心正文是 %d 段，必须正好五段", n))
		}
		if seasonCitesPalace(detail.SeasonCore.ThemeTitle + detail.SeasonCore.MainReading + detail.SeasonCore.ActionAdvice) {
			issues = append(issues, "核心正文写了宫位来源，不要出现宫位编号或宫名")
		}
	}
	for _, line := range detail.Seasons {
		body := line.ThemeTitle + line.MainReading + line.Opportunity + line.ActionAdvice
		if n := len(bodyParagraphs(line.MainReading)); n != 7 {
			issues = append(issues, fmt.Sprintf("%s正文是 %d 段，必须正好七段", seasonName(line.Position), n))
		}
		if seasonCitesPalace(body) {
			issues = append(issues, seasonName(line.Position)+"正文写了宫位来源，不要出现宫位编号或宫名")
		}
		if yearlyFixedPhaseKeyword(line.PhaseKeyword) {
			issues = append(issues, seasonName(line.Position)+"阶段词不能套用固定四季顺序")
		}
	}
	return issues
}

func yearlyFixedPhaseKeyword(word string) bool {
	switch strings.TrimSpace(word) {
	case "启动", "流动", "收束", "沉淀":
		return true
	default:
		return false
	}
}

// bodyParagraphs splits a body on blank lines. A single newline stays inside one paragraph.
func bodyParagraphs(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(text, "\n\n") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func seasonName(position int) string {
	switch position {
	case 1:
		return "春"
	case 2:
		return "夏"
	case 3:
		return "秋"
	case 4:
		return "冬"
	case 5:
		return "核心"
	default:
		return fmt.Sprintf("第%d季", position)
	}
}

func seasonCitesPalace(text string) bool {
	if strings.Contains(text, "十二宫") || strings.Contains(text, "宫位") {
		return true
	}
	for _, name := range []string{"自我", "财富", "沟通", "家庭", "创造", "日常", "伴侣", "深层", "远行", "事业", "社群", "潜意识"} {
		if strings.Contains(text, name+"宫") {
			return true
		}
	}
	lower := strings.ToLower(text)
	for _, name := range []string{
		"house 1", "house 2", "house 3", "house 4", "house 5", "house 6",
		"house 7", "house 8", "house 9", "house 10", "house 11", "house 12",
		"1st house", "2nd house", "3rd house", "4th house", "5th house", "6th house",
		"7th house", "8th house", "9th house", "10th house", "11th house", "12th house",
		"self house", "wealth house", "communication house", "home house", "creativity house",
		"daily house", "partnership house", "depth house", "travel house", "career house",
		"community house", "unconscious house",
		"第1ハウス", "第2ハウス", "第3ハウス", "第4ハウス", "第5ハウス", "第6ハウス",
		"第7ハウス", "第8ハウス", "第9ハウス", "第10ハウス", "第11ハウス", "第12ハウス",
		"1ハウス", "12ハウス",
		"1하우스", "2하우스", "3하우스", "4하우스", "5하우스", "6하우스",
		"7하우스", "8하우스", "9하우스", "10하우스", "11하우스", "12하우스",
	} {
		if strings.Contains(lower, name) {
			return true
		}
	}
	return strings.Contains(text, "第") && strings.Contains(text, "宫")
}

type yearlyPalaceInput struct {
	Number         int      `json:"palace_number"`
	ThemeTitle     string   `json:"theme_title"`
	Main           string   `json:"main_reading"`
	Second         string   `json:"second_reading"`
	Opportunity    string   `json:"opportunity_challenge"`
	Action         string   `json:"action_advice"`
	PalaceKeywords []string `json:"palace_keywords"`
}

type yearlySeasonInput struct {
	Season       string `json:"season"`
	ThemeTitle   string `json:"theme_title"`
	Main         string `json:"main_reading"`
	Opportunity  string `json:"opportunity_challenge"`
	Action       string `json:"action_advice"`
	Related      []int  `json:"related_palaces"`
	PhaseKeyword string `json:"phase_keyword"`
}

type yearlyCoreInput struct {
	PositionName string `json:"position_name"`
	CoreKeyword  string `json:"core_keyword"`
	ThemeTitle   string `json:"theme_title"`
	Main         string `json:"main_reading"`
	Action       string `json:"action_advice"`
	Related      []int  `json:"related_palaces"`
}

func yearlyPalaces(in []yearlyPalaceInput, cards []drawnCard) ([]yearlyLine, error) {
	if len(in) != len(cards) {
		return nil, fmt.Errorf("张数")
	}
	lines := make([]yearlyLine, len(cards))
	for i, card := range cards {
		item := in[i]
		if item.Number != card.Position {
			return nil, fmt.Errorf("牌位")
		}
		line, err := yearlySection(fmt.Sprintf("第%d宫", card.Position), item.ThemeTitle, []string{item.Main})
		if err != nil {
			return nil, err
		}
		line.Position = card.Position
		line.PalaceKeywords = trimWords(item.PalaceKeywords)
		if len(line.PalaceKeywords) != 0 && !yearlyPalaceKeywordsOK(line.PalaceKeywords) {
			return nil, fmt.Errorf("关键词")
		}
		applyYearlyExtras(&line, item.Second, item.Opportunity, item.Action)
		lines[i] = line
	}
	return lines, nil
}

func yearlySeasons(in []yearlySeasonInput, cards []drawnCard) ([]yearlyLine, []string, error) {
	if len(in) != len(cards) {
		return nil, nil, fmt.Errorf("张数")
	}
	lines := make([]yearlyLine, len(cards))
	advice := make([]string, 0, len(cards))
	for i, card := range cards {
		item := in[i]
		if strings.TrimSpace(item.Season) != strings.TrimSpace(card.PositionName) {
			return nil, nil, fmt.Errorf("牌位")
		}
		related, err := cleanRelatedPalaces(item.Related)
		if err != nil {
			return nil, nil, err
		}
		line, err := yearlySection(strings.TrimSpace(item.Season), item.ThemeTitle, []string{item.Main})
		if err != nil {
			return nil, nil, err
		}
		line.Position = card.Position
		line.Related = related
		line.PhaseKeyword = strings.TrimSpace(item.PhaseKeyword)
		applyYearlyExtras(&line, "", item.Opportunity, item.Action)
		lines[i] = line
	}
	return lines, advice, nil
}

func yearlyCoreLine(in yearlyCoreInput, card drawnCard) (yearlyLine, error) {
	name := strings.TrimSpace(in.PositionName)
	if name == "" {
		name = "核心"
	}
	if name != "核心" || strings.TrimSpace(card.PositionName) != "核心" {
		return yearlyLine{}, fmt.Errorf("牌位")
	}
	related, err := cleanRelatedPalaces(in.Related)
	if err != nil {
		return yearlyLine{}, err
	}
	line, err := yearlySection("核心", in.ThemeTitle, []string{in.Main})
	if err != nil {
		return yearlyLine{}, err
	}
	line.Position = card.Position
	line.Related = related
	line.CoreKeyword = strings.TrimSpace(in.CoreKeyword)
	applyYearlyExtras(&line, "", "", in.Action)
	return line, nil
}

// applyYearlyExtras keeps a legacy second paragraph only when the V1.3 fields are empty.
// Opportunity and advice stay off the report-level advice list; the card readings carry them.
func applyYearlyExtras(line *yearlyLine, second, opportunity, action string) {
	opportunity = strings.TrimSpace(opportunity)
	action = strings.TrimSpace(action)
	line.Opportunity = opportunity
	line.ActionAdvice = action
	if opportunity == "" && action == "" {
		line.SecondReading = strings.TrimSpace(second)
	}
}

func yearlyLetter(content string, paragraphs []string) []string {
	if text := strings.TrimSpace(content); text != "" {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		return trimWords(strings.Split(text, "\n"))
	}
	return trimWords(paragraphs)
}

func yearlySection(label, title string, parts []string) (yearlyLine, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return yearlyLine{}, fmt.Errorf("%s标题为空", label)
	}
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		return yearlyLine{}, fmt.Errorf("%s正文为空", label)
	}
	line := yearlyLine{ThemeTitle: title, Summary: strings.TrimSpace(parts[0]), MainReading: strings.TrimSpace(parts[0])}
	if len(parts) > 1 {
		line.SecondReading = strings.TrimSpace(parts[1])
	}
	return line, nil
}

func cleanRelatedPalaces(raw []int) ([]int, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(raw))
	for _, n := range raw {
		if n < 1 || n > 12 || seen[n] {
			return nil, fmt.Errorf("关联宫位")
		}
		seen[n] = true
		out = append(out, n)
	}
	return out, nil
}

func appendParagraphs(dst []string, text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, part := range strings.Split(text, "\n") {
		part = strings.TrimSpace(part)
		if part != "" {
			dst = append(dst, part)
		}
	}
	return dst
}

func decodeYearlyDetail(raw string) (yearlyDetail, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "{") {
		return yearlyDetail{}, false
	}
	var detail yearlyDetail
	if json.Unmarshal([]byte(raw), &detail) != nil || strings.TrimSpace(detail.ThemeTitle) == "" {
		return yearlyDetail{}, false
	}
	return detail, true
}

func extractJSONObject(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSuffix(raw, "```")
	i := strings.Index(raw, "{")
	j := strings.LastIndex(raw, "}")
	if i < 0 || j <= i {
		return ""
	}
	return raw[i : j+1]
}

// yearlyPalaceKeywordsOK checks V1.14 palace_keywords: exactly two words, each 3 to 4 characters.
func yearlyPalaceKeywordsOK(words []string) bool {
	words = trimWords(words)
	if len(words) != 2 {
		return false
	}
	for _, word := range words {
		n := utf8.RuneCountInString(word)
		if n < 3 || n > 4 {
			return false
		}
	}
	return true
}

func trimWords(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func seasonFace(name string) (en, months string, ok bool) {
	switch name {
	case "春":
		return "SPRING", "1–3月", true
	case "夏":
		return "SUMMER", "4–6月", true
	case "秋":
		return "AUTUMN", "7–9月", true
	case "冬":
		return "WINTER", "10–12月", true
	case "核心":
		return "CORE", "", true
	default:
		return "", "", false
	}
}

func cardPosition(card map[string]any) int {
	switch v := card["position"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		return 0
	}
}

func applyYearlyDetail(_ context.Context, houses, seasons []map[string]any, detail yearlyDetail, ok bool) {
	if !ok {
		return
	}
	attachYearlyLines(houses, detail.Houses, true)
	attachYearlyLines(seasons, detail.Seasons, false)
	if detail.SeasonCore.Position != 0 {
		attachYearlyLines(seasons, []yearlyLine{detail.SeasonCore}, false)
	}
}

func attachYearlyLines(cards []map[string]any, lines []yearlyLine, house bool) {
	byPos := map[int]yearlyLine{}
	for _, line := range lines {
		byPos[line.Position] = line
	}
	for _, card := range cards {
		line, ok := byPos[cardPosition(card)]
		if !ok {
			continue
		}
		if line.Summary != "" {
			card["summary"] = line.Summary
		}
		if line.ThemeTitle != "" {
			card["theme_title"] = line.ThemeTitle
		}
		if line.MainReading != "" {
			card["main_reading"] = line.MainReading
		}
		if line.SecondReading != "" {
			card["second_reading"] = line.SecondReading
		}
		readings := make([]string, 0, 4)
		if line.MainReading != "" {
			readings = appendParagraphs(readings, line.MainReading)
		} else if line.Summary != "" {
			readings = appendParagraphs(readings, line.Summary)
		}
		if line.SecondReading != "" {
			readings = appendParagraphs(readings, line.SecondReading)
		}
		readings = appendParagraphs(readings, line.Opportunity)
		readings = appendParagraphs(readings, line.ActionAdvice)
		if len(readings) > 0 {
			card["readings"] = readings
		}
		if house && (line.MainReading != "" || line.SecondReading != "") {
			if name, _ := card["position_name"].(string); name != "" {
				card["section_label"] = name + "运势解析"
			}
		}
		if line.Opportunity != "" {
			card["opportunity_challenge"] = line.Opportunity
		}
		if line.ActionAdvice != "" {
			card["action_advice"] = line.ActionAdvice
		}
		if len(line.Related) > 0 {
			card["related_palaces"] = line.Related
		}
		if len(line.PalaceKeywords) > 0 {
			card["palace_keywords"] = line.PalaceKeywords
		}
		if line.PhaseKeyword != "" {
			card["phase_keyword"] = line.PhaseKeyword
		}
		if line.CoreKeyword != "" {
			card["core_keyword"] = line.CoreKeyword
		}
	}
}

func yearlyIntro(ctx context.Context, year int) map[string]any {
	y := fmt.Sprintf("%d", year)
	return map[string]any{
		"pages": []map[string]any{
			{
				"key":      "seal",
				"kicker":   y + " · ANNUAL TAROT",
				"title":    T(ctx, "新的一年，\n从一张牌开始"),
				"subtitle": T(ctx, "用塔罗，看这一年的前行方向"),
				"chip":     T(ctx, "这一年，你想先看清什么？"),
			},
			{
				"key":      "contents",
				"kicker":   y + " · WHAT YOU GET",
				"title":    T(ctx, "这份报告，\n会带给你什么"),
				"subtitle": T(ctx, "看见趋势，也看见自己的选择"),
				"items": []map[string]string{
					{"title": T(ctx, "年度主题"), "body": T(ctx, "理解这一年的关注重点与成长方向")},
					{"title": T(ctx, "领域启示"), "body": T(ctx, "从关系、事业与自我等角度获得启发")},
					{"title": T(ctx, "节奏变化"), "body": T(ctx, "留意值得把握与调整的阶段")},
					{"title": T(ctx, "行动建议"), "body": T(ctx, "把牌面的启示，转化为具体的下一步")},
				},
				"footnote": T(ctx, "以塔罗为启发，为自己的选择保留空间"),
			},
			{
				"key":      "flow",
				"kicker":   y + " · ANNUAL TAROT",
				"title":    T(ctx, "年度报告解锁流程"),
				"subtitle": T(ctx, "三步，开启专属于你的年度探索"),
				"steps": []map[string]string{
					{"index": "01", "title": T(ctx, "抽取十二宫牌阵"), "body": T(ctx, "用 12 张牌看全年主题与十二领域")},
					{"index": "02", "title": T(ctx, "抽取四季牌阵"), "body": T(ctx, "春权杖、夏圣杯、秋宝剑、冬星币，核心抽大阿尔卡纳")},
					{"index": "03", "title": T(ctx, "生成年度报告"), "body": T(ctx, "获得年度总览、趋势解读与行动建议")},
				},
				"footnote": T(ctx, "解锁成功后，按三步生成你的年度报告"),
			},
		},
	}
}

func (a *App) yearlyReadingStats(ctx context.Context, uid int64, year int) (int, []string, error) {
	loc := a.userLocation(ctx, uid)
	start := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	end := start.AddDate(1, 0, 0)
	rows, err := a.Store.Query(ctx, `SELECT COALESCE(theme_key,''), count(*) FROM readings
		WHERE user_id=$1 AND deleted_at IS NULL AND status='COMPLETED'
		  AND created_at >= $2 AND created_at < $3
		GROUP BY 1`, uid, start, end)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	type themeCount struct {
		title string
		n     int
	}
	var themes []themeCount
	total := 0
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return 0, nil, err
		}
		total += n
		if title := yearlyThemeTitle(key); title != "" && n > 0 {
			themes = append(themes, themeCount{title: title, n: n})
		}
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	for i := 0; i < len(themes); i++ {
		for j := i + 1; j < len(themes); j++ {
			if themes[j].n > themes[i].n || (themes[j].n == themes[i].n && themes[j].title < themes[i].title) {
				themes[i], themes[j] = themes[j], themes[i]
			}
		}
	}
	if len(themes) > 3 {
		themes = themes[:3]
	}
	out := make([]string, 0, len(themes))
	for _, item := range themes {
		out = append(out, T(ctx, item.title))
	}
	return total, out, nil
}

func demoYearlyReply(prompt string) (string, bool) {
	if !strings.Contains(prompt, "yearly-report-json") {
		return "", false
	}
	raw, ok := demoYearlyDocument()
	if !ok {
		return "", false
	}
	if !strings.Contains(prompt, "本次只生成") {
		return raw, true
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return "", false
	}
	if strings.Contains(prompt, "本次只生成核心") {
		raw, err := json.Marshal(map[string]any{"season_core": doc["season_core"]})
		return string(raw), err == nil
	}
	if seasonName, ok := demoSeasonName(prompt); ok {
		all, _ := doc["seasons"].([]any)
		for _, item := range all {
			row, _ := item.(map[string]any)
			if row["season"] == seasonName {
				body, err := json.Marshal(map[string]any{"seasons": []any{item}})
				return string(body), err == nil
			}
		}
		return "", false
	}
	switch {
	case strings.Contains(prompt, "本次只生成年度总览"):
		raw, err := json.Marshal(map[string]any{
			"annual_theme_title": doc["annual_theme_title"],
			"annual_subtitle":    doc["annual_subtitle"],
			"annual_keywords":    doc["annual_keywords"],
			"overview_title":     doc["overview_title"],
			"annual_overview":    doc["annual_overview"],
			"mainline_quote":     doc["mainline_quote"],
		})
		return string(raw), err == nil
	case strings.Contains(prompt, "本次只生成四季"):
		raw, err := json.Marshal(map[string]any{"seasons": doc["seasons"]})
		return string(raw), err == nil
	case strings.Contains(prompt, "本次只生成寄语"):
		raw, err := json.Marshal(map[string]any{
			"letter_title":   doc["letter_title"],
			"letter_content": doc["letter_content"],
		})
		return string(raw), err == nil
	default:
		from, to, ok := demoPalaceSpan(prompt)
		if !ok {
			return raw, true
		}
		all, _ := doc["palaces"].([]any)
		if to > len(all) || from < 1 {
			return "", false
		}
		body, err := json.Marshal(map[string]any{"palaces": all[from-1 : to]})
		return string(body), err == nil
	}
}

func demoSeasonName(prompt string) (string, bool) {
	for _, name := range []string{"春", "夏", "秋", "冬"} {
		if strings.Contains(prompt, "本次只生成"+name+"季") {
			return name, true
		}
	}
	return "", false
}

func demoPalaceSpan(prompt string) (int, int, bool) {
	rest := sliceAfter(prompt, "本次只生成第")
	from, to := 0, 0
	if _, err := fmt.Sscanf(rest, "%d宫到第%d宫", &from, &to); err == nil && from >= 1 && to >= from {
		return from, to, true
	}
	if _, err := fmt.Sscanf(rest, "%d宫", &from); err == nil && from >= 1 {
		return from, from, true
	}
	return 0, 0, false
}

func sliceAfter(s, mark string) string {
	i := strings.Index(s, mark)
	if i < 0 {
		return ""
	}
	return s[i+len(mark):]
}

func demoYearlyDocument() (string, bool) {
	palace := func(n int, title string) yearlyPalaceInput {
		return yearlyPalaceInput{
			Number: n, ThemeTitle: title,
			Main: blankParas(5), PalaceKeywords: []string{"稳住节奏", "看下一步"},
		}
	}
	palaces := make([]yearlyPalaceInput, 12)
	for i := range palaces {
		palaces[i] = palace(i+1, "稳住节奏，看下一步")
	}
	palaces[9].ThemeTitle = "深耕积累，稳步成长"
	palaces[9].Opportunity = "事业上的进展取决于能不能把已有方法用熟，而不是再接更多新任务。"
	season := func(name, title, phase string, related []int) yearlySeasonInput {
		return yearlySeasonInput{
			Season: name, ThemeTitle: title, Related: related, PhaseKeyword: phase,
			Main: blankParas(7),
		}
	}
	spring := season("春", "定下能开始的方向", "试探", []int{10})
	spring.Action = "先确认这一季真正要推进的一件事，再投入时间。"
	doc := map[string]any{
		"annual_theme_title": "在变化中，找到平衡",
		"annual_subtitle":    "这一年宜在观察与选择之间，慢慢看清自己的方向。",
		"annual_keywords":    []string{"平衡", "成长", "新生"},
		"overview_title":     "先看清这一年真正要面对的选择",
		"annual_overview":    hanPad(1400) + "\n" + hanPad(1400),
		"mainline_quote":     "这一年先把已经松动的部分看清，再决定把力气放在哪里。",
		"palaces":            palaces,
		"season_core": yearlyCoreInput{
			PositionName: "核心", CoreKeyword: "定调", ThemeTitle: "先认清贯穿全年的那件事",
			Main: blankParas(5),
		},
		"seasons": []yearlySeasonInput{
			spring,
			season("夏", "把力气用在进行中", "推进", nil),
			season("秋", "看看成果后再调整", "筛选", nil),
			season("冬", "把这一年慢慢收束", "收口", nil),
		},
		"letter_title":   "写给这一年的你",
		"letter_content": "这一年先看清已经松动的部分，再决定把力气放在哪里。",
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return "", false
	}
	return string(raw), true
}

func blankParas(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = hanPad(40)
	}
	return strings.Join(parts, "\n\n")
}

func hanPad(n int) string {
	const seed = "这一年宜先看清现状再决定下一步值得留意机会也不要忽略还不稳定的部分"
	rs := []rune(seed)
	out := make([]rune, 0, n)
	for len(out) < n {
		out = append(out, rs...)
	}
	return string(out[:n])
}

func exactRunes(n int) string {
	const seed = "这一年宜先看清现状，再决定下一步。值得留意机会，也不要忽略还不稳定的部分。"
	rs := []rune(seed)
	out := make([]rune, 0, n)
	for len(out) < n {
		out = append(out, rs...)
	}
	return string(out[:n])
}

func yearlyThemeTitle(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	for _, item := range prdExploreSpreads() {
		if item.Key == key {
			return item.Title
		}
	}
	for _, item := range presetSceneDefs {
		if item.scene == key {
			return item.title
		}
	}
	return ""
}
