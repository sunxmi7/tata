package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"tata/server/internal/readingflow"
)

const (
	followupRedrawMark  = "[[补抽]]"
	followupRedrawLimit = 3
)

func followupKindUsesRules(kind string) bool {
	switch kind {
	case "normal", "explore", "daily":
		return true
	default:
		return false
	}
}

// splitFollowupRedraw removes a trailing redraw marker from model output.
// The marker is ignored when the user themselves typed it.
func splitFollowupRedraw(output, userText string) (body, purpose string) {
	output = strings.TrimSpace(output)
	if output == "" {
		return "", ""
	}
	lines := strings.Split(output, "\n")
	cut := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if p, ok := parseRedrawMark(lines[i]); ok {
			cut = i
			if !strings.Contains(userText, followupRedrawMark) {
				purpose = p
			}
		}
		break
	}
	if cut >= 0 {
		lines = append(lines[:cut], lines[cut+1:]...)
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), purpose
}

func parseRedrawMark(line string) (string, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, followupRedrawMark) {
		return "", false
	}
	purpose := strings.TrimSpace(strings.TrimPrefix(line, followupRedrawMark))
	purpose = strings.TrimPrefix(purpose, "目的")
	purpose = strings.Trim(purpose, "：: \t")
	n := utf8.RuneCountInString(purpose)
	if n < 4 || n > 40 {
		return "", true
	}
	return purpose, true
}

// consumeFollowupStream drops a redraw-marker line from streamed text and holds a partial marker.
func consumeFollowupStream(pending, chunk string) (emit, next string) {
	buf := pending + chunk
	var b strings.Builder
	for {
		i := strings.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		line := buf[:i]
		buf = buf[i+1:]
		if _, ok := parseRedrawMark(line); ok {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if redrawMarkPending(buf) {
		return b.String(), buf
	}
	b.WriteString(buf)
	return b.String(), ""
}

func redrawMarkPending(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	return strings.HasPrefix(followupRedrawMark, t) || strings.HasPrefix(t, followupRedrawMark)
}

func (a *App) followupPrompt(ctx context.Context, readingID, uid int64, text string) (system, prompt string, err error) {
	var kind string
	var tarotistID *int64
	if err := a.Store.QueryRow(ctx, `SELECT type, tarotist_id FROM readings WHERE id=$1`, readingID).Scan(&kind, &tarotistID); err != nil {
		return "", "", err
	}
	if kind == "tarotist" {
		var cards *string
		var question string
		if err := a.Store.QueryRow(ctx, `SELECT question, cards FROM readings WHERE id=$1`, readingID).Scan(&question, &cards); err != nil {
			return "", "", err
		}
		cardText := ""
		if cards != nil {
			cardText = *cards
		}
		prompt = a.personaPrompt(ctx, tarotistID, uid) + "\n问题：" + question + "\n牌面：" + cardText + "\n追问：" + text + "\n不要改牌。把回答拆成不超过四个短气泡，气泡之间用空行分隔。"
		prompt += a.cardGlossaryBlock(ctx, contentLangFromContext(ctx), cardText)
		return readingflow.DefaultSystem("tarotist"), prompt, nil
	}
	prompt, err = a.buildFollowupPrompt(ctx, readingID, text)
	if err != nil {
		return "", "", err
	}
	return readingflow.FollowupSystem(), prompt, nil
}

func (a *App) buildFollowupPrompt(ctx context.Context, readingID int64, text string) (string, error) {
	var kind, question, cardsRaw, interpretation, drawMode, spreadName, themeKey, spreadTitle, themeTitle, positionsRaw, targetDate string
	err := a.Store.QueryRow(ctx, `SELECT r.type, r.question, COALESCE(r.cards,''), COALESCE(r.interpretation,''),
		COALESCE(r.draw_mode,''), COALESCE(r.spread_name,''), COALESCE(r.theme_key,''), COALESCE(r.target_date,''),
		COALESCE(s.name,''), COALESCE(s.theme_title,''), COALESCE(s.positions,'[]')
		FROM readings r
		LEFT JOIN spreads s ON s.id = r.spread_id
		WHERE r.id=$1`, readingID).Scan(
		&kind, &question, &cardsRaw, &interpretation, &drawMode, &spreadName, &themeKey, &targetDate,
		&spreadTitle, &themeTitle, &positionsRaw)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(spreadName) == "" {
		spreadName = spreadTitle
	}
	var positions []position
	_ = json.Unmarshal([]byte(positionsRaw), &positions)
	drawn := parseDrawnCards(cardsRaw)
	_, history, err := a.followupHistory(ctx, readingID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("只根据下列材料回答本轮追问。不要输出思考过程、规则说明或工作备注。\n")
	fmt.Fprintf(&b, "类型：%s\n", followupKindLabel(kind))
	if targetDate != "" {
		fmt.Fprintf(&b, "日期：%s\n", targetDate)
	}
	if q := strings.TrimSpace(question); q != "" {
		fmt.Fprintf(&b, "原问题：%s\n", q)
	} else {
		b.WriteString("原问题：用户没有另外填写问题。\n")
	}
	if themeTitle != "" {
		fmt.Fprintf(&b, "主题：%s\n", themeTitle)
	} else if themeKey != "" {
		fmt.Fprintf(&b, "主题：%s\n", themeKey)
	}
	if spreadName != "" {
		fmt.Fprintf(&b, "牌阵：%s\n", spreadName)
	}
	fmt.Fprintf(&b, "抽牌方式：%s\n", followupDrawModeLabel(drawMode))
	writeFollowupCards(&b, drawn, positions)
	if strings.TrimSpace(interpretation) != "" {
		b.WriteString("已展示解读：\n")
		fmt.Fprintf(&b, "%s\n", strings.TrimSpace(interpretation))
	}
	if n := len(history); n > 0 && history[n-1] == "用户："+strings.TrimSpace(text) {
		history = history[:n-1]
	}
	if len(history) > 0 {
		b.WriteString("此前追问：\n")
		for _, item := range history {
			fmt.Fprintf(&b, "%s\n", item)
		}
	}
	fmt.Fprintf(&b, "本轮追问：%s\n", strings.TrimSpace(text))
	writeFollowupFocus(&b)
	b.WriteString(a.cardGlossaryBlock(ctx, contentLangFromContext(ctx), cardsRaw))
	return b.String(), nil
}

func writeFollowupFocus(b *strings.Builder) {
	b.WriteString("直接回答本轮追问，只写一条完整答复。不要把已展示解读再讲一遍，不要重新抽牌，不要输出补抽标记。现有牌面能够回答的就回答；不能回答的写明边界。如果这是另一个独立问题，说明不沿用本次牌面，并建议重新占卜。\n")
}

// stripFollowupMarkup removes emphasis marks the model sometimes wraps around a sentence.
func stripFollowupMarkup(s string) string {
	for {
		start := strings.Index(s, "**")
		if start < 0 {
			break
		}
		rest := s[start+2:]
		end := strings.Index(rest, "**")
		if end < 0 {
			s = strings.ReplaceAll(s, "**", "")
			break
		}
		s = s[:start] + rest[:end] + rest[end+2:]
	}
	s = strings.ReplaceAll(s, "**", "")
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		lines = append(lines, strings.TrimLeft(line, "# "))
	}
	return strings.Join(lines, "\n")
}

func followupKindLabel(kind string) string {
	switch kind {
	case "daily":
		return "今日或明日运势"
	case "explore":
		return "探索"
	default:
		return "普通占卜"
	}
}

func followupDrawModeLabel(mode string) string {
	if mode == "numerology" {
		return "灵数抽牌"
	}
	return "常规抽牌"
}

func writeFollowupCards(b *strings.Builder, drawn []drawnCard, positions []position) {
	if len(drawn) == 0 {
		b.WriteString("牌面：尚未固定\n")
		return
	}
	b.WriteString("正式牌面：\n")
	var extra []string
	for i, card := range drawn {
		if strings.TrimSpace(card.PositionName) == "补抽" {
			extra = append(extra, formatFollowupCard(card, position{}))
			continue
		}
		pos, _ := positionAt(positions, card, i)
		if pos.Name == "" && i >= len(positions) && len(positions) > 0 {
			extra = append(extra, formatFollowupCard(card, position{}))
			continue
		}
		fmt.Fprintf(b, "%s\n", formatFollowupCard(card, pos))
	}
	if len(extra) > 0 {
		b.WriteString("补抽牌（不属于正式牌位）：\n")
		for _, line := range extra {
			fmt.Fprintf(b, "%s\n", line)
		}
	}
}

func formatFollowupCard(card drawnCard, pos position) string {
	name := strings.TrimSpace(card.PositionName)
	meaning := strings.TrimSpace(pos.Meaning)
	if name == "" {
		name = strings.TrimSpace(pos.Name)
	}
	if name == "" {
		name = "补抽"
	}
	line := fmt.Sprintf("%d. %s", card.Position, name)
	if card.Position <= 0 {
		line = name
	}
	if meaning != "" && name != "补抽" {
		line += "：" + meaning
	}
	cardName := strings.TrimSpace(card.Name)
	if cardName != "" {
		line += " / " + cardName + " " + orientationLabel(card.Orientation)
		line += fmt.Sprintf(" card_id=%d", card.CardID)
	}
	return line
}

func (a *App) followupHistory(ctx context.Context, readingID int64) (redraws, turns []string, err error) {
	rows, err := a.Store.Query(ctx, `SELECT role, style, content FROM reading_messages
		WHERE reading_id=$1 ORDER BY turn_id, seq`, readingID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var pendingPurpose string
	for rows.Next() {
		var role, style, content string
		if err := rows.Scan(&role, &style, &content); err != nil {
			return nil, nil, err
		}
		switch style {
		case "redraw":
			var offer redrawOffer
			if json.Unmarshal([]byte(content), &offer) == nil {
				pendingPurpose = strings.TrimSpace(offer.Purpose)
				if offer.Choice == "skip" {
					redraws = append(redraws, "用户跳过了补抽")
					pendingPurpose = ""
				}
			}
		case "single":
			var card drawnCard
			if json.Unmarshal([]byte(content), &card) == nil && card.Name != "" {
				item := "补抽牌 " + card.Name + " " + orientationLabel(card.Orientation)
				if pendingPurpose != "" {
					item += "，目的：" + pendingPurpose
				}
				redraws = append(redraws, item)
			}
			pendingPurpose = ""
		default:
			text := strings.TrimSpace(content)
			if text == "" || strings.HasPrefix(text, "{") {
				continue
			}
			if role == "user" {
				turns = append(turns, "用户："+text)
			} else if role == "assistant" {
				turns = append(turns, "回答："+text)
			}
		}
	}
	return redraws, turns, rows.Err()
}

func (a *App) followupRedrawCount(ctx context.Context, readingID int64) (int, error) {
	var n int
	err := a.Store.QueryRow(ctx, `SELECT count(*) FROM reading_messages
		WHERE reading_id=$1 AND style='redraw' AND COALESCE(content::json->>'choice','')='draw'`, readingID).Scan(&n)
	return n, err
}

func (a *App) followupRedrawOpen(ctx context.Context, readingID int64) (bool, error) {
	var n int
	err := a.Store.QueryRow(ctx, `SELECT count(*) FROM reading_messages
		WHERE reading_id=$1 AND style='redraw' AND COALESCE(content::json->>'choice','')=''`, readingID).Scan(&n)
	return n > 0, err
}
