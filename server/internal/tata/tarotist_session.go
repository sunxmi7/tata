package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"tata/server/internal/readingflow"
	"tata/server/internal/tarotreaders"
)

const tarotistSessionStyle = "session"

func (a *App) resumeTarotistSession(ctx context.Context, uid int64) (map[string]any, bool, error) {
	if uid <= 0 {
		return nil, false, nil
	}
	var id int64
	err := a.Store.QueryRow(ctx, `SELECT id FROM readings
		WHERE user_id=$1 AND type='tarotist' AND session_flow=TRUE AND deleted_at IS NULL
		AND status NOT IN ('COMPLETED')
		ORDER BY id DESC LIMIT 1`, uid).Scan(&id)
	if err != nil {
		return nil, false, nil
	}
	item, err := a.loadReading(ctx, id)
	if err != nil {
		return nil, false, err
	}
	return item, true, nil
}

func (a *App) startTarotistSession(ctx context.Context, uid, readingID int64, firstQuestion string) error {
	if _, err := a.Store.Exec(ctx, `UPDATE readings SET session_flow=TRUE, question='', clarify_rounds=0, updated_at=now() WHERE id=$1`, readingID); err != nil {
		return err
	}
	var tarotistID *int64
	if err := a.Store.QueryRow(ctx, `SELECT tarotist_id FROM readings WHERE id=$1`, readingID).Scan(&tarotistID); err != nil {
		return err
	}
	if err := a.savePersonaSnapshot(ctx, readingID, tarotistID); err != nil {
		return err
	}
	if err := a.ensureTarotistOpening(ctx, uid, readingID); err != nil {
		return err
	}
	firstQuestion = strings.TrimSpace(firstQuestion)
	if firstQuestion == "" {
		return nil
	}
	_, err := a.advanceTarotistTalk(ctx, uid, readingID, firstQuestion)
	return err
}

func (a *App) ensureTarotistOpening(ctx context.Context, uid, readingID int64) error {
	var n int
	if err := a.Store.QueryRow(ctx, `SELECT count(*) FROM reading_messages WHERE reading_id=$1 AND style=$2`, readingID, tarotistSessionStyle).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	block := a.personaForReading(ctx, readingID, uid, "")
	prompt := "【塔罗师开场】\n" + tarotreaders.VisibleCue(block) + "\n用户刚选定你。先说一句，请对方讲想看的事。不讲牌，不编造对方还没说的事。只写这一句开场。"
	reply := a.tarotistSessionReply(ctx, uid, readingID, block, prompt, cannedTarotistOpening(block))
	return a.insertSessionMessage(ctx, readingID, 0, 1, "assistant", reply)
}

func (a *App) appTarotistTalk(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.ownReading(r.Context(), id, uid, ""); err != nil {
		return err
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := decode(r, &req); err != nil || strings.TrimSpace(req.Text) == "" {
		return biz("请先说想看的事")
	}
	if len([]rune(strings.TrimSpace(req.Text))) > 200 {
		return biz("问题超过 200 个码点，正式计数口径尚未确认")
	}
	if _, err := a.advanceTarotistTalk(r.Context(), uid, id, strings.TrimSpace(req.Text)); err != nil {
		return err
	}
	item, err := a.loadReadingAbs(r.Context(), r, id)
	if err != nil {
		return err
	}
	messages, err := a.loadConversation(r, id)
	if err != nil {
		return err
	}
	item["reading_id"] = id
	item["messages"] = messages
	item["has_more"] = false
	writeOK(w, item)
	return nil
}

func (a *App) advanceTarotistTalk(ctx context.Context, uid, readingID int64, text string) (string, error) {
	var kind, status, question string
	var sessionFlow bool
	var rounds int
	if err := a.Store.QueryRow(ctx, `SELECT type, status, COALESCE(question,''), session_flow, clarify_rounds FROM readings WHERE id=$1`,
		readingID).Scan(&kind, &status, &question, &sessionFlow, &rounds); err != nil {
		return "", err
	}
	if kind != "tarotist" || !sessionFlow {
		return "", biz("当前记录不能对话")
	}
	switch status {
	case "QUESTION_CREATED", "SPREAD_SELECTED", "SHUFFLING", "CUTTING":
	default:
		return "", biz("牌面固定后不能再改这一局要看的问题")
	}
	if strings.Contains(text, "别这样说") || strings.Contains(text, "不舒服") {
		_, _ = a.Store.Exec(ctx, `UPDATE app_users SET tease_off=true WHERE id=$1`, uid)
	}
	turn, err := a.nextSessionTurn(ctx, readingID)
	if err != nil {
		return "", err
	}
	if err := a.insertSessionMessage(ctx, readingID, turn, 0, "user", text); err != nil {
		return "", err
	}
	det := detectQuestion(text)
	action := "clarify"
	switch {
	case det.Kind == questionInvalid:
		action = "retry"
	case det.Kind == questionSpecific || rounds >= 2:
		action = "confirm"
	default:
		action = "clarify"
	}
	if strings.TrimSpace(question) != "" && action != "confirm" && action != "retry" {
		action = "confirm"
	}
	block := a.personaForReading(ctx, readingID, uid, text)
	history := a.tarotistSessionTranscript(ctx, readingID)
	var reply string
	switch action {
	case "retry":
		prompt := "【塔罗师对话】\n" + tarotreaders.VisibleCue(block) + "\n" + history + "用户说：" + text + "\n还看不出在问什么。请对方再说一次，不要进入选阵，不要讲牌。"
		reply = a.tarotistSessionReply(ctx, uid, readingID, block, prompt, cannedTarotistRetry(block))
	case "clarify":
		prompt := "【塔罗师对话】\n" + tarotreaders.VisibleCue(block) + "\n" + history + "用户说：" + text + "\n问题还不够清楚。按你的澄清方式只问一层，把问题收窄。不要解读，不要假装已经抽牌。"
		reply = a.tarotistSessionReply(ctx, uid, readingID, block, prompt, cannedTarotistClarify(block))
		if _, err := a.Store.Exec(ctx, `UPDATE readings SET clarify_rounds=clarify_rounds+1, updated_at=now() WHERE id=$1`, readingID); err != nil {
			return "", err
		}
	default:
		spreadID, spreadName := a.pickTarotistSpread(ctx, readingID, text)
		prompt := "【塔罗师对话】\n" + tarotreaders.VisibleCue(block) + "\n" + history + "已确认问题：" + text + "\n建议牌阵：" + spreadName + "\n确认这句问题，并用你的口气说明为什么这样看。提醒对方确认牌阵后再抽牌。不要解读。"
		reply = a.tarotistSessionReply(ctx, uid, readingID, block, prompt, cannedTarotistConfirm(block, text, spreadName))
		if _, err := a.Store.Exec(ctx, `UPDATE readings SET question=$1, suggested_spread_id=$2, updated_at=now() WHERE id=$3`, text, nullIfZero(spreadID), readingID); err != nil {
			return "", err
		}
	}
	if err := a.insertSessionMessage(ctx, readingID, turn, 1, "assistant", reply); err != nil {
		return "", err
	}
	return action, nil
}

func (a *App) tarotistSessionReply(ctx context.Context, uid, readingID int64, block, prompt, fallback string) string {
	ctx = mergeAIBill(ctx, aiBill{UserID: uid, ReadingID: readingID, Kind: "tarotist_session", ChargeKey: chargeKeyPlay})
	_, _, text, err := a.runEinoVars(ctx, "tarotist", map[string]any{"question": prompt, "system": readingflow.TarotistSystem(block)})
	text = strings.TrimSpace(text)
	if err != nil || text == "" || strings.HasPrefix(text, "【演示解读】") {
		return fallback
	}
	return text
}

func (a *App) pickTarotistSpread(ctx context.Context, readingID int64, question string) (int64, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	if err == nil {
		payload := map[string]any{"question": strings.TrimSpace(question)}
		if err := a.attachRecommendation(req, payload); err == nil {
			if list, _ := payload["recommended_spreads"].([]map[string]any); len(list) > 0 {
				id, _ := list[0]["id"].(int64)
				name, _ := list[0]["name"].(string)
				if id > 0 && strings.TrimSpace(name) != "" {
					a.rememberRecommendation(ctx, readingID, payload)
					return id, name
				}
			}
		}
	}
	var id int64
	var name string
	err = a.Store.QueryRow(ctx, `SELECT id, name FROM spreads WHERE enabled=TRUE AND theme_key='' AND depth_group<>'' ORDER BY recommended DESC, id LIMIT 1`).Scan(&id, &name)
	if err != nil {
		return 0, "普通牌阵"
	}
	return id, name
}

func (a *App) tarotistSessionTranscript(ctx context.Context, readingID int64) string {
	rows, err := a.Store.Query(ctx, `SELECT role, content FROM reading_messages WHERE reading_id=$1 AND style=$2 ORDER BY turn_id, seq`, readingID, tarotistSessionStyle)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("本局对话：\n")
	for rows.Next() {
		var role, content string
		if err := rows.Scan(&role, &content); err != nil {
			return b.String()
		}
		text := strings.TrimSpace(content)
		if text == "" {
			continue
		}
		if role == "user" {
			fmt.Fprintf(&b, "用户：%s\n", text)
		} else {
			fmt.Fprintf(&b, "塔罗师：%s\n", text)
		}
	}
	return b.String()
}

func (a *App) maybeTarotistDrawPrompt(ctx context.Context, uid, readingID int64) {
	var kind string
	var sessionFlow bool
	if err := a.Store.QueryRow(ctx, `SELECT type, session_flow FROM readings WHERE id=$1`, readingID).Scan(&kind, &sessionFlow); err != nil {
		return
	}
	if kind != "tarotist" || !sessionFlow {
		return
	}
	var n int
	_ = a.Store.QueryRow(ctx, `SELECT count(*) FROM reading_messages WHERE reading_id=$1 AND style=$2 AND content LIKE '%抽牌%'`, readingID, tarotistSessionStyle).Scan(&n)
	if n > 0 {
		return
	}
	block := a.personaForReading(ctx, readingID, uid, "")
	prompt := "【塔罗师对话】\n" + tarotreaders.VisibleCue(block) + "\n牌阵已经确认。请对方自己抽牌。不要解读，不要编造牌面。"
	reply := a.tarotistSessionReply(ctx, uid, readingID, block, prompt, cannedTarotistDraw(block))
	turn, err := a.nextSessionTurn(ctx, readingID)
	if err != nil {
		return
	}
	_ = a.insertSessionMessage(ctx, readingID, turn, 1, "assistant", reply)
}

func cannedTarotistDraw(block string) string {
	switch tarotistNameFromBlock(block) {
	case "明序":
		return "牌阵定了。你按这个顺序自己抽牌，抽完我再按牌位看。"
	case "隐川":
		return "抽牌。"
	case "照野":
		return "牌阵你确认了。自己抽，抽完我按牌面说。"
	default:
		return "牌阵已经选好。你慢慢抽，抽完我们再看。"
	}
}

func (a *App) nextSessionTurn(ctx context.Context, readingID int64) (int64, error) {
	var turn int64
	if err := a.Store.QueryRow(ctx, `SELECT COALESCE(max(turn_id),0)+1 FROM reading_messages WHERE reading_id=$1`, readingID).Scan(&turn); err != nil {
		return 0, err
	}
	if turn <= 0 {
		turn = 1
	}
	return turn, nil
}

func (a *App) insertSessionMessage(ctx context.Context, readingID, turn int64, seq int, role, content string) error {
	_, err := a.Store.Exec(ctx, `INSERT INTO reading_messages(reading_id, turn_id, seq, role, kind, style, content) VALUES ($1,$2,$3,$4,'',$5,$6)`,
		readingID, turn, seq, role, tarotistSessionStyle, content)
	return err
}

func cannedTarotistOpening(block string) string {
	switch tarotistNameFromBlock(block) {
	case "明序":
		return "先把你想看的事说清楚。你现在最想确认的是什么？"
	case "隐川":
		return "说你想看的那件事。"
	case "照野":
		return "别绕。你到底想看什么？"
	default:
		return "你可以慢慢说。现在最想看清的，是哪一件事？"
	}
}

func cannedTarotistClarify(block string) string {
	switch tarotistNameFromBlock(block) {
	case "明序":
		return "先确认一下：你到底在问什么？这件事里，哪一个变量最关键？"
	case "隐川":
		return "还缺一点。你最想看清的是哪一层？"
	case "照野":
		return "这句还太空。具体一点，你到底想看什么？"
	default:
		return "我听到了。这件事里，你现在最想看清的是哪一点？"
	}
}

func cannedTarotistRetry(block string) string {
	switch tarotistNameFromBlock(block) {
	case "隐川":
		return "还听不出问题。再说一次。"
	case "照野":
		return "这句看不出你在问什么。重说。"
	default:
		return "还看不出你想问什么。请再说一次你关心的事。"
	}
}

func cannedTarotistConfirm(block, question, spreadName string) string {
	switch tarotistNameFromBlock(block) {
	case "明序":
		return fmt.Sprintf("问题先定为：%s。我建议用「%s」来看，层次比较清楚。你确认后再抽牌。", question, spreadName)
	case "隐川":
		return fmt.Sprintf("就看：%s。用「%s」。确认后抽牌。", question, spreadName)
	case "照野":
		return fmt.Sprintf("就问这句：%s。我建议「%s」。你确认，然后自己抽牌。", question, spreadName)
	default:
		return fmt.Sprintf("我们就看这句：%s。我建议用「%s」，慢一点把这件事看清。你确认后再抽牌。", question, spreadName)
	}
}

func tarotistNameFromBlock(block string) string {
	_, rest, ok := strings.Cut(block, "人设：")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "。")
	return strings.TrimSpace(name)
}

func (a *App) requireTarotistQuestion(ctx context.Context, readingID int64) error {
	var kind, question string
	var sessionFlow bool
	if err := a.Store.QueryRow(ctx, `SELECT type, COALESCE(question,''), session_flow FROM readings WHERE id=$1`, readingID).Scan(&kind, &question, &sessionFlow); err != nil {
		return err
	}
	if kind == "tarotist" && sessionFlow && strings.TrimSpace(question) == "" {
		return biz("请先把问题说清楚")
	}
	return nil
}

func (a *App) buildTarotistFollowupPrompt(ctx context.Context, readingID, uid int64, tarotistID *int64, text string) (string, error) {
	var question, cardsRaw, interpretation, spreadName, positionsRaw string
	err := a.Store.QueryRow(ctx, `SELECT r.question, COALESCE(r.cards,''), COALESCE(r.interpretation,''),
		COALESCE(NULLIF(r.spread_name,''), COALESCE(s.name,'')), COALESCE(s.positions,'[]')
		FROM readings r LEFT JOIN spreads s ON s.id=r.spread_id WHERE r.id=$1`, readingID).
		Scan(&question, &cardsRaw, &interpretation, &spreadName, &positionsRaw)
	if err != nil {
		return "", err
	}
	var positions []position
	_ = json.Unmarshal([]byte(positionsRaw), &positions)
	drawn := parseDrawnCards(cardsRaw)
	history, err := a.tarotistFollowupHistory(ctx, readingID, text)
	if err != nil {
		return "", err
	}
	block := a.personaForReading(ctx, readingID, uid, question+"\n"+text)
	var b strings.Builder
	b.WriteString("只根据本局材料回答本轮追问。不要输出思考过程、规则说明或工作备注。\n")
	if cue := tarotreaders.VisibleCue(block); cue != "" {
		b.WriteString(cue)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "原问题：%s\n", strings.TrimSpace(question))
	if spreadName != "" {
		fmt.Fprintf(&b, "牌阵：%s\n", spreadName)
	}
	writeFollowupCards(&b, drawn, positions)
	if strings.TrimSpace(interpretation) != "" {
		b.WriteString("已展示解读：\n")
		b.WriteString(strings.TrimSpace(interpretation))
		b.WriteByte('\n')
	}
	if session := a.tarotistSessionTranscript(ctx, readingID); session != "" {
		b.WriteString(session)
	}
	if len(history) > 0 {
		b.WriteString("此前追问：\n")
		for _, item := range history {
			fmt.Fprintf(&b, "%s\n", item)
		}
	}
	fmt.Fprintf(&b, "本轮追问：%s\n", strings.TrimSpace(text))
	b.WriteString("直接回答本轮追问，只写一条完整答复。不要把已展示解读再讲一遍，不要重新抽牌，不要建议补抽。现有牌面能够回答的就回答；不能回答的写明边界。如果这是另一个独立问题，说明这副牌不回答新问题，并建议重新开一局。\n")
	return b.String(), nil
}

func (a *App) tarotistFollowupHistory(ctx context.Context, readingID int64, current string) ([]string, error) {
	rows, err := a.Store.Query(ctx, `SELECT role, style, content FROM reading_messages WHERE reading_id=$1 ORDER BY turn_id, seq`, readingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var history []string
	for rows.Next() {
		var role, style, content string
		if err := rows.Scan(&role, &style, &content); err != nil {
			return nil, err
		}
		if style == tarotistSessionStyle || style == "followup" || style == "redraw" || style == "single" {
			continue
		}
		text := strings.TrimSpace(content)
		if text == "" || strings.HasPrefix(text, "{") {
			continue
		}
		if role == "user" {
			history = append(history, "用户："+text)
		} else if role == "assistant" {
			history = append(history, "回答："+text)
		}
	}
	if n := len(history); n > 0 && history[n-1] == "用户："+strings.TrimSpace(current) {
		history = history[:n-1]
	}
	return history, rows.Err()
}

func (a *App) maybeTarotistFollowupSuggestions(ctx context.Context, readingID, uid int64) {
	var kind, status, question, interpretation string
	var sessionFlow bool
	if err := a.Store.QueryRow(ctx, `SELECT type, status, COALESCE(question,''), COALESCE(interpretation,''), session_flow FROM readings WHERE id=$1`,
		readingID).Scan(&kind, &status, &question, &interpretation, &sessionFlow); err != nil {
		return
	}
	if kind != "tarotist" || !sessionFlow || status != "COMPLETED" || strings.TrimSpace(interpretation) == "" {
		return
	}
	if err := rejectFreeFollowup(ctx, a.Store, uid, readingID, kind); err != nil {
		return
	}
	if limit, ok, err := loadFollowupLimit(ctx, a.Store); err == nil && ok {
		var used int
		_ = a.Store.QueryRow(ctx, `SELECT count(DISTINCT turn_id) FROM reading_messages WHERE reading_id=$1 AND role='user' AND COALESCE(style,'')<>'session'`, readingID).Scan(&used)
		if used >= limit {
			return
		}
	}
	var lastUserTurn int64
	_ = a.Store.QueryRow(ctx, `SELECT COALESCE(max(turn_id),0) FROM reading_messages WHERE reading_id=$1 AND role='user' AND COALESCE(style,'')<>'session'`, readingID).Scan(&lastUserTurn)
	var existing int
	_ = a.Store.QueryRow(ctx, `SELECT count(*) FROM reading_messages WHERE reading_id=$1 AND style='followup' AND turn_id>$2`, readingID, lastUserTurn).Scan(&existing)
	if existing > 0 {
		return
	}
	block := a.personaForReading(ctx, readingID, uid, question)
	prompt := "【塔罗师推荐追问】\n" + tarotreaders.VisibleCue(block) + "\n原问题：" + question + "\n已展示解读：" + interpretation + "\n给出 2 到 3 条可继续问的追问，每行一条，不要序号。不要建议补抽，不要换成另一个独立问题。"
	billCtx := mergeAIBill(ctx, aiBill{UserID: uid, ReadingID: readingID, Kind: "tarotist_suggest", ChargeKey: chargeKeyPlay})
	_, _, text, err := a.runEinoVars(billCtx, "tarotist", map[string]any{"question": prompt, "system": readingflow.TarotistSystem(block)})
	options := parseTarotistSuggestions(text)
	if err != nil || len(options) < 2 {
		return
	}
	if len(options) > 3 {
		options = options[:3]
	}
	raw, _ := json.Marshal(map[string]any{"title": "继续解读", "options": options})
	turn := lastUserTurn
	if turn <= 0 {
		turn = 1
	}
	var seq int
	_ = a.Store.QueryRow(ctx, `SELECT COALESCE(max(seq),0)+1 FROM reading_messages WHERE reading_id=$1 AND turn_id=$2`, readingID, turn).Scan(&seq)
	_, _ = a.Store.Exec(ctx, `INSERT INTO reading_messages(reading_id, turn_id, seq, role, kind, style, content) VALUES ($1,$2,$3,'assistant','suggestion','followup',$4)`,
		readingID, turn, seq, string(raw))
}

func parseTarotistSuggestions(text string) []map[string]any {
	var options []map[string]any
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "0123456789.-、）) ")
		if line == "" || strings.HasPrefix(line, "【") {
			continue
		}
		options = append(options, map[string]any{"text": line})
		if len(options) == 3 {
			break
		}
	}
	return options
}

