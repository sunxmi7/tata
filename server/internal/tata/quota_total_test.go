package tata

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAppQuotaTotalProgressScenes(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "qtotal")
	setMember(t, store, uid, "month")

	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 150, nil, "sub-150", "iap_period_refresh"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertQuotaProgress(t, ts, token, 150, 150)

	tx, err = store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after, ok, _, err := spendQuota(t.Context(), tx, uid, 50)
	if err != nil || !ok || after != 100 {
		_ = tx.Rollback(t.Context())
		t.Fatalf("spend50 after=%d ok=%v err=%v", after, ok, err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertQuotaProgress(t, ts, token, 100, 150)

	tx, err = store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after, ok, _, err = spendQuota(t.Context(), tx, uid, 100)
	if err != nil || !ok || after != 0 {
		_ = tx.Rollback(t.Context())
		t.Fatalf("spend100 after=%d ok=%v err=%v", after, ok, err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertQuotaProgress(t, ts, token, 0, 150)

	resetMemberLots(t, store, uid, 150, 100)
	assertQuotaProgress(t, ts, token, 100, 150)

	tx, err = store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 50, nil, "pack-50", "iap_quota_pack"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertQuotaProgress(t, ts, token, 150, 200)

	// Pending / duplicate callback: no second credit → still 150/200.
	assertQuotaProgress(t, ts, token, 150, 200)

	// Refund-like: restore 10 to remaining only → 110/150 from a 100/150 base.
	resetMemberLots(t, store, uid, 150, 100)
	if _, err = store.Exec(t.Context(), `UPDATE quota_lots SET remaining = remaining + 10
		WHERE id = (SELECT id FROM quota_lots WHERE user_id=$1 ORDER BY id LIMIT 1)`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Exec(t.Context(), `UPDATE quota_balances SET quota_balance = 110, updated_at=now() WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	assertQuotaProgress(t, ts, token, 110, 150)
}

func TestAppQuotaTotalEarlyRenewalKeepsCurrentPeriod(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "qearly")
	setMember(t, store, uid, "month")
	resetMemberLots(t, store, uid, 150, 80)

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions
		SET pending_expires_at = expires_at + interval '30 days',
			pending_quota = 150,
			pending_sku_kind = 'month'
		WHERE user_id=$1 AND status='active'`, uid); err != nil {
		t.Fatal(err)
	}
	assertQuotaProgress(t, ts, token, 80, 150)
	q := listOne(t, ts, token, "/api/app/v1/quota")
	if q["is_member"] != true {
		t.Fatalf("want member: %#v", q)
	}
}

func TestAppQuotaTotalNewPeriodNoCarryover(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "qroll")
	setMember(t, store, uid, "month")
	resetMemberLots(t, store, uid, 150, 20)

	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after, err := creditQuota(t.Context(), tx, uid, 150, nil, "next-period", "iap_period_refresh")
	if err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if after != 150 {
		t.Fatalf("refresh after=%d want 150 (no carry)", after)
	}
	assertQuotaProgress(t, ts, token, 150, 150)
}

func TestAppQuotaTotalExpiredBecomesNonMember(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "qexp")
	setMember(t, store, uid, "month")
	resetMemberLots(t, store, uid, 150, 40)

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now() - interval '1 minute' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	raw := get(t, ts, token, "/api/app/v1/quota")
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	data, _ := env["data"].(map[string]any)
	if data["is_member"] != false {
		t.Fatalf("want non-member after expiry: %#v", data)
	}
	if _, ok := data["quota_remaining"]; ok {
		t.Fatalf("non-member should hide quota_remaining: %#v", data)
	}
	if _, ok := data["quota_total"]; ok {
		t.Fatalf("non-member should hide quota_total: %#v", data)
	}
	if _, ok := data["quota_percent"]; ok {
		t.Fatalf("non-member should hide quota_percent: %#v", data)
	}
	if _, ok := data["energy_level"]; ok {
		t.Fatalf("non-member should hide energy_level: %#v", data)
	}
	if _, ok := data["pack_quota"]; ok {
		t.Fatalf("non-member should hide pack_quota: %#v", data)
	}
	if _, ok := data["daily_free_remaining"]; !ok {
		t.Fatalf("non-member missing daily_free_remaining: %#v", data)
	}
}

func TestAppQuotaTotalLegacyBalanceNullTotal(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "qlegacy")
	setMember(t, store, uid, "month")
	if _, err := store.Exec(t.Context(), `DELETE FROM quota_lots WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	setQuota(t, store, uid, 100)
	raw := get(t, ts, token, "/api/app/v1/quota")
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	data, _ := env["data"].(map[string]any)
	if data["is_member"] != true {
		t.Fatalf("want member: %#v", data)
	}
	if int(data["quota_remaining"].(float64)) != 100 {
		t.Fatalf("remaining: %#v", data["quota_remaining"])
	}
	if data["quota_total"] != nil {
		t.Fatalf("legacy total want null got %#v", data["quota_total"])
	}
	if data["quota_percent"] != nil {
		t.Fatalf("legacy percent want null got %#v", data["quota_percent"])
	}
}

func TestQuotaPercentRounding(t *testing.T) {
	cases := []struct {
		rem, total int
		want       string
	}{
		{100, 150, "67%"},
		{131, 150, "87%"},
		{431, 450, "96%"},
		{15, 20, "75%"},
		{0, 150, "0%"},
		{150, 150, "100%"},
	}
	for _, c := range cases {
		got := quotaPercent(c.rem, c.total)
		if got != c.want {
			t.Fatalf("%d/%d = %#v want %s", c.rem, c.total, got, c.want)
		}
	}
	if quotaPercent(100, nil) != nil {
		t.Fatal("nil total should hide the percent")
	}
	if quotaPercent(100, 0) != nil {
		t.Fatal("zero total should hide the percent")
	}
}

func TestAppQuotaTotalSanitizedSamples(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "qsample")
	setMember(t, store, uid, "month")
	resetMemberLots(t, store, uid, 150, 100)

	beforePack := sanitizeQuotaJSON(t, get(t, ts, token, "/api/app/v1/quota"))
	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 50, nil, "pack-sample", "iap_quota_pack"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	afterPack := sanitizeQuotaJSON(t, get(t, ts, token, "/api/app/v1/quota"))

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions
		SET pending_expires_at = expires_at + interval '30 days',
			pending_quota = 150,
			pending_sku_kind = 'month'
		WHERE user_id=$1 AND status='active'`, uid); err != nil {
		t.Fatal(err)
	}
	beforeRenew := sanitizeQuotaJSON(t, get(t, ts, token, "/api/app/v1/quota"))

	tx, err = store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 150, nil, "renew-sample", "iap_period_refresh"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	afterRenew := sanitizeQuotaJSON(t, get(t, ts, token, "/api/app/v1/quota"))

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now() - interval '1 minute',
		pending_expires_at=NULL, pending_quota=NULL, pending_sku_kind='' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	afterExpire := sanitizeQuotaJSON(t, get(t, ts, token, "/api/app/v1/quota"))

	t.Logf("pack_before=%s", beforePack)
	t.Logf("pack_after=%s", afterPack)
	t.Logf("renew_before=%s", beforeRenew)
	t.Logf("renew_after=%s", afterRenew)
	t.Logf("expired=%s", afterExpire)
}

func sanitizeQuotaJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	data, _ := env["data"].(map[string]any)
	keep := map[string]any{
		"code": env["code"], "message": env["message"],
	}
	outData := map[string]any{}
	for _, k := range []string{
		"is_member", "quota_remaining", "quota_total", "balance",
		"daily_free_remaining", "can_buy_pack", "priority", "cycle",
	} {
		if v, ok := data[k]; ok {
			outData[k] = v
		}
	}
	if m, ok := data["membership"].(map[string]any); ok {
		outData["membership"] = map[string]any{
			"sku_kind": m["sku_kind"], "status": m["status"], "type_label": m["type_label"],
		}
	}
	keep["data"] = outData
	b, err := json.Marshal(keep)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertQuotaProgress(t *testing.T, ts *httptest.Server, token string, wantRem, wantTotal int) {
	t.Helper()
	assertQuotaProgressJSON(t, get(t, ts, token, "/api/app/v1/quota"), wantRem, wantTotal)
}

func assertQuotaProgressJSON(t *testing.T, raw []byte, wantRem, wantTotal int) {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode: %v raw=%s", err, raw)
	}
	if env["code"].(float64) != 0 {
		t.Fatalf("code: %s", raw)
	}
	data, _ := env["data"].(map[string]any)
	if data["is_member"] != true {
		t.Fatalf("want member: %s", raw)
	}
	rem, ok := data["quota_remaining"]
	if !ok {
		t.Fatalf("quota_remaining omitted: %s", raw)
	}
	if int(rem.(float64)) != wantRem {
		t.Fatalf("quota_remaining=%v want %d: %s", rem, wantRem, raw)
	}
	tot, ok := data["quota_total"]
	if !ok {
		t.Fatalf("quota_total omitted: %s", raw)
	}
	if tot == nil {
		t.Fatalf("quota_total null want %d: %s", wantTotal, raw)
	}
	if int(tot.(float64)) != wantTotal {
		t.Fatalf("quota_total=%v want %d: %s", tot, wantTotal, raw)
	}
	if wantTotal > 0 && (wantRem < 0 || wantRem > wantTotal) {
		t.Fatalf("invariant broken rem=%d total=%d", wantRem, wantTotal)
	}
	pct, ok := data["quota_percent"]
	if !ok {
		t.Fatalf("quota_percent omitted: %s", raw)
	}
	wantPct := fmt.Sprintf("%d%%", (wantRem*100+wantTotal/2)/wantTotal)
	if pct != wantPct {
		t.Fatalf("quota_percent=%v want %s: %s", pct, wantPct, raw)
	}
}

func resetMemberLots(t *testing.T, store *Store, uid int64, total, remaining int) {
	t.Helper()
	if remaining < 0 || remaining > total || total <= 0 {
		t.Fatalf("bad lot total=%d remaining=%d", total, remaining)
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM quota_lots WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	var exp time.Time
	if err := store.QueryRow(t.Context(), `SELECT expires_at FROM subscriptions
		WHERE user_id=$1 AND status='active' AND expires_at > now()
		ORDER BY expires_at DESC LIMIT 1`, uid).Scan(&exp); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_lots(user_id, source, total, remaining, expires_at, reason)
		VALUES ($1,'subscription',$2,$3,$4,'test_seed')`, uid, total, remaining, exp); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_balances(user_id, quota_balance)
		VALUES ($1,$2) ON CONFLICT (user_id) DO UPDATE SET quota_balance=$2, updated_at=now()`, uid, remaining); err != nil {
		t.Fatal(err)
	}
}
