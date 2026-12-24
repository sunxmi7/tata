package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"tata/server/internal/readingflow"
)

// composeYearly writes one unit at a time. V1.14 does not set a length target.
// Each unit sees the cards, the yearly thread, and the text already accepted.
func (a *App) composeYearly(ctx context.Context, run *jobRun, uid int64, year int, houseJSON, seasonJSON string) (string, yearlyDetail, error) {
	lang := contentLangFromContext(ctx)
	cards := buildYearlyPrompt(year, houseJSON, seasonJSON)
	cards += a.cardGlossaryBlock(ctx, lang, houseJSON)
	cards += a.cardGlossaryBlock(ctx, lang, seasonJSON)
	system := withOutputLanguage(readingflow.YearlySystem(), lang)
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
	var core yearlyCoreDoc
	if _, ok := yearlyCoreCard(seasons); ok {
		core, err = a.yearlyCoreText(ctx, run, uid, year, system, cards, overview.Body, palaces)
		if err != nil {
			return "", yearlyDetail{}, err
		}
		core, err = a.reviewYearlyCore(ctx, run, uid, year, system, cards, overview.Body, palaces, core)
		if err != nil {
			return "", yearlyDetail{}, err
		}
	}
	seasonLines, err := a.yearlySeasonText(ctx, run, uid, year, system, cards, overview.Body, palaces, core)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	seasonLines, err = a.reviewYearlySeasons(ctx, run, uid, year, system, cards, overview.Body, palaces, core, seasonLines)
	if err != nil {
		return "", yearlyDetail{}, err
	}
	letter, err := a.yearlyLetter(ctx, run, uid, year, system, cards, overview.Body)
	if err != nil {
		return "", yearlyDetail{}, err
	}

	raw, err := marshalYearlyModules(overview, palaces, core, seasonLines, letter)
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
	Title         string   `json:"annual_theme_title"`
	Subtitle      string   `json:"annual_subtitle"`
	Keywords      []string `json:"annual_keywords"`
	OverviewTitle string   `json:"overview_title"`
	Body          string   `json:"annual_overview"`
	MainlineQuote string   `json:"mainline_quote"`
}

type yearlyPalaceDoc struct {
	Number         int      `json:"palace_number"`
	Title          string   `json:"theme_title"`
	Main           string   `json:"main_reading"`
	Opportunity    string   `json:"opportunity_challenge"`
	Action         string   `json:"action_advice"`
	PalaceKeywords []string `json:"palace_keywords"`
}

type yearlySeasonDoc struct {
	Season       string `json:"season"`
	Title        string `json:"theme_title"`
	Main         string `json:"main_reading"`
	Opportunity  string `json:"opportunity_challenge"`
	Action       string `json:"action_advice"`
	Related      []int  `json:"related_palaces"`
	PhaseKeyword string `json:"phase_keyword"`
}

type yearlyCoreDoc struct {
	PositionName string `json:"position_name"`
	CoreKeyword  string `json:"core_keyword"`
	Title        string `json:"theme_title"`
	Main         string `json:"main_reading"`
	Action       string `json:"action_advice"`
	Related      []int  `json:"related_palaces"`
}

type yearlyLetterDoc struct {
	Title   string `json:"letter_title"`
	Content string `json:"letter_content"`
}

func (a *App) yearlyOverview(ctx context.Context, run *jobRun, uid int64, year int, system, cards string) (yearlyOverviewDoc, error) {
	ask := cards + "\n本次只生成年度总览。只输出 JSON，字段为 annual_theme_title、annual_subtitle、annual_keywords、overview_title、annual_overview、mainline_quote。\n" +
		"overview_title 是总览正文上方的阅读标题，不要和年度主题重复。mainline_quote 是总览末尾一句收束，可空。总览按观点自然分段，不要挤成一段。事业、财富、感情各用至少一个完整自然段讲透。至少有一组多牌合看，并说明合看后怎样修正了最初判断。写完后挑出最能改变这一判断的另一张牌。不要把后面十二宫各自的结论提前说完，不要按宫位把每张牌的判断各写一遍。正文不要出现春、夏、秋、冬、核心、月份或某一季抽到的牌，不要预告四季，不要写行动优先级。写清楚就停，不要为了变长扩写。"
	var doc yearlyOverviewDoc
	err := a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(raw string) error {
		doc = yearlyOverviewDoc{}
		if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil {
			return fmt.Errorf("总览 JSON 无法解析")
		}
		if strings.TrimSpace(doc.Title) == "" || strings.TrimSpace(doc.Subtitle) == "" || strings.TrimSpace(doc.OverviewTitle) == "" || len(trimWords(doc.Keywords)) != 3 {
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
	for n := 1; n <= 12; n++ {
		ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n%s\n本次只生成第%d宫。只输出 JSON：{\"palaces\":[这一宫]}。含 palace_number、palace_keywords、theme_title、main_reading、opportunity_challenge、action_advice。palace_keywords 正好两个短词，每个必须是 3 个字或 4 个字，例如「灵感萌芽」「顺势推进」。不要写「静观」「自持」这种两个字的词。\nmain_reading 必须正好五个自然段，段与段之间空一行。每段讲清一个判断和它的原因或后果，不要小标题，不要序号，不要把一句话单独成段。五个段落讲透两个彼此相关的判断，第九到十二宫和前面各宫同一标准。不得把总览或相邻宫已经展开的判断再写一遍。opportunity_challenge 和 action_advice 只有 main_reading 完全没写到、且确有额外依据时才填，否则必须是空字符串。不要用重复凑满五段。",
			cards, overview, palaceBrief(all), n)
		var one yearlyPalaceDoc
		err := a.yearlyModule(ctx, run, uid, year, system, ask, 4096, func(raw string) error {
			got, err := onePalace(raw, n)
			if err != nil {
				return err
			}
			one = got
			return nil
		})
		if err != nil {
			return nil, err
		}
		all = append(all, one)
	}
	return all, nil
}

func (a *App) yearlyCoreText(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, palaces []yearlyPalaceDoc) (yearlyCoreDoc, error) {
	ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n已接受的十二宫正文：\n%s\n本次只生成核心。这张核心牌来自大阿尔卡纳牌池，统领全年灵魂课题。只输出 JSON：{\"season_core\":{...}}。含 position_name、core_keyword、theme_title、main_reading、action_advice、related_palaces。position_name 固定为「核心」。core_keyword 是 2 字节奏词，必须来自这张牌，不要套模板。\nmain_reading 必须正好五个自然段，段与段之间空一行。写清全年内核、日常里怎样显影、容易误读的一面、它如何牵动春夏秋冬四个维度，以及带进四季的观察视角。不要复述总览，不要剧透春夏秋冬的牌名，不要出现宫位名、宫位编号或其他牌名，不要写元素或牌池术语。action_advice 没有新内容就给空字符串。",
		cards, overview, palaceFull(palaces))
	var doc yearlyCoreDoc
	err := a.yearlyModule(ctx, run, uid, year, system, ask, 4096, func(raw string) error {
		got, err := oneCore(raw)
		if err != nil {
			return err
		}
		doc = got
		return nil
	})
	return doc, err
}

func (a *App) yearlySeasonText(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, palaces []yearlyPalaceDoc, core yearlyCoreDoc) ([]yearlySeasonDoc, error) {
	var lines []yearlySeasonDoc
	for _, name := range []string{"春", "夏", "秋", "冬"} {
		ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n已接受的十二宫正文：\n%s\n已接受的核心：\n%s\n%s\n本次只生成%s季。本季牌来自固定花色牌池：春权杖看行动，夏圣杯看情感，秋宝剑看判断，冬星币看现实。只输出 JSON：{\"seasons\":[这一季]}。含 season、phase_keyword、theme_title、main_reading、opportunity_challenge、action_advice、related_palaces。phase_keyword 是 2 字阶段词，必须来自本季的牌，不要写成启动、流动、收束、沉淀。\nmain_reading 必须正好七个自然段，段与段之间空一行。七段分别写这一季的主导倾向、起点或前期条件、最相关的现实情境、容易误读的细节、发展后的影响、可以分辨的不同走向、季末仍要观察的事。顺序可以调整，不要写成七句提纲，不要把一句话单独成段。必须按这张牌在同花色 14 张里的数字或宫廷阶段和正逆位来写，不要套春必起步、夏必恋爱、秋必焦虑、冬必存钱的模板。写清本季怎样落实或考验中央大牌课题，并承接前季条件。秋可回望春的行动，冬可回望夏的情感，有依据才写。不要写火元素、风元素、权杖牌池这类术语。拿掉季节名之后如果放到任意一季都成立，就按本季的牌、核心底色和上一季留下的条件重写。标题和正文不要出现宫位名、宫位编号或其他牌名。related_palaces 只放编号。不要大段复述十二宫或核心。opportunity_challenge 和 action_advice 没有超出正文的新内容就给空字符串。不要用重复凑满七段，不要拆成逐月预测。",
			cards, overview, palaceFull(palaces), coreBrief(core), seasonBrief(lines), name)
		var one yearlySeasonDoc
		err := a.yearlyModule(ctx, run, uid, year, system, ask, 4096, func(raw string) error {
			got, err := oneSeason(raw, name)
			if err != nil {
				return err
			}
			one = got
			return nil
		})
		if err != nil {
			return nil, err
		}
		lines = append(lines, one)
	}
	return lines, nil
}

func (a *App) yearlyLetter(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string) (yearlyLetterDoc, error) {
	ask := fmt.Sprintf("%s\n已接受的总览开头：\n%s\n本次只生成寄语。只输出 JSON，字段为 letter_title、letter_content。letter_title 固定为「写给这一年的你」。letter_content 只写一个短自然段，不要换行。从前文只选一处牵挂或取舍，点到即止。不要解牌，不要总结四季，不要复述关键词，不要布置任务，不要追加预测，不要输出 signature。",
		cards, firstRunes(overview, 180))
	var doc yearlyLetterDoc
	err := a.yearlyModule(ctx, run, uid, year, system, ask, 2048, func(raw string) error {
		doc = yearlyLetterDoc{}
		if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil {
			return fmt.Errorf("寄语 JSON 无法解析")
		}
		doc.Content = strings.TrimSpace(doc.Content)
		if doc.Content == "" {
			return fmt.Errorf("寄语为空")
		}
		if strings.Contains(doc.Content, "\n") {
			return fmt.Errorf("寄语只留一个短自然段")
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
	ask := cards + "\n待复核总览：\n" + string(raw) + "\n本次只生成年度总览。按规则复核后只输出改正的 JSON，字段仍是 annual_theme_title、annual_subtitle、annual_keywords、overview_title、annual_overview、mainline_quote。\n若总览把每个宫的结论各写了一遍，改成只保留会互相改变判断的领域关系，不要把后面十二宫的独立结论提前说完。若正文出现春、夏、秋、冬、核心、月份或某一季抽到的牌，删掉这些四季预告。重复的句子删掉。缺依据或现实含义时再补。已经写清的判断保留。保留自然段。不要写行动优先级，不要为了变长扩写。"
	var out yearlyOverviewDoc
	err = a.yearlyModule(ctx, run, uid, year, system, ask, 8192, func(text string) error {
		out = yearlyOverviewDoc{}
		if err := json.Unmarshal([]byte(extractJSONObject(text)), &out); err != nil {
			return fmt.Errorf("总览 JSON 无法解析")
		}
		if strings.TrimSpace(out.Title) == "" || strings.TrimSpace(out.Subtitle) == "" || strings.TrimSpace(out.OverviewTitle) == "" || len(trimWords(out.Keywords)) != 3 {
			return fmt.Errorf("总览字段不齐")
		}
		if strings.TrimSpace(out.Body) == "" || !strings.Contains(out.Body, "\n") {
			return fmt.Errorf("总览需要按观点自然分段")
		}
		return nil
	})
	return out, err
}

// reviewYearlyPalaces checks each palace on its own. V1.10 only revises a real gap.
func (a *App) reviewYearlyPalaces(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, lines []yearlyPalaceDoc) ([]yearlyPalaceDoc, error) {
	var all []yearlyPalaceDoc
	for _, line := range lines {
		raw, err := json.Marshal(map[string]any{"palaces": []yearlyPalaceDoc{line}})
		if err != nil {
			return nil, err
		}
		ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n待复核宫位：\n%s\n本次只生成第%d宫。palace_keywords 正好两个短词，每个必须是 3 个字或 4 个字。两个字的词不合格。main_reading 必须正好五个自然段，段间空一行。若已经是五段且每段有不同判断，只修正空段、重复段和总览里已经写过的句子。opportunity_challenge 和 action_advice 如果只是重复正文或布置一件要做的事，改成空字符串。不要用重复凑段。只输出 JSON：{\"palaces\":[这一宫]}。",
			cards, overview, string(raw), line.Number)
		var one yearlyPalaceDoc
		err = a.yearlyModule(ctx, run, uid, year, system, ask, 4096, func(text string) error {
			got, err := onePalace(text, line.Number)
			if err != nil {
				return err
			}
			one = got
			return nil
		})
		if err != nil {
			return nil, err
		}
		all = append(all, one)
	}
	return all, nil
}

// reviewYearlySeasons checks each season on its own. V1.10 rewrites a season that would fit any quarter.
func (a *App) reviewYearlyCore(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, palaces []yearlyPalaceDoc, core yearlyCoreDoc) (yearlyCoreDoc, error) {
	raw, err := json.Marshal(map[string]any{"season_core": core})
	if err != nil {
		return yearlyCoreDoc{}, err
	}
	ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n已接受的十二宫正文：\n%s\n待复核核心：\n%s\n本次只生成核心。main_reading 必须正好五个自然段，段间空一行。若复述了总览，或剧透了春夏秋冬的牌名，按核心牌重写。删掉宫位名和其他牌名。opportunity_challenge 不要输出。action_advice 如果只是重复正文，改成空字符串。只输出 JSON：{\"season_core\":{...}}。",
		cards, overview, palaceFull(palaces), string(raw))
	var out yearlyCoreDoc
	err = a.yearlyModule(ctx, run, uid, year, system, ask, 4096, func(text string) error {
		got, err := oneCore(text)
		if err != nil {
			return err
		}
		out = got
		return nil
	})
	return out, err
}

func (a *App) reviewYearlySeasons(ctx context.Context, run *jobRun, uid int64, year int, system, cards, overview string, palaces []yearlyPalaceDoc, core yearlyCoreDoc, lines []yearlySeasonDoc) ([]yearlySeasonDoc, error) {
	var out []yearlySeasonDoc
	for _, line := range lines {
		raw, err := json.Marshal(map[string]any{"seasons": []yearlySeasonDoc{line}})
		if err != nil {
			return nil, err
		}
		ask := fmt.Sprintf("%s\n已接受的总览：\n%s\n已接受的十二宫正文：\n%s\n已接受的核心：\n%s\n待复核这一季：\n%s\n本次只生成%s季。phase_keyword 必须来自本季的牌。main_reading 必须正好七个自然段，段间空一行。若拿掉季节名之后放到任意一季都成立，按本季的牌、核心底色和前期条件重写。删掉宫位名、其他牌名和大段复述十二宫或核心的句子。不要把七段写成七句提纲。opportunity_challenge 和 action_advice 如果只是重复正文，改成空字符串。不要用重复凑段。只输出 JSON：{\"seasons\":[这一季]}。",
			cards, overview, palaceFull(palaces), coreBrief(core), string(raw), line.Season)
		var one yearlySeasonDoc
		err = a.yearlyModule(ctx, run, uid, year, system, ask, 4096, func(text string) error {
			got, err := oneSeason(text, line.Season)
			if err != nil {
				return err
			}
			one = got
			return nil
		})
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, nil
}

func onePalace(raw string, n int) (yearlyPalaceDoc, error) {
	var doc struct {
		Palaces []yearlyPalaceDoc `json:"palaces"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil || len(doc.Palaces) != 1 {
		return yearlyPalaceDoc{}, fmt.Errorf("第%d宫 JSON 无法解析", n)
	}
	line := doc.Palaces[0]
	if line.Number != n {
		return yearlyPalaceDoc{}, fmt.Errorf("宫位编号 %d，应为 %d", line.Number, n)
	}
	if strings.TrimSpace(line.Title) == "" || strings.TrimSpace(line.Main) == "" {
		return yearlyPalaceDoc{}, fmt.Errorf("第%d宫正文为空", n)
	}
	if npara := len(bodyParagraphs(line.Main)); npara != 5 {
		return yearlyPalaceDoc{}, fmt.Errorf("第%d宫正文是 %d 段，必须正好五段，段间空一行", n, npara)
	}
	line.PalaceKeywords = trimWords(line.PalaceKeywords)
	if !yearlyPalaceKeywordsOK(line.PalaceKeywords) {
		return yearlyPalaceDoc{}, fmt.Errorf("第%d宫关键词必须是两个 3 到 4 字短词", n)
	}
	return line, nil
}

func oneSeason(raw, name string) (yearlySeasonDoc, error) {
	var doc struct {
		Seasons []yearlySeasonDoc `json:"seasons"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil || len(doc.Seasons) != 1 {
		return yearlySeasonDoc{}, fmt.Errorf("%s JSON 无法解析", name)
	}
	line := doc.Seasons[0]
	if line.Season != name {
		return yearlySeasonDoc{}, fmt.Errorf("季节 %s，应为 %s", line.Season, name)
	}
	if strings.TrimSpace(line.Title) == "" || strings.TrimSpace(line.Main) == "" {
		return yearlySeasonDoc{}, fmt.Errorf("%s正文为空", name)
	}
	if npara := len(bodyParagraphs(line.Main)); npara != 7 {
		return yearlySeasonDoc{}, fmt.Errorf("%s正文是 %d 段，必须正好七段，段间空一行", name, npara)
	}
	if seasonCitesPalace(line.Title + line.Main + line.Opportunity + line.Action) {
		return yearlySeasonDoc{}, fmt.Errorf("%s正文写了宫位来源", name)
	}
	if strings.TrimSpace(line.PhaseKeyword) == "" || yearlyFixedPhaseKeyword(line.PhaseKeyword) {
		return yearlySeasonDoc{}, fmt.Errorf("%s阶段词不合格", name)
	}
	return line, nil
}

func oneCore(raw string) (yearlyCoreDoc, error) {
	var doc struct {
		Core yearlyCoreDoc `json:"season_core"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &doc); err != nil {
		return yearlyCoreDoc{}, fmt.Errorf("核心 JSON 无法解析")
	}
	line := doc.Core
	if strings.TrimSpace(line.PositionName) == "" {
		line.PositionName = "核心"
	}
	if line.PositionName != "核心" {
		return yearlyCoreDoc{}, fmt.Errorf("核心牌位不正确")
	}
	if strings.TrimSpace(line.Title) == "" || strings.TrimSpace(line.Main) == "" {
		return yearlyCoreDoc{}, fmt.Errorf("核心正文为空")
	}
	if npara := len(bodyParagraphs(line.Main)); npara != 5 {
		return yearlyCoreDoc{}, fmt.Errorf("核心正文是 %d 段，必须正好五段，段间空一行", npara)
	}
	if seasonCitesPalace(line.Title + line.Main + line.Action) {
		return yearlyCoreDoc{}, fmt.Errorf("核心正文写了宫位来源")
	}
	if strings.TrimSpace(line.CoreKeyword) == "" {
		return yearlyCoreDoc{}, fmt.Errorf("核心关键词为空")
	}
	return line, nil
}

func coreBrief(core yearlyCoreDoc) string {
	if strings.TrimSpace(core.Main) == "" {
		return ""
	}
	return strings.TrimSpace(core.Title) + "：" + firstRunes(core.Main, 80)
}

func seasonBrief(lines []yearlySeasonDoc) string {
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("已接受的季节：\n")
	for _, line := range lines {
		fmt.Fprintf(&b, "%s %s：%s\n", line.Season, strings.TrimSpace(line.Title), firstRunes(line.Main, 80))
	}
	return b.String()
}

func (a *App) yearlyModule(ctx context.Context, run *jobRun, uid int64, year int, system, ask string, maxTokens int, accept func(string) error) error {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		question := ask
		if last != nil {
			question += "\n上一稿不合格：" + last.Error() + "。按这个问题改正本模块。已经写清的判断保留。缺依据或现实含义时再补，重复的删掉。不要整篇另起，也不要为了变长扩写。"
			if strings.Contains(last.Error(), "关键词") {
				question += " palace_keywords 必须正好两个词，每个 3 到 4 个汉字。两个字的词不合格。只改关键词，已经写好的正文保留。"
			}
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
			shown := finalizeGeneratedText(contentLangFromContext(ctx), partial)
			a.persistJobPartial(ctx, run.jobID, shown)
			_, _ = a.Store.Exec(ctx, `UPDATE yearly_reports SET report=$1, updated_at=now() WHERE user_id=$2 AND year=$3 AND report_status='generating'`, shown, uid, year)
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

func marshalYearlyModules(overview yearlyOverviewDoc, palaces []yearlyPalaceDoc, core yearlyCoreDoc, seasons []yearlySeasonDoc, letter yearlyLetterDoc) (string, error) {
	payload := map[string]any{
		"annual_theme_title": overview.Title,
		"annual_subtitle":    overview.Subtitle,
		"annual_keywords":    overview.Keywords,
		"overview_title":     overview.OverviewTitle,
		"annual_overview":    overview.Body,
		"mainline_quote":     overview.MainlineQuote,
		"palaces":            palaces,
		"seasons":            seasons,
		"letter_title":       "写给这一年的你",
		"letter_content":     letter.Content,
	}
	if strings.TrimSpace(core.Main) != "" {
		payload["season_core"] = core
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(body), nil
}
