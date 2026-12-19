package tata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"tata/server/internal/readingflow"
)

type monthlySource struct {
	id             int64
	kind           string
	question       string
	interpretation string
	cards          string
	day            string
	updated        time.Time
}

type monthlyFocus struct {
	State     string
	Text      string
	Detail    string
	Count     int
	CountText string
}

func localizeMonthlyFocus(ctx context.Context, focus monthlyFocus) monthlyFocus {
	focus.Text = localizeServerText(ctx, focus.Text)
	focus.Detail = localizeServerText(ctx, focus.Detail)
	focus.CountText = localizeServerText(ctx, focus.CountText)
	return focus
}

func (f monthlyFocus) asMap() map[string]any {
	item := map[string]any{
		"state":  f.State,
		"text":   f.Text,
		"detail": f.Detail,
		"count":  f.Count,
	}
	if f.CountText != "" {
		item["count_text"] = f.CountText
	}
	return item
}

func (a *App) loadMonthlySources(ctx context.Context, uid int64, loc *time.Location) ([]monthlySource, error) {
	rows, err := a.Store.Query(ctx, `SELECT id, type, question, COALESCE(interpretation,''), COALESCE(cards,''),
		COALESCE(target_date,''), COALESCE(business_date,''), created_at, updated_at
		FROM readings
		WHERE user_id=$1 AND deleted_at IS NULL AND status='COMPLETED'
		  AND type IN ('normal','explore','daily')
		ORDER BY created_at, id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []monthlySource
	for rows.Next() {
		var item monthlySource
		var target, business string
		var created time.Time
		if err := rows.Scan(&item.id, &item.kind, &item.question, &item.interpretation, &item.cards, &target, &business, &created, &item.updated); err != nil {
			return nil, err
		}
		item.day = monthlyDay(target, business, created, loc)
		item.question = strings.TrimSpace(item.question)
		item.interpretation = strings.TrimSpace(item.interpretation)
		out = append(out, item)
	}
	return out, rows.Err()
}

func monthlyDay(target, business string, created time.Time, loc *time.Location) string {
	if day := strings.TrimSpace(target); len(day) >= 10 {
		return day[:10]
	}
	if day := strings.TrimSpace(business); len(day) >= 10 {
		return day[:10]
	}
	if loc == nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	return created.In(loc).Format("2006-01-02")
}

func monthlyInMonth(sources []monthlySource, month string) []monthlySource {
	var out []monthlySource
	for _, item := range sources {
		if len(item.day) >= 7 && item.day[:7] == month {
			out = append(out, item)
		}
	}
	return out
}

func monthlyStats(sources []monthlySource) (explorations, days, themes int, focus monthlyFocus) {
	explorations = len(sources)
	seenDay := map[string]bool{}
	seenTheme := map[string]bool{}
	var usable []monthlyTagged
	for _, item := range sources {
		if item.day != "" {
			seenDay[item.day] = true
		}
		theme, aspect, ok := classifyMonthlyQuestion(item.kind, item.question)
		if !ok {
			continue
		}
		seenTheme[theme] = true
		usable = append(usable, monthlyTagged{day: item.day, theme: theme, aspect: aspect})
	}
	days = len(seenDay)
	themes = len(seenTheme)
	focus = buildMonthlyFocus(explorations, usable)
	return explorations, days, themes, focus
}

type monthlyGroup struct {
	theme  string
	aspect string
	count  int
	days   map[string]bool
}

type monthlyTagged struct {
	day    string
	theme  string
	aspect string
}

func buildMonthlyFocus(explorations int, items []monthlyTagged) monthlyFocus {
	if explorations == 0 {
		return monthlyFocus{State: "empty"}
	}
	if explorations == 1 || len(items) < 2 {
		return monthlyFocus{State: "none", Text: "暂时还没有形成明显的关注问题。"}
	}
	themes := map[string]*monthlyGroup{}
	aspects := map[string]*monthlyGroup{}
	for _, item := range items {
		g := themes[item.theme]
		if g == nil {
			g = &monthlyGroup{theme: item.theme, days: map[string]bool{}}
			themes[item.theme] = g
		}
		g.count++
		if item.day != "" {
			g.days[item.day] = true
		}
		if item.aspect == "" {
			continue
		}
		key := item.theme + "\n" + item.aspect
		ag := aspects[key]
		if ag == nil {
			ag = &monthlyGroup{theme: item.theme, aspect: item.aspect, days: map[string]bool{}}
			aspects[key] = ag
		}
		ag.count++
		if item.day != "" {
			ag.days[item.day] = true
		}
	}
	if best, ok := uniqueMonthlyGroup(aspects); ok {
		return focusedMonthly(best)
	}
	if best, ok := uniqueMonthlyGroup(themes); ok {
		return focusedMonthly(best)
	}
	if monthlyRepeatWithoutSpan(aspects) || monthlyRepeatWithoutSpan(themes) {
		return monthlyFocus{State: "none", Text: "暂时还没有形成明显的关注问题。"}
	}
	return monthlyFocus{
		State:  "scattered",
		Text:   "探索涉及多个方面",
		Detail: "本月的话题比较多元，暂时没有明显的集中关注。",
	}
}

func monthlyRepeatWithoutSpan(groups map[string]*monthlyGroup) bool {
	for _, g := range groups {
		if g.count >= 2 && len(g.days) < 2 {
			return true
		}
	}
	return false
}

func uniqueMonthlyGroup(groups map[string]*monthlyGroup) (*monthlyGroup, bool) {
	var best *monthlyGroup
	tie := false
	for _, g := range groups {
		if g.count < 2 || len(g.days) < 2 {
			continue
		}
		if best == nil || g.count > best.count {
			best = g
			tie = false
			continue
		}
		if g.count == best.count {
			tie = true
		}
	}
	if best == nil || tie {
		return nil, false
	}
	return best, true
}

func focusedMonthly(g *monthlyGroup) monthlyFocus {
	text := monthlyFocusTitle(g.theme, g.aspect)
	detailTopic := text
	if g.aspect == "" {
		detailTopic = g.theme
	}
	return monthlyFocus{
		State:     "focused",
		Text:      text,
		Detail:    fmt.Sprintf("本月你多次围绕%s进行探索。", detailTopic),
		Count:     g.count,
		CountText: fmt.Sprintf("本月共%d次相关探索", g.count),
	}
}

func monthlyFocusTitle(theme, aspect string) string {
	if aspect == "" {
		return theme
	}
	switch theme {
	case "情感关系":
		switch aspect {
		case "沟通":
			return "关系中的沟通"
		case "想法":
			return "关系中的想法"
		case "发展":
			return "关系的发展"
		}
	case "工作事业":
		if aspect == "沟通" {
			return "工作中的沟通"
		}
	}
	return theme + "里的" + aspect
}

func classifyMonthlyQuestion(kind, question string) (theme, aspect string, ok bool) {
	if !usableMonthlyQuestion(kind, question) {
		return "", "", false
	}
	q := strings.TrimSpace(question)
	switch {
	case containsAny(q, "父母", "家人", "家庭", "爸爸", "妈妈", "爸", "妈", "孩子", "结婚"):
		theme = "家庭生活"
	case containsAny(q, "考试", "学业", "考研", "论文", "成绩", "学习", "学校", "作业"):
		theme = "学业发展"
	case containsAny(q, "工作", "事业", "职业", "公司", "老板", "跳槽", "升职", "面试"):
		theme = "工作事业"
	case containsAny(q, "感情", "恋爱", "男友", "女友", "对象", "伴侣", "复合", "分手", "关系", "暗恋", "表白"):
		theme = "情感关系"
	case containsAny(q, "朋友", "人际", "同事", "相处"):
		theme = "人际沟通"
	case containsAny(q, "要不要", "该不该", "选择", "决定", "搬家"):
		theme = "生活决策"
	case containsAny(q, "自己", "自我", "成长", "迷茫", "内心"):
		theme = "自我探索"
	case containsAny(q, "沟通"):
		theme = "人际沟通"
	default:
		theme = "其他"
	}
	aspect = monthlyAspect(q)
	return theme, aspect, true
}

func monthlyAspect(q string) string {
	switch {
	case containsAny(q, "沟通", "回应", "联系", "说话"):
		return "沟通"
	case containsAny(q, "想法", "态度", "感觉", "怎么想"):
		return "想法"
	case containsAny(q, "发展", "走向", "结果", "未来", "还会"):
		return "发展"
	default:
		return ""
	}
}

func usableMonthlyQuestion(kind, question string) bool {
	q := strings.TrimSpace(question)
	if q == "" {
		return false
	}
	if kind == "daily" {
		switch q {
		case "今日一牌", "明日运势", "今日", "明日":
			return false
		}
	}
	return true
}

func monthlyFingerprint(sources []monthlySource) string {
	var b strings.Builder
	for _, item := range sources {
		fmt.Fprintf(&b, "%d|%d|%d\n", item.id, item.updated.UnixNano(), len(item.interpretation))
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (a *App) monthlyQuote(ctx context.Context, uid int64, month, focusText string, sources []monthlySource) (string, string) {
	var grounded []string
	for _, item := range sources {
		if item.interpretation != "" {
			grounded = append(grounded, item.interpretation)
		}
	}
	if len(grounded) == 0 {
		return "", "insufficient"
	}
	fp := monthlyFingerprint(sources)
	var cachedFP, cached string
	lang := AppLanguageFromContext(ctx)
	err := a.Store.QueryRow(ctx, `SELECT fingerprint, quote FROM monthly_report_quotes WHERE user_id=$1 AND month=$2 AND lang=$3`, uid, month, lang).Scan(&cachedFP, &cached)
	if err == nil && cachedFP == fp && strings.TrimSpace(cached) != "" {
		return cached, "ready"
	}
	if _, _, _, _, _, _, err := a.binding(ctx, "interpret"); err != nil {
		return "", "pending"
	}
	prompt := buildMonthlyQuotePrompt(focusText, sources)
	for _, item := range sources {
		prompt += a.cardGlossaryBlock(ctx, lang, item.cards)
	}
	ctx = withContentLang(ctx, lang)
	_, _, output, err := a.runEinoVars(ctx, "interpret", map[string]any{
		"question": prompt,
		"system":   withOutputLanguage(readingflow.MonthlyQuoteSystem(), lang),
	})
	if err != nil {
		return "", "pending"
	}
	output = finalizeGeneratedText(lang, output)
	quote, ok := acceptMonthlyQuote(output, focusText, grounded, lang)
	if !ok {
		return "", "pending"
	}
	_, _ = a.Store.Exec(ctx, `INSERT INTO monthly_report_quotes(user_id, month, lang, fingerprint, quote, updated_at)
		VALUES ($1,$2,$3,$4,$5,now())
		ON CONFLICT (user_id, month, lang) DO UPDATE SET fingerprint=EXCLUDED.fingerprint, quote=EXCLUDED.quote, updated_at=now()`,
		uid, month, lang, fp, quote)
	return quote, "ready"
}

func buildMonthlyQuotePrompt(focusText string, sources []monthlySource) string {
	var b strings.Builder
	b.WriteString("只根据下列本月已完成的记录写一句寄语。不要输出思考过程或规则说明。\n")
	switch {
	case len(sources) == 1:
		b.WriteString("本月只有一次探索。提炼这一次的提醒，不要写成整个月的趋势。\n")
	default:
		b.WriteString("本月有多次探索。有共同指向就写共同提醒；没有就不要编成一个月的趋势。\n")
	}
	if text := strings.TrimSpace(focusText); text != "" && text != "暂时还没有形成明显的关注问题。" && text != "探索涉及多个方面" {
		fmt.Fprintf(&b, "这个月的关注：%s\n寄语不要重复这句。\n", text)
	}
	for i, item := range sources {
		if item.interpretation == "" && item.cards == "" {
			continue
		}
		fmt.Fprintf(&b, "%d. 日期：%s\n", i+1, item.day)
		if usableMonthlyQuestion(item.kind, item.question) {
			fmt.Fprintf(&b, "问题：%s\n", item.question)
		} else {
			b.WriteString("问题：这条记录没有用户提出的具体问题。\n")
		}
		if line := monthlyCardLine(item.cards); line != "" {
			fmt.Fprintf(&b, "牌面：%s\n", line)
		}
		if item.interpretation != "" {
			fmt.Fprintf(&b, "解读：%s\n", clipText(item.interpretation, 180))
		}
	}
	return b.String()
}

func monthlyCardLine(cardsJSON string) string {
	cards := parseDrawnCards(cardsJSON)
	if len(cards) == 0 {
		return ""
	}
	parts := make([]string, 0, len(cards))
	for _, card := range cards {
		name := strings.TrimSpace(card.Name)
		if name == "" {
			continue
		}
		parts = append(parts, name+" "+orientationLabel(card.Orientation))
	}
	return strings.Join(parts, "、")
}

func acceptMonthlyQuote(text, focusText string, interpretations []string, lang string) (string, bool) {
	text = strings.TrimSpace(text)
	text = strings.Trim(text, "「」\"“”")
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, "\r\n") || strings.Contains(text, "演示解读") || strings.Contains(text, "Demo reading") || readingflow.InterpretationLeakReason(text) != "" {
		return "", false
	}
	n := utf8.RuneCountInString(text)
	min, max := monthlyQuoteBounds(lang)
	if n < min || n > max {
		return "", false
	}
	if focus := strings.TrimSpace(focusText); focus != "" && strings.Contains(text, focus) {
		return "", false
	}
	for _, raw := range interpretations {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if raw == text || strings.HasPrefix(raw, text) {
			return "", false
		}
	}
	return text, true
}
