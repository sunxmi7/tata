package tata

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func enableReviewAccount(t *testing.T, email string) {
	t.Helper()
	SetReviewAccount(ReviewAccount{Enabled: true, Email: email, Code: "123456"})
	t.Cleanup(func() { SetReviewAccount(ReviewAccount{}) })
}

func TestReviewAccountUnrestrictedFlow(t *testing.T) {
	store, app, ts := newMergeApp(t)
	email := fmt.Sprintf("review-%d@tata.local", time.Now().UnixNano())
	enableReviewAccount(t, email)
	if err := store.EnsureReviewUser(t.Context()); err != nil {
		t.Fatal(err)
	}
	app.Mail = nil

	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/auth/email/code", map[string]string{
		"email": email, "scene": "login",
	}); msg != "" {
		t.Fatalf("review send code: %s", msg)
	}
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/auth/email/code", map[string]string{
		"email": "other-review@tata.local", "scene": "login",
	}); msg != "邮件服务未配置" {
		t.Fatalf("other send code: %q", msg)
	}
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/auth/login", map[string]string{
		"email": email, "code": "000000",
	}); msg != "验证码不正确或已过期" {
		t.Fatalf("wrong review code: %q", msg)
	}

	token := create(t, ts, "", "/api/app/v1/auth/login", map[string]string{
		"email": email, "code": "123456",
	})["accessToken"].(string)
	uid := userIDByEmail(t, store, email)

	quota := listOne(t, ts, token, "/api/app/v1/quota")
	if quota["is_member"] != true {
		t.Fatalf("review quota member: %#v", quota)
	}
	if quota["quota_remaining"] != float64(reviewQuotaDisplay) {
		t.Fatalf("review quota remaining: %#v", quota["quota_remaining"])
	}
	if quota["followup_limit"] != nil {
		t.Fatalf("review followup limit: %#v", quota["followup_limit"])
	}

	resetDiamondCost(t, store)
	var readingID int64
	if err := store.QueryRow(t.Context(), `INSERT INTO readings(user_id, type, question, status, skip_detect)
		VALUES ($1,'normal','审核账号解读','CARDS_FIXED',true) RETURNING id`, uid).Scan(&readingID); err != nil {
		t.Fatal(err)
	}
	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cover, err := playCover(t.Context(), tx, chargeOpts{UserID: uid, ReadingID: readingID, ChargeKey: chargeKeyPlay})
	if err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if cover != "now" {
		_ = tx.Rollback(t.Context())
		t.Fatalf("review play cover: %s", cover)
	}
	decision, err := settleSharedQuota(t.Context(), tx, chargeOpts{
		UserID: uid, ReadingID: readingID, ChargeKey: chargeKeyPlay, Cycle: cycleOf(time.Now()),
	})
	if err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if !decision.Continue {
		_ = tx.Rollback(t.Context())
		t.Fatalf("review settle: %#v", decision)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Exec(t.Context(), `UPDATE quota_settings SET followup_limit=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `UPDATE quota_settings SET followup_limit=5 WHERE id=1`)
	})
	app.Mail = testMail
	if _, err := store.Exec(t.Context(), `INSERT INTO reading_messages(reading_id, turn_id, seq, role, content)
		VALUES ($1,1,1,'user','第一问')`, readingID); err != nil {
		t.Fatal(err)
	}
	if err := enforceFollowupLimit(t.Context(), store, readingID, 2); err != nil {
		t.Fatalf("review followup: %v", err)
	}

	yearly := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if yearly["unlocked"] != true {
		t.Fatalf("review yearly: %#v", yearly)
	}

	code := fmt.Sprintf("review-deck-%d", time.Now().UnixNano())
	if _, err := store.Exec(t.Context(), `INSERT INTO decks(code, name, enabled, unlock_required) VALUES ($1,'审核测试牌',true,true)`, code); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM decks WHERE code=$1`, code)
	})
	must(t, ts, token, http.MethodPut, "/api/app/v1/deck-preference", map[string]any{"code": code})

	skus := list(t, ts, token, "/api/app/v1/iap/skus")
	seenPack, seenYearly := false, false
	for _, item := range skus {
		switch item["kind"] {
		case iapKindQuotaPack:
			seenPack = true
		case iapKindYearlyUnlock:
			seenYearly = true
		}
	}
	if !seenPack || !seenYearly {
		t.Fatalf("review sku catalog pack=%v yearly=%v", seenPack, seenYearly)
	}

	otherToken, otherUID := registerUser(t, ts, store, "reviewother")
	otherQuota := listOne(t, ts, otherToken, "/api/app/v1/quota")
	if otherQuota["is_member"] == true {
		t.Fatalf("other user became member: %#v", otherQuota)
	}
	otherYearly := listOne(t, ts, otherToken, "/api/app/v1/yearly-reports/2026")
	if otherYearly["unlocked"] == true {
		t.Fatalf("other yearly unlocked: %#v", otherYearly)
	}
	var otherReading int64
	if err := store.QueryRow(t.Context(), `INSERT INTO readings(user_id, type, question, status, skip_detect)
		VALUES ($1,'normal','普通账号解读','CARDS_FIXED',true) RETURNING id`, otherUID).Scan(&otherReading); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO reading_messages(reading_id, turn_id, seq, role, content)
		VALUES ($1,1,1,'user','第一问')`, otherReading); err != nil {
		t.Fatal(err)
	}
	if err := enforceFollowupLimit(t.Context(), store, otherReading, 2); err == nil {
		t.Fatal("other user followup should stop")
	}

	must(t, ts, token, http.MethodPost, "/api/app/v1/auth/cancel", map[string]any{})
	again := create(t, ts, "", "/api/app/v1/auth/login", map[string]string{
		"email": email, "code": "123456",
	})
	if again["accessToken"] == nil || again["accessToken"] == "" {
		t.Fatalf("review relogin after cancel: %#v", again)
	}
}

func TestReviewAccountDisabledKeepsNormalLogin(t *testing.T) {
	_, ts := newMergeServer(t)
	SetReviewAccount(ReviewAccount{})
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/auth/email/code", map[string]string{
		"email": "demo@tata.local", "scene": "login",
	}); msg != "" {
		t.Fatalf("disabled review still uses mailer: %s", msg)
	}
}
