package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestAppQuotaDailyFreeRemainingScenes(t *testing.T) {
	store, ts := newMergeServer(t)
	resetDailyCounts(t, store)

	token, uid := registerUser(t, ts, store, "daily-left")
	cycle := cycleOf(time.Now())

	// Scene 1: unused → remaining equals configured daily_free_count (seed 1).
	raw := get(t, ts, token, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 1)

	quota := listOne(t, ts, token, "/api/app/v1/quota")
	if quota["is_member"] != false {
		t.Fatalf("want non-member: %#v", quota)
	}
	if _, ok := quota["daily_free_remaining"]; !ok {
		t.Fatalf("missing daily_free_remaining: %#v", quota)
	}
	if int(quota["daily_free_remaining"].(float64)) != 1 {
		t.Fatalf("remaining want 1 got %#v", quota["daily_free_remaining"])
	}
	// Invite / admin grants must stay on their own fields.
	if _, ok := quota["invite_remaining"]; !ok {
		t.Fatalf("missing invite_remaining: %#v", quota)
	}
	if _, ok := quota["admin_grant_free_remaining"]; !ok {
		t.Fatalf("missing admin_grant_free_remaining: %#v", quota)
	}

	// Scene 2: exhaust via deduction record → remaining is explicit 0.
	readingID := mustInsertReading(t, store, uid)
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_use(user_id, cycle, reading_id) VALUES ($1,$2,$3)`, uid, cycle, readingID); err != nil {
		t.Fatal(err)
	}
	raw = get(t, ts, token, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 0)
	quota = listOne(t, ts, token, "/api/app/v1/quota")
	if int(quota["daily_free_remaining"].(float64)) != 0 {
		t.Fatalf("exhausted want 0 got %#v", quota["daily_free_remaining"])
	}

	// Scene 3: prior-cycle use does not reduce today's remaining.
	token2, uid2 := registerUser(t, ts, store, "daily-rollover")
	prev := previousBusinessCycle(cycle)
	readingPrev := mustInsertReading(t, store, uid2)
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_use(user_id, cycle, reading_id) VALUES ($1,$2,$3)`, uid2, prev, readingPrev); err != nil {
		t.Fatal(err)
	}
	raw = get(t, ts, token2, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 1)
	quota = listOne(t, ts, token2, "/api/app/v1/quota")
	if quota["cycle"] != cycle {
		t.Fatalf("cycle want %s got %#v", cycle, quota["cycle"])
	}
	if int(quota["daily_free_remaining"].(float64)) != 1 {
		t.Fatalf("cross-day want 1 got %#v", quota["daily_free_remaining"])
	}
}

func TestAppQuotaDailyFreeRemainingFromMergedBalance(t *testing.T) {
	store, ts := newMergeServer(t)
	resetDailyCounts(t, store)
	token, uid := registerUser(t, ts, store, "daily-merged")
	cycle := cycleOf(time.Now())
	if _, err := store.Exec(t.Context(), `INSERT INTO daily_free_balance(user_id, cycle, used_flags, remaining, daily_slot_used, daily_slot_remaining)
		VALUES ($1,$2,1,0,0,1)`, uid, cycle); err != nil {
		t.Fatal(err)
	}
	raw := get(t, ts, token, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 0)
}

func assertDailyFreeRemainingJSON(t *testing.T, raw []byte, member bool, want int) {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode: %v raw=%s", err, raw)
	}
	if envelope["code"].(float64) != 0 {
		t.Fatalf("code: %s", raw)
	}
	data, _ := envelope["data"].(map[string]any)
	if data == nil {
		t.Fatalf("no data: %s", raw)
	}
	if data["is_member"] != member {
		t.Fatalf("is_member=%v want %v: %s", data["is_member"], member, raw)
	}
	// Ensure the key is present even when value is 0 (no omitempty drop).
	v, ok := data["daily_free_remaining"]
	if !ok {
		t.Fatalf("daily_free_remaining omitted: %s", raw)
	}
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("daily_free_remaining type %#v in %s", v, raw)
	}
	if int(n) != want {
		t.Fatalf("daily_free_remaining=%v want %d: %s", v, want, raw)
	}
}

func mustInsertReading(t *testing.T, store *Store, uid int64) int64 {
	t.Helper()
	var id int64
	q := fmt.Sprintf("free-remaining-%d", time.Now().UnixNano())
	err := store.QueryRow(context.Background(),
		`INSERT INTO readings(user_id, type, question, status) VALUES ($1,'normal',$2,'QUESTION_CREATED') RETURNING id`,
		uid, q).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func previousBusinessCycle(cycle string) string {
	t, err := time.ParseInLocation("2006-01-02", cycle, time.FixedZone("CST", 8*3600))
	if err != nil {
		return cycle
	}
	return t.AddDate(0, 0, -1).Format("2006-01-02")
}