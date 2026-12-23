package tata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	timeLetterQuota     = 3
	timeLetterHeartMax  = 200
	timeLetterNoteMax   = 200
	timeLetterReplyMax  = 2000
	timeLetterNotFound  = "信件不存在"
	timeLetterDateMsg   = "请选择明天或之后的日期"
	timeLetterHeartMsg  = "请先写下问题"
	timeLetterLockedMsg = "还不能拆开这封信"
	timeLetterSavedSQL  = `abandoned_at IS NULL AND quota_consumed=true`
	timeLetterDraftSQL  = `abandoned_at IS NULL AND quota_consumed=false AND status='DRAFT'`
	timeLetterSlotSQL   = `abandoned_at IS NULL AND slot BETWEEN 1 AND 3 AND (quota_consumed=true OR status='DRAFT')`
)

var timeLetterPositions = []string{"此刻的你", "尚未发现的力量", "未来想对你说的话"}
var timeLetterStamps = []string{"信鸽", "钥匙", "白玫瑰", "水晶"}

type timeLetterRow struct {
	ID               int64
	UserID           int64
	Slot             int
	Status           string
	OpenDate         string
	SealedDate       string
	Heart            string
	Note             string
	Stamp            int
	DraftStep        string
	SpreadID         sql.NullInt64
	SpreadName       string
	Cards            sql.NullString
	DeckCode         string
	LetterTitle      string
	LetterParagraphs string
	LetterSign       string
	LetterLang       string
	FailReason       sql.NullString
	Reply            string
	RepliedAt        sql.NullTime
	QuotaConsumed    bool
	OpenedAt         sql.NullTime
	OpenTimezone     string
	UnlockAt         sql.NullTime
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (a *App) appTimeLetterSummary(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if err := a.resumeUserTimeLetters(r, uid); err != nil {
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
	if err := a.resumeUserTimeLetters(r, uid); err != nil {
		return err
	}
	slots, err := a.timeLetterSlots(r, uid)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for _, slot := range slots {
		if slot["empty"] == true || slot["mailbox_status"] == "draft" {
			continue
		}
		items = append(items, slot)
	}
	writeOK(w, map[string]any{"slots": slots, "items": items})
	return nil
}

func (a *App) appCreateTimeLetter(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	var req struct {
		Slot     int         `json:"slot"`
		OpenDate string      `json:"open_date"`
		Question string      `json:"question"`
		Note     string      `json:"note"`
		Stamp    *int        `json:"stamp"`
		Cards    []drawnCard `json:"cards"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Slot < 1 || req.Slot > timeLetterQuota {
		return biz("请选择信箱位置")
	}
	day := a.timeLetterCalendarDate(r, uid)
	if err := requireFutureDate(req.OpenDate, day); err != nil {
		return err
	}
	tz := userTimezone(r.Context(), a.Store, uid)
	unlockAt, err := timeLetterUnlockAt(strings.TrimSpace(req.OpenDate), tz)
	if err != nil {
		return biz(timeLetterDateMsg)
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		return biz(timeLetterHeartMsg)
	}
	if utf8.RuneCountInString(question) > timeLetterHeartMax {
		return biz("问题超过 200 字")
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > timeLetterNoteMax {
		return biz("留言超过 200 字")
	}
	stamp := 0
	if req.Stamp != nil {
		stamp = *req.Stamp
	}
	if stamp < 0 || stamp >= len(timeLetterStamps) {
		return biz("请选择正确的邮票")
	}
	cards, err := validateTimeLetterCards(req.Cards)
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
		return bizCode("time_letter_quota_exhausted", "寄信次数已用完")
	}
	var occupied int
	if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM time_letters WHERE user_id=$1 AND slot=$2 AND `+timeLetterSavedSQL, uid, req.Slot).Scan(&occupied); err != nil {
		return err
	}
	if occupied > 0 {
		return biz("这个位置已经寄出")
	}
	var id int64
	err = tx.QueryRow(r.Context(), `SELECT id FROM time_letters WHERE user_id=$1 AND slot=$2 AND `+timeLetterDraftSQL, uid, req.Slot).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if id > 0 {
		if _, err := tx.Exec(r.Context(), `UPDATE time_letters SET status='CARDS_FIXED', open_date=$1, sealed_date=$2, heart=$3, note=$4, stamp=$5, spread_name=$6, cards=$7, deck_code=$8, quota_consumed=true, draft_step='', fail_reason=NULL, open_timezone=$9, unlock_at=$10, updated_at=now()
			WHERE id=$11 AND user_id=$12 AND `+timeLetterDraftSQL,
			strings.TrimSpace(req.OpenDate), day, question, note, stamp, "时光胶囊三张牌", mustJSON(cards), deck, tz, unlockAt, id, uid); err != nil {
			return err
		}
	} else {
		err = tx.QueryRow(r.Context(), `INSERT INTO time_letters(user_id, slot, status, open_date, sealed_date, heart, note, stamp, spread_name, cards, deck_code, quota_consumed, open_timezone, unlock_at)
			VALUES ($1,$2,'CARDS_FIXED',$3,$4,$5,$6,$7,$8,$9,$10,true,$11,$12) RETURNING id`,
			uid, req.Slot, strings.TrimSpace(req.OpenDate), day, question, note, stamp, "时光胶囊三张牌", mustJSON(cards), deck, tz, unlockAt).Scan(&id)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	_, _ = a.ensureTimeLetterJob(r.Context(), uid, id)
	row, err := a.loadTimeLetter(r.Context(), uid, id)
	if err != nil {
		return err
	}
	return a.writeTimeLetterDetail(w, r, uid, row)
}

func (a *App) appSaveTimeLetterDraft(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	var req struct {
		Slot      int          `json:"slot"`
		OpenDate  string       `json:"open_date"`
		Question  string       `json:"question"`
		Note      string       `json:"note"`
		Stamp     *int         `json:"stamp"`
		Cards     *[]drawnCard `json:"cards"`
		DraftStep string       `json:"draft_step"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Slot < 1 || req.Slot > timeLetterQuota {
		return biz("请选择信箱位置")
	}
	day := a.timeLetterCalendarDate(r, uid)
	if err := requireFutureDate(req.OpenDate, day); err != nil {
		return err
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		return biz(timeLetterHeartMsg)
	}
	if utf8.RuneCountInString(question) > timeLetterHeartMax {
		return biz("问题超过 200 字")
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > timeLetterNoteMax {
		return biz("留言超过 200 字")
	}
	stamp := 0
	if req.Stamp != nil {
		stamp = *req.Stamp
	}
	if stamp < 0 || stamp >= len(timeLetterStamps) {
		return biz("请选择正确的邮票")
	}
	var cards []drawnCard
	replaceCards := req.Cards != nil
	if replaceCards && len(*req.Cards) > 0 {
		cards, err = validateTimeLetterCards(*req.Cards)
		if err != nil {
			return err
		}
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
		return bizCode("time_letter_quota_exhausted", "寄信次数已用完")
	}
	var occupied int
	if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM time_letters WHERE user_id=$1 AND slot=$2 AND `+timeLetterSavedSQL, uid, req.Slot).Scan(&occupied); err != nil {
		return err
	}
	if occupied > 0 {
		return biz("这个位置已经寄出")
	}
	var cardsJSON any
	if len(cards) == 3 {
		cardsJSON = mustJSON(cards)
	}
	var id int64
	var existingCards sql.NullString
	err = tx.QueryRow(r.Context(), `SELECT id, cards FROM time_letters WHERE user_id=$1 AND slot=$2 AND `+timeLetterDraftSQL, uid, req.Slot).Scan(&id, &existingCards)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	hasCards := len(cards) == 3
	if !replaceCards && existingCards.Valid && strings.TrimSpace(existingCards.String) != "" {
		hasCards = true
		cardsJSON = existingCards.String
	}
	step, err := normalizeTimeLetterDraftStep(req.DraftStep, hasCards)
	if err != nil {
		return err
	}
	if id > 0 {
		if _, err := tx.Exec(r.Context(), `UPDATE time_letters SET open_date=$1, heart=$2, note=$3, stamp=$4, cards=$5, deck_code=$6, draft_step=$7, updated_at=now()
			WHERE id=$8 AND user_id=$9 AND `+timeLetterDraftSQL,
			strings.TrimSpace(req.OpenDate), question, note, stamp, cardsJSON, deck, step, id, uid); err != nil {
			return err
		}
	} else {
		if err := tx.QueryRow(r.Context(), `INSERT INTO time_letters(user_id, slot, status, open_date, heart, note, stamp, cards, deck_code, draft_step, quota_consumed)
			VALUES ($1,$2,'DRAFT',$3,$4,$5,$6,$7,$8,$9,false) RETURNING id`,
			uid, req.Slot, strings.TrimSpace(req.OpenDate), question, note, stamp, cardsJSON, deck, step).Scan(&id); err != nil {
			return err
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	row, err := a.loadTimeLetterDraft(r.Context(), uid, id)
	if err != nil {
		return err
	}
	writeOK(w, a.timeLetterDraftView(r, row))
	return nil
}

func (a *App) resumeUserTimeLetters(r *http.Request, uid int64) error {
	rows, err := a.Store.Query(r.Context(), `SELECT id FROM time_letters WHERE user_id=$1 AND `+timeLetterSavedSQL+` AND status IN ('CARDS_FIXED','FAILED_RETRYABLE','GENERATING')`, uid)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		_, _ = a.ensureTimeLetterJob(r.Context(), uid, id)
	}
	return nil
}

func (a *App) waitTimeLetterReady(r *http.Request, uid int64, row *timeLetterRow) (*timeLetterRow, error) {
	deadline := time.Now().Add(a.staleAfter(r.Context(), "interpret"))
	for {
		if row.Status == "SEALED" || row.Status == "OPENED" {
			return row, nil
		}
		_, _ = a.ensureTimeLetterJob(r.Context(), uid, row.ID)
		next, err := a.loadTimeLetter(r.Context(), uid, row.ID)
		if err != nil {
			return nil, err
		}
		row = next
		if row.Status == "SEALED" || row.Status == "OPENED" {
			return row, nil
		}
		if time.Now().After(deadline) {
			return nil, bizCode("time_letter_not_due", timeLetterLockedMsg)
		}
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (a *App) appOpenTimeLetter(w http.ResponseWriter, r *http.Request) error {
	uid, row, err := a.timeLetterActor(r)
	if err != nil {
		return err
	}
	if err := decodeOptionalEmpty(r); err != nil {
		return err
	}
	if row.Status == "OPENED" {
		return a.writeTimeLetterDetail(w, r, uid, row)
	}
	if !row.dueAt(time.Now()) {
		return bizCode("time_letter_not_due", timeLetterLockedMsg)
	}
	row, err = a.waitTimeLetterReady(r, uid, row)
	if err != nil {
		return err
	}
	if row.Status == "OPENED" {
		return a.writeTimeLetterDetail(w, r, uid, row)
	}
	if row.Status != "SEALED" {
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

func (a *App) appReplyTimeLetter(w http.ResponseWriter, r *http.Request) error {
	uid, row, err := a.timeLetterActor(r)
	if err != nil {
		return err
	}
	var req struct {
		Reply string `json:"reply"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if row.Status != "OPENED" {
		return biz("请先拆开这封信")
	}
	if strings.TrimSpace(row.Reply) != "" {
		return biz("这封信已经回过了")
	}
	reply := strings.TrimSpace(req.Reply)
	if reply == "" {
		return biz("请先写下回信")
	}
	if utf8.RuneCountInString(reply) > timeLetterReplyMax {
		return biz("回信超过 2000 字")
	}
	tag, err := a.Store.Exec(r.Context(), `UPDATE time_letters SET reply=$1, replied_at=now(), updated_at=now() WHERE id=$2 AND user_id=$3 AND status='OPENED' AND reply=''`, reply, row.ID, uid)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("这封信已经回过了")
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
	err := a.Store.QueryRow(ctx, `SELECT id, user_id, slot, status, open_date, sealed_date, heart, note, stamp, draft_step, spread_id, spread_name, cards, deck_code, letter_title, letter_paragraphs, letter_sign, letter_lang, fail_reason, reply, replied_at, quota_consumed, opened_at, open_timezone, unlock_at, created_at, updated_at
		FROM time_letters WHERE id=$1 AND user_id=$2 AND `+timeLetterSavedSQL, id, uid).
		Scan(&row.ID, &row.UserID, &row.Slot, &row.Status, &row.OpenDate, &row.SealedDate, &row.Heart, &row.Note, &row.Stamp, &row.DraftStep, &row.SpreadID, &row.SpreadName, &row.Cards, &row.DeckCode, &row.LetterTitle, &row.LetterParagraphs, &row.LetterSign, &row.LetterLang, &row.FailReason, &row.Reply, &row.RepliedAt, &row.QuotaConsumed, &row.OpenedAt, &row.OpenTimezone, &row.UnlockAt, &row.CreatedAt, &row.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, bizCode("time_letter_not_found", timeLetterNotFound)
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (a *App) loadTimeLetterDraft(ctx context.Context, uid, id int64) (*timeLetterRow, error) {
	row := &timeLetterRow{}
	err := a.Store.QueryRow(ctx, `SELECT id, user_id, slot, status, open_date, sealed_date, heart, note, stamp, draft_step, spread_id, spread_name, cards, deck_code, letter_title, letter_paragraphs, letter_sign, letter_lang, fail_reason, reply, replied_at, quota_consumed, opened_at, created_at, updated_at
		FROM time_letters WHERE id=$1 AND user_id=$2 AND `+timeLetterDraftSQL, id, uid).
		Scan(&row.ID, &row.UserID, &row.Slot, &row.Status, &row.OpenDate, &row.SealedDate, &row.Heart, &row.Note, &row.Stamp, &row.DraftStep, &row.SpreadID, &row.SpreadName, &row.Cards, &row.DeckCode, &row.LetterTitle, &row.LetterParagraphs, &row.LetterSign, &row.LetterLang, &row.FailReason, &row.Reply, &row.RepliedAt, &row.QuotaConsumed, &row.OpenedAt, &row.CreatedAt, &row.UpdatedAt)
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

func (a *App) timeLetterCalendarDate(r *http.Request, uid int64) string {
	return calendarDateFor(time.Now(), userTimezone(r.Context(), a.Store, uid))
}

func (a *App) timeLetterSentDate(ctx context.Context, uid int64, row *timeLetterRow) string {
	if row == nil {
		return ""
	}
	tz := row.OpenTimezone
	if tz == "" {
		tz = userTimezone(ctx, a.Store, uid)
	}
	if !row.CreatedAt.IsZero() {
		return calendarDateFor(row.CreatedAt, tz)
	}
	return row.SealedDate
}

func calendarDateFor(now time.Time, tz string) string {
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	return now.In(loc).Format("2006-01-02")
}

func (a *App) timeLetterSummary(r *http.Request, uid int64) (map[string]any, error) {
	day := a.timeLetterCalendarDate(r, uid)
	minOpen, err := nextBusinessDate(day)
	if err != nil {
		return nil, err
	}
	remaining, err := a.timeLetterRemaining(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	slots, err := a.timeLetterSlots(r, uid)
	if err != nil {
		return nil, err
	}
	openable := 0
	var openableDate any
	var openableSlot any
	for _, slot := range slots {
		if slot["mailbox_status"] != "ready" {
			continue
		}
		openable++
		date, _ := slot["open_date"].(string)
		slotNo, _ := slot["slot"].(int)
		if date == "" {
			continue
		}
		if openableDate == nil || date < openableDate.(string) || (date == openableDate.(string) && slotNo < openableSlot.(int)) {
			openableDate = date
			openableSlot = slotNo
		}
	}
	return map[string]any{
		"remaining":      remaining,
		"total":          timeLetterQuota,
		"can_create":     remaining > 0,
		"openable_count": openable,
		"openable_date":  openableDate,
		"openable_slot":  openableSlot,
		"calendar_date":  day,
		"business_date":  day,
		"min_open_date":  minOpen,
		"slots":          slots,
		"positions":      timeLetterPositionViews(r),
		"stamps":         timeLetterStampViews(r),
	}, nil
}

func (a *App) timeLetterSlots(r *http.Request, uid int64) ([]map[string]any, error) {
	rows, err := a.Store.Query(r.Context(), `SELECT id, status FROM time_letters WHERE user_id=$1 AND `+timeLetterSlotSQL+` ORDER BY slot`, uid)
	if err != nil {
		return nil, err
	}
	type slotRef struct {
		id     int64
		status string
	}
	refs := []slotRef{}
	for rows.Next() {
		var item slotRef
		if err := rows.Scan(&item.id, &item.status); err != nil {
			rows.Close()
			return nil, err
		}
		refs = append(refs, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	bySlot := map[int]map[string]any{}
	for _, item := range refs {
		if item.status == "DRAFT" {
			row, err := a.loadTimeLetterDraft(r.Context(), uid, item.id)
			if err != nil {
				return nil, err
			}
			bySlot[row.Slot] = a.timeLetterDraftView(r, row)
			continue
		}
		row, err := a.loadTimeLetter(r.Context(), uid, item.id)
		if err != nil {
			return nil, err
		}
		view := a.timeLetterSlotView(r.Context(), row, a.timeLetterSentDate(r.Context(), uid, row))
		if row.Status == "OPENED" {
			detail, err := a.timeLetterDetail(r, uid, row)
			if err != nil {
				return nil, err
			}
			for _, key := range []string{"question", "note", "stamp", "stamp_name", "spread_name", "positions", "cards", "letter", "reply", "replied_at", "can_review"} {
				view[key] = detail[key]
			}
		}
		bySlot[row.Slot] = view
	}
	out := make([]map[string]any, 0, timeLetterQuota)
	for slot := 1; slot <= timeLetterQuota; slot++ {
		if item, ok := bySlot[slot]; ok {
			out = append(out, item)
			continue
		}
		out = append(out, map[string]any{
			"slot":           slot,
			"empty":          true,
			"id":             nil,
			"status":         nil,
			"mailbox_status": "empty",
			"status_label":   T(r.Context(), "未寄出"),
			"open_date":      nil,
			"sealed_date":    nil,
			"days_left":      nil,
			"can_open":       false,
			"can_reply":      false,
			"locked":         false,
			"replied":        false,
		})
	}
	return out, nil
}

func (a *App) timeLetterSlotView(ctx context.Context, row *timeLetterRow, sealedDate string) map[string]any {
	mailbox := timeLetterMailboxStatus(row.Status, row.Reply, row.dueAt(time.Now()))
	return map[string]any{
		"slot":           row.Slot,
		"empty":          false,
		"id":             row.ID,
		"status":         timeLetterAppStatus(row.Status),
		"mailbox_status": mailbox,
		"status_label":   T(ctx, timeLetterMailboxLabel(row.Status, mailbox)),
		"open_date":      row.OpenDate,
		"sealed_date":    emptyAsNil(sealedDate),
		"days_left":      row.daysLeft(time.Now()),
		"can_open":       mailbox == "ready",
		"can_reply":      mailbox == "read",
		"locked":         mailbox == "locked" || row.Status != "OPENED",
		"replied":        mailbox == "replied",
	}
}

func (a *App) timeLetterDraftView(r *http.Request, row *timeLetterRow) map[string]any {
	step := row.DraftStep
	if step == "" {
		step = "question"
		if row.Cards.Valid && strings.TrimSpace(row.Cards.String) != "" {
			step = "cards"
		}
	}
	out := map[string]any{
		"slot":            row.Slot,
		"empty":           false,
		"id":              row.ID,
		"status":          "DRAFT",
		"mailbox_status":  "draft",
		"status_label":    T(r.Context(), "草稿"),
		"open_date":       emptyAsNil(row.OpenDate),
		"sealed_date":     nil,
		"days_left":       nil,
		"can_open":        false,
		"can_reply":       false,
		"locked":          false,
		"replied":         false,
		"continue_action": timeLetterContinueAction(step),
		"draft_step":      step,
		"question":        emptyAsNil(row.Heart),
		"note":            emptyAsNil(row.Note),
		"stamp":           row.Stamp,
		"stamp_name":      nil,
		"cards":           nil,
	}
	if row.Stamp >= 0 && row.Stamp < len(timeLetterStamps) {
		out["stamp_name"] = T(r.Context(), timeLetterStamps[row.Stamp])
	}
	if row.Cards.Valid && strings.TrimSpace(row.Cards.String) != "" {
		out["cards"] = localizeJSONFields(r.Context(), json.RawMessage(row.Cards.String), "name", "position_name")
	}
	return out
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
	day := a.timeLetterCalendarDate(r, uid)
	due := row.dueAt(time.Now())
	mailbox := timeLetterMailboxStatus(row.Status, row.Reply, due)
	opened := row.Status == "OPENED"
	remaining, err := a.timeLetterRemaining(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"id":                 row.ID,
		"slot":               row.Slot,
		"status":             timeLetterAppStatus(row.Status),
		"mailbox_status":     mailbox,
		"status_label":       T(r.Context(), timeLetterMailboxLabel(row.Status, mailbox)),
		"open_date":          row.OpenDate,
		"sealed_date":        emptyAsNil(a.timeLetterSentDate(r.Context(), uid, row)),
		"days_left":          row.daysLeft(time.Now()),
		"calendar_date":      day,
		"business_date":      day,
		"locked":             !opened,
		"can_open":           !opened && due,
		"can_reply":          opened && strings.TrimSpace(row.Reply) == "",
		"can_review":         opened,
		"question":           nil,
		"question_max_runes": timeLetterHeartMax,
		"note":               nil,
		"note_max_runes":     timeLetterNoteMax,
		"reply_max_runes":    timeLetterReplyMax,
		"stamp":              nil,
		"stamp_name":         nil,
		"spread_name":        nil,
		"positions":          nil,
		"cards":              nil,
		"letter":             nil,
		"reply":              nil,
		"replied_at":         nil,
		"remaining":          remaining,
		"deck_code":          emptyAsNil(row.DeckCode),
		"deck_back_url":      nil,
	}
	if deck := a.userDeckBackView(r, uid); deck != nil {
		out["deck_back_url"] = deck["back_url"]
		if row.DeckCode == "" {
			out["deck_code"] = deck["code"]
		}
	}
	if !opened {
		return out, nil
	}
	out["question"] = emptyAsNil(row.Heart)
	out["note"] = emptyAsNil(row.Note)
	out["stamp"] = row.Stamp
	if row.Stamp >= 0 && row.Stamp < len(timeLetterStamps) {
		out["stamp_name"] = T(r.Context(), timeLetterStamps[row.Stamp])
	}
	out["spread_name"] = T(r.Context(), "时光胶囊三张牌")
	out["positions"] = timeLetterPositionViews(r)
	if row.Cards.Valid && strings.TrimSpace(row.Cards.String) != "" {
		out["cards"] = localizeJSONFields(r.Context(), json.RawMessage(row.Cards.String), "name", "position_name")
	}
	out["letter"] = timeLetterView(row)
	if strings.TrimSpace(row.Reply) != "" {
		out["reply"] = row.Reply
		if row.RepliedAt.Valid {
			out["replied_at"] = row.RepliedAt.Time.UTC().Format(time.RFC3339)
		}
	}
	return out, nil
}

func validateTimeLetterCards(cards []drawnCard) ([]drawnCard, error) {
	if len(cards) == 0 {
		return nil, biz("请交上抽好的牌")
	}
	if len(cards) != 3 {
		return nil, biz("牌数须等于三张")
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
		cards[i].PositionName = timeLetterPositions[i]
	}
	return cards, nil
}

func timeLetterMailboxStatus(status, reply string, due bool) string {
	if status == "OPENED" {
		if strings.TrimSpace(reply) != "" {
			return "replied"
		}
		return "read"
	}
	if due {
		return "ready"
	}
	return "locked"
}

func timeLetterLocation(tz string) *time.Location {
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}

func timeLetterUnlockAt(openDate, tz string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02", strings.TrimSpace(openDate), timeLetterLocation(tz))
}

func (row *timeLetterRow) frozenTimezone() string {
	if row != nil && strings.TrimSpace(row.OpenTimezone) != "" {
		return row.OpenTimezone
	}
	return "Asia/Shanghai"
}

func (row *timeLetterRow) dueAt(now time.Time) bool {
	if row == nil {
		return false
	}
	if row.UnlockAt.Valid {
		return !now.Before(row.UnlockAt.Time)
	}
	return row.OpenDate <= calendarDateFor(now, row.frozenTimezone())
}

func (row *timeLetterRow) daysLeft(now time.Time) int {
	if row == nil || row.dueAt(now) {
		return 0
	}
	return timeLetterDaysLeft(row.OpenDate, calendarDateFor(now, row.frozenTimezone()))
}

func timeLetterAppStatus(status string) string {
	if status == "OPENED" {
		return "OPENED"
	}
	return "SEALED"
}

func normalizeTimeLetterDraftStep(step string, hasCards bool) (string, error) {
	step = strings.TrimSpace(step)
	if step == "" {
		if hasCards {
			return "cards", nil
		}
		return "question", nil
	}
	switch step {
	case "question", "draw":
		return step, nil
	case "cards", "seal":
		if !hasCards {
			return "", biz("请交上抽好的牌")
		}
		return step, nil
	default:
		return "", biz("请求字段不正确")
	}
}

func timeLetterContinueAction(step string) string {
	switch step {
	case "draw":
		return "draw"
	case "cards":
		return "cards"
	case "seal":
		return "seal"
	default:
		return "question"
	}
}

func timeLetterMailboxLabel(status, mailbox string) string {
	switch mailbox {
	case "empty":
		return "未寄出"
	case "draft":
		return "草稿"
	case "locked":
		return "封存中"
	case "ready":
		return "可拆信"
	case "read":
		return "待回信"
	case "replied":
		return "已回信"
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
		title = "亲爱的我"
	}
	sign := row.LetterSign
	if sign == "" {
		sign = "未来的我"
	}
	return map[string]any{"title": title, "paragraphs": paragraphs, "sign": sign}
}

func timeLetterPositionViews(r *http.Request) []map[string]any {
	out := make([]map[string]any, 0, len(timeLetterPositions))
	for i, name := range timeLetterPositions {
		out = append(out, map[string]any{"position": i + 1, "name": T(r.Context(), name)})
	}
	return out
}

func timeLetterStampViews(r *http.Request) []map[string]any {
	out := make([]map[string]any, 0, len(timeLetterStamps))
	for i, name := range timeLetterStamps {
		out = append(out, map[string]any{"stamp": i, "name": T(r.Context(), name)})
	}
	return out
}

func timeLetterDaysLeft(openDate, day string) int {
	open, err1 := time.Parse("2006-01-02", openDate)
	now, err2 := time.Parse("2006-01-02", day)
	if err1 != nil || err2 != nil {
		return 0
	}
	days := int(open.Sub(now).Hours() / 24)
	if days < 0 {
		return 0
	}
	return days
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

func decodeOptionalEmpty(r *http.Request) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	var req struct{}
	return decode(r, &req)
}
