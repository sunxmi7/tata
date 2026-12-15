package tata

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSingleDeckOrderUnlocksOnlyThatDeck(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "singledeck")
	var singleProduct string
	if err := store.QueryRow(t.Context(), `SELECT app_store_product_id FROM iap_skus WHERE code='deck_single_star'`).Scan(&singleProduct); err != nil {
		t.Fatal(err)
	}
	msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/iap/orders", map[string]any{
		"product_id": singleProduct,
	})
	if msg != "请指定牌组" {
		t.Fatalf("shared product without deck: %s", msg)
	}
	star := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{
		"sku_code": "deck_single_star", "deck_code": "star-realm",
	})
	moon := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{
		"sku_code": "deck_single_moon", "deck_code": "moon-journey",
	})
	if star["product_id"] != singleProduct || moon["product_id"] != star["product_id"] {
		t.Fatalf("shared product: %#v %#v", star["product_id"], moon["product_id"])
	}
	if star["deck_code"] != "star-realm" || star["purchase_ready"] != true {
		t.Fatalf("star order: %#v", star)
	}
	txn := fmt.Sprintf("txn-star-%d", time.Now().UnixNano())
	body := iapBody("app_store", singleProduct, txn, txn, "receipt-"+txn, nil)
	body["order_uuid"] = star["order_uuid"]
	body["environment"] = "Sandbox"
	out := create(t, ts, token, "/api/app/v1/iap/verify", body)
	if out["grant_result"] != "granted" || out["deck_code"] != "star-realm" || out["environment"] != "Sandbox" {
		t.Fatalf("verify: %#v", out)
	}
	again := create(t, ts, token, "/api/app/v1/iap/verify", body)
	if again["grant_result"] != "already_processed" || again["idempotent"] != true {
		t.Fatalf("repeat: %#v", again)
	}
	var starN, moonN int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM user_deck_unlocks WHERE user_id=$1 AND deck_code='star-realm'`, uid).Scan(&starN); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM user_deck_unlocks WHERE user_id=$1 AND deck_code='moon-journey'`, uid).Scan(&moonN); err != nil {
		t.Fatal(err)
	}
	if starN != 1 || moonN != 0 {
		t.Fatalf("unlocks star=%d moon=%d", starN, moonN)
	}
}

func TestBundleFreezesDeckListAndOwnedFlag(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "bundle")
	shop := listOne(t, ts, token, "/api/app/v1/deck-shop")
	if shop["bundle_owned"] != false {
		t.Fatalf("bundle before buy: %#v", shop["bundle_owned"])
	}
	order := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{"sku_code": "deck_bundle_4"})
	codes, _ := order["deck_codes"].([]any)
	if len(codes) != 4 {
		t.Fatalf("frozen list: %#v", order["deck_codes"])
	}
	var original string
	if err := store.QueryRow(t.Context(), `SELECT deck_codes FROM iap_skus WHERE code='deck_bundle_4'`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `UPDATE iap_skus SET deck_codes=$1 WHERE code='deck_bundle_4'`, original)
	})
	if _, err := store.Exec(t.Context(), `UPDATE iap_skus SET deck_codes='["star-realm"]' WHERE code='deck_bundle_4'`); err != nil {
		t.Fatal(err)
	}
	txn := fmt.Sprintf("txn-bundle-%d", time.Now().UnixNano())
	product, _ := order["product_id"].(string)
	body := iapBody("app_store", product, txn, txn, "receipt-"+txn, nil)
	body["order_uuid"] = order["order_uuid"]
	out := create(t, ts, token, "/api/app/v1/iap/verify", body)
	if out["grant_result"] != "granted" {
		t.Fatalf("bundle verify: %#v", out)
	}
	var n int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM user_deck_unlocks WHERE user_id=$1 AND source='deck_bundle'`, uid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("granted %d decks from the frozen list", n)
	}
	shop = listOne(t, ts, token, "/api/app/v1/deck-shop")
	if shop["bundle_owned"] != true {
		t.Fatalf("bundle owned: %#v", shop["bundle_owned"])
	}
	pref := listOne(t, ts, token, "/api/app/v1/deck-preference")
	if pref["bundle_owned"] != true {
		t.Fatalf("preference bundle: %#v", pref["bundle_owned"])
	}
	found := false
	for _, raw := range pref["available"].([]any) {
		item := raw.(map[string]any)
		if item["code"] == "moon-journey" {
			found = true
			if item["access"] != "bundle" {
				t.Fatalf("bundle access: %#v", item)
			}
		}
	}
	if !found {
		t.Fatalf("moon missing: %#v", pref["available"])
	}
}

func TestYearUpgradeShowsYearWhenStoreExpiryIsSooner(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "year-sooner")
	original := fmt.Sprintf("orig-sooner-%d", time.Now().UnixNano())
	monthEnd := time.Now().Add(30 * 24 * time.Hour).UTC()
	monthOut := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", "tarot.himoou.member.month", "m-"+original, original, "receipt-m-"+original, &monthEnd))
	if monthOut["grant_result"] != "granted" {
		t.Fatalf("month: %#v", monthOut)
	}
	yearEnd := time.Now().Add(48 * time.Hour).UTC()
	yearOut := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", "tarot.himoou.member.year", "y-"+original, original, "receipt-y-"+original, &yearEnd))
	if yearOut["credit_status"] != "deferred" {
		t.Fatalf("year: %#v", yearOut)
	}
	ent, _ := yearOut["entitlements"].(map[string]any)
	member, _ := ent["membership"].(map[string]any)
	if member["sku_kind"] != "month" || member["pending_sku_kind"] != "year" {
		t.Fatalf("membership: %#v", member)
	}
	gotExp, err := time.Parse(time.RFC3339Nano, fmt.Sprint(member["expires_at"]))
	if err != nil {
		gotExp, err = time.Parse(time.RFC3339, fmt.Sprint(member["expires_at"]))
	}
	if err != nil || gotExp.Sub(monthEnd).Abs() > time.Minute {
		t.Fatalf("expires %v want %s", member["expires_at"], monthEnd)
	}
	gotPending, err := time.Parse(time.RFC3339Nano, fmt.Sprint(member["pending_expires_at"]))
	if err != nil {
		gotPending, err = time.Parse(time.RFC3339, fmt.Sprint(member["pending_expires_at"]))
	}
	want := monthEnd.AddDate(1, 0, 0)
	if yearEnd.After(want) {
		want = yearEnd
	}
	if err != nil || gotPending.Sub(want).Abs() > time.Minute {
		t.Fatalf("pending %v want %s", member["pending_expires_at"], want)
	}
	if quotaOf(t, store, uid) != 100 {
		t.Fatalf("month quota %d", quotaOf(t, store, uid))
	}
}

func TestMembershipPurchasesQueueInOrder(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "queue-line")
	original := fmt.Sprintf("orig-queue-%d", time.Now().UnixNano())
	monthEnd := time.Now().Add(30 * 24 * time.Hour).UTC()
	monthOut := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", "tarot.himoou.member.month", "m1-"+original, original, "receipt-m1-"+original, &monthEnd))
	if monthOut["credit_status"] != "credited" {
		t.Fatalf("month: %#v", monthOut)
	}
	secondEnd := time.Now().Add(40 * 24 * time.Hour).UTC()
	second := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", "tarot.himoou.member.month", "m2-"+original, original, "receipt-m2-"+original, &secondEnd))
	if second["credit_status"] != "deferred" {
		t.Fatalf("second month: %#v", second)
	}
	thirdEnd := time.Now().Add(48 * time.Hour).UTC()
	third := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", "tarot.himoou.member.year", "y-"+original, original, "receipt-y-"+original, &thirdEnd))
	if third["credit_status"] != "deferred" || quotaOf(t, store, uid) != 100 {
		t.Fatalf("year: %#v quota=%d", third, quotaOf(t, store, uid))
	}
	ent, _ := third["entitlements"].(map[string]any)
	member, _ := ent["membership"].(map[string]any)
	if member["sku_kind"] != "month" || member["pending_sku_kind"] != "month" {
		t.Fatalf("membership: %#v", member)
	}
	queue, _ := member["queue"].([]any)
	if len(queue) != 2 {
		t.Fatalf("queue: %#v", member["queue"])
	}
	firstQueued := queue[0].(map[string]any)
	secondQueued := queue[1].(map[string]any)
	if firstQueued["sku_kind"] != "month" || secondQueued["sku_kind"] != "year" {
		t.Fatalf("queue order: %#v", queue)
	}
	var current, monthPending, yearPending time.Time
	if err := store.QueryRow(t.Context(), `SELECT expires_at FROM subscriptions WHERE user_id=$1`, uid).Scan(&current); err != nil {
		t.Fatal(err)
	}
	rows, err := store.Query(t.Context(), `SELECT sku_kind, expires_at FROM subscription_queue WHERE user_id=$1 ORDER BY expires_at, id`, uid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var kinds []string
	var ends []time.Time
	for rows.Next() {
		var kind string
		var end time.Time
		if err = rows.Scan(&kind, &end); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, kind)
		ends = append(ends, end)
	}
	if len(ends) != 2 || kinds[0] != "month" || kinds[1] != "year" {
		t.Fatalf("stored queue %#v %#v", kinds, ends)
	}
	monthPending, yearPending = ends[0], ends[1]
	if current.Sub(monthEnd).Abs() > time.Minute || monthPending.Sub(monthEnd.AddDate(0, 1, 0)).Abs() > time.Minute || yearPending.Sub(monthPending.AddDate(1, 0, 0)).Abs() > time.Minute {
		t.Fatalf("current %s month %s year %s", current, monthPending, yearPending)
	}
}

func TestYearPassFollowsMembership(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearpass")
	original := fmt.Sprintf("orig-year-%d", time.Now().UnixNano())
	monthTxn := "m-" + original
	monthEnd := time.Now().Add(20 * 24 * time.Hour).UTC()
	monthBody := iapBody("app_store", "tarot.himoou.member.month", monthTxn, original, "receipt-"+monthTxn, &monthEnd)
	monthOut := create(t, ts, token, "/api/app/v1/iap/verify", monthBody)
	if monthOut["grant_result"] != "granted" {
		t.Fatalf("month: %#v", monthOut)
	}
	yearTxn := "y-" + original
	yearEnd := time.Now().Add(400 * 24 * time.Hour).UTC()
	yearBody := iapBody("app_store", "tarot.himoou.member.year", yearTxn, original, "receipt-"+yearTxn, &yearEnd)
	yearOut := create(t, ts, token, "/api/app/v1/iap/verify", yearBody)
	if yearOut["grant_result"] != "granted" || yearOut["credit_status"] != "deferred" {
		t.Fatalf("upgrade: %#v", yearOut)
	}
	if quotaOf(t, store, uid) != 100 {
		t.Fatalf("quota before roll %d", quotaOf(t, store, uid))
	}
	ent, _ := yearOut["entitlements"].(map[string]any)
	member, _ := ent["membership"].(map[string]any)
	if member["sku_kind"] != "month" || member["pending_sku_kind"] != "year" {
		t.Fatalf("membership upgrade: %#v", member)
	}
	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now() - interval '1 minute' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := rollDueSubscription(t.Context(), tx, uid); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if quotaOf(t, store, uid) != 1500 {
		t.Fatalf("year quota %d", quotaOf(t, store, uid))
	}
	pref := listOne(t, ts, token, "/api/app/v1/deck-preference")
	pass, _ := pref["year_pass"].(map[string]any)
	if pass["active"] != true || pass["pending"] != false {
		t.Fatalf("year pass: %#v", pass)
	}
	for _, raw := range pref["available"].([]any) {
		item := raw.(map[string]any)
		if item["code"] == "forest-song" && item["access"] != "year_card" {
			t.Fatalf("deck access: %#v", item)
		}
	}
	payload := map[string]any{
		"notificationType": "EXPIRED",
		"notificationUUID": "exp-1",
		"data": map[string]any{
			"environment": "Sandbox",
			"signedTransactionInfo": fakeSignedTxn(t, map[string]any{
				"transactionId": yearTxn, "originalTransactionId": original,
				"productId": "tarot.himoou.member.year", "environment": "Sandbox",
				"expiresDate": time.Now().Add(-time.Hour).UnixMilli(),
			}),
		},
	}
	note := create(t, ts, "", "/api/app/v1/apple/notifications", map[string]any{"signedPayload": fakeSignedTxn(t, payload)})
	if note["action"] != "expired" {
		t.Fatalf("expire: %#v", note)
	}
	pref = listOne(t, ts, token, "/api/app/v1/deck-preference")
	pass, _ = pref["year_pass"].(map[string]any)
	if pass["active"] != false {
		t.Fatalf("year pass after expire: %#v", pass)
	}
	for _, raw := range pref["available"].([]any) {
		item := raw.(map[string]any)
		if item["code"] == "forest-song" && (item["available"] != false || item["access"] != "locked") {
			t.Fatalf("expired year should keep the deck listed but locked: %#v", item)
		}
	}
	var status string
	if err := store.QueryRow(t.Context(), `SELECT status FROM subscriptions WHERE user_id=$1`, uid).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "expired" {
		t.Fatalf("subscription %s", status)
	}
}

func TestAppleMonthRefundLeavesUpgradedYear(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "iosupgrade")
	original := fmt.Sprintf("orig-up-%d", time.Now().UnixNano())
	monthTxn := "m-" + original
	monthEnd := time.Now().Add(20 * 24 * time.Hour).UTC()
	monthOut := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", "tarot.himoou.member.month", monthTxn, original, "receipt-"+monthTxn, &monthEnd))
	if monthOut["grant_result"] != "granted" {
		t.Fatalf("month: %#v", monthOut)
	}
	yearTxn := "y-" + original
	yearEnd := time.Now().Add(400 * 24 * time.Hour).UTC()
	yearOut := create(t, ts, token, "/api/app/v1/iap/verify", iapBody("app_store", "tarot.himoou.member.year", yearTxn, original, "receipt-"+yearTxn, &yearEnd))
	if yearOut["credit_status"] != "deferred" {
		t.Fatalf("year: %#v", yearOut)
	}

	refund := func(txn, uuid string) map[string]any {
		payload := map[string]any{
			"notificationType": "REFUND",
			"notificationUUID": uuid,
			"data": map[string]any{
				"environment": "Sandbox",
				"signedTransactionInfo": fakeSignedTxn(t, map[string]any{
					"transactionId": txn, "originalTransactionId": original,
					"productId": "tarot.himoou.member.year", "environment": "Sandbox",
				}),
			},
		}
		return create(t, ts, "", "/api/app/v1/apple/notifications", map[string]any{"signedPayload": fakeSignedTxn(t, payload)})
	}
	if note := refund(monthTxn, "refund-month"); note["action"] != "refunded" {
		t.Fatalf("month refund: %#v", note)
	}
	var status, kind, pendingKind string
	if err := store.QueryRow(t.Context(), `SELECT status, sku_kind, pending_sku_kind FROM subscriptions WHERE user_id=$1`, uid).Scan(&status, &kind, &pendingKind); err != nil {
		t.Fatal(err)
	}
	if status != "active" || kind != "month" || pendingKind != "year" {
		t.Fatalf("after month refund status=%s kind=%s pending=%s", status, kind, pendingKind)
	}
	if quotaOf(t, store, uid) != 100 {
		t.Fatalf("quota after month refund %d", quotaOf(t, store, uid))
	}
	if note := refund(yearTxn, "refund-year"); note["action"] != "refunded" {
		t.Fatalf("year refund: %#v", note)
	}
	if err := store.QueryRow(t.Context(), `SELECT status FROM subscriptions WHERE user_id=$1`, uid).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "revoked" {
		t.Fatalf("year refund status %s", status)
	}
}

func TestYearlyReportYearIsFrozenAtCreate(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "reportyear")
	order := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{
		"sku_code": "unlock_yearly", "report_year": 2025,
	})
	product, _ := order["product_id"].(string)
	if order["report_year"].(float64) != 2025 || product == "" {
		t.Fatalf("order: %#v", order)
	}
	txn := fmt.Sprintf("txn-year-%d", time.Now().UnixNano())
	body := iapBody("app_store", product, txn, txn, "receipt-"+txn, nil)
	body["order_uuid"] = order["order_uuid"]
	out := create(t, ts, token, "/api/app/v1/iap/verify", body)
	if out["grant_result"] != "granted" || out["report_year"].(float64) != 2025 {
		t.Fatalf("verify: %#v", out)
	}
	var unlocked bool
	if err := store.QueryRow(t.Context(), `SELECT unlocked FROM yearly_reports WHERE user_id=$1 AND year=2025`, uid).Scan(&unlocked); err != nil || !unlocked {
		t.Fatalf("2025 unlocked=%v err=%v", unlocked, err)
	}
	var current int
	_ = store.QueryRow(t.Context(), `SELECT count(*) FROM yearly_reports WHERE user_id=$1 AND year=$2`, uid, beijingNow().Year()).Scan(&current)
	if beijingNow().Year() != 2025 && current != 0 {
		t.Fatalf("credit used the delivery year")
	}
	plain := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{"sku_code": "unlock_yearly"})
	if plain["report_year"].(float64) != float64(beijingNow().Year()) {
		t.Fatalf("default year: %#v", plain["report_year"])
	}
}

func TestLateCreditUsesCreateOrderDeckAndYear(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "latecredit")
	order := create(t, ts, token, "/api/app/v1/iap/orders", map[string]any{
		"sku_code": "unlock_yearly", "report_year": 2024,
	})
	uuid, _ := order["order_uuid"].(string)
	product, _ := order["product_id"].(string)
	txn := fmt.Sprintf("txn-late-%d", time.Now().UnixNano())
	payload := map[string]any{
		"notificationType": "SUBSCRIBED",
		"notificationUUID": "late-1",
		"data": map[string]any{
			"environment": "Sandbox",
			"signedTransactionInfo": fakeSignedTxn(t, map[string]any{
				"transactionId": txn, "originalTransactionId": txn,
				"productId": product, "environment": "Sandbox",
				"appAccountToken": uuid,
			}),
		},
	}
	note := create(t, ts, "", "/api/app/v1/apple/notifications", map[string]any{"signedPayload": fakeSignedTxn(t, payload)})
	if note["action"] != "fulfilled" {
		t.Fatalf("late credit: %#v", note)
	}
	var unlocked bool
	if err := store.QueryRow(t.Context(), `SELECT unlocked FROM yearly_reports WHERE user_id=$1 AND year=2024`, uid).Scan(&unlocked); err != nil || !unlocked {
		t.Fatalf("late year err=%v unlocked=%v", err, unlocked)
	}
	again := create(t, ts, "", "/api/app/v1/apple/notifications", map[string]any{"signedPayload": fakeSignedTxn(t, payload)})
	snap, _ := again["order"].(map[string]any)
	if snap["grant_result"] != "already_processed" {
		t.Fatalf("repeat notify: %#v", again)
	}
}

func TestPurchaseReadyBlocksAppleAndRestoreOutcomes(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "ready")
	skus := list(t, ts, token, "/api/app/v1/iap/skus")
	var month map[string]any
	for _, row := range skus {
		if row["code"] == "sub_month" {
			month = row
		}
	}
	if month["purchase_ready"] != true || month["app_store_product_id"] != "tarot.himoou.member.month" {
		t.Fatalf("month ready: %#v", month)
	}
	bare := fmt.Sprintf("bare-%d", time.Now().UnixNano())
	if _, err := store.Exec(t.Context(), `INSERT INTO iap_skus(code, kind, display_name, price_amount_minor, price_currency, quota_grant, period_unit, period_count)
		VALUES ($1,'month_subscription','未配置商品',1990,'CNY',100,'month',1)`, bare); err != nil {
		t.Fatal(err)
	}
	msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/iap/orders", map[string]any{"sku_code": bare})
	if msg != "商品未配置 App Store 商品号" {
		t.Fatalf("missing product: %s", msg)
	}

	app := testApp(store)
	app.AppleStore = &mockAppleStore{real: true, err: biz("苹果交易不存在")}
	realTS := httptest.NewServer(app.Handler())
	t.Cleanup(realTS.Close)
	token2 := register(t, realTS, fmt.Sprintf("restore-%d@tata.local", time.Now().UnixNano()))
	restored := create(t, realTS, token2, "/api/app/v1/iap/restore", map[string]any{
		"platform": "app_store",
		"purchases": []map[string]any{{
			"product_id": "tarot.himoou.member.month", "transaction_id": "missing-txn",
			"receipt": "r", "environment": "Sandbox",
		}},
	})
	results := restored["results"].([]any)
	row := results[0].(map[string]any)
	if row["restore_outcome"] != "no_record" || row["grant_result"] != "pending_confirm" {
		t.Fatalf("no record: %#v", row)
	}
	app.AppleStore = &mockAppleStore{real: true, err: fmt.Errorf("apple store api 503: down")}
	retry := create(t, realTS, token2, "/api/app/v1/iap/restore", map[string]any{
		"platform": "app_store",
		"purchases": []map[string]any{{
			"product_id": "tarot.himoou.member.month", "transaction_id": "retry-txn",
			"receipt": "r", "environment": "Sandbox",
		}},
	})
	retryRow := retry["results"].([]any)[0].(map[string]any)
	if retryRow["restore_outcome"] != "retryable" {
		t.Fatalf("retryable: %#v", retryRow)
	}

	ownerTok, ownerID := registerUser(t, ts, store, "owner")
	otherTok, _ := registerUser(t, ts, store, "other")
	product := fmt.Sprintf("cross-%d", time.Now().UnixNano())
	insertPricedIAPSKU(t, store, "quota_pack", product, 2000, 50)
	setMember(t, store, ownerID, "month")
	txn := fmt.Sprintf("txn-cross-%d", time.Now().UnixNano())
	_ = create(t, ts, ownerTok, "/api/app/v1/iap/verify", iapBody("app_store", product, txn, txn, "receipt-"+txn, nil))
	cross := create(t, ts, otherTok, "/api/app/v1/iap/restore", map[string]any{
		"platform": "app_store",
		"purchases": []map[string]any{{
			"product_id": product, "transaction_id": txn, "receipt": "receipt-" + txn,
		}},
	})
	crossRow := cross["results"].([]any)[0].(map[string]any)
	if crossRow["restore_outcome"] != "cross_account" {
		t.Fatalf("cross account: %#v", crossRow)
	}
}

func TestYearMembershipUnlocksPaidDecksWithoutUnlockRow(t *testing.T) {
	store, ts := newMergeServer(t)
	code := fmt.Sprintf("year-deck-%d", time.Now().UnixNano())
	if _, err := store.Exec(t.Context(), `INSERT INTO decks(code, name, enabled, unlock_required) VALUES ($1,'年卡测试牌',true,true)`, code); err != nil {
		t.Fatal(err)
	}

	token, uid := registerUser(t, ts, store, "yearnode")
	setMember(t, store, uid, "year")
	var rows int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM user_deck_unlocks WHERE user_id=$1`, uid).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("year member setup wrote unlock rows: %d", rows)
	}
	assertPaidDeckAccess(t, ts, token, code, true, "year_card")
	if !shopDeckUnlocked(t, ts, token, code) {
		t.Fatal("year member shop still asks to buy")
	}
	must(t, ts, token, http.MethodPut, "/api/app/v1/deck-preference", map[string]any{"code": code})

	monthToken, monthUID := registerUser(t, ts, store, "monthnode")
	setMember(t, store, monthUID, "month")
	assertPaidDeckAccess(t, ts, monthToken, code, false, "locked")
	if shopDeckUnlocked(t, ts, monthToken, code) {
		t.Fatal("month member should still buy the deck")
	}

	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now() - interval '1 minute' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	assertPaidDeckAccess(t, ts, token, code, false, "locked")

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	_, grantedUID := registerUser(t, ts, store, "grantedyear")
	create(t, ts, admin.access, "/api/admin/v1/memberships", map[string]any{
		"user_id": grantedUID, "sku_kind": "year", "note": "开通年卡应带上牌组",
	})
	var star int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM user_deck_unlocks WHERE user_id=$1 AND deck_code='*' AND source='year_subscription'`, grantedUID).Scan(&star); err != nil || star != 1 {
		t.Fatalf("admin year pass rows=%d err=%v", star, err)
	}

	redeemTok, redeemUID := registerUser(t, ts, store, "redeemyear")
	redeemed := create(t, ts, admin.access, "/api/admin/v1/redeem-codes", map[string]any{
		"sku_code": "sub_year", "max_redemptions": 1,
	})
	redeemCode := redeemed["items"].([]any)[0].(map[string]any)["code"].(string)
	create(t, ts, redeemTok, "/api/app/v1/redeem", map[string]any{"code": redeemCode})
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM user_deck_unlocks WHERE user_id=$1 AND deck_code='*' AND source='year_subscription'`, redeemUID).Scan(&star); err != nil || star != 1 {
		t.Fatalf("redeem year pass rows=%d err=%v", star, err)
	}
	assertPaidDeckAccess(t, ts, redeemTok, code, true, "year_card")
}

func assertPaidDeckAccess(t *testing.T, ts *httptest.Server, token, code string, available bool, access string) {
	t.Helper()
	pref := listOne(t, ts, token, "/api/app/v1/deck-preference")
	for _, raw := range pref["available"].([]any) {
		item := raw.(map[string]any)
		if item["code"] != code {
			continue
		}
		if item["available"] != available || item["access"] != access {
			t.Fatalf("deck access available=%v access=%s: %#v", available, access, item)
		}
		pass, _ := pref["year_pass"].(map[string]any)
		if available && pass["active"] != true {
			t.Fatalf("year pass: %#v", pass)
		}
		return
	}
	t.Fatalf("deck %s missing from %#v", code, pref["available"])
}

func shopDeckUnlocked(t *testing.T, ts *httptest.Server, token, code string) bool {
	t.Helper()
	shop := listOne(t, ts, token, "/api/app/v1/deck-shop")
	for _, raw := range shop["decks"].([]any) {
		item := raw.(map[string]any)
		if item["code"] == code {
			unlocked, _ := item["unlocked"].(bool)
			return unlocked
		}
	}
	t.Fatalf("shop missing %s: %#v", code, shop["decks"])
	return false
}
