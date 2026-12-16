package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"tata/server/internal/readingflow"
)

// composeYearly writes the report in modules. V1.7 does not set a length target.
// Each module sees the cards and the text already accepted, then the pieces are merged.
func (a *App) composeYearly(ctx context.Context, run *jobRun, uid int64, year int, houseJSON, seasonJSON string) (string, yearlyDetail, error) {
	cards := buildYearlyPrompt(year, houseJSON, seasonJSON)
	system := readingflow.YearlySystem()
	houses, err := parseYearlyDrawn(houseJSON)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	seasons, err := parseYearlyDrawn(seasonJSON)
	if err != nil {
		return "", yearlyDetail{}, err
	}

	overview, err := a.yearlyOverview(ctx, run, uid, year, system, cards)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	overview, err = a.reviewYearlyOverview(ctx, run, uid, year, system, cards, overview)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	palaces, err := a.yearlyPalaces(ctx, run, uid, year, system, cards, overview.Body)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	palaces, err = a.reviewYearlyPalaces(ctx, run, uid, year, system, cards, overview.Body, palaces)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	seasonLines, err := a.yearlySeasonText(ctx, run, uid, year, system, cards, overview.Body, palaces)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	seasonLines, err = a.reviewYearlySeasons(ctx, run, uid, year, system, cards, overview.Body, palaces, seasonLines)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	letter, err := a.yearlyLetter(ctx, run, uid, year, system, cards, overview.Body)
	if err != nil {
		return "", yearlyDetail{}, err
	}

	raw, err := marshalYearlyModules(overview, palaces, seasonLines, letter)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	detail, err := parseYearlyModel(raw, houses, seasons)
	if err != nil {
		return raw, yearlyDetail{}, fmt.Errorf("解读输出异常:%w", err)
	}
	return raw, detail, nil
}

type yearlyOverviewDoc struct {
	Title    string   `json:"annual_theme_title"`
	Subtitle string   `json:"annual_subtitle"`
	Keywords []string `json:"annual_keywords"`
	Body     string   `json:"annual_overview"`
}

type yearlyPalaceDoc struct {
	Number      int    `json:"palace_number"`
	Title       string `json:"theme_title"`
	Main        string `json:"main_reading"`
	Opportunity string `json:"opportunity_challenge"`
	Action      string `json:"action_advice"`
}

type yearlySeasonDoc struct {
	Season      string `json:"season"`
	Title       string `json:"theme_title"`
	Main        string `json:"main_reading"`
	Opportunity string `json:"opportunity_challenge"`
	Action      string `json:"action_advice"`
	Related     []int  `json:"related_palaces"`
}

type yearlyLetterDoc struct {
	Title   string `json:"letter_title"`
	Content string `json:"letter_content"`
}

func (a *App) yearlyOverview(ctx context.Context, run *jobRun, uid int64, year int, system, cards string) (yearlyOverviewDoc, error) {
	ask := cards + "\n本次只生成年度总览。只输出 JSON，字段为 annual_theme_title、annual_subtitle、annual_keywords、annual_overview。\n" +
		"总览按观点自然分段，不要挤成一段。总览不是十二宫的摘要，不要把后面十二宫各自的结论提前说完，不要按宫位把每张牌的判断各写一遍。只写会互相改变判断的领域关系。正文不要出现春、夏、秋、冬、月份或某一季抽到的牌，不要预告四季，不要写行动优先级。写清楚就停，不要为了变长扩写。"
	var doc yearlyOverviewDoc
	err := a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(raw string) error {
		doc = yearlyOverviewDoc{}
		if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil {
			return fmt.Errorf("总览 JSON 无法解析")
		}
		if strings.TrimSpace(doc.Title) == "" || strings.TrimSpace(doc.Subtitle) == "" || len(trimWords(doc.Keywords)) != 3 {
			return fmt.Errorf("总览字段不齐")
		}
		if !strings.Contains(doc.Body, "\n") {
			return fmt.Errorf("总览需要按观点自然分段")
		}
		return nil
	})
	return doc, err
}

func (a *App) yearlyPalaces(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string) ([]yearlyPalaceDoc, error) {
	var all []yearlyPalaceDoc
	for _, span := range [][2]int{{1, 6}, {7, 12}} {
		ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n%s\n本次只生成第%d宫到第%d宫。只输出 JSON：{\"palaces\":[按 palace_number 升序]}。每项含 palace_number、theme_title、main_reading、opportunity_challenge、action_advice。\n不得把总览已经展开的判断再解释一遍，最多留一句很短的衔接。正文必须是这一宫还没写过的体验、选择、条件或限制。opportunity_challenge 和 action_advice 只有 main_reading 完全没写到、且确有额外依据时才填，否则必须是空字符串。不要把每一宫都写成一件要做的事。写清楚就停。",
			cards, overview, palaceBrief(all), span[0], span[1])
		var batch []yearlyPalaceDoc
		err := a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(raw string) error {
			var doc struct {
				Palaces []yearlyPalaceDoc `json:"palaces"`
			}
			if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil {
				return fmt.Errorf("宫位 JSON 无法解析")
			}
			if len(doc.Palaces) != span[1]-span[0]+1 {
				return fmt.Errorf("宫位数量 %d，应为 %d", len(doc.Palaces), span[1]-span[0]+1)
			}
			for i, line := range doc.Palaces {
				want := span[0] + i
				if line.Number != want {
					return fmt.Errorf("宫位编号 %d，应为 %d", line.Number, want)
				}
				if strings.TrimSpace(line.Title) == "" || strings.TrimSpace(line.Main) == "" {
					return fmt.Errorf("第%d宫正文为空", line.Number)
				}
			}
			batch = doc.Palaces
			return nil
		})
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
	}
	return all, nil
}

func (a *App) yearlySeasonText(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, palaces []yearlyPalaceDoc) ([]yearlySeasonDoc, error) {
	ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n已接受的十二宫正文：\n%s\n本次只生成四季。只输出 JSON：{\"seasons\":[按春、夏、秋、冬]}。每项含 season、theme_title、main_reading、opportunity_challenge、action_advice、related_palaces。\n每一季讲清这一阶段的状态、和相邻阶段留下的条件，以及对生活领域的影响。夏、秋、冬要接上一阶段，写出十二宫还没写过的时间变化。标题和正文不要出现宫位编号、宫名或来源牌的交叉说明。related_palaces 只放编号，没有就给空数组。不要大段复述十二宫的牌义、例子、结论和建议。opportunity_challenge 和 action_advice 没有超出正文的新内容就给空字符串，不要每季都布置一件要做的事。写清楚就停。",
		cards, overview, palaceFull(palaces))
	var lines []yearlySeasonDoc
	err := a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(raw string) error {
		var doc struct {
			Seasons []yearlySeasonDoc `json:"seasons"`
		}
		if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil {
			return fmt.Errorf("四季 JSON 无法解析")
		}
		want := []string{"春", "夏", "秋", "冬"}
		if len(doc.Seasons) != 4 {
			return fmt.Errorf("季数 %d，应为 4", len(doc.Seasons))
		}
		for i, line := range doc.Seasons {
			if line.Season != want[i] {
				return fmt.Errorf("季节 %s，应为 %s", line.Season, want[i])
			}
			body := line.Main + line.Opportunity + line.Action
			if strings.TrimSpace(line.Title) == "" || strings.TrimSpace(line.Main) == "" {
				return fmt.Errorf("%s正文为空", line.Season)
			}
			if seasonCitesPalace(line.Title + body) {
				return fmt.Errorf("%s正文写了宫位来源", line.Season)
			}
		}
		lines = doc.Seasons
		return nil
	})
	return lines, err
}

func (a *App) yearlyLetter(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string) (yearlyLetterDoc, error) {
	ask := fmt.Sprintf("%s\n已接受的总览开头：\n%s\n本次只生成寄语。只输出 JSON，字段为 letter_title、letter_content。letter_title 固定为「写给这一年的你」。不要重新解释牌义，不要复述三个关键词，不要总结四季，不要加入新的预测，不要输出 signature。写清楚就停。",
		cards, firstRunes(overview, 180))
	var doc yearlyLetterDoc
	err := a.yearlyModule(ctx, run, uid, year, system, ask, 2048, func(raw string) error {
		doc = yearlyLetterDoc{}
		if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil {
			return fmt.Errorf("寄语 JSON 无法解析")
		}
		if strings.TrimSpace(doc.Content) == "" {
			return fmt.Errorf("寄语为空")
		}
		return nil
	})
	return doc, err
}

// reviewYearlyOverview applies the V1.7 check that the overview is not a palace list or a season preview.
func (a *App) reviewYearlyOverview(ctx context.Context, run *jobRun, uid int64, year int, system, cards string, doc yearlyOverviewDoc) (yearlyOverviewDoc, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return yearlyOverviewDoc{}, err
	}
	ask := cards + "\n待复核总览：\n" + string(raw) + "\n本次只生成年度总览。按规则复核后只输出改正的 JSON，字段仍是 annual_theme_title、annual_subtitle、annual_keywords、annual_overview。\n若总览把每个宫的结论各写了一遍，改成只保留会互相改变判断的领域关系，不要把后面十二宫的独立结论提前说完。若正文出现春、夏、秋、冬、月份或某一季抽到的牌，删掉这些四季预告。重复的句子删掉。缺依据或现实含义时再补。已经写清的判断保留。保留自然段。不要写行动优先级，不要为了变长扩写。"
	var out yearlyOverviewDoc
	err = a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(text string) error {
		out = yearlyOverviewDoc{}
		if err := json.Unmarshal([]byte(extractJSONObject(text)), &out); err != nil {
			return fmt.Errorf("总览 JSON 无法解析")
		}
		if strings.TrimSpace(out.Title) == "" || strings.TrimSpace(out.Subtitle) == "" || len(trimWords(out.Keywords)) != 3 {
			return fmt.Errorf("总览字段不齐")
		}
		if strings.TrimSpace(out.Body) == "" || !strings.Contains(out.Body, "\n") {
			return fmt.Errorf("总览需要按观点自然分段")
		}
		return nil
	})
	return out, err
}

// reviewYearlyPalaces applies the V1.7 check that later chapters do not rephrase the overview, and that extra fields stay empty unless they add something.
func (a *App) reviewYearlyPalaces(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, lines []yearlyPalaceDoc) ([]yearlyPalaceDoc, error) {
	var all []yearlyPalaceDoc
	for _, span := range [][2]int{{1, 6}, {7, 12}} {
		batch := lines[span[0]-1 : span[1]]
		raw, err := json.Marshal(map[string]any{"palaces": batch})
		if err != nil {
			return nil, err
		}
		ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n待复核宫位：\n%s\n本次只生成第%d宫到第%d宫。按规则复核后只输出改正的 JSON：{\"palaces\":[按 palace_number 升序]}。\n总览已经展开的判断，删掉后再写这一宫自己还没出现过的体验、选择、条件或限制，最多留一句衔接。opportunity_challenge 和 action_advice 如果只是重复 main_reading，或只是给用户布置一件要做的事，改成空字符串。已经写清的判断保留，不要为了变长扩写。",
			cards, overview, string(raw), span[0], span[1])
		var next []yearlyPalaceDoc
		err = a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(text string) error {
			var doc struct {
				Palaces []yearlyPalaceDoc `json:"palaces"`
			}
			if err := json.Unmarshal([]byte(extractJSONObject(text)), &doc); err != nil {
				return fmt.Errorf("宫位 JSON 无法解析")
			}
			if len(doc.Palaces) != 6 {
				return fmt.Errorf("宫位数量 %d，应为 6", len(doc.Palaces))
			}
			for i, line := range doc.Palaces {
				want := span[0] + i
				if line.Number != want {
					return fmt.Errorf("宫位编号 %d，应为 %d", line.Number, want)
				}
				if strings.TrimSpace(line.Title) == "" || strings.TrimSpace(line.Main) == "" {
					return fmt.Errorf("第%d宫正文为空", line.Number)
				}
			}
			next = doc.Palaces
			return nil
		})
		if err != nil {
			return nil, err
		}
		all = append(all, next...)
	}
	return all, nil
}

// reviewYearlySeasons applies the V1.7 check that seasons add time, and do not repeat the palace text or name the palaces.
func (a *App) reviewYearlySeasons(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, palaces []yearlyPalaceDoc, lines []yearlySeasonDoc) ([]yearlySeasonDoc, error) {
	raw, err := json.Marshal(map[string]any{"seasons": lines})
	if err != nil {
		return nil, err
	}
	ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n已接受的十二宫正文：\n%s\n待复核四季：\n%s\n本次只生成四季。按规则复核后只输出改正的 JSON：{\"seasons\":[按春、夏、秋、冬]}。\n删掉宫位编号、宫名和来源牌的交叉说明。删掉大段复述十二宫的牌义、例子、结论和建议，改写成这一季才有的时间变化。opportunity_challenge 和 action_advice 如果只是重复正文，或只是布置一件要做的事，改成空字符串。每季要讲清这一阶段的状态、和相邻阶段的条件，以及对生活领域的影响。已经写清的判断保留，不要为了变长扩写。",
		cards, overview, palaceFull(palaces), string(raw))
	var out []yearlySeasonDoc
	err = a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(text string) error {
		var doc struct {
			Seasons []yearlySeasonDoc `json:"seasons"`
		}
		if err := json.Unmarshal([]byte(extractJSONObject(text)), &doc); err != nil {
			return fmt.Errorf("四季 JSON 无法解析")
		}
		want := []string{"春", "夏", "秋", "冬"}
		if len(doc.Seasons) != 4 {
			return fmt.Errorf("季数 %d，应为 4", len(doc.Seasons))
		}
		for i, line := range doc.Seasons {
			if line.Season != want[i] {
				return fmt.Errorf("季节 %s，应为 %s", line.Season, want[i])
			}
			body := line.Title + line.Main + line.Opportunity + line.Action
			if strings.TrimSpace(line.Title) == "" || strings.TrimSpace(line.Main) == "" {
				return fmt.Errorf("%s正文为空", line.Season)
			}
			if seasonCitesPalace(body) {
				return fmt.Errorf("%s正文写了宫位来源", line.Season)
			}
		}
		out = doc.Seasons
		return nil
	})
	return out, err
}

func (a *App) yearlyModule(ctx context.Context, run *jobRun, uid int64, year int, system, ask string, maxTokens int, accept func(string) error) error {
	var last error
	for attempt := 0; attempt < 2; attempt++ {
		question := ask
		if last != nil {
			question += "\n上一稿不合格：" + last.Error() + "。按这个问题改正本模块。已经写清的判断保留。缺依据或现实含义时再补，重复的删掉。不要整篇另起，也不要为了变长扩写。"
		}
		raw, err := a.yearlyAsk(ctx, run, uid, year, system, question, maxTokens)
		if err != nil {
			return err
		}
		if err = accept(raw); err == nil {
			return nil
		}
		last = err
	}
	return last
}

func (a *App) yearlyAsk(ctx context.Context, run *jobRun, uid int64, year int, system, question string, maxTokens int) (string, error) {
	ctx = withModelMaxTokens(ctx, maxTokens)
	lastWrite := time.Now().Add(-time.Second)
	_, _, text, err := a.runEinoStreamVars(ctx, "interpret", map[string]any{
		"question": question,
		"system":   system,
	}, func(chunk string) error {
		partial := run.appendDelta(chunk)
		if time.Since(lastWrite) >= 200*time.Millisecond {
			lastWrite = time.Now()
			a.persistJobPartial(ctx, run.jobID, partial)
			_, _ = a.Store.Exec(ctx, `UPDATE yearly_reports SET report=$1, updated_at=now() WHERE user_id=$2 AND year=$3 AND report_status='generating'`, partial, uid, year)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	_ = run.appendDelta("\n")
	return text, nil
}

func palaceBrief(lines []yearlyPalaceDoc) string {
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("已接受的宫位：\n")
	for _, line := range lines {
		fmt.Fprintf(&b, "第%d宫 %s：%s\n", line.Number, strings.TrimSpace(line.Title), firstRunes(line.Main, 80))
	}
	return b.String()
}

func palaceFull(lines []yearlyPalaceDoc) string {
	var b strings.Builder
	for _, line := range lines {
		fmt.Fprintf(&b, "第%d宫 %s\n%s\n", line.Number, strings.TrimSpace(line.Title), strings.TrimSpace(line.Main+line.Opportunity+line.Action))
	}
	return b.String()
}

func firstRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n])
}

func marshalYearlyModules(overview yearlyOverviewDoc, palaces []yearlyPalaceDoc, seasons []yearlySeasonDoc, letter yearlyLetterDoc) (string, error) {
	body, err := json.Marshal(map[string]any{
		"annual_theme_title": overview.Title,
		"annual_subtitle":    overview.Subtitle,
		"annual_keywords":    overview.Keywords,
		"annual_overview":    overview.Body,
		"palaces":            palaces,
		"seasons":            seasons,
		"letter_title":       "写给这一年的你",
		"letter_content":     letter.Content,
	})
	if err != nil {
		return "", err
	}
	return string(body), nil
}
