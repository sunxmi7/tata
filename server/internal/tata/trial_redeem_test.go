package tata

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTrialRedeemCode(t *testing.T) {
	store, ts := newMergeServer(t)
	restoreMonth := func() {
		_, _ = store.Exec(context.Background(), `UPDATE iap_skus SET quota_grant=100, actual_quota=NULL, enabled=TRUE WHERE code='sub_month'`)
	}
	restoreMonth()
	t.Cleanup(restoreMonth)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})

	if _, err := store.Exec(t.Context(), `UPDATE iap_skus SET enabled=FALSE WHERE code='sub_month'`); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPost, "/api/admin/v1/redeem-codes", map[string]any{
		"kind": "trial_3d", "count": 1,
	}); !strings.Contains(msg, "月卡额度不足") {
		t.Fatalf("disabled month: %s", msg)
	}
	if _, err := store.Exec(t.Context(), `UPDATE iap_skus SET enabled=TRUE, quota_grant=9, actual_quota=NULL WHERE code='sub_month'`); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPost, "/api/admin/v1/redeem-codes", map[string]any{
		"kind": "trial_3d",
	}); !strings.Contains(msg, "月卡额度不足") {
		t.Fatalf("small grant: %s", msg)
	}
	if _, err := store.Exec(t.Context(), `UPDATE iap_skus SET quota_grant=100, actual_quota=NULL WHERE code='sub_month'`); err != nil {
		t.Fatal(err)
	}

	created := create(t, ts, admin.access, "/api/admin/v1/redeem-codes", map[string]any{
		"kind": "trial_3d", "count": 1, "max_redemptions": 1,
	})
	item := created["items"].([]any)[0].(map[string]any)
	code := item["code"].(string)
	if item["kind"] != "trial_3d" || item["amount"].(float64) != 10 {
		t.Fatalf("created: %#v", item)
	}
	if _, err := store.Exec(t.Context(), `UPDATE iap_skus SET quota_grant=50, actual_quota=NULL WHERE code='sub_month'`); err != nil {
		t.Fatal(err)
	}

	memberToken := register(t, ts, "trial-member-"+code+"@test.local")
	memberID := userIDByEmail(t, store, "trial-member-"+code+"@test.local")
	month := create(t, ts, admin.access, "/api/admin/v1/redeem-codes", map[string]any{
		"sku_code": "sub_month", "count": 1, "max_redemptions": 1,
	})
	monthCode := month["items"].([]any)[0].(map[string]any)["code"].(string)
	create(t, ts, memberToken, "/api/app/v1/redeem", map[string]any{"code": monthCode})
	var expBefore time.Time
	if err := store.QueryRow(t.Context(), `SELECT expires_at FROM subscriptions WHERE user_id=$1 AND status='active' ORDER BY expires_at DESC LIMIT 1`, memberID).Scan(&expBefore); err != nil {
		t.Fatal(err)
	}
	var ordersBefore int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM iap_orders WHERE user_id=$1`, memberID).Scan(&ordersBefore); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, memberToken, http.MethodPost, "/api/app/v1/redeem", map[string]any{"code": code}); msg != "会员结束后可使用兑换码" {
		t.Fatalf("existing member: %s", msg)
	}
	var expAfter time.Time
	var ordersAfter, used int
	if err := store.QueryRow(t.Context(), `SELECT expires_at FROM subscriptions WHERE user_id=$1 AND status='active' ORDER BY expires_at DESC LIMIT 1`, memberID).Scan(&expAfter); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM iap_orders WHERE user_id=$1`, memberID).Scan(&ordersAfter); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM redeem_redemptions r JOIN redeem_codes c ON c.id=r.code_id WHERE c.code=$1`, code).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if !expAfter.Equal(expBefore) || ordersAfter != ordersBefore || used != 0 {
		t.Fatalf("member mutated exp %s->%s orders %d->%d used %d", expBefore, expAfter, ordersBefore, ordersAfter, used)
	}

	token := register(t, ts, "trial-new-"+code+"@test.local")
	uid := userIDByEmail(t, store, "trial-new-"+code+"@test.local")
	redeemed := create(t, ts, token, "/api/app/v1/redeem", map[string]any{"code": code})
	if redeemed["kind"] != "trial_3d" || redeemed["amount"].(float64) != 10 {
		t.Fatalf("redeem: %#v", redeemed)
	}
	end, err := time.Parse(time.RFC3339Nano, redeemed["expires_at"].(string))
	if err != nil {
		end, err = time.Parse(time.RFC3339, redeemed["expires_at"].(string))
	}
	if err != nil {
		t.Fatal(err)
	}
	left := time.Until(end)
	if left < 71*time.Hour || left > 73*time.Hour {
		t.Fatalf("duration %s", left)
	}
	var orders, yearly int
	var kind string
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM iap_orders WHERE user_id=$1`, uid).Scan(&orders); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM yearly_reports WHERE user_id=$1`, uid).Scan(&yearly); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT sku_kind FROM subscriptions WHERE user_id=$1 AND status='active' AND expires_at>now()`, uid).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if orders != 0 || yearly != 0 || kind != "trial" {
		t.Fatalf("orders %d yearly %d kind %s", orders, yearly, kind)
	}
	ent := jsonData(t, get(t, ts, token, "/api/app/v1/iap/entitlements"))
	membership := ent["membership"].(map[string]any)
	if ent["is_member"] != true || membership["sku_kind"] != "trial" || membership["type_label"] != "三天体验" || ent["can_buy_pack"] != true {
		t.Fatalf("entitlements: %#v", ent)
	}
	quota := jsonData(t, get(t, ts, token, "/api/app/v1/quota"))
	qMember := quota["membership"].(map[string]any)
	if quota["is_member"] != true || qMember["sku_kind"] != "trial" || qMember["type_label"] != "三天体验" || quota["quota_remaining"].(float64) != 10 {
		t.Fatalf("quota: %#v", quota)
	}

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now()-interval '1 minute' WHERE user_id=$1 AND sku_kind='trial'`, uid); err != nil {
		t.Fatal(err)
	}
	after := jsonData(t, get(t, ts, token, "/api/app/v1/quota"))
	if after["is_member"] != false {
		t.Fatalf("still member: %#v", after)
	}
	var balance int
	if err := store.QueryRow(t.Context(), `SELECT quota_balance FROM quota_balances WHERE user_id=$1`, uid).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if balance != 0 {
		t.Fatalf("quota left %d", balance)
	}

	if _, err := store.Exec(t.Context(), `UPDATE iap_skus SET quota_grant=100, actual_quota=NULL WHERE code='sub_month'`); err != nil {
		t.Fatal(err)
	}
	again := create(t, ts, admin.access, "/api/admin/v1/redeem-codes", map[string]any{"kind": "trial_3d"})
	againCode := again["items"].([]any)[0].(map[string]any)["code"].(string)
	second := create(t, ts, token, "/api/app/v1/redeem", map[string]any{"code": againCode})
	if second["amount"].(float64) != 10 || second["kind"] != "trial_3d" {
		t.Fatalf("second trial: %#v", second)
	}

	bare := create(t, ts, admin.access, "/api/admin/v1/redeem-codes", map[string]any{
		"kind": "quota", "amount": 3, "benefit_name": "裸额度仍可用",
	})
	if bare["items"].([]any)[0].(map[string]any)["kind"] != "quota" {
		t.Fatalf("bare: %#v", bare)
	}
}

func jsonData(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}
