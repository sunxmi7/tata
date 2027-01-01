package tata

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOnboardingGuideFollowsDeviceTrialFollowsAccount(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "guideacct")
	deviceID := fmt.Sprintf("device-guide-%d", time.Now().UnixNano())
	must(t, ts, token, http.MethodPut, "/api/app/v1/onboarding", map[string]any{
		"device_id": deviceID, "guide_completed": true,
	})
	guide := listOne(t, ts, token, "/api/app/v1/onboarding?device_id="+deviceID)
	if guide["show_guide"] != false || guide["reading_trial_available"] != true {
		t.Fatalf("logged-in account still has the starter reading: %#v", guide)
	}
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "第一次解读", "type": "normal", "device_id": deviceID})
	rid := asID(reading["id"])
	var storedDevice string
	if err := store.QueryRow(t.Context(), `SELECT device_id FROM readings WHERE id=$1`, rid).Scan(&storedDevice); err != nil {
		t.Fatal(err)
	}
	if storedDevice != deviceID {
		t.Fatalf("device bind: %s", storedDevice)
	}
	spreadID := ensureTimeFlow(t, store)
	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", rid), map[string]any{"spread_id": spreadID, "draw_mode": "normal"})
	var used bool
	if err := store.QueryRow(t.Context(), `SELECT reading_trial_used FROM app_users WHERE id=$1`, uid).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used {
		t.Fatal("spread select consumed a free reading")
	}

	nextDevice := deviceID + "-next"
	again := listOne(t, ts, token, "/api/app/v1/onboarding?device_id="+nextDevice)
	if again["show_guide"] != true || again["reading_trial_available"] != true {
		t.Fatalf("old account new device: %#v", again)
	}

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	listed := listOne(t, ts, admin.access, "/api/admin/v1/onboarding")
	found := false
	for _, raw := range listed["items"].([]any) {
		row, _ := raw.(map[string]any)
		if row["device_id"] == deviceID && row["guide_completed"] == true {
			found = true
			if asID(row["user_id"]) != uid {
				t.Fatalf("onboarding user_id: %#v", row)
			}
			if row["nickname"] == nil || row["nickname"] == "" {
				t.Fatalf("onboarding missing nickname: %#v", row)
			}
			if row["avatar_url"] == nil || row["avatar_url"] == "" {
				t.Fatalf("onboarding missing avatar_url: %#v", row)
			}
		}
	}
	if !found {
		t.Fatalf("admin onboarding: %#v", listed)
	}
}

func TestLoginBackfillsOnboardingUser(t *testing.T) {
	store, ts := newMergeServer(t)
	deviceID := fmt.Sprintf("device-login-bind-%d", time.Now().UnixNano())
	listOne(t, ts, "", "/api/app/v1/onboarding?device_id="+deviceID)
	email := uniqueEmail("loginbind")
	otp := sendEmailCode(t, ts, "", email, "login")
	session := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{
		"email": email, "code": otp, "device_id": deviceID,
	})
	uid := asID(session["id"])
	var bound sql.NullInt64
	if err := store.QueryRow(t.Context(), `SELECT user_id FROM device_experiences WHERE lower(device_id)=lower($1)`, deviceID).Scan(&bound); err != nil {
		t.Fatal(err)
	}
	if !bound.Valid || bound.Int64 != uid {
		t.Fatalf("login did not backfill user_id: %#v", bound)
	}
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	listed := listOne(t, ts, admin.access, "/api/admin/v1/onboarding")
	found := false
	for _, raw := range listed["items"].([]any) {
		row, _ := raw.(map[string]any)
		if row["device_id"] != deviceID {
			continue
		}
		found = true
		if asID(row["user_id"]) != uid {
			t.Fatalf("admin onboarding user: %#v", row)
		}
		if row["nickname"] == nil || row["nickname"] == "" || row["avatar_url"] == nil || row["avatar_url"] == "" {
			t.Fatalf("admin onboarding profile: %#v", row)
		}
	}
	if !found {
		t.Fatalf("admin onboarding missing device: %#v", listed)
	}
}

func TestGuideHiddenOnRelaunchWithoutProfile(t *testing.T) {
	_, ts := newMergeServer(t)
	deviceID := fmt.Sprintf("device-relaunch-%d", time.Now().UnixNano())
	first := listOne(t, ts, "", "/api/app/v1/onboarding?device_id="+deviceID)
	if first["show_guide"] != true || first["guide_completed"] != false || first["reading_trial_available"] != true {
		t.Fatalf("first launch: %#v", first)
	}
	if first["gender"] != "" || first["birth_date"] != "" {
		t.Fatalf("profile was invented: %#v", first)
	}
	again := listOne(t, ts, "", "/api/app/v1/onboarding?device_id="+deviceID)
	if again["show_guide"] != false || again["guide_completed"] != false || again["reading_trial_available"] != true {
		t.Fatalf("relaunch without profile: %#v", again)
	}
	if again["gender"] != "" || again["birth_date"] != "" {
		t.Fatalf("relaunch invented a profile: %#v", again)
	}
}

func TestGuideHiddenAfterProfileWithoutCompletedFlag(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "guideprof")
	if _, err := store.Exec(t.Context(), `UPDATE app_users SET reading_trial_used=TRUE WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	deviceID := fmt.Sprintf("device-profile-%d", time.Now().UnixNano())
	must(t, ts, token, http.MethodPut, "/api/app/v1/onboarding", map[string]any{
		"device_id": deviceID, "gender": "男", "birth_date": "2021-11-24",
		"explore_preferences": []string{"感情与关系"},
	})
	guide := listOne(t, ts, token, "/api/app/v1/onboarding?device_id="+deviceID)
	if guide["show_guide"] != false || guide["guide_completed"] != true || guide["reading_trial_available"] != false {
		t.Fatalf("logged-in relaunch with profile: %#v", guide)
	}
	if guide["gender"] != "男性" || guide["birth_date"] != "2021-11-24" {
		t.Fatalf("profile lost: %#v", guide)
	}
	account := listOne(t, ts, token, "/api/app/v1/profile")
	if account["gender"] != "男性" || account["birth_date"] != "2021-11-24" {
		t.Fatalf("onboarding draft not synced to account: %#v", account)
	}
	prefs, _ := account["explore_preferences"].([]any)
	if len(prefs) != 1 || prefs[0] != "感情与关系" {
		t.Fatalf("explore prefs not synced: %#v", account["explore_preferences"])
	}
	again := listOne(t, ts, token, "/api/app/v1/onboarding?device_id="+deviceID)
	if again["show_guide"] != false || again["guide_completed"] != true {
		t.Fatalf("second logged-in relaunch: %#v", again)
	}
}

func TestOnboardingDraftSyncsOnLogin(t *testing.T) {
	store, ts := newMergeServer(t)
	deviceID := fmt.Sprintf("device-draft-sync-%d", time.Now().UnixNano())
	must(t, ts, "", http.MethodPut, "/api/app/v1/onboarding", map[string]any{
		"device_id": deviceID, "gender": "女", "birth_date": "1999-05-01",
		"explore_preferences": []string{"自我成长"},
	})
	email := fmt.Sprintf("draft-sync-%d@tata.local", time.Now().UnixNano())
	otp := sendEmailCode(t, ts, "", email, "login")
	session := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{
		"email": email, "code": otp, "device_id": deviceID,
	})
	token := session["accessToken"].(string)
	account := listOne(t, ts, token, "/api/app/v1/profile")
	if account["gender"] != "女性" || account["birth_date"] != "1999-05-01" {
		t.Fatalf("login did not copy draft: %#v", account)
	}
	var uid int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM app_users WHERE lower(email)=lower($1)`, email).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	must(t, ts, token, http.MethodPut, "/api/app/v1/profile", map[string]any{"gender": "男性", "birth_date": "1988-01-02"})
	must(t, ts, token, http.MethodPut, "/api/app/v1/onboarding", map[string]any{
		"device_id": deviceID, "gender": "女", "birth_date": "1999-05-01",
	})
	kept := listOne(t, ts, token, "/api/app/v1/profile")
	if kept["gender"] != "男性" || kept["birth_date"] != "1988-01-02" {
		t.Fatalf("existing profile overwritten by draft: %#v", kept)
	}
}

func TestOnboardingDraftMergesAcrossDeviceIDCase(t *testing.T) {
	store, ts := newMergeServer(t)
	base := fmt.Sprintf("CaseMix-%d", time.Now().UnixNano())
	must(t, ts, "", http.MethodPut, "/api/app/v1/onboarding", map[string]any{
		"device_id": strings.ToUpper(base), "gender": "男", "birth_date": "2001-02-03",
	})
	email := fmt.Sprintf("case-mix-%d@tata.local", time.Now().UnixNano())
	otp := sendEmailCode(t, ts, "", email, "login")
	session := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{
		"email": email, "code": otp, "device_id": strings.ToLower(base),
	})
	token := session["accessToken"].(string)
	account := listOne(t, ts, token, "/api/app/v1/profile")
	if account["gender"] != "男性" || account["birth_date"] != "2001-02-03" {
		t.Fatalf("case-mismatched device_id failed to merge draft: %#v", account)
	}
	var stored string
	if err := store.QueryRow(t.Context(), `SELECT device_id FROM device_experiences WHERE lower(device_id)=lower($1)`, base).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != strings.ToLower(base) {
		t.Fatalf("device_id not canonicalized: %q", stored)
	}
}

func TestAnonymousReadingFollowsDevice(t *testing.T) {
	store, ts := newMergeServer(t)
	deviceID := fmt.Sprintf("device-anon-%d", time.Now().UnixNano())
	if msg, raw := call(t, ts, "", http.MethodPost, "/api/app/v1/auth/anonymous", map[string]any{"device_id": deviceID}); msg == "" && !strings.Contains(string(raw), "404") {
		t.Fatalf("anonymous login still open: %s %s", msg, raw)
	}
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/readings", map[string]any{"question": "没有设备", "type": "normal"}); msg != "缺少设备标识" {
		t.Fatalf("reading without device: %s", msg)
	}
	reading := create(t, ts, "", "/api/app/v1/readings", map[string]any{
		"question": "登录前的问题", "type": "normal", "device_id": deviceID,
	})
	rid := asID(reading["id"])
	got := listOne(t, ts, "", fmt.Sprintf("/api/app/v1/readings/%d?device_id=%s", rid, deviceID))
	if got["question"] != "登录前的问题" {
		t.Fatalf("device reading: %#v", got)
	}
	spreadID := ensureTimeFlow(t, store)
	must(t, ts, "", http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread?device_id=%s", rid, deviceID), map[string]any{"spread_id": spreadID, "draw_mode": "normal"})
	if msg, _ := call(t, ts, "", http.MethodGet, fmt.Sprintf("/api/app/v1/readings/%d?device_id=%s", rid, deviceID+"-other"), nil); msg != "记录不属于当前用户" {
		t.Fatalf("other device: %s", msg)
	}
	guide := listOne(t, ts, "", "/api/app/v1/onboarding?device_id="+deviceID)
	if guide["show_guide"] != true {
		t.Fatalf("device guide: %#v", guide)
	}
	email := uniqueEmail("devbind")
	otp := sendEmailCode(t, ts, "", email, "login")
	session := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{
		"email": email, "code": otp, "device_id": deviceID,
	})
	uid := asID(session["id"])
	var owner int64
	if err := store.QueryRow(t.Context(), `SELECT user_id FROM readings WHERE id=$1`, rid).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != uid {
		t.Fatalf("device reading owner=%d want %d", owner, uid)
	}
}

func TestDeletedDailyKeepsTheDay(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "dailydel")
	seedGift(t, store, uid, 1)
	first := create(t, ts, token, "/api/app/v1/daily", map[string]any{"target": "today"})
	must(t, ts, token, http.MethodDelete, fmt.Sprintf("/api/app/v1/readings/%d", asID(first["id"])), nil)
	msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/daily", map[string]any{"target": "today"})
	if !strings.Contains(msg, "删除记录后不能再抽") {
		t.Fatalf("deleted daily: %s", msg)
	}
}

func TestOnboardChargesOnSuccessAndAbandonExpires(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "onboardok")
	deviceID := fmt.Sprintf("device-onboard-%d", time.Now().UnixNano())
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "第一次解读", "type": "normal", "device_id": deviceID})
	rid := asID(reading["id"])
	spreadID := ensureTimeFlow(t, store)
	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", rid), map[string]any{"spread_id": spreadID, "draw_mode": "normal"})
	var used bool
	var charges int
	if err := store.QueryRow(t.Context(), `SELECT reading_trial_used FROM app_users WHERE id=$1`, uid).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM quota_charges WHERE reading_id=$1`, rid).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if used || charges != 0 {
		t.Fatalf("spread consumed the starter reading used=%v charges=%d", used, charges)
	}
	if _, err := store.Exec(t.Context(), `UPDATE readings SET status='COMPLETED', interpretation='ok', cards='[]' WHERE id=$1`, rid); err != nil {
		t.Fatal(err)
	}
	if err := (&App{Store: store}).consumeOnboardIfReady(t.Context(), rid); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT reading_trial_used FROM app_users WHERE id=$1`, uid).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if !used {
		t.Fatal("success did not consume the starter reading")
	}
	var boundUser int64
	var consumed bool
	if err := store.QueryRow(t.Context(), `SELECT user_id, consumed FROM device_experiences WHERE lower(device_id)=lower($1)`, deviceID).Scan(&boundUser, &consumed); err != nil {
		t.Fatal(err)
	}
	if boundUser != uid || !consumed {
		t.Fatalf("device experience user=%d consumed=%v", boundUser, consumed)
	}
	msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", rid), map[string]any{"text": "再问一句", "continuation": true})
	if !strings.Contains(msg, "不能追问") {
		t.Fatalf("starter followup: %s", msg)
	}

	other, otherID := registerUser(t, ts, store, "onboarddrop")
	emptyDevice := deviceID + "-empty"
	empty := create(t, ts, other, "/api/app/v1/readings", map[string]any{"question": "   ", "type": "normal", "device_id": emptyDevice})
	must(t, ts, other, http.MethodPost, "/api/app/v1/onboarding/abandon", map[string]any{"device_id": emptyDevice})
	var deleted *time.Time
	if err := store.QueryRow(t.Context(), `SELECT deleted_at FROM readings WHERE id=$1`, asID(empty["id"])).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted == nil {
		t.Fatal("empty question stayed in history")
	}
	if err := store.QueryRow(t.Context(), `SELECT reading_trial_used FROM app_users WHERE id=$1`, otherID).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if !used {
		t.Fatal("abandon kept the starter entitlement")
	}
	synced := create(t, ts, token, "/api/app/v1/onboarding/sync", map[string]any{
		"device_id": deviceID + "-sync", "question": "本地没传完的问题", "status": "QUESTION_CREATED",
	})
	var onboard bool
	var question string
	if err := store.QueryRow(t.Context(), `SELECT onboard_experience, question FROM readings WHERE id=$1`, asID(synced["id"])).Scan(&onboard, &question); err != nil {
		t.Fatal(err)
	}
	if question != "本地没传完的问题" || onboard {
		t.Fatalf("sync after the account already used the starter reading onboard=%v question=%s", onboard, question)
	}
}

func TestNewAccountOnboardingSyncKeepsStarterReading(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "onboardnew")
	var eligible bool
	if err := store.QueryRow(t.Context(), `SELECT onboard_trial_eligible FROM app_users WHERE id=$1`, uid).Scan(&eligible); err != nil {
		t.Fatal(err)
	}
	if !eligible {
		t.Fatal("new registration was not marked for the starter reading")
	}
	spreadID := ensureTimeFlow(t, store)
	synced := create(t, ts, token, "/api/app/v1/onboarding/sync", map[string]any{
		"device_id": fmt.Sprintf("device-new-%d", time.Now().UnixNano()),
		"question":  "新账号的问题", "spread_id": spreadID, "status": "SPREAD_SELECTED",
	})
	id := asID(synced["id"])
	var onboard bool
	if err := store.QueryRow(t.Context(), `SELECT onboard_experience FROM readings WHERE id=$1`, id).Scan(&onboard); err != nil {
		t.Fatal(err)
	}
	if !onboard {
		t.Fatal("new account sync was not a starter reading")
	}
	msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{})
	if chargeCount(t, store, id) != 0 {
		t.Fatalf("new account interpret charged a free count: %s", msg)
	}
}

func TestReturningAccountOnboardingChargesFreeCount(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "onboardold")
	if _, err := store.Exec(t.Context(), `UPDATE app_users SET onboard_trial_eligible=FALSE, reading_trial_used=FALSE WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	// 注册赠送若在登录时已经入账，先清掉，才能单独验证「没有免费次数就不解读」。
	if _, err := store.Exec(t.Context(), `INSERT INTO registration_gifts(user_id, registered_at, granted_at, usable_at, expires_at, total, remaining)
		VALUES ($1, now(), now(), now(), now() + interval '1 day', 0, 0)
		ON CONFLICT (user_id) DO UPDATE SET granted_at=now(), total=0, remaining=0`, uid); err != nil {
		t.Fatal(err)
	}
	spreadID := ensureTimeFlow(t, store)
	blocked := create(t, ts, token, "/api/app/v1/onboarding/sync", map[string]any{
		"device_id": fmt.Sprintf("device-old-%d", time.Now().UnixNano()),
		"question":  "老账号没次数", "spread_id": spreadID, "status": "SPREAD_SELECTED",
	})
	blockedID := asID(blocked["id"])
	var onboard bool
	if err := store.QueryRow(t.Context(), `SELECT onboard_experience FROM readings WHERE id=$1`, blockedID).Scan(&onboard); err != nil {
		t.Fatal(err)
	}
	if onboard {
		t.Fatal("returning account still received the starter reading")
	}
	msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", blockedID), map[string]any{})
	if !strings.Contains(msg, "请开通会员") && !strings.Contains(msg, "额度") {
		t.Fatalf("interpret without free count: %s", msg)
	}
	if chargeCount(t, store, blockedID) != 0 {
		t.Fatal("interpret without free count still charged")
	}

	if _, err := store.Exec(t.Context(), `INSERT INTO rewards(user_id, granted_at, expires_at, remaining, admin_grant_remaining)
		VALUES ($1, now(), now() + interval '30 days', 0, 1)
		ON CONFLICT (user_id) DO UPDATE SET admin_grant_remaining=1`, uid); err != nil {
		t.Fatal(err)
	}
	paid := create(t, ts, token, "/api/app/v1/onboarding/sync", map[string]any{
		"device_id": fmt.Sprintf("device-old-paid-%d", time.Now().UnixNano()),
		"question":  "老账号有次数", "spread_id": spreadID, "status": "SPREAD_SELECTED",
	})
	paidID := asID(paid["id"])
	if err := store.QueryRow(t.Context(), `SELECT onboard_experience FROM readings WHERE id=$1`, paidID).Scan(&onboard); err != nil {
		t.Fatal(err)
	}
	if onboard {
		t.Fatal("returning account with free count still received the starter reading")
	}
	msg, _ = call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", paidID), map[string]any{})
	if playEntitlement(t, store, paidID) != entAdminFree {
		t.Fatalf("free count not charged: %s", msg)
	}
	var left int
	if err := store.QueryRow(t.Context(), `SELECT admin_grant_remaining FROM rewards WHERE user_id=$1`, uid).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("admin grant left=%d", left)
	}
}

func TestMemberQuickReadingIsNotStarterAndCanFollowup(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "memberquick")
	setMember(t, store, uid, "month")
	setQuota(t, store, uid, 20)
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "最近有什么值得我留意的新机会？", "type": "normal", "source": "preset"})
	id := asID(reading["id"])
	var onboard bool
	if err := store.QueryRow(t.Context(), `SELECT onboard_experience FROM readings WHERE id=$1`, id).Scan(&onboard); err != nil {
		t.Fatal(err)
	}
	if onboard {
		t.Fatal("member quick reading was marked as starter")
	}
	completeReading(t, store, id)
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_charges(user_id, reading_id, charge_key, entitlement, amount, bucket)
		VALUES ($1,$2,'play',$3,13,'quota')`, uid, id, entQuota); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `UPDATE readings SET quota_settled=TRUE WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	msg, raw := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{"text": "再看清楚一点", "continuation": true})
	if strings.Contains(msg, "新人体验不能追问") {
		t.Fatalf("member followup blocked as starter: %s %s", msg, raw)
	}
}

func TestPaidReadingClearsMisflaggedStarterFollowup(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "misflag")
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "第一次解读", "type": "normal"})
	id := asID(reading["id"])
	var onboard bool
	if err := store.QueryRow(t.Context(), `SELECT onboard_experience FROM readings WHERE id=$1`, id).Scan(&onboard); err != nil {
		t.Fatal(err)
	}
	if !onboard {
		t.Fatal("new account reading was not a starter reading")
	}
	completeReading(t, store, id)
	if _, err := store.Exec(t.Context(), `INSERT INTO quota_charges(user_id, reading_id, charge_key, entitlement, amount, bucket)
		VALUES ($1,$2,'play',$3,13,'quota')`, uid, id, entQuota); err != nil {
		t.Fatal(err)
	}
	if err := (&App{Store: store}).consumeOnboardIfReady(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT onboard_experience FROM readings WHERE id=$1`, id).Scan(&onboard); err != nil {
		t.Fatal(err)
	}
	if onboard {
		t.Fatal("paid reading kept the starter flag")
	}
	setMember(t, store, uid, "month")
	msg, raw := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{"text": "再问一句", "continuation": true})
	if strings.Contains(msg, "新人体验不能追问") {
		t.Fatalf("paid starter flag still blocked followup: %s %s", msg, raw)
	}
}

func TestStarterInterpretDoesNotChargeMemberTokens(t *testing.T) {
	store, ts := newMergeServer(t)
	var prev sql.NullInt64
	if err := store.QueryRow(t.Context(), `SELECT tokens_per_quota FROM quota_settings WHERE id=1`).Scan(&prev); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `UPDATE quota_settings SET tokens_per_quota=$1 WHERE id=1`, prev)
	})
	if _, err := store.Exec(t.Context(), `UPDATE quota_settings SET tokens_per_quota=1000 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	_, uid := registerUser(t, ts, store, "startertoken")
	setMember(t, store, uid, "month")
	setQuota(t, store, uid, 10)
	var readingID int64
	if err := store.QueryRow(t.Context(), `INSERT INTO readings(user_id, type, status, onboard_experience)
		VALUES ($1,'normal','CARDS_FIXED',TRUE) RETURNING id`, uid).Scan(&readingID); err != nil {
		t.Fatal(err)
	}
	app := &App{Store: store}
	app.settleTokenUsage(t.Context(), aiBill{UserID: uid, ReadingID: readingID, Kind: "interpret", ChargeKey: chargeKeyPlay}, 1500, 500, 2000)
	if quotaOf(t, store, uid) != 10 {
		t.Fatalf("starter reading charged member tokens, balance=%d", quotaOf(t, store, uid))
	}
}

func TestInviteLinkAttributesOnLogin(t *testing.T) {
	store, ts := newMergeServer(t)
	inviterToken, inviterID := registerUser(t, ts, store, "inviter")
	view := listOne(t, ts, inviterToken, "/api/app/v1/invites")
	code, _ := view["code"].(string)
	if code == "" || len(code) != 6 || view["link"] != "/invite/"+code {
		t.Fatalf("link: %#v", view)
	}
	deviceID := fmt.Sprintf("device-invite-%d", time.Now().UnixNano())
	must(t, ts, "", http.MethodPost, "/api/app/v1/invites/open", map[string]any{"device_id": deviceID, "code": code})
	email := uniqueEmail("invited")
	otp := sendEmailCode(t, ts, "", email, "login")
	session := create(t, ts, "", "/api/app/v1/auth/login", map[string]any{"email": email, "code": otp, "device_id": deviceID})
	var source, storedCode string
	if err := store.QueryRow(t.Context(), `SELECT source, invite_code FROM invite_rewards WHERE invitee_id=$1`, asID(session["id"])).Scan(&source, &storedCode); err != nil {
		t.Fatal(err)
	}
	if source != "link" || storedCode != code {
		t.Fatalf("source=%s code=%s want %s", source, storedCode, code)
	}

	// Old decimal app_users.id invite codes are rejected.
	msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/invites/open", map[string]any{
		"device_id": fmt.Sprintf("device-invite-legacy-%d", time.Now().UnixNano()),
		"code":      fmt.Sprint(inviterID),
	})
	if msg != "邀请码不正确" {
		t.Fatalf("legacy code: %s", msg)
	}
}

func TestRecommendUsesConfiguredSpread(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "recommend")
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "这份工作还要不要继续", "type": "normal"})
	rid := asID(reading["id"])
	payload := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", rid), map[string]any{})
	items, _ := payload["recommended_spreads"].([]any)
	if len(items) != 2 {
		t.Fatalf("want exactly 2 zone spreads: %#v", payload)
	}
	item := items[0].(map[string]any)
	if item["name"] != "单张牌占卜" || item["recommended"] != true {
		t.Fatalf("I01 should badge 单张牌占卜: %#v", item)
	}
	if item["description"] == nil || item["description"] == "" || item["card_count"] != float64(1) || item["thumbnail"] == nil || item["thumbnail"] == "" {
		t.Fatalf("recommend fields incomplete: %#v", item)
	}
	if items[1].(map[string]any)["recommended"] != false {
		t.Fatalf("second zone must not carry badge: %#v", items[1])
	}
	if payload["match_status"] != "MATCHED" || payload["mapping_status"] != "draft_v1" || payload["main_intent"] != "I01" {
		t.Fatalf("recommend: %#v", payload)
	}
}
