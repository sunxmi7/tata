package tata

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAppQuotaDailyFreeRemainingScenes(t *testing.T) {
	store, ts := newMergeServer(t)
	resetDailyCounts(t, store)

	token, uid := registerUser(t, ts, store, "daily-left")
	if _, err := store.Exec(t.Context(), `UPDATE registration_gifts SET granted_at=NULL, usable_at=NULL, expires_at=NULL, total=0, remaining=0 WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM rewards WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}

	// No usable gift, invite, or redeem count. The retired daily bucket is not added.
	raw := get(t, ts, token, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 0)

	if _, err := store.Exec(t.Context(), `UPDATE registration_gifts
		SET granted_at=now(), usable_at=now(), expires_at=now() + interval '3 days', total=20, remaining=20
		WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO rewards(user_id, granted_at, expires_at, remaining, admin_grant_remaining, invite_remaining)
		VALUES ($1, now(), now() + interval '1 year', 0, 2, 3)
		ON CONFLICT (user_id) DO UPDATE SET admin_grant_remaining=2, invite_remaining=3`, uid); err != nil {
		t.Fatal(err)
	}
	raw = get(t, ts, token, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 25)
	quota := listOne(t, ts, token, "/api/app/v1/quota")
	if int(quota["invite_remaining"].(float64)) != 3 || int(quota["admin_grant_free_remaining"].(float64)) != 2 {
		t.Fatalf("parts: %#v", quota)
	}

	// Expired gift drops out. Invite and redeem counts stay.
	if _, err := store.Exec(t.Context(), `UPDATE registration_gifts SET expires_at=now() - interval '1 minute' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	raw = get(t, ts, token, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 5)
}

func TestAppQuotaDailyFreeRemainingFromMergedBalance(t *testing.T) {
	store, ts := newMergeServer(t)
	resetDailyCounts(t, store)
	token, uid := registerUser(t, ts, store, "daily-merged")
	cycle := cycleOf(time.Now())
	if _, err := store.Exec(t.Context(), `UPDATE registration_gifts
		SET granted_at=now(), usable_at=now(), expires_at=now() + interval '3 days', total=4, remaining=4
		WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO daily_free_balance(user_id, cycle, used_flags, remaining, daily_slot_used, daily_slot_remaining)
		VALUES ($1,$2,1,9,0,1)`, uid, cycle); err != nil {
		t.Fatal(err)
	}
	raw := get(t, ts, token, "/api/app/v1/quota")
	assertDailyFreeRemainingJSON(t, raw, false, 4)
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
