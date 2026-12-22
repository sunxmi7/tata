package tata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	timeLetterQuota     = 3
	timeLetterHeartMax  = 200
	timeLetterNotFound  = "信件不存在"
	timeLetterDateMsg   = "请选择未来的日期"
	timeLetterHeartMsg  = "请先写下心事"
	timeLetterLockedMsg = "还不能拆开这封信"
	timeLetterSavedSQL  = `abandoned_at IS NULL AND quota_consumed=true`
)

type timeLetterRow struct {
	ID               int64
	UserID           int64
	Status           string
	OpenDate         string
	SealedDate       string
	Heart            string
	SpreadID         sql.NullInt64
	SpreadName       string
	Cards            sql.NullString
	DeckCode         string
	LetterTitle      string
	LetterParagraphs string
	LetterSign       string
	LetterLang       string
	FailReason       sql.NullString
	QuotaConsumed    bool
	OpenedAt         sql.NullTime
	UpdatedAt        time.Time
}

func (a *App) appTimeLetterSummary(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	out, err := a.timeLetterSummary(r, uid)
	if err != nil {
		return err
	}
	writeOK(w, out)
	return nil
}

func (a *App) appListTimeLetters(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	limit := parseLimit(q.Get("limit"), 20, 100)
	bucket := strings.TrimSpace(q.Get("bucket"))
	if bucket != "" && bucket != "waiting" && bucket != "openable" && bucket != "opened" {
		return biz("bucket 不正确")
	}
	var beforeID int64
	if s := q.Get("before_id"); s != "" {
		v, perr := strconv.ParseInt(s, 10, 64)
		if perr != nil || v <= 0 {
			return biz("before_id 不正确")
		}
		beforeID = v
	}
	cycle := a.userCycle(r, uid)
	where := []string{"user_id=$1", timeLetterSavedSQL}
	args := []any{uid}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	switch bucket {
	case "waiting":
		add("(status IN ('GENERATING','FAILED_RETRYABLE','CARDS_FIXED') OR (status='SEALED' AND open_date>$%d))", cycle)
	case "openable":
		add("status='SEALED' AND open_date<=$%d", cycle)
	case "opened":
		where = append(where, "status='OPENED'")
	}
	if beforeID > 0 {
		add("id<$%d", beforeID)
	}
	args = append(args, limit+1)
	rows, err := a.Store.Query(r.Context(), `SELECT id, status, open_date, sealed_date, heart, letter_title FROM time_letters WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id int64
		var status, openDate, sealedDate, heart, title string
		if err := rows.Scan(&id, &status, &openDate, &sealedDate, &heart, &title); err != nil {
			return err
		}
		items = append(items, a.timeLetterListItem(r.Context(), id, status, openDate, sealedDate, heart, title, cycle))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	var next int64
	if hasMore && len(items) > 0 {
		next, _ = items[len(items)-1]["id"].(int64)
	}
	writeOK(w, map[string]any{"items": items, "has_more": hasMore, "next_cursor": next, "limit": limit})
	return nil
}

func (a *App) appCreateTimeLetter(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	var req struct {
		OpenDate string      `json:"open_date"`
		Heart    string      `json:"heart"`
		SpreadID int64       `json:"spread_id"`
		Cards    []drawnCard `json:"cards"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	cycle := a.userCycle(r, uid)
	if err := requireFutureDate(req.OpenDate, cycle); err != nil {
		return err
	}
	heart := strings.TrimSpace(req.Heart)
	if heart == "" {
		return biz(timeLetterHeartMsg)
	}
	if utf8.RuneCountInString(heart) > timeLetterHeartMax {
		return biz("心事超过 200 字")
	}
	if req.SpreadID <= 0 {
		return biz("请先选择牌阵")
	}
	var spreadName string
	err = a.Store.QueryRow(r.Context(), `SELECT name FROM spreads WHERE id=$1 AND enabled=true AND theme_key='' AND depth_group<>''`, req.SpreadID).Scan(&spreadName)
	if err != nil {
		return biz("牌阵不可用")
	}
	cards, err := validateDrawnCards(r.Context(), a, req.SpreadID, req.Cards)
	if err != nil {
		return err
	}
	deck := a.readingDeckCode(r.Context(), uid)
	tx, err := a.Store.Begin(r.Context())
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock($1)`, uid); err != nil {
		return err
	}
	var used int
	if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM time_letters WHERE user_id=$1 AND quota_consumed=true`, uid).Scan(&used); err != nil {
		return err
	}
	if used >= timeLetterQuota {
		return bizCode("time_letter_quota_exhausted", "时光来信次数已用完")
	}
	var id int64
	err = tx.QueryRow(r.Context(), `INSERT INTO time_letters(user_id, status, open_date, heart, spread_id, spread_name, cards, deck_code, quota_consumed)
		VALUES ($1,'CARDS_FIXED',$2,$3,$4,$5,$6,$7,true) RETURNING id`,
		uid, strings.TrimSpace(req.OpenDate), heart, req.SpreadID, spreadName, mustJSON(cards), deck).Scan(&id)
	if err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	if _, err := a.ensureTimeLetterJob(r.Context(), uid, id); err != nil {
		row, loadErr := a.loadTimeLetter(r.Context(), uid, id)
		if loadErr != nil {
			return err
		}
		return a.writeTimeLetterDetail(w, r, uid, row)
	}
	row, err := a.loadTimeLetter(r.Context(), uid, id)
	if err != nil {
		return err
	}
	return a.writeTimeLetterDetail(w, r, uid, row)
}

func (a *App) appGetTimeLetter(w http.ResponseWriter, r *http.Request) error {
	uid, row, err := a.timeLetterActor(r)
	if err != nil {
		return err
	}
	return a.writeTimeLetterDetail(w, r, uid, row)
}

func (a *App) appTimeLetterSpreadChoices(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	heart := strings.TrimSpace(r.URL.Query().Get("heart"))
	if heart == "" {
		return biz(timeLetterHeartMsg)
	}
	if utf8.RuneCountInString(heart) > timeLetterHeartMax {
		return biz("心事超过 200 字")
	}
	row := &timeLetterRow{Heart: heart}
	spreads, err := a.ordinarySpreadChoiceItems(r, row)
	if err != nil {
		return err
	}
	if len(spreads) == 0 {
		return biz("牌阵不可用")
	}
	spreads = a.recommendTimeLetterSpreads(r, row, spreads)
	out := map[string]any{"spreads": spreads}
	if deck := a.userDeckBackView(r, uid); deck != nil {
		out["deck"] = deck
		out["deck_back_url"] = deck["back_url"]
	}
	writeOK(w, out)
	return nil
}

func (a *App) appSealTimeLetter(w http.ResponseWriter, r *http.Request) error {
	uid, row, err := a.timeLetterActor(r)
	if err != nil {
		return err
	}
	if err := decodeOptionalEmpty(r); err != nil {
		return err
	}
	switch row.Status {
	case "SEALED", "OPENED":
		return a.writeTimeLetterDetail(w, r, uid, row)
	case "CARDS_FIXED", "FAILED_RETRYABLE", "GENERATING":
	default:
		return biz("当前状态不能封存")
	}
	if strings.TrimSpace(row.Heart) == "" || !row.Cards.Valid || strings.TrimSpace(row.Cards.String) == "" {
		return biz("牌面尚未固定")
	}
	if _, err := a.ensureTimeLetterJob(r.Context(), uid, row.ID); err != nil {
		row, loadErr := a.loadTimeLetter(r.Context(), uid, row.ID)
		if loadErr != nil {
			return err
		}
		return a.writeTimeLetterDetail(w, r, uid, row)
	}
	row, err = a.loadTimeLetter(r.Context(), uid, row.ID)
	if err != nil {
		return err
	}
	return a.writeTimeLetterDetail(w, r, uid, row)
}

func (a *App) appOpenTimeLetter(w http.ResponseWriter, r *http.Request) error {
	uid, row, err := a.timeLetterActor(r)
	if err != nil {
		return err
	}
	if err := decodeOptionalEmpty(r); err != nil {
		return err
	}
	cycle := a.userCycle(r, uid)
	if row.Status == "OPENED" {
		return a.writeTimeLetterDetail(w, r, uid, row)
	}
	if row.Status != "SEALED" || row.OpenDate > cycle {
		return bizCode("time_letter_not_due", timeLetterLockedMsg)
	}
	if _, err := a.Store.Exec(r.Context(), `UPDATE time_letters SET status='OPENED', opened_at=now(), updated_at=now() WHERE id=$1 AND user_id=$2 AND status='SEALED'`, row.ID, uid); err != nil {
		return err
	}
	row, err = a.loadTimeLetter(r.Context(), uid, row.ID)
	if err != nil {
		return err
	}
	return a.writeTimeLetterDetail(w, r, uid, row)
}

func (a *App) timeLetterActor(r *http.Request) (int64, *timeLetterRow, error) {
	uid, err := a.appActor(r)
	if err != nil {
		return 0, nil, err
	}
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	row, err := a.loadTimeLetter(r.Context(), uid, id)
	if err != nil {
		return 0, nil, err
	}
	return uid, row, nil
}

func (a *App) loadTimeLetter(ctx context.Context, uid, id int64) (*timeLetterRow, error) {
	row := &timeLetterRow{}
	err := a.Store.QueryRow(ctx, `SELECT id, user_id, status, open_date, sealed_date, heart, spread_id, spread_name, cards, deck_code, letter_title, letter_paragraphs, letter_sign, letter_lang, fail_reason, quota_consumed, opened_at, updated_at
		FROM time_letters WHERE id=$1 AND user_id=$2 AND `+timeLetterSavedSQL, id, uid).
		Scan(&row.ID, &row.UserID, &row.Status, &row.OpenDate, &row.SealedDate, &row.Heart, &row.SpreadID, &row.SpreadName, &row.Cards, &row.DeckCode, &row.LetterTitle, &row.LetterParagraphs, &row.LetterSign, &row.LetterLang, &row.FailReason, &row.QuotaConsumed, &row.OpenedAt, &row.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, bizCode("time_letter_not_found", timeLetterNotFound)
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (a *App) timeLetterRemaining(ctx context.Context, uid int64) (int, error) {
	var used int
	if err := a.Store.QueryRow(ctx, `SELECT count(*) FROM time_letters WHERE user_id=$1 AND quota_consumed=true`, uid).Scan(&used); err != nil {
		return 0, err
	}
	left := timeLetterQuota - used
	if left < 0 {
		return 0, nil
	}
	return left, nil
}

func (a *App) timeLetterSummary(r *http.Request, uid int64) (map[string]any, error) {
	cycle := a.userCycle(r, uid)
	minOpen, err := nextBusinessDate(cycle)
	if err != nil {
		return nil, err
	}
	remaining, err := a.timeLetterRemaining(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	var openable int
	if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM time_letters WHERE user_id=$1 AND `+timeLetterSavedSQL+` AND status='SEALED' AND open_date<=$2`, uid, cycle).Scan(&openable); err != nil {
		return nil, err
	}
	return map[string]any{
		"remaining":      remaining,
		"total":          timeLetterQuota,
		"can_create":     remaining > 0,
		"openable_count": openable,
		"business_date":  cycle,
		"min_open_date":  minOpen,
	}, nil
}

func (a *App) writeTimeLetterDetail(w http.ResponseWriter, r *http.Request, uid int64, row *timeLetterRow) error {
	out, err := a.timeLetterDetail(r, uid, row)
	if err != nil {
		return err
	}
	writeOK(w, out)
	return nil
}

func (a *App) timeLetterDetail(r *http.Request, uid int64, row *timeLetterRow) (map[string]any, error) {
	cycle := a.userCycle(r, uid)
	bucket := timeLetterBucket(row.Status, row.OpenDate, cycle)
	locked := bucket == "waiting"
	remaining, err := a.timeLetterRemaining(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	due := row.OpenDate <= cycle
	out := map[string]any{
		"id":              row.ID,
		"status":          row.Status,
		"bucket":          bucket,
		"status_label":    T(r.Context(), timeLetterStatusLabel(row.Status, bucket)),
		"open_date":       row.OpenDate,
		"sealed_date":     emptyAsNil(row.SealedDate),
		"business_date":   cycle,
		"locked":          locked,
		"can_review":      (row.Status == "SEALED" && due) || row.Status == "OPENED",
		"can_open":        row.Status == "SEALED" && due,
		"can_seal":        row.Status == "FAILED_RETRYABLE" || row.Status == "CARDS_FIXED",
		"can_abandon":     false,
		"heart_max_runes": timeLetterHeartMax,
		"remaining":       remaining,
		"heart":           nil,
		"spread_id":       nil,
		"spread_name":     nil,
		"positions":       nil,
		"cards":           nil,
		"letter":          nil,
		"fail_reason":     nil,
		"deck_code":       emptyAsNil(row.DeckCode),
		"deck_back_url":   nil,
	}
	if deck := a.userDeckBackView(r, uid); deck != nil {
		out["deck_back_url"] = deck["back_url"]
		if row.DeckCode == "" {
			out["deck_code"] = deck["code"]
		}
	}
	if row.FailReason.Valid && strings.TrimSpace(row.FailReason.String) != "" {
		out["fail_reason"] = T(r.Context(), row.FailReason.String)
	}
	if locked {
		return out, nil
	}
	out["heart"] = emptyAsNil(row.Heart)
	if row.SpreadID.Valid {
		out["spread_id"] = row.SpreadID.Int64
		out["spread_name"] = T(r.Context(), row.SpreadName)
		out["positions"] = a.timeLetterPositions(r, row.SpreadID.Int64)
	}
	if row.Cards.Valid && strings.TrimSpace(row.Cards.String) != "" {
		out["cards"] = localizeJSONFields(r.Context(), json.RawMessage(row.Cards.String), "name", "position_name")
	}
	if row.Status == "OPENED" {
		out["letter"] = timeLetterView(row)
	}
	return out, nil
}

func (a *App) timeLetterListItem(ctx context.Context, id int64, status, openDate, sealedDate, heart, title, cycle string) map[string]any {
	bucket := timeLetterBucket(status, openDate, cycle)
	item := map[string]any{
		"id":            id,
		"status":        status,
		"bucket":        bucket,
		"status_label":  T(ctx, timeLetterStatusLabel(status, bucket)),
		"open_date":     openDate,
		"sealed_date":   emptyAsNil(sealedDate),
		"heart_preview": nil,
		"letter_title":  nil,
		"can_open":      bucket == "openable",
		"locked":        bucket == "waiting",
	}
	if bucket != "waiting" {
		item["heart_preview"] = emptyAsNil(previewRunes(heart, 40))
	}
	if bucket == "opened" {
		item["letter_title"] = emptyAsNil(title)
	}
	return item
}

func (a *App) ordinarySpreadChoiceItems(r *http.Request, row *timeLetterRow) ([]map[string]any, error) {
	rows, err := a.Store.Query(r.Context(), `SELECT id, name, description, short_sentence, card_count, recommended, thumbnail, positions FROM spreads WHERE enabled=true AND theme_key='' AND depth_group<>'' ORDER BY recommended DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	spreads := []map[string]any{}
	for rows.Next() {
		var sid int64
		var name, desc, short, thumb, posRaw string
		var count int
		var recommended bool
		if err := rows.Scan(&sid, &name, &desc, &short, &count, &recommended, &thumb, &posRaw); err != nil {
			return nil, err
		}
		var positions any
		if strings.TrimSpace(posRaw) != "" {
			positions = localizeJSONFields(r.Context(), json.RawMessage(posRaw), "name", "meaning")
		} else {
			positions = []any{}
		}
		spreads = append(spreads, map[string]any{
			"id": sid, "name": T(r.Context(), name), "description": T(r.Context(), desc),
			"short_sentence": T(r.Context(), short), "card_count": count, "positions": positions,
			"recommended": recommended, "selected": row.SpreadID.Valid && row.SpreadID.Int64 == sid,
			"thumbnail": absoluteAssetURL(r, deckPreviewURL(thumb)),
		})
	}
	return spreads, rows.Err()
}

func (a *App) recommendTimeLetterSpreads(r *http.Request, row *timeLetterRow, spreads []map[string]any) []map[string]any {
	payload := map[string]any{"question": strings.TrimSpace(row.Heart)}
	if err := a.attachRecommendation(r, 0, payload, false); err != nil {
		return spreads
	}
	list, _ := payload["recommended_spreads"].([]map[string]any)
	if len(list) != 2 {
		for _, item := range spreads {
			item["recommended"] = false
		}
		return spreads
	}
	byID := map[int64]map[string]any{}
	for _, item := range spreads {
		id, _ := item["id"].(int64)
		byID[id] = item
	}
	ordered := make([]map[string]any, 0, 2)
	for _, rec := range list {
		id, _ := rec["id"].(int64)
		src := byID[id]
		if src == nil {
			continue
		}
		src["recommended"] = rec["recommended"] == true
		if zone, _ := rec["category"].(string); zone != "" {
			src["category"] = zone
		}
		if label, _ := rec["category_label"].(string); label != "" {
			src["category_label"] = label
		}
		ordered = append(ordered, src)
	}
	if len(ordered) != 2 {
		for _, item := range spreads {
			item["recommended"] = false
		}
		return spreads
	}
	return ordered
}

func (a *App) timeLetterPositions(r *http.Request, spreadID int64) any {
	var posRaw string
	if err := a.Store.QueryRow(r.Context(), `SELECT positions FROM spreads WHERE id=$1`, spreadID).Scan(&posRaw); err != nil || strings.TrimSpace(posRaw) == "" {
		return []any{}
	}
	return localizeJSONFields(r.Context(), json.RawMessage(posRaw), "name", "meaning")
}

func validateDrawnCards(ctx context.Context, a *App, spreadID int64, cards []drawnCard) ([]drawnCard, error) {
	if spreadID <= 0 {
		return nil, biz("请先选择牌阵")
	}
	if len(cards) == 0 {
		return nil, biz("请交上抽好的牌")
	}
	var enabled bool
	var cardCount int
	var posRaw string
	err := a.Store.QueryRow(ctx, `SELECT enabled, card_count, positions FROM spreads WHERE id=$1`, spreadID).Scan(&enabled, &cardCount, &posRaw)
	if err != nil || !enabled {
		return nil, biz("牌阵不可用")
	}
	if len(cards) != cardCount {
		return nil, biz("牌数须等于牌阵张数")
	}
	var positions []position
	if err := json.Unmarshal([]byte(posRaw), &positions); err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	for i := range cards {
		card, ok := cardByName(strings.TrimSpace(cards[i].Name))
		if !ok {
			return nil, biz("牌面不正确")
		}
		if seen[card.ID] {
			return nil, biz("牌面不能重复")
		}
		seen[card.ID] = true
		if cards[i].Orientation != "upright" && cards[i].Orientation != "reversed" {
			return nil, biz("正逆位不正确")
		}
		cards[i].CardID = card.ID
		cards[i].Name = card.Name
		cards[i].Position = i + 1
		if cards[i].PositionName == "" && i < len(positions) {
			cards[i].PositionName = positions[i].Name
		}
	}
	return cards, nil
}

func timeLetterBucket(status, openDate, cycle string) string {
	switch status {
	case "OPENED":
		return "opened"
	case "SEALED":
		if openDate <= cycle {
			return "openable"
		}
		return "waiting"
	default:
		return "waiting"
	}
}

func timeLetterStatusLabel(status, bucket string) string {
	switch status {
	case "GENERATING", "CARDS_FIXED":
		return "生成中"
	case "FAILED_RETRYABLE":
		return "失败可重试"
	}
	switch bucket {
	case "waiting":
		return "等待中"
	case "openable":
		return "可拆开"
	case "opened":
		return "已读"
	default:
		return status
	}
}

func timeLetterView(row *timeLetterRow) map[string]any {
	var paragraphs []string
	_ = json.Unmarshal([]byte(row.LetterParagraphs), &paragraphs)
	if paragraphs == nil {
		paragraphs = []string{}
	}
	title := row.LetterTitle
	if title == "" {
		title = "写给未来的你"
	}
	sign := row.LetterSign
	if sign == "" {
		sign = "塔塔"
	}
	return map[string]any{"title": title, "paragraphs": paragraphs, "sign": sign}
}

func requireFutureDate(openDate, cycle string) error {
	openDate = strings.TrimSpace(openDate)
	if _, err := time.Parse("2006-01-02", openDate); err != nil {
		return biz(timeLetterDateMsg)
	}
	if openDate <= cycle {
		return biz(timeLetterDateMsg)
	}
	return nil
}

func previewRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

func decodeOptionalEmpty(r *http.Request) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	var req struct{}
	return decode(r, &req)
}
