package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// yearlyDetail is the generated report the design screens render.
// Card faces stay on the draw record. This object only adds the words.
type yearlyDetail struct {
	ThemeTitle    string       `json:"theme_title"`
	ThemeBody     string       `json:"theme_body"`
	Keywords      []string     `json:"keywords"`
	Houses        []yearlyLine `json:"houses"`
	Seasons       []yearlyLine `json:"seasons"`
	Advice        []string     `json:"advice"`
	Letter        []string     `json:"letter"`
	ShareSummary  string       `json:"share_summary"`
	ShareBlessing string       `json:"share_blessing"`
	Energy        yearlyEnergy `json:"energy"`
}

type yearlyLine struct {
	Position int    `json:"position"`
	Summary  string `json:"summary"`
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
		ThemeTitle    string          `json:"theme_title"`
		ThemeBody     string          `json:"theme_body"`
		Keywords      []string        `json:"keywords"`
		Houses        []yearlyLine    `json:"houses"`
		Seasons       []yearlyLine    `json:"seasons"`
		Advice        []string        `json:"advice"`
		Letter        json.RawMessage `json:"letter"`
		ShareSummary  string          `json:"share_summary"`
		ShareBlessing string          `json:"share_blessing"`
		Energy        struct {
			CardID   int      `json:"card_id"`
			Keywords []string `json:"keywords"`
		} `json:"energy"`
	}
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		return yearlyDetail{}, fmt.Errorf("JSON 无法解析")
	}
	letter, err := decodeYearlyLetter(in.Letter)
	if err != nil {
		return yearlyDetail{}, err
	}
	detail := yearlyDetail{
		ThemeTitle:    strings.TrimSpace(in.ThemeTitle),
		ThemeBody:     strings.TrimSpace(in.ThemeBody),
		Keywords:      trimWords(in.Keywords),
		Houses:        in.Houses,
		Seasons:       in.Seasons,
		Advice:        trimWords(in.Advice),
		Letter:        letter,
		ShareSummary:  strings.TrimSpace(in.ShareSummary),
		ShareBlessing: strings.TrimSpace(in.ShareBlessing),
	}
	if runeLen(detail.ThemeTitle) < 4 || runeLen(detail.ThemeTitle) > 20 || strings.Contains(detail.ThemeTitle, "\n") {
		return yearlyDetail{}, fmt.Errorf("主题标题")
	}
	if runeLen(detail.ThemeBody) < 8 || runeLen(detail.ThemeBody) > 80 || strings.Count(detail.ThemeBody, "\n") > 1 {
		return yearlyDetail{}, fmt.Errorf("主题正文")
	}
	if err := checkShortWords(detail.Keywords, 3, 3, 2, 4); err != nil {
		return yearlyDetail{}, fmt.Errorf("关键词")
	}
	if err := checkLines(detail.Houses, houses); err != nil {
		return yearlyDetail{}, fmt.Errorf("十二宫释义")
	}
	if err := checkLines(detail.Seasons, seasons); err != nil {
		return yearlyDetail{}, fmt.Errorf("四季释义")
	}
	if n := len(detail.Advice); n < 2 || n > 3 {
		return yearlyDetail{}, fmt.Errorf("建议条数")
	}
	for _, item := range detail.Advice {
		if runeLen(item) < 6 || runeLen(item) > 40 || strings.Contains(item, "\n") {
			return yearlyDetail{}, fmt.Errorf("建议")
		}
	}
	if len(detail.Letter) != 2 {
		return yearlyDetail{}, fmt.Errorf("信件")
	}
	for _, item := range detail.Letter {
		if runeLen(item) < 4 || runeLen(item) > 48 || strings.Count(item, "\n") > 1 {
			return yearlyDetail{}, fmt.Errorf("信件")
		}
	}
	if runeLen(detail.ShareSummary) < 16 || runeLen(detail.ShareSummary) > 80 || strings.Contains(detail.ShareSummary, "\n") {
		return yearlyDetail{}, fmt.Errorf("分享总结")
	}
	if runeLen(detail.ShareBlessing) < 8 || runeLen(detail.ShareBlessing) > 50 || strings.Contains(detail.ShareBlessing, "\n") {
		return yearlyDetail{}, fmt.Errorf("寄语")
	}
	if err := checkShortWords(trimWords(in.Energy.Keywords), 3, 3, 2, 4); err != nil {
		return yearlyDetail{}, fmt.Errorf("能量关键词")
	}
	energy, ok := energyFromCards(in.Energy.CardID, trimWords(in.Energy.Keywords), houses, seasons)
	if !ok {
		return yearlyDetail{}, fmt.Errorf("能量牌不在 16 张里")
	}
	detail.Energy = energy
	return detail, nil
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

func checkLines(lines []yearlyLine, cards []drawnCard) error {
	if len(lines) != len(cards) {
		return fmt.Errorf("张数")
	}
	seen := map[int]bool{}
	for i, card := range cards {
		line := lines[i]
		summary, err := fitYearlyLine(line.Summary, 6, 36)
		if err != nil {
			return err
		}
		line.Summary = summary
		lines[i] = line
		if line.Position != card.Position || seen[line.Position] {
			return fmt.Errorf("牌位")
		}
		seen[line.Position] = true
	}
	return nil
}

func checkShortWords(words []string, minN, maxN, minR, maxR int) error {
	if len(words) < minN || len(words) > maxN {
		return fmt.Errorf("个数")
	}
	seen := map[string]bool{}
	for _, word := range words {
		if seen[word] || runeLen(word) < minR || runeLen(word) > maxR || strings.ContainsAny(word, " \n\t·、，。") {
			return fmt.Errorf("用词")
		}
		seen[word] = true
	}
	return nil
}

func energyFromCards(cardID int, keywords []string, houses, seasons []drawnCard) (yearlyEnergy, bool) {
	for _, spread := range [][]drawnCard{houses, seasons} {
		for _, card := range spread {
			if card.CardID == cardID {
				return yearlyEnergy{
					CardID: card.CardID, Name: card.Name, Orientation: card.Orientation, Keywords: keywords,
				}, true
			}
		}
	}
	return yearlyEnergy{}, false
}

// decodeYearlyLetter accepts the schema's string array, and also the one-string
// form models keep returning (two paragraphs joined by a newline).
func decodeYearlyLetter(raw json.RawMessage) ([]string, error) {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf("信件")
	}
	switch raw[0] {
	case '[':
		var parts []string
		if json.Unmarshal(raw, &parts) != nil {
			return nil, fmt.Errorf("信件")
		}
		parts = trimWords(parts)
		if len(parts) == 1 {
			parts = splitLetterParagraphs(parts[0])
		}
		return parts, nil
	case '"':
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return nil, fmt.Errorf("信件")
		}
		return splitLetterParagraphs(text), nil
	default:
		return nil, fmt.Errorf("信件")
	}
}

func splitLetterParagraphs(text string) []string {
	var parts []string
	for _, item := range strings.Split(text, "\n") {
		item = strings.TrimSpace(item)
		if item != "" {
			parts = append(parts, item)
		}
	}
	if len(parts) == 1 {
		sentences := splitYearlySentences(parts[0])
		if len(sentences) >= 2 {
			mid := len(sentences) / 2
			return []string{
				strings.TrimSpace(strings.Join(sentences[:mid], "")),
				strings.TrimSpace(strings.Join(sentences[mid:], "")),
			}
		}
	}
	return parts
}

func splitYearlySentences(text string) []string {
	var sentences []string
	var b strings.Builder
	for _, r := range text {
		b.WriteRune(r)
		if strings.ContainsRune("。！？", r) {
			item := strings.TrimSpace(b.String())
			if item != "" {
				sentences = append(sentences, item)
			}
			b.Reset()
		}
	}
	if tail := strings.TrimSpace(b.String()); tail != "" {
		sentences = append(sentences, tail)
	}
	return sentences
}

// fitYearlyLine keeps a one-line summary inside the card limit.
// A sentence that runs a little long is cut at the last punctuation that still fits,
// so one extra clause does not discard the whole report.
func fitYearlyLine(summary string, minR, maxR int) (string, error) {
	summary = strings.TrimSpace(summary)
	if strings.Contains(summary, "\n") || runeLen(summary) < minR {
		return "", fmt.Errorf("释义")
	}
	if runeLen(summary) <= maxR {
		return summary, nil
	}
	cut := shortenAtPunct(summary, maxR)
	if runeLen(cut) < minR || runeLen(cut) > maxR {
		return "", fmt.Errorf("释义")
	}
	return cut, nil
}

func shortenAtPunct(summary string, maxR int) string {
	rs := []rune(summary)
	best := -1
	for i, r := range rs {
		if i+1 > maxR {
			break
		}
		if strings.ContainsRune("，。；、！？", r) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	out := strings.TrimSpace(string(rs[:best+1]))
	return strings.TrimRight(out, "，、；")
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
	houseSummary := map[int]string{}
	for _, line := range detail.Houses {
		houseSummary[line.Position] = line.Summary
	}
	seasonSummary := map[int]string{}
	for _, line := range detail.Seasons {
		seasonSummary[line.Position] = line.Summary
	}
	for _, card := range houses {
		if summary := houseSummary[cardPosition(card)]; summary != "" {
			card["summary"] = summary
		}
	}
	for _, card := range seasons {
		if summary := seasonSummary[cardPosition(card)]; summary != "" {
			card["summary"] = summary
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
					{"index": "02", "title": T(ctx, "抽取四季牌阵"), "body": T(ctx, "用 4 张牌看春夏秋冬的节奏变化")},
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
	energy := 0
	rest := prompt
	for {
		i := strings.Index(rest, "card_id=")
		if i < 0 {
			break
		}
		rest = rest[i+len("card_id="):]
		n := 0
		read := false
		for len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
			n = n*10 + int(rest[0]-'0')
			rest = rest[1:]
			read = true
		}
		if read {
			energy = n
			break
		}
	}
	line := func(position int) yearlyLine {
		return yearlyLine{Position: position, Summary: "这一宫宜稳住节奏，再看下一步。"}
	}
	houses := make([]yearlyLine, 12)
	for i := range houses {
		houses[i] = line(i + 1)
	}
	houses[9].Summary = "稳中有进，累积将带来更大的突破。"
	seasons := []yearlyLine{
		{1, "年初适合定下一个能开始的方向。"},
		{2, "这一季宜把力气用在已经开始的事上。"},
		{3, "这一季适合看看成果，并做必要调整。"},
		{4, "年末适合收束，把这一年慢慢放稳。"},
	}
	detail := yearlyDetail{
		ThemeTitle:    "在变化中，找到平衡",
		ThemeBody:     "这一年，你将在观察与等待中，走向更清晰的选择。",
		Keywords:      []string{"平衡", "成长", "新生"},
		Houses:        houses,
		Seasons:       seasons,
		Advice:        []string{"把模糊的判断写成下一步能做的事。", "先看清这一季的节奏，再决定投入多少。"},
		Letter:        []string{"这一年，你走过许多旅程，也更了解自己。", "愿你在变化中保持笃定，在日常中积蓄力量。"},
		ShareSummary:  "这一年你在变化里慢慢看清自己，也更知道下一步该把力气放在哪里。",
		ShareBlessing: "在整理与沉淀中，你重新找回了内在的秩序。",
		Energy:        yearlyEnergy{CardID: energy, Keywords: []string{"希望", "疗愈", "指引"}},
	}
	// Name and orientation are filled when the reply is checked against the draw.
	raw, err := json.Marshal(detail)
	if err != nil {
		return "", false
	}
	return string(raw), true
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
