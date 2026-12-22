package tata

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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
		{http.MethodGet, "/api/app/v1/time-letters/spread-choices?heart=心事"},
		{http.MethodGet, "/api/app/v1/time-letters/1"},
		{http.MethodPost, "/api/app/v1/time-letters/1/seal"},
		{http.MethodPost, "/api/app/v1/time-letters/1/open"},
	}
	for _, item := range unauth {
		if msg, _ := doCall(t, ts, "", item.method, item.path, map[string]any{}); msg != "401" {
			t.Fatalf("unauth %s %s: %s", item.method, item.path, msg)
		}
	}

	token, uid := registerUser(t, ts, store, "letter")
	cycle := cycleFor(time.Now(), "Asia/Shanghai")
	tomorrow, err := nextBusinessDate(cycle)
	if err != nil {
		t.Fatal(err)
	}

	if msg, _ := doCall(t, ts, token, http.MethodGet, "/api/app/v1/time-letters/spread-choices", nil); !strings.Contains(msg, "心事") {
		t.Fatalf("choices without heart: %s", msg)
	}
	choices := listOne(t, ts, token, "/api/app/v1/time-letters/spread-choices?heart="+url.QueryEscape("想把此刻的不安留给以后的自己"))
	spreads, _ := choices["spreads"].([]any)
	if len(spreads) == 0 {
		t.Fatalf("no spreads: %#v", choices)
	}
	if _, ok := choices["draw_modes"]; ok {
		t.Fatalf("draw_modes leaked: %#v", choices)
	}
	spread := spreads[0].(map[string]any)
	spreadID := asID(spread["id"])
	count := int(spread["card_count"].(float64))
	hand := timeLetterHand(t, count)

	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"open_date": cycle, "heart": "想把此刻的不安留给以后的自己", "spread_id": spreadID, "cards": hand,
	}); !strings.Contains(msg, "未来") {
		t.Fatalf("today accepted: %s", msg)
	}
	yesterday, err := prevBusinessDate(cycle)
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"open_date": yesterday, "heart": "想把此刻的不安留给以后的自己", "spread_id": spreadID, "cards": hand,
	}); !strings.Contains(msg, "未来") {
		t.Fatalf("past accepted: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"open_date": tomorrow, "heart": strings.Repeat("心", 201), "spread_id": spreadID, "cards": hand,
	}); !strings.Contains(msg, "200") {
		t.Fatalf("long heart: %s", msg)
	}

	before := listOne(t, ts, token, "/api/app/v1/time-letters/summary")
	if before["remaining"] != float64(3) || before["can_create"] != true {
		t.Fatalf("summary before: %#v", before)
	}
	if _, ok := before["draft_id"]; ok {
		t.Fatalf("draft leaked: %#v", before)
	}

	quotaBefore := listOne(t, ts, token, "/api/app/v1/quota")
	sealed := create(t, ts, token, "/api/app/v1/time-letters", map[string]any{
		"open_date": tomorrow, "heart": "想把此刻的不安留给以后的自己", "spread_id": spreadID, "cards": hand,
	})
	id := asID(sealed["id"])
	if id == 0 || sealed["status"] != "SEALED" {
		t.Fatalf("submit: %#v", sealed)
	}
	sealed = listOne(t, ts, token, fmt.Sprintf("/api/app/v1/time-letters/%d", id))
	if sealed["heart"] != nil || sealed["cards"] != nil || sealed["letter"] != nil {
		t.Fatalf("sealed leaked: %#v", sealed)
	}
	if sealed["locked"] != true {
		t.Fatalf("not locked: %#v", sealed)
	}
	summary := listOne(t, ts, token, "/api/app/v1/time-letters/summary")
	if summary["remaining"] != float64(2) {
		t.Fatalf("remaining after submit: %#v", summary)
	}
	quotaAfter := listOne(t, ts, token, "/api/app/v1/quota")
	if fmt.Sprint(quotaBefore["daily_free_remaining"]) != fmt.Sprint(quotaAfter["daily_free_remaining"]) || fmt.Sprint(quotaBefore["quota_remaining"]) != fmt.Sprint(quotaAfter["quota_remaining"]) {
		t.Fatalf("quota changed: before=%#v after=%#v", quotaBefore, quotaAfter)
	}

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

	waiting := listOne(t, ts, token, "/api/app/v1/time-letters?bucket=waiting")
	items, _ := waiting["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("waiting list: %#v", waiting)
	}
	item := items[0].(map[string]any)
	if item["heart_preview"] != nil || item["locked"] != true {
		t.Fatalf("waiting item leaked: %#v", item)
	}

	if msg, raw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/time-letters/%d/open", id), map[string]any{}); !strings.Contains(msg, "拆开") {
		t.Fatalf("early open: %s", msg)
	} else if strings.Contains(string(raw), "想把此刻") {
		t.Fatalf("early open leaked heart: %s", raw)
	}

	if _, err := store.Exec(t.Context(), `UPDATE time_letters SET open_date=$1 WHERE id=$2`, cycle, id); err != nil {
		t.Fatal(err)
	}
	review := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/time-letters/%d", id))
	if review["heart"] == nil || review["cards"] == nil || review["letter"] != nil || review["can_open"] != true {
		t.Fatalf("review: %#v", review)
	}
	opened := create(t, ts, token, fmt.Sprintf("/api/app/v1/time-letters/%d/open", id), map[string]any{})
	if opened["status"] != "OPENED" || opened["letter"] == nil {
		t.Fatalf("open: %#v", opened)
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
	if strings.Contains(string(rawCal), "不安") || strings.Contains(string(rawCal), "写给未来的你") {
		t.Fatalf("letter leaked into calendar: %s", rawCal)
	}

	memberToken, memberUID := registerUser(t, ts, store, "letterm")
	setMember(t, store, memberUID, "month")
	setQuota(t, store, memberUID, 20)
	memberQuota := listOne(t, ts, memberToken, "/api/app/v1/quota")
	for i := 0; i < 3; i++ {
		submitOneTimeLetter(t, ts, memberToken, tomorrow, fmt.Sprintf("会员第%d封心事要写清楚", i+1), spreadID, count)
	}
	if msg, _ := call(t, ts, memberToken, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"open_date": tomorrow, "heart": "第四封不该成功", "spread_id": spreadID, "cards": timeLetterHand(t, count),
	}); !strings.Contains(msg, "用完") {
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
	failSubmit := createAllowFail(t, ts, failToken, tomorrow, "生成失败也算一次", spreadID, count)
	failID := asID(failSubmit["id"])
	if failID == 0 {
		t.Fatalf("fail submit: %#v", failSubmit)
	}
	var failView map[string]any
	for i := 0; i < 50; i++ {
		failView = listOne(t, ts, failToken, fmt.Sprintf("/api/app/v1/time-letters/%d", failID))
		if failView["status"] == "FAILED_RETRYABLE" || failView["status"] == "SEALED" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if failView["status"] != "FAILED_RETRYABLE" {
		t.Fatalf("fail view: %#v", failView)
	}
	failSummary := listOne(t, ts, failToken, "/api/app/v1/time-letters/summary")
	if failSummary["remaining"] != float64(2) {
		t.Fatalf("submit did not consume: %#v", failSummary)
	}
	bindDemoInterpret(t, ts)
	second := create(t, ts, failToken, "/api/app/v1/time-letters", map[string]any{
		"open_date": tomorrow, "heart": "失败那封还在时也能再写一封", "spread_id": spreadID, "cards": timeLetterHand(t, count),
	})
	if asID(second["id"]) == 0 || second["status"] != "SEALED" {
		t.Fatalf("second letter while first retryable: %#v", second)
	}
	if listOne(t, ts, failToken, "/api/app/v1/time-letters/summary")["remaining"] != float64(1) {
		t.Fatal("second submit did not consume")
	}
	retried := create(t, ts, failToken, fmt.Sprintf("/api/app/v1/time-letters/%d/seal", failID), map[string]any{})
	if retried["status"] != "SEALED" {
		t.Fatalf("retry seal: %#v", retried)
	}
	if listOne(t, ts, failToken, "/api/app/v1/time-letters/summary")["remaining"] != float64(1) {
		t.Fatal("retry consumed again")
	}
}

func bindDemoInterpret(t *testing.T, ts *httptest.Server) {
	t.Helper()
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": fmt.Sprintf("时光演示-%d", time.Now().UnixNano()), "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/interpret", map[string]any{"vendor_id": vendor["id"], "model": "demo"})
}

func submitOneTimeLetter(t *testing.T, ts *httptest.Server, token, openDate, heart string, spreadID int64, count int) int64 {
	t.Helper()
	sealed := create(t, ts, token, "/api/app/v1/time-letters", map[string]any{
		"open_date": openDate, "heart": heart, "spread_id": spreadID, "cards": timeLetterHand(t, count),
	})
	if sealed["status"] != "SEALED" {
		t.Fatalf("submit: %#v", sealed)
	}
	return asID(sealed["id"])
}

func createAllowFail(t *testing.T, ts *httptest.Server, token, openDate, heart string, spreadID int64, count int) map[string]any {
	t.Helper()
	msg, raw := doCall(t, ts, token, http.MethodPost, "/api/app/v1/time-letters", map[string]any{
		"open_date": openDate, "heart": heart, "spread_id": spreadID, "cards": timeLetterHand(t, count),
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

func TestTimeLetterJSONShape(t *testing.T) {
	title, paragraphs := parseTimeLetterOutput("```json\n{\"title\":\"写给未来的你\",\"paragraphs\":[\"一段\",\"二段\"]}\n```")
	if title != "写给未来的你" || len(paragraphs) != 2 {
		t.Fatalf("%s %#v", title, paragraphs)
	}
	raw, _ := json.Marshal(paragraphs)
	if !strings.Contains(string(raw), "一段") {
		t.Fatal(string(raw))
	}
}
