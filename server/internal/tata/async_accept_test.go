package tata

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAsyncInterpretAcceptsBeforeModel(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": "异步演示", "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	for _, task := range []string{"interpret", "tarotist"} {
		must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/"+task, map[string]any{"vendor_id": vendor["id"], "model": "demo"})
	}
	token, uid := registerUser(t, ts, store, "asyncacc")
	setMember(t, store, uid, "month")
	setQuota(t, store, uid, 20)
	spreadID := ensureTimeFlow(t, store)
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "要不要换工作", "type": "normal"})
	id := asID(reading["id"])
	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", id), map[string]any{"spread_id": spreadID, "draw_mode": "normal"})
	hand := []map[string]any{
		{"position": 1, "position_name": "过去", "name": "愚者", "orientation": "upright"},
		{"position": 2, "position_name": "现在", "name": "魔术师", "orientation": "reversed"},
		{"position": 3, "position_name": "未来", "name": "女祭司", "orientation": "upright"},
	}
	DemoHold.Store(int64(800 * time.Millisecond))
	t.Cleanup(func() { DemoHold.Store(0) })

	started := time.Now()
	msg, raw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{
		"spread_id": spreadID, "cards": hand,
	})
	if msg != "" {
		t.Fatalf("accept: %s %s", msg, raw)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("interpret blocked for %s", time.Since(started))
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.Data["status"] != "INTERPRETING" {
		t.Fatalf("status %#v", env.Data["status"])
	}
	if _, err := store.Exec(t.Context(), `UPDATE readings SET interpretation='写到一半' WHERE id=$1 AND status='INTERPRETING'`, id); err != nil {
		t.Fatal(err)
	}
	partialView := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", id))
	if !strings.Contains(anyString(partialView["interpretation"]), "写到一半") {
		t.Fatalf("missing partial interpretation: %#v", partialView["interpretation"])
	}
	var jobs int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='interpret'`, id).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 {
		t.Fatalf("jobs %d", jobs)
	}
	again, againRaw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{})
	if again != "" {
		t.Fatalf("second accept: %s %s", again, againRaw)
	}
	var jobs2 int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='interpret'`, id).Scan(&jobs2); err != nil {
		t.Fatal(err)
	}
	if jobs2 != 1 {
		t.Fatalf("second post started another job: %d", jobs2)
	}

	DemoHold.Store(0)
	deadline := time.Now().Add(5 * time.Second)
	for {
		view := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", id))
		if view["status"] == "COMPLETED" {
			text := anyString(view["interpretation"])
			if !strings.Contains(text, "演示解读") {
				t.Fatalf("interpretation %#v", view["interpretation"])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("did not complete: %#v", view["status"])
		}
		time.Sleep(20 * time.Millisecond)
	}

	var ledger int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ledger WHERE reading_id=$1`, id).Scan(&ledger); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `UPDATE readings SET status='INTERPRETING', interpretation=NULL, updated_at=now() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	fresh, freshRaw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{})
	if fresh != "" {
		t.Fatalf("fresh in-progress: %s %s", fresh, freshRaw)
	}
	var jobsFresh int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='interpret'`, id).Scan(&jobsFresh); err != nil {
		t.Fatal(err)
	}
	if jobsFresh != 1 {
		t.Fatalf("fresh post relaunched: %d", jobsFresh)
	}
	if _, err := store.Exec(t.Context(), `UPDATE readings SET updated_at=now()-interval '1 day' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	stale, staleRaw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{})
	if stale != "" {
		t.Fatalf("stale relaunch: %s %s", stale, staleRaw)
	}
	var jobsStale, ledgerAfter int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='interpret'`, id).Scan(&jobsStale); err != nil {
		t.Fatal(err)
	}
	if jobsStale != 2 {
		t.Fatalf("stale jobs %d", jobsStale)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ledger WHERE reading_id=$1`, id).Scan(&ledgerAfter); err != nil {
		t.Fatal(err)
	}
	if ledgerAfter != ledger {
		t.Fatalf("stale charged again %d -> %d", ledger, ledgerAfter)
	}

	DemoHold.Store(0)
	deadline = time.Now().Add(5 * time.Second)
	for {
		view := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", id))
		if view["status"] == "COMPLETED" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stale rerun: %#v", view["status"])
		}
		time.Sleep(20 * time.Millisecond)
	}

	if _, err := store.Exec(t.Context(), `UPDATE readings SET onboard_experience=false WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	DemoHold.Store(int64(800 * time.Millisecond))
	started = time.Now()
	idemKey := "async-followup-1"
	msg, raw = doCallExtra(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{
		"text": "再看清楚一点", "continuation": true,
	}, map[string]string{"Idempotency-Key": idemKey})
	if msg != "" {
		t.Fatalf("followup accept: %s %s", msg, raw)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("followup blocked for %s", time.Since(started))
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	pending := false
	for _, item := range messageList(t, env.Data) {
		if item["style"] == "body" && item["pending"] == true {
			pending = true
		}
	}
	if !pending {
		t.Fatalf("missing pending followup: %s", raw)
	}
	var idemStatus string
	if err := store.QueryRow(t.Context(), `SELECT status FROM idempotency WHERE scope=$1 AND key=$2`, fmt.Sprintf("followup:%d", id), idemKey).Scan(&idemStatus); err != nil {
		t.Fatal(err)
	}
	if idemStatus != "pending" {
		t.Fatalf("idempotency froze the in-progress body: %s", idemStatus)
	}
	tag, err := store.Exec(t.Context(), `UPDATE ai_jobs SET partial_text='写到一半' WHERE reading_id=$1 AND kind='followup' AND status='running'`, id)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("partial update rows %d", tag.RowsAffected())
	}
	progress := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", id))
	if !followupShows(t, progress, "写到一半", true) {
		t.Fatalf("GET missed pending fragment: %#v", progress["messages"])
	}
	msg, raw = doCallExtra(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{
		"text": "再看清楚一点", "continuation": true,
	}, map[string]string{"Idempotency-Key": idemKey})
	if msg != "" {
		t.Fatalf("idem progress: %s %s", msg, raw)
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if !followupShows(t, env.Data, "写到一半", true) {
		t.Fatalf("idempotency replayed a frozen body: %s", raw)
	}
	if err := store.QueryRow(t.Context(), `SELECT status FROM idempotency WHERE scope=$1 AND key=$2`, fmt.Sprintf("followup:%d", id), idemKey).Scan(&idemStatus); err != nil {
		t.Fatal(err)
	}
	if idemStatus != "pending" {
		t.Fatalf("idempotency closed early: %s", idemStatus)
	}
	DemoHold.Store(0)
	deadline = time.Now().Add(5 * time.Second)
	for {
		view := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", id))
		pending = false
		answered := false
		for _, item := range messageList(t, view) {
			if item["pending"] == true && item["style"] == "body" {
				pending = true
			}
			if item["style"] == "body" && item["turn_id"] != nil && item["pending"] != true && strings.Contains(anyString(item["text"]), "演示解读") {
				answered = true
			}
		}
		if answered && !pending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("followup did not finish: pending=%v answered=%v", pending, answered)
		}
		time.Sleep(20 * time.Millisecond)
	}
	msg, raw = doCallExtra(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{
		"text": "再看清楚一点", "continuation": true,
	}, map[string]string{"Idempotency-Key": idemKey})
	if msg != "" {
		t.Fatalf("idem done: %s %s", msg, raw)
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if followupShows(t, env.Data, "", true) {
		t.Fatalf("finished followup still pending: %s", raw)
	}
	if err := store.QueryRow(t.Context(), `SELECT status FROM idempotency WHERE scope=$1 AND key=$2`, fmt.Sprintf("followup:%d", id), idemKey).Scan(&idemStatus); err != nil {
		t.Fatal(err)
	}
	if idemStatus != "done" {
		t.Fatalf("idempotency status %s", idemStatus)
	}
}

func TestAsyncDailyAndYearlyAcceptBeforeModel(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": "异步日运年运", "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/interpret", map[string]any{"vendor_id": vendor["id"], "model": "demo"})
	resetDiamondCost(t, store)

	token, uid := registerUser(t, ts, store, "asyncdaily")
	seedInvite(t, store, uid, 1)
	DemoHold.Store(int64(800 * time.Millisecond))
	t.Cleanup(func() { DemoHold.Store(0) })
	started := time.Now()
	msg, raw := doCall(t, ts, token, http.MethodPost, "/api/app/v1/daily", map[string]any{
		"target": "today",
		"cards": []map[string]any{
			{"name": "女皇", "orientation": "reversed", "position": 1, "position_name": "今日"},
		},
	})
	if msg != "" {
		t.Fatalf("daily accept: %s %s", msg, raw)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("daily blocked for %s", time.Since(started))
	}
	daily := decodeData(t, raw)
	if daily["status"] != "INTERPRETING" {
		t.Fatalf("daily status %#v", daily["status"])
	}
	dailyID := asID(daily["id"])
	if _, err := store.Exec(t.Context(), `UPDATE readings SET interpretation='日运片段' WHERE id=$1 AND status='INTERPRETING'`, dailyID); err != nil {
		t.Fatal(err)
	}
	if got := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", dailyID)); !strings.Contains(anyString(got["interpretation"]), "日运片段") {
		t.Fatalf("daily partial %#v", got["interpretation"])
	}
	dailyJobs := waitAIJobs(t, store, `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='interpret'`, dailyID, 1)
	againMsg, _ := doCall(t, ts, token, http.MethodPost, "/api/app/v1/daily", map[string]any{"target": "today"})
	if !strings.Contains(againMsg, "已占用") {
		t.Fatalf("second daily: %s", againMsg)
	}
	var dailyJobs2 int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='interpret'`, dailyID).Scan(&dailyJobs2); err != nil {
		t.Fatal(err)
	}
	if dailyJobs2 != dailyJobs || dailyJobs != 1 {
		t.Fatalf("daily jobs %d -> %d", dailyJobs, dailyJobs2)
	}
	DemoHold.Store(0)

	yearToken, yearUID := registerUser(t, ts, store, "asyncyear")
	setMember(t, store, yearUID, "month")
	setQuota(t, store, yearUID, 8)
	if _, err := store.Exec(t.Context(), `INSERT INTO yearly_reports(user_id, year, unlocked, unlock_source, unlocked_at)
		VALUES ($1, 2026, true, 'purchase', now())`, yearUID); err != nil {
		t.Fatal(err)
	}
	msg, _ = doCall(t, ts, yearToken, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if !strings.Contains(msg, "十二宫") {
		t.Fatalf("yearly before cards: %s", msg)
	}
	if rhythm := create(t, ts, yearToken, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{}); rhythm["step"] != "domains" {
		t.Fatalf("yearly rhythm: %#v", rhythm["step"])
	}
	if seasons := create(t, ts, yearToken, "/api/app/v1/yearly-reports/2026/domains", map[string]any{}); seasons["step"] != "generate" {
		t.Fatalf("yearly seasons: %#v", seasons["step"])
	}
	setDiamondCost(t, store, 1)
	DemoHold.Store(int64(800 * time.Millisecond))
	started = time.Now()
	msg, raw = doCall(t, ts, yearToken, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if msg != "" {
		t.Fatalf("yearly accept: %s %s", msg, raw)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("yearly blocked for %s", time.Since(started))
	}
	yearly := decodeData(t, raw)
	if yearly["report_status"] != "generating" {
		t.Fatalf("yearly status %#v", yearly["report_status"])
	}
	if _, err := store.Exec(t.Context(), `UPDATE yearly_reports SET report='年运片段' WHERE user_id=$1 AND year=2026 AND report_status='generating'`, yearUID); err != nil {
		t.Fatal(err)
	}
	if got := listOne(t, ts, yearToken, "/api/app/v1/yearly-reports/2026"); !strings.Contains(anyString(got["report"]), "年运片段") {
		t.Fatalf("yearly partial %#v", got["report"])
	}
	if waitAIJobs(t, store, `SELECT count(*) FROM ai_jobs WHERE user_id=$1 AND kind='yearly' AND yearly_year=2026`, yearUID, 1) != 1 {
		t.Fatal("yearly job was not inserted")
	}
	msg, raw = doCall(t, ts, yearToken, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if msg != "" {
		t.Fatalf("second yearly: %s %s", msg, raw)
	}
	if decodeData(t, raw)["report_status"] != "generating" {
		t.Fatalf("second yearly status %#v", decodeData(t, raw)["report_status"])
	}
	var yearJobs2 int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE user_id=$1 AND kind='yearly' AND yearly_year=2026`, yearUID).Scan(&yearJobs2); err != nil {
		t.Fatal(err)
	}
	if yearJobs2 != 1 {
		t.Fatalf("second yearly started another job: %d", yearJobs2)
	}
	chargeKey := fmt.Sprintf("yearly:%d:2026", yearUID)
	var charges int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM quota_charges WHERE user_id=$1 AND charge_key=$2`, yearUID, chargeKey).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	DemoHold.Store(0)
	deadline := time.Now().Add(5 * time.Second)
	for {
		view := listOne(t, ts, yearToken, "/api/app/v1/yearly-reports/2026")
		if view["report_status"] == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("yearly did not finish: %#v", view["report_status"])
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := store.Exec(t.Context(), `UPDATE yearly_reports SET report_status='generating', report='', updated_at=now() WHERE user_id=$1 AND year=2026`, yearUID); err != nil {
		t.Fatal(err)
	}
	msg, raw = doCall(t, ts, yearToken, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if msg != "" {
		t.Fatalf("fresh yearly: %s %s", msg, raw)
	}
	var yearFresh int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE user_id=$1 AND kind='yearly' AND yearly_year=2026`, yearUID).Scan(&yearFresh); err != nil {
		t.Fatal(err)
	}
	if yearFresh != 1 {
		t.Fatalf("fresh yearly relaunched: %d", yearFresh)
	}
	if _, err := store.Exec(t.Context(), `UPDATE yearly_reports SET updated_at=now()-interval '1 day' WHERE user_id=$1 AND year=2026`, yearUID); err != nil {
		t.Fatal(err)
	}
	msg, raw = doCall(t, ts, yearToken, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if msg != "" {
		t.Fatalf("stale yearly: %s %s", msg, raw)
	}
	yearStale := waitAIJobs(t, store, `SELECT count(*) FROM ai_jobs WHERE user_id=$1 AND kind='yearly' AND yearly_year=2026`, yearUID, 2)
	var chargesAfter int
	if yearStale != 2 {
		t.Fatalf("stale yearly jobs %d", yearStale)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM quota_charges WHERE user_id=$1 AND charge_key=$2`, yearUID, chargeKey).Scan(&chargesAfter); err != nil {
		t.Fatal(err)
	}
	if chargesAfter != charges {
		t.Fatalf("stale yearly charged again %d -> %d", charges, chargesAfter)
	}
}

func TestAsyncFollowupFailureRetriesWithoutCharge(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	demo := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": "追问失败前的解读", "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/interpret", map[string]any{"vendor_id": demo["id"], "model": "demo"})
	token, uid := registerUser(t, ts, store, "asyncfail")
	setMember(t, store, uid, "month")
	setQuota(t, store, uid, 12)
	spreadID := ensureTimeFlow(t, store)
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "失败后还能再问吗", "type": "normal"})
	id := asID(reading["id"])
	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", id), map[string]any{"spread_id": spreadID, "draw_mode": "normal"})
	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{
		"spread_id": spreadID,
		"cards": []map[string]any{
			{"position": 1, "position_name": "过去", "name": "愚者", "orientation": "upright"},
			{"position": 2, "position_name": "现在", "name": "魔术师", "orientation": "reversed"},
			{"position": 3, "position_name": "未来", "name": "女祭司", "orientation": "upright"},
		},
	})
	if _, err := store.Exec(t.Context(), `UPDATE readings SET onboard_experience=false WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	timeout := 1
	dead := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": "追问失败", "base_url": "http://127.0.0.1:1", "api_key": "dead", "models": []string{"demo"}, "timeout_sec": timeout, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/tarotist", map[string]any{"vendor_id": dead["id"], "model": "demo"})

	started := time.Now()
	msg, raw := doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{
		"text": "如果失败了呢", "continuation": true,
	})
	if msg != "" {
		t.Fatalf("failure accept: %s %s", msg, raw)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("failed followup blocked for %s", time.Since(started))
	}
	charges := followupCharges(t, store, id)
	balance := quotaOf(t, store, uid)
	deadline := time.Now().Add(8 * time.Second)
	for {
		view := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", id))
		if followupFailed(t, view) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing failure sentence: %#v", view["messages"])
		}
		time.Sleep(30 * time.Millisecond)
	}
	var assistants int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM reading_messages WHERE reading_id=$1 AND role='assistant' AND style IS DISTINCT FROM 'redraw' AND turn_id IS NOT NULL`, id).Scan(&assistants); err != nil {
		t.Fatal(err)
	}
	if assistants != 0 {
		t.Fatalf("failure stored a real bubble: %d", assistants)
	}
	var jobs int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='followup'`, id).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	msg, raw = doCall(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{
		"text": "如果失败了呢", "continuation": true,
	})
	if msg != "" {
		t.Fatalf("retry accept: %s %s", msg, raw)
	}
	var jobs2, charges2 int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE reading_id=$1 AND kind='followup'`, id).Scan(&jobs2); err != nil {
		t.Fatal(err)
	}
	if jobs2 != jobs+1 {
		t.Fatalf("retry jobs %d -> %d", jobs, jobs2)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM quota_charges WHERE reading_id=$1 AND charge_key LIKE 'followup:%'`, id).Scan(&charges2); err != nil {
		t.Fatal(err)
	}
	if charges2 != charges || quotaOf(t, store, uid) != balance {
		t.Fatalf("retry charged again charges %d -> %d quota %d -> %d", charges, charges2, balance, quotaOf(t, store, uid))
	}
}

func waitAIJobs(t *testing.T, store *Store, query string, arg any, want int) int {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var n int
	for {
		if err := store.QueryRow(t.Context(), query, arg).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= want {
			return n
		}
		if time.Now().After(deadline) {
			t.Fatalf("ai_jobs %d, want at least %d", n, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func followupFailed(t *testing.T, body map[string]any) bool {
	t.Helper()
	for _, item := range messageList(t, body) {
		if item["style"] == "error" && item["pending"] == false && strings.Contains(anyString(item["text"]), "生成失败，可重试，未重新扣额度") {
			return true
		}
	}
	return false
}

func followupShows(t *testing.T, body map[string]any, text string, pending bool) bool {
	t.Helper()
	for _, item := range messageList(t, body) {
		if item["style"] != "body" || item["pending"] != pending {
			continue
		}
		if text == "" || strings.Contains(anyString(item["text"]), text) {
			return true
		}
	}
	return false
}
