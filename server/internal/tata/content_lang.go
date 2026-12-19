package tata

import (
	"context"
	"strings"
)

type ctxContentLangKey struct{}

const outputLangMark = "输出语言："
const modelLangMark = "模型书写语言："

func normalizeContentLang(lang string) string {
	if tag := normalizeAppLanguageTag(lang); tag != "" {
		return tag
	}
	if _, ok := supportedAppLanguages[strings.TrimSpace(lang)]; ok {
		return strings.TrimSpace(lang)
	}
	return defaultAppLanguage
}

func contentLangFromContext(ctx context.Context) string {
	if ctx != nil {
		if v, ok := ctx.Value(ctxContentLangKey{}).(string); ok && v != "" {
			return normalizeContentLang(v)
		}
	}
	return AppLanguageFromContext(ctx)
}

func withContentLang(ctx context.Context, lang string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, ctxContentLangKey{}, normalizeContentLang(lang))
}

func modelWriteLang(lang string) string {
	lang = normalizeContentLang(lang)
	if lang == "zh-Hant" {
		return "zh-Hans"
	}
	return lang
}

func outputLanguageInstruction(lang string) string {
	lang = normalizeContentLang(lang)
	write := modelWriteLang(lang)
	var b strings.Builder
	b.WriteString("\n\n")
	b.WriteString(outputLangMark)
	b.WriteString(lang)
	b.WriteString("\n")
	b.WriteString(modelLangMark)
	b.WriteString(write)
	b.WriteString("\n")
	b.WriteString("用户可见正文、标题、关键词、检测说明和改写问句用上述模型书写语言。")
	b.WriteString("牌名用该语言的展示名。正位不等于好，逆位不等于坏；写倾向，不写必然。")
	b.WriteString("JSON 字段名、宫位编号、入库用的春/夏/秋/冬不改。")
	b.WriteString("用户问题、追问保持原文，不先译成中文再解读。提问语言与 App 语言可以不同。")
	if lang == "zh-Hant" {
		b.WriteString("目标语言是繁体。你先写规范简体，服务端再转繁体。")
	}
	switch write {
	case "en":
		b.WriteString(" Write the user-visible text in English.")
	case "ja":
		b.WriteString(" ユーザーに見せる本文は日本語で書く。")
	case "ko":
		b.WriteString(" 사용자에게 보이는 본문은 한국어로 쓴다.")
	}
	return b.String()
}

func withOutputLanguage(system, lang string) string {
	system = strings.TrimSpace(system)
	inst := strings.TrimSpace(outputLanguageInstruction(lang))
	if system == "" {
		return inst
	}
	if strings.Contains(system, outputLangMark) {
		return system
	}
	return system + "\n\n" + inst
}

func parseOutputLang(prompt string) string {
	for _, mark := range []string{modelLangMark, outputLangMark} {
		i := strings.Index(prompt, mark)
		if i < 0 {
			continue
		}
		rest := prompt[i+len(mark):]
		if n := strings.IndexAny(rest, "\r\n"); n >= 0 {
			rest = rest[:n]
		}
		if tag := normalizeAppLanguageTag(strings.TrimSpace(rest)); tag != "" {
			return tag
		}
	}
	return defaultAppLanguage
}

func toTraditional(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if t, ok := hansToHant[r]; ok {
			b.WriteRune(t)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func finalizeGeneratedText(lang, text string) string {
	if normalizeContentLang(lang) != "zh-Hant" {
		return text
	}
	return toTraditional(text)
}

func monthlyQuoteBounds(lang string) (min, max int) {
	switch normalizeContentLang(lang) {
	case "en":
		return 40, 280
	case "ja", "ko":
		return 18, 90
	default:
		return 18, 55
	}
}

func (a *App) stampReadingLang(ctx context.Context, id int64) {
	if a == nil || a.Store == nil || id <= 0 {
		return
	}
	var status string
	if err := a.Store.QueryRow(ctx, `SELECT status FROM readings WHERE id=$1`, id).Scan(&status); err != nil {
		return
	}
	if status != "CARDS_FIXED" {
		return
	}
	_, _ = a.Store.Exec(ctx, `UPDATE readings SET content_lang=$1 WHERE id=$2 AND status='CARDS_FIXED'`, AppLanguageFromContext(ctx), id)
}

func (a *App) readingContentLang(ctx context.Context, id int64) string {
	var lang string
	if a != nil && a.Store != nil && id > 0 {
		_ = a.Store.QueryRow(ctx, `SELECT COALESCE(content_lang,'') FROM readings WHERE id=$1`, id).Scan(&lang)
	}
	return normalizeContentLang(lang)
}

func (a *App) stampYearlyLang(ctx context.Context, uid int64, year int) {
	if a == nil || a.Store == nil {
		return
	}
	var status string
	if err := a.Store.QueryRow(ctx, `SELECT report_status FROM yearly_reports WHERE user_id=$1 AND year=$2`, uid, year).Scan(&status); err != nil {
		return
	}
	if status != "pending" {
		return
	}
	_, _ = a.Store.Exec(ctx, `UPDATE yearly_reports SET content_lang=$1 WHERE user_id=$2 AND year=$3 AND report_status='pending'`, AppLanguageFromContext(ctx), uid, year)
}

func (a *App) yearlyContentLang(ctx context.Context, uid int64, year int) string {
	var lang string
	if a != nil && a.Store != nil {
		_ = a.Store.QueryRow(ctx, `SELECT COALESCE(content_lang,'') FROM yearly_reports WHERE user_id=$1 AND year=$2`, uid, year).Scan(&lang)
	}
	return normalizeContentLang(lang)
}

func (a *App) cardGlossaryBlock(ctx context.Context, lang, cardsJSON string) string {
	lang = normalizeContentLang(lang)
	if lang == "zh-Hans" {
		return ""
	}
	cards := parseDrawnCards(cardsJSON)
	if len(cards) == 0 {
		return ""
	}
	cfg := map[string]string{}
	if a != nil {
		cfg = a.cardConfig(ctx)
	}
	nameCtx := ctxWithAppLanguage(context.Background(), lang)
	var b strings.Builder
	seenCards := map[string]bool{}
	var cardLines strings.Builder
	for _, card := range cards {
		name := strings.TrimSpace(card.Name)
		if name == "" || seenCards[name] {
			continue
		}
		seenCards[name] = true
		shown := localizeCardName(nameCtx, cfg, name)
		if shown == "" {
			shown = name
		}
		cardLines.WriteString(name)
		cardLines.WriteString(" → ")
		cardLines.WriteString(shown)
		cardLines.WriteString("\n")
	}
	if cardLines.Len() > 0 {
		b.WriteString("牌名展示：\n")
		b.WriteString(cardLines.String())
	}
	seenPos := map[string]bool{}
	var posLines strings.Builder
	for _, card := range cards {
		name := strings.TrimSpace(card.PositionName)
		if name == "" || seenPos[name] {
			continue
		}
		seenPos[name] = true
		shown := T(nameCtx, name)
		if shown == "" {
			shown = name
		}
		posLines.WriteString(name)
		posLines.WriteString(" → ")
		posLines.WriteString(shown)
		posLines.WriteString("\n")
	}
	if posLines.Len() > 0 {
		b.WriteString("牌位展示：\n")
		b.WriteString(posLines.String())
	}
	return b.String()
}

func ctxWithAppLanguage(ctx context.Context, lang string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, ctxAppLanguage, normalizeContentLang(lang))
}
