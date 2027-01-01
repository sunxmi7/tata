package tata

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTimeLetterContract(t *testing.T) {
	store, ts := newMergeServer(t)
	bindDemoInterpret(t, ts)

	unauth := []struct{ method, path string }{
		{http.MethodGet, "/api/app/v1/time-letters/summary"},
		{http.MethodGet, "/api/app/v1/time-letters"},
		{http.MethodPost, "/api/app/v1/time-letters"},
		{http.MethodPut, "/api/app/v1/time-letters/draft"},
		{http.MethodPost, "/api/app/v1/time-letters/1/open"},
		{http.MethodPost, "/api/app/v1/time-letters/1/reply"},
	}
	for _, item := range unauth {
		if msg, _ := doCall(t, ts, "", item.method, item.path, map[string]any{}); msg != "401" {
			t.Fatalf("unauth %s %s: %s", item.method, item.path, msg)
		}
	}

	token, uid := registerUser(t, ts, store, "letter")
	day := calendarDateFor(time.Now(), "Asia/Shanghai")
	tomorrow, err := nextBusinessDate(day)
	if err != nil {
		t.Fatal(err)
	}
	hand := timeLetterHand(t, 3)

	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"slot": 1, "open_date": day, "question": "明天就要去新公司了，我该怎么面对那份不安？", "cards": hand,
	}); !strings.Contains(msg, "明天") {
		t.Fatalf("today accepted: %s", msg)
	}
	yesterday, err := prevBusinessDate(day)
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"slot": 1, "open_date": yesterday, "question": "明天就要去新公司了，我该怎么面对那份不安？", "cards": hand,
	}); !strings.Contains(msg, "明天") {
		t.Fatalf("past accepted: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"slot": 1, "open_date": tomorrow, "question": strings.Repeat("问", 201), "cards": hand,
	}); !strings.Contains(msg, "200") {
		t.Fatalf("long question: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"slot": 1, "open_date": tomorrow, "question": "明天就要去新公司了，我该怎么面对那份不安？", "spread_id": 1, "cards": hand,
	}); !strings.Contains(msg, "字段") {
		t.Fatalf("spread_id accepted: %s", msg)
	}

	before := listOne(t, ts, token, "/api/app/v1/time-letters/summary")
	if before["remaining"] != float64(3) || before["can_create"] != true {
		t.Fatalf("summary before: %#v", before)
	}
	if before["calendar_date"] != day || before["min_open_date"] != tomorrow {
		t.Fatalf("calendar: %#v", before)
	}
	if before["openable_date"] != nil || before["openable_slot"] != nil {
		t.Fatalf("openable before: %#v", before)
	}
	slots, _ := before["slots"].([]any)
	if len(slots) != 3 {
		t.Fatalf("slots: %#v", before)
	}
	if _, ok := before["draft_id"]; ok {
		t.Fatalf("draft leaked: %#v", before)
	}

	if msg, _ := call(t, ts, token, http.MethodPut, "/api/app/v1/time-letters/draft", map[string]any{
		"slot": 2, "open_date": tomorrow, "question": "",
	}); !strings.Contains(msg, "问题") {
		t.Fatalf("empty draft question: %s", msg)
	}
	draft := putTimeLetter(t, ts, token, "/api/app/v1/time-letters/draft", map[string]any{
		"slot": 2, "open_date": tomorrow, "question": "先把问题暂存起来",
	})
	if draft["mailbox_status"] != "draft" || draft["status_label"] != "草稿" || draft["continue_action"] != "question" {
		t.Fatalf("save draft: %#v", draft)
	}
	if draft["question"] != "先把问题暂存起来" || draft["remaining"] != nil {
		t.Fatalf("draft content: %#v", draft)
	}
	draftSummary := listOne(t, ts, token, "/api/app/v1/time-letters/summary")
	if draftSummary["remaining"] != float64(3) {
		t.Fatalf("draft consumed quota: %#v", draftSummary)
	}
	draftSlot := draftSummary["slots"].([]any)[1].(map[string]any)
	if draftSlot["mailbox_status"] != "draft" || draftSlot["status_label"] != "草稿" || draftSlot["question"] != "先把问题暂存起来" {
		t.Fatalf("mailbox draft: %#v", draftSlot)
	}
	if draftSlot["continue_action"] != "question" {
		t.Fatalf("continue question: %#v", draftSlot)
	}
	listedDraft := listOne(t, ts, token, "/api/app/v1/time-letters")
	if len(listedDraft["items"].([]any)) != 0 {
		t.Fatalf("draft leaked into items: %#v", listedDraft)
	}
	sealedDraft := putTimeLetter(t, ts, token, "/api/app/v1/time-letters/draft", map[string]any{
		"slot": 2, "open_date": tomorrow, "question": "先把问题暂存起来", "cards": hand, "draft_step": "seal", "stamp": 1,
	})
	if sealedDraft["continue_action"] != "seal" || sealedDraft["cards"] == nil {
		t.Fatalf("seal draft: %#v", sealedDraft)
	}
	if msg, raw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/time-letters/%d/open", asID(draft["id"])), map[string]any{}); !strings.Contains(msg, "不存在") {
		t.Fatalf("open draft: %s %s", msg, raw)
	}

	quotaBefore := listOne(t, ts, token, "/api/app/v1/quota")
	sealed := create(t, ts, token, "/api/app/v1/time-letters", map[string]any{
		"slot": 1, "open_date": tomorrow, "question": "明天就要去新公司了，我该怎么面对那份不安？",
		"note": "希望拆信的时候，我已经有了一家喜欢的午餐店。", "stamp": 2, "cards": hand,
	})
	id := asID(sealed["id"])
	if id == 0 || sealed["mailbox_status"] != "locked" || sealed["status_label"] != "封存中" {
		t.Fatalf("submit: %#v", sealed)
	}
	if sealed["question"] != nil || sealed["cards"] != nil || sealed["letter"] != nil || sealed["note"] != nil {
		t.Fatalf("submit leaked: %#v", sealed)
	}
	if sealed["sealed_date"] != day {
		t.Fatalf("sent date missing after submit: %#v", sealed)
	}
	if sealed["days_left"] != float64(1) {
		t.Fatalf("days left after submit: %#v", sealed)
	}
	if _, ok := sealed["heart"]; ok {
		t.Fatalf("submit still returns heart: %#v", sealed)
	}
	if _, ok := sealed["can_abandon"]; ok {
		t.Fatalf("submit still returns can_abandon: %#v", sealed)
	}
	if _, ok := sealed["heart_max_runes"]; ok {
		t.Fatalf("submit still returns heart_max_runes: %#v", sealed)
	}
	if _, raw := doCall(t, ts, token, http.MethodGet, fmt.Sprintf("/api/app/v1/time-letters/%d", id), nil); !strings.Contains(string(raw), "404") {
		t.Fatalf("detail still exposed: %s", raw)
	}
	summary := listOne(t, ts, token, "/api/app/v1/time-letters/summary")
	if summary["remaining"] != float64(2) {
		t.Fatalf("remaining after submit: %#v", summary)
	}
	keptDraft := summary["slots"].([]any)[1].(map[string]any)
	if keptDraft["mailbox_status"] != "draft" || keptDraft["question"] != "先把问题暂存起来" {
		t.Fatalf("other slot draft lost: %#v", keptDraft)
	}
	sentFromDraft := create(t, ts, token, "/api/app/v1/time-letters", map[string]any{
		"slot": 2, "open_date": tomorrow, "question": "先把问题暂存起来", "stamp": 1, "cards": hand,
	})
	if sentFromDraft["mailbox_status"] != "locked" || sentFromDraft["question"] != nil {
		t.Fatalf("submit draft: %#v", sentFromDraft)
	}
	if listOne(t, ts, token, "/api/app/v1/time-letters/summary")["remaining"] != float64(1) {
		t.Fatal("submit draft did not consume")
	}
	quotaAfter := listOne(t, ts, token, "/api/app/v1/quota")
	if fmt.Sprint(quotaBefore["daily_free_remaining"]) != fmt.Sprint(quotaAfter["daily_free_remaining"]) || fmt.Sprint(quotaBefore["quota_remaining"]) != fmt.Sprint(quotaAfter["quota_remaining"]) {
		t.Fatalf("quota changed: before=%#v after=%#v", quotaBefore, quotaAfter)
	}

	waitTimeLetterSealed(t, store, id)
	var jobKind string
	var jobReading any
	if err := store.QueryRow(t.Context(), `SELECT kind, reading_id FROM ai_jobs WHERE time_letter_id=$1 ORDER BY id DESC LIMIT 1`, id).Scan(&jobKind, &jobReading); err != nil {
		t.Fatal(err)
	}
	if jobKind != "time_letter" || jobReading != nil {
		t.Fatalf("job: kind=%s reading_id=%v", jobKind, jobReading)
	}
	var leaked int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_call_logs WHERE user_id=$1 AND (user_query LIKE '%不安%' OR prompt LIKE '%不安%' OR model_reply LIKE '%演示来信%')`, uid).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Fatalf("call log leaked letter content: %d", leaked)
	}

	listed := listOne(t, ts, token, "/api/app/v1/time-letters")
	listSlots, _ := listed["slots"].([]any)
	if len(listSlots) != 3 {
		t.Fatalf("list slots: %#v", listed)
	}
	first := listSlots[0].(map[string]any)
	if first["empty"] != false || first["locked"] != true || first["mailbox_status"] != "locked" {
		t.Fatalf("waiting slot leaked: %#v", first)
	}
	if first["sealed_date"] != day {
		t.Fatalf("waiting slot sent date: %#v", first)
	}
	if first["days_left"] != float64(1) {
		t.Fatalf("waiting slot days left: %#v", first)
	}
	if first["question"] != nil || first["letter"] != nil {
		t.Fatalf("waiting list leaked content: %#v", first)
	}

	if msg, raw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/time-letters/%d/open", id), map[string]any{}); !strings.Contains(msg, "拆开") {
		t.Fatalf("early open: %s", msg)
	} else if strings.Contains(string(raw), "新公司") {
		t.Fatalf("early open leaked question: %s", raw)
	}

	if _, err := store.Exec(t.Context(), `UPDATE time_letters SET open_date=$1, unlock_at=now() - interval '1 second' WHERE id=$2`, day, id); err != nil {
		t.Fatal(err)
	}
	readyList := listOne(t, ts, token, "/api/app/v1/time-letters")
	ready := readyList["slots"].([]any)[0].(map[string]any)
	if ready["question"] != nil || ready["cards"] != nil || ready["letter"] != nil || ready["can_open"] != true || ready["mailbox_status"] != "ready" {
		t.Fatalf("due before open leaked: %#v", ready)
	}
	if ready["days_left"] != float64(0) {
		t.Fatalf("due days left: %#v", ready)
	}
	readySummary := listOne(t, ts, token, "/api/app/v1/time-letters/summary")
	if readySummary["openable_count"] != float64(1) || readySummary["openable_date"] != day || readySummary["openable_slot"] != float64(1) {
		t.Fatalf("home openable: %#v", readySummary)
	}
	opened := create(t, ts, token, fmt.Sprintf("/api/app/v1/time-letters/%d/open", id), map[string]any{})
	if opened["status"] != "OPENED" || opened["letter"] == nil || opened["question"] == nil || opened["cards"] == nil {
		t.Fatalf("open: %#v", opened)
	}
	if opened["note"] == nil || opened["stamp"] != float64(2) {
		t.Fatalf("open missing note/stamp: %#v", opened)
	}
	letter, _ := opened["letter"].(map[string]any)
	if letter["sign"] != "未来的我" {
		t.Fatalf("letter sign: %#v", letter)
	}
	if opened["can_reply"] != true {
		t.Fatalf("can_reply: %#v", opened)
	}
	if _, ok := opened["heart"]; ok {
		t.Fatalf("open still returns heart: %#v", opened)
	}
	if _, ok := opened["can_abandon"]; ok {
		t.Fatalf("open still returns can_abandon: %#v", opened)
	}
	review := listOne(t, ts, token, "/api/app/v1/time-letters")["slots"].([]any)[0].(map[string]any)
	if review["letter"] == nil || review["question"] == nil || review["mailbox_status"] != "read" {
		t.Fatalf("review list: %#v", review)
	}

	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/time-letters/%d/reply", id), map[string]any{"reply": ""}); !strings.Contains(msg, "回信") {
		t.Fatalf("empty reply: %s", msg)
	}
	replied := create(t, ts, token, fmt.Sprintf("/api/app/v1/time-letters/%d/reply", id), map[string]any{
		"reply": "我找到了一家小面馆。",
	})
	if replied["reply"] != "我找到了一家小面馆。" || replied["mailbox_status"] != "replied" || replied["can_reply"] != false {
		t.Fatalf("reply: %#v", replied)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/time-letters/%d/reply", id), map[string]any{"reply": "再写一次"}); !strings.Contains(msg, "回过") {
		t.Fatalf("second reply: %s", msg)
	}

	page := listOne(t, ts, token, "/api/app/v1/readings")
	for _, raw := range page["items"].([]any) {
		row := raw.(map[string]any)
		if strings.Contains(fmt.Sprint(row["question"]), "不安") {
			t.Fatalf("letter leaked into readings: %#v", row)
		}
	}
	cal := listOne(t, ts, token, "/api/app/v1/calendar")
	rawCal, _ := json.Marshal(cal)
	if strings.Contains(string(rawCal), "不安") || strings.Contains(string(rawCal), "亲爱的我") {
		t.Fatalf("letter leaked into calendar: %s", rawCal)
	}

	memberToken, memberUID := registerUser(t, ts, store, "letterm")
	setMember(t, store, memberUID, "month")
	setQuota(t, store, memberUID, 20)
	memberQuota := listOne(t, ts, memberToken, "/api/app/v1/quota")
	for i := 0; i < 3; i++ {
		submitOneTimeLetter(t, ts, memberToken, tomorrow, fmt.Sprintf("会员第%d封问题要写清楚", i+1), i+1)
	}
	if msg, _ := call(t, ts, memberToken, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"slot": 1, "open_date": tomorrow, "question": "第四封不该成功", "cards": timeLetterHand(t, 3),
	}); !strings.Contains(msg, "用完") && !strings.Contains(msg, "寄出") {
		t.Fatalf("fourth letter: %s", msg)
	}
	memberAfter := listOne(t, ts, memberToken, "/api/app/v1/quota")
	if fmt.Sprint(memberQuota["quota_remaining"]) != fmt.Sprint(memberAfter["quota_remaining"]) {
		t.Fatalf("member quota changed: %#v %#v", memberQuota, memberAfter)
	}

	failToken, _ := registerUser(t, ts, store, "letterf")
	if _, err := store.Exec(t.Context(), `DELETE FROM bindings WHERE task='interpret'`); err != nil {
		t.Fatal(err)
	}
	failSubmit := createAllowFail(t, ts, failToken, tomorrow, "生成失败也算一次", 1)
	failID := asID(failSubmit["id"])
	if failID == 0 || failSubmit["mailbox_status"] != "locked" || failSubmit["status_label"] != "封存中" {
		t.Fatalf("fail submit: %#v", failSubmit)
	}
	if failSubmit["question"] != nil || failSubmit["letter"] != nil {
		t.Fatalf("fail leaked to app: %#v", failSubmit)
	}
	if failSubmit["sealed_date"] != calendarDateFor(time.Now(), "Asia/Shanghai") {
		t.Fatalf("fail submit missing sent date: %#v", failSubmit)
	}
	if _, raw := doCall(t, ts, failToken, http.MethodPost, fmt.Sprintf("/api/app/v1/time-letters/%d/seal", failID), map[string]any{}); !strings.Contains(string(raw), "404") {
		t.Fatalf("seal still exposed: %s", raw)
	}
	failSummary := listOne(t, ts, failToken, "/api/app/v1/time-letters/summary")
	if failSummary["remaining"] != float64(2) {
		t.Fatalf("submit did not consume: %#v", failSummary)
	}
	failSlot := failSummary["slots"].([]any)[0].(map[string]any)
	if failSlot["status_label"] != "封存中" || failSlot["mailbox_status"] != "locked" {
		t.Fatalf("fail mailbox: %#v", failSlot)
	}
	bindDemoInterpret(t, ts)
	second := create(t, ts, failToken, "/api/app/v1/time-letters", map[string]any{
		"slot": 2, "open_date": tomorrow, "question": "失败那封还在时也能再写一封", "cards": timeLetterHand(t, 3),
	})
	if asID(second["id"]) == 0 || second["mailbox_status"] != "locked" {
		t.Fatalf("second letter while first generating: %#v", second)
	}
	if listOne(t, ts, failToken, "/api/app/v1/time-letters/summary")["remaining"] != float64(1) {
		t.Fatal("second submit did not consume")
	}
	_ = listOne(t, ts, failToken, "/api/app/v1/time-letters")
	waitTimeLetterSealed(t, store, failID)
	if listOne(t, ts, failToken, "/api/app/v1/time-letters/summary")["remaining"] != float64(1) {
		t.Fatal("resume consumed again")
	}
}

func waitTimeLetterSealed(t *testing.T, store *Store, id int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var status string
		if err := store.QueryRow(t.Context(), `SELECT status FROM time_letters WHERE id=$1`, id).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "SEALED" || status == "OPENED" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("letter %d not sealed: %s", id, status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func bindDemoInterpret(t *testing.T, ts *httptest.Server) {
	t.Helper()
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": fmt.Sprintf("时光演示-%d", time.Now().UnixNano()), "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/interpret", map[string]any{"vendor_id": vendor["id"], "model": "demo"})
}

func putTimeLetter(t *testing.T, ts *httptest.Server, token, path string, body any) map[string]any {
	t.Helper()
	msg, raw := call(t, ts, token, http.MethodPut, path, body)
	if msg != "" {
		t.Fatalf("PUT %s: %s", path, msg)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

func submitOneTimeLetter(t *testing.T, ts *httptest.Server, token, openDate, question string, slot int) int64 {
	t.Helper()
	sealed := create(t, ts, token, "/api/app/v1/time-letters", map[string]any{
		"slot": slot, "open_date": openDate, "question": question, "cards": timeLetterHand(t, 3),
	})
	if sealed["mailbox_status"] != "locked" {
		t.Fatalf("submit: %#v", sealed)
	}
	return asID(sealed["id"])
}

func createAllowFail(t *testing.T, ts *httptest.Server, token, openDate, question string, slot int) map[string]any {
	t.Helper()
	msg, raw := doCall(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"slot": slot, "open_date": openDate, "question": question, "cards": timeLetterHand(t, 3),
	})
	var env struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(raw, &env)
	if env.Data == nil {
		t.Fatalf("submit failed without data: %s %s", msg, raw)
	}
	return env.Data
}

func timeLetterHand(t *testing.T, count int) []map[string]any {
	t.Helper()
	names := []string{"愚者", "魔术师", "女祭司", "皇后", "皇帝", "教皇", "恋人", "战车", "力量", "隐者"}
	if count > len(names) {
		t.Fatalf("spread too large: %d", count)
	}
	out := make([]map[string]any, 0, count)
	for i := 0; i < count; i++ {
		ori := "upright"
		if i%2 == 1 {
			ori = "reversed"
		}
		out = append(out, map[string]any{"position": i + 1, "name": names[i], "orientation": ori})
	}
	return out
}

func TestTimeLetterUnlockFrozen(t *testing.T) {
	store, ts := newMergeServer(t)
	bindDemoInterpret(t, ts)
	token, _ := registerUser(t, ts, store, "lettertz")
	day := calendarDateFor(time.Now(), "Asia/Shanghai")
	tomorrow, err := nextBusinessDate(day)
	if err != nil {
		t.Fatal(err)
	}
	id := submitOneTimeLetter(t, ts, token, tomorrow, "换时区后开启时刻不能变", 1)
	want, err := timeLetterUnlockAt(tomorrow, "Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	var tz string
	var unlock time.Time
	if err := store.QueryRow(t.Context(), `SELECT open_timezone, unlock_at FROM time_letters WHERE id=$1`, id).Scan(&tz, &unlock); err != nil {
		t.Fatal(err)
	}
	if tz != "Asia/Shanghai" || !unlock.Equal(want) {
		t.Fatalf("frozen unlock: tz=%s unlock=%s want=%s", tz, unlock, want)
	}
	if msg, _ := call(t, ts, token, http.MethodPut, "/api/app/v1/profile", map[string]any{"timezone": "Pacific/Kiritimati"}); msg != "" {
		t.Fatalf("timezone: %s", msg)
	}
	listed := listOne(t, ts, token, "/api/app/v1/time-letters")
	slot := listed["slots"].([]any)[0].(map[string]any)
	if slot["can_open"] != false || slot["mailbox_status"] != "locked" {
		t.Fatalf("timezone change opened letter: %#v", slot)
	}
	if _, err := store.Exec(t.Context(), `UPDATE time_letters SET unlock_at=now() - interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	ready := listOne(t, ts, token, "/api/app/v1/time-letters")["slots"].([]any)[0].(map[string]any)
	if ready["can_open"] != true || ready["mailbox_status"] != "ready" {
		t.Fatalf("frozen unlock due: %#v", ready)
	}
}

func TestTimeLetterJSONShape(t *testing.T) {
	title, paragraphs := parseTimeLetterOutput("```json\n{\"paragraphs\":[\"一段\",\"二段\"]}\n```")
	if title != "亲爱的我" || len(paragraphs) != 2 {
		t.Fatalf("%s %#v", title, paragraphs)
	}
	row := &timeLetterRow{Heart: "明天就要去新公司了", Note: "这条留言不能进提示词", OpenDate: "2027-01-22", SealedDate: "2026-12-23"}
	row.Cards.Valid = true
	row.Cards.String = `[{"position":1,"card_id":18,"name":"月亮","orientation":"upright"}]`
	prompt := buildTimeLetterPrompt(row)
	for _, banned := range []string{"留言", "封存日", "开启日", "这条留言不能进提示词", "2027-01-22", "2026-12-23"} {
		if strings.Contains(prompt, banned) {
			t.Fatalf("prompt leaked %s: %s", banned, prompt)
		}
	}
	if !strings.Contains(prompt, "明天就要去新公司了") || !strings.Contains(prompt, "月亮") || !strings.Contains(prompt, "正位") {
		t.Fatalf("prompt missing question or card: %s", prompt)
	}
	raw, _ := json.Marshal(paragraphs)
	if !strings.Contains(string(raw), "一段") {
		t.Fatal(string(raw))
	}
}
