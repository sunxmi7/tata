package tata

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"tata/server/internal/readingflow"
)

func (a *App) ensureTimeLetterJob(ctx context.Context, uid, id int64) (*jobRun, error) {
	row, err := a.loadTimeLetter(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	if row.Status == "SEALED" || row.Status == "OPENED" {
		return finishedRun(nil, nil), nil
	}
	if row.Status != "CARDS_FIXED" && row.Status != "FAILED_RETRYABLE" && row.Status != "GENERATING" {
		return nil, biz("当前状态不能封存")
	}
	key := "time_letter:" + fmtID(id)
	if live := a.jobs().live(key); live != nil {
		return live, nil
	}
	if row.Status == "GENERATING" && !generationStale(row.UpdatedAt, a.staleAfter(ctx, "interpret")) {
		return detachedRun(), nil
	}
	run, isNew := a.jobs().liveOrNew(key)
	if !isNew {
		return run, nil
	}
	if !run.tryBecomeWorker() {
		return run, nil
	}
	a.jobs().forgetLater(key, run)
	if err := a.claimTimeLetter(ctx, uid, id); err != nil {
		if errors.Is(err, errTimeLetterAlreadySealed) {
			run.finish(nil, nil)
			return finishedRun(nil, nil), nil
		}
		run.finish(err, nil)
		if err.Error() == "生成进行中" {
			if live := a.jobs().live(key); live != nil && live != run {
				return live, nil
			}
			return detachedRun(), nil
		}
		return nil, err
	}
	go a.executeTimeLetter(ctx, uid, id)
	return run, nil
}

var errTimeLetterAlreadySealed = errors.New("time letter already sealed")

func (a *App) claimTimeLetter(ctx context.Context, uid, id int64) error {
	row, err := a.loadTimeLetter(ctx, uid, id)
	if err != nil {
		return err
	}
	if row.Status == "SEALED" || row.Status == "OPENED" {
		return errTimeLetterAlreadySealed
	}
	if !row.Cards.Valid || strings.TrimSpace(row.Cards.String) == "" {
		return biz("牌面尚未固定")
	}
	if _, _, _, _, _, _, err := a.binding(ctx, "interpret"); err != nil {
		_, _ = a.Store.Exec(ctx, `UPDATE time_letters SET status='FAILED_RETRYABLE', fail_reason=$1, updated_at=now() WHERE id=$2 AND status IN ('CARDS_FIXED','FAILED_RETRYABLE','GENERATING')`, "未绑定供应商", id)
		return err
	}
	_, _ = a.Store.Exec(ctx, `UPDATE ai_jobs SET status='failed', error_text=$1, finished_at=now(), updated_at=now()
		WHERE time_letter_id=$2 AND kind='time_letter' AND status='running'`, "生成中断，可重试", id)
	lang := contentLangFromContext(ctx)
	tag, err := a.Store.Exec(ctx, `UPDATE time_letters SET status='GENERATING', letter_lang=$1, fail_reason=NULL, updated_at=now() WHERE id=$2 AND user_id=$3 AND status IN ('CARDS_FIXED','FAILED_RETRYABLE','GENERATING')`, lang, id, uid)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		now, loadErr := a.loadTimeLetter(ctx, uid, id)
		if loadErr == nil && (now.Status == "SEALED" || now.Status == "OPENED") {
			return errTimeLetterAlreadySealed
		}
		return biz("生成进行中")
	}
	return nil
}

func (a *App) executeTimeLetter(ctx context.Context, uid, id int64) {
	key := "time_letter:" + fmtID(id)
	run := a.jobs().ensure(key)
	bg := withContentLang(ensureTrace(detachAudit(ctx)), contentLangFromContext(ctx))
	fail := func(err error) {
		a.persistJobDone(bg, run.jobID, err, "")
		run.finish(err, nil)
	}
	row, err := a.loadTimeLetter(bg, uid, id)
	if err != nil {
		fail(err)
		return
	}
	if row.Status == "SEALED" || row.Status == "OPENED" {
		run.finish(nil, nil)
		return
	}
	if _, _, _, _, _, _, err := a.binding(bg, "interpret"); err != nil {
		_, _ = a.Store.Exec(bg, `UPDATE time_letters SET status='FAILED_RETRYABLE', fail_reason=$1, updated_at=now() WHERE id=$2 AND status IN ('CARDS_FIXED','FAILED_RETRYABLE','GENERATING')`, "未绑定供应商", id)
		fail(err)
		return
	}
	run.jobID = a.insertTimeLetterJob(bg, id, uid)
	lang := row.LetterLang
	if lang == "" {
		lang = contentLangFromContext(bg)
	}
	bg = withContentLang(bg, lang)
	prompt := buildTimeLetterPrompt(row, a.userCycleDate(bg, uid))
	spec, specErr := a.modelSpec(bg, "interpret")
	wait := 120 * time.Second
	if specErr == nil && spec.Timeout > 0 {
		wait = spec.Timeout + 15*time.Second
	}
	jobCtx, cancel := context.WithTimeout(bg, wait)
	defer cancel()
	jobCtx = mergeAIBill(jobCtx, aiBill{UserID: uid, JobID: run.jobID, Kind: "time_letter"})
	_, _, text, callErr := a.runEinoStreamVars(jobCtx, "interpret", map[string]any{
		"question": prompt,
		"system":   readingflow.TimeLetterSystem(),
	}, func(chunk string) error {
		run.appendDelta(chunk)
		return nil
	})
	if callErr != nil {
		_, _ = a.Store.Exec(bg, `UPDATE time_letters SET status='FAILED_RETRYABLE', fail_reason=$1, updated_at=now() WHERE id=$2 AND status='GENERATING'`, "来信生成失败，可重试", id)
		fail(biz("来信生成失败，可重试"))
		return
	}
	text = finalizeGeneratedText(lang, text)
	title, paragraphs := parseTimeLetterOutput(text)
	if len(paragraphs) == 0 {
		_, _ = a.Store.Exec(bg, `UPDATE time_letters SET status='FAILED_RETRYABLE', fail_reason=$1, updated_at=now() WHERE id=$2 AND status='GENERATING'`, "来信生成失败，可重试", id)
		fail(biz("来信生成失败，可重试"))
		return
	}
	cycle := a.userCycleDate(bg, uid)
	tx, err := a.Store.Begin(bg)
	if err != nil {
		fail(err)
		return
	}
	defer tx.Rollback(bg)
	tag, err := tx.Exec(bg, `UPDATE time_letters SET status='SEALED', sealed_date=$1, letter_title=$2, letter_paragraphs=$3, letter_sign=$4, letter_lang=$5, quota_consumed=true, fail_reason=NULL, updated_at=now()
		WHERE id=$6 AND user_id=$7 AND status='GENERATING'`, cycle, title, mustJSON(paragraphs), "塔塔", lang, id, uid)
	if err != nil {
		fail(err)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(biz("生成进行中"))
		return
	}
	if err := tx.Commit(bg); err != nil {
		fail(err)
		return
	}
	a.persistJobDone(bg, run.jobID, nil, "")
	run.finish(nil, nil)
}

func (a *App) insertTimeLetterJob(ctx context.Context, letterID, userID int64) int64 {
	var id int64
	_ = a.Store.QueryRow(ctx, `INSERT INTO ai_jobs(kind, time_letter_id, user_id, status, started_at, trace_id)
		VALUES ('time_letter',$1,$2,'running',now(),$3) RETURNING id`, letterID, userID, traceFrom(ctx)).Scan(&id)
	return id
}

func (a *App) userCycleDate(ctx context.Context, uid int64) string {
	return cycleFor(time.Now(), userTimezone(ctx, a.Store, uid))
}

func buildTimeLetterPrompt(row *timeLetterRow, sealedDate string) string {
	var b strings.Builder
	b.WriteString("任务：时光来信。只根据下列材料写一封到期再拆的信。不得改牌。不要输出思考过程。\n")
	b.WriteString("心事：")
	b.WriteString(strings.TrimSpace(row.Heart))
	b.WriteString("\n封存日：")
	b.WriteString(sealedDate)
	b.WriteString("\n到期日：")
	b.WriteString(row.OpenDate)
	b.WriteString("\n牌阵：")
	b.WriteString(row.SpreadName)
	b.WriteString("\n牌面：")
	if row.Cards.Valid {
		b.WriteString(row.Cards.String)
	}
	b.WriteString("\n请输出 JSON：{\"title\":\"写给未来的你\",\"paragraphs\":[\"...\"]}")
	return b.String()
}

func parseTimeLetterOutput(text string) (string, []string) {
	text = strings.TrimSpace(text)
	title := "写给未来的你"
	if text == "" {
		return title, nil
	}
	raw := text
	if i := strings.Index(raw, "{"); i >= 0 {
		if j := strings.LastIndex(raw, "}"); j > i {
			raw = raw[i : j+1]
		}
	}
	var parsed struct {
		Title      string   `json:"title"`
		Paragraphs []string `json:"paragraphs"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil && len(parsed.Paragraphs) > 0 {
		if strings.TrimSpace(parsed.Title) != "" {
			title = strings.TrimSpace(parsed.Title)
		}
		out := make([]string, 0, len(parsed.Paragraphs))
		for _, p := range parsed.Paragraphs {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		return title, out
	}
	parts := strings.Split(text, "\n")
	out := []string{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 && utf8.RuneCountInString(text) > 0 {
		out = []string{text}
	}
	return title, out
}
