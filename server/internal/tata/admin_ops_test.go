package tata

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestAdminUsersPageAndSearch(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	email := fmt.Sprintf("ops-user-%d@tata.local", time.Now().UnixNano())
	token := register(t, ts, email)
	me := listOne(t, ts, token, "/api/app/v1/profile")
	uid := asID(me["id"])

	page := listOne(t, ts, admin.access, "/api/admin/v1/users?limit=10&offset=0")
	if page["total"] == nil || page["items"] == nil {
		t.Fatalf("page shape: %#v", page)
	}
	items := page["items"].([]any)
	if len(items) == 0 {
		t.Fatal("expected users")
	}
	found := list(t, ts, admin.access, "/api/admin/v1/users?q="+email)
	if len(found) != 1 {
		t.Fatalf("search by email: %#v", found)
	}
	if found[0]["is_member"] != false {
		t.Fatalf("non-member should be false: %#v", found[0])
	}
	if _, ok := found[0]["avatar_url"]; !ok {
		t.Fatalf("list missing avatar_url: %#v", found[0])
	}
	if found[0]["nickname"] == nil {
		t.Fatalf("list missing nickname: %#v", found[0])
	}
	if found[0]["register_type"] != "email" {
		t.Fatalf("register_type: %#v", found[0]["register_type"])
	}
	if found[0]["last_login_at"] == nil {
		t.Fatalf("last_login_at missing after register: %#v", found[0])
	}
	setMember(t, store, uid, "month")
	found = list(t, ts, admin.access, "/api/admin/v1/users?q="+email)
	if len(found) != 1 || found[0]["is_member"] != true {
		t.Fatalf("active member should be true: %#v", found)
	}
	if found[0]["membership_kind"] != "month" {
		t.Fatalf("membership_kind: %#v", found[0])
	}
	if found[0]["membership_expires_at"] == nil {
		t.Fatalf("membership_expires_at: %#v", found[0])
	}
	detail := listOne(t, ts, admin.access, fmt.Sprintf("/api/admin/v1/users/%d", uid))
	user := detail["user"].(map[string]any)
	if user["is_member"] != true {
		t.Fatalf("user detail is_member: %#v", user)
	}
	if _, ok := detail["recent_followups"].([]any); !ok {
		t.Fatalf("recent_followups: %#v", detail["recent_followups"])
	}
	if _, ok := detail["quota_remaining"]; !ok {
		t.Fatalf("quota_remaining: %#v", detail)
	}
	if _, ok := detail["quota_total"]; !ok {
		t.Fatalf("quota_total: %#v", detail)
	}
	if _, ok := detail["quota_used"]; !ok {
		t.Fatalf("quota_used: %#v", detail)
	}
}

func TestAdminBannerEnabledFilter(t *testing.T) {
	_, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	now := time.Now()
	created := create(t, ts, admin.access, "/api/admin/v1/banners", map[string]any{
		"copy": "关闭弹窗", "start_at": now.Add(-time.Hour).Format(time.RFC3339),
		"end_at": now.Add(time.Hour).Format(time.RFC3339), "priority": 9, "target": "",
		"enabled": false, "frequency": "daily_once",
	})
	id := int64(created["id"].(float64))
	appList := list(t, ts, "", "/api/app/v1/banners")
	for _, b := range appList {
		if int64(b["id"].(float64)) == id {
			t.Fatalf("disabled banner visible: %#v", appList)
		}
	}
	must(t, ts, admin.access, http.MethodPut, fmt.Sprintf("/api/admin/v1/banners/%d", id), map[string]any{
		"copy": "关闭弹窗", "start_at": now.Add(-time.Hour).Format(time.RFC3339),
		"end_at": now.Add(time.Hour).Format(time.RFC3339), "priority": 9, "target": "",
		"enabled": true, "frequency": "daily_once", "daily_times": 3,
	})
	appList = list(t, ts, "", "/api/app/v1/banners")
	ok := false
	for _, b := range appList {
		if int64(b["id"].(float64)) == id {
			ok = true
			if b["frequency"] != "daily_once" || b["daily_times"] != float64(3) {
				t.Fatalf("daily times: %#v", b)
			}
		}
	}
	if !ok {
		t.Fatalf("enabled banner missing: %#v", appList)
	}
	must(t, ts, admin.access, http.MethodPut, fmt.Sprintf("/api/admin/v1/banners/%d", id), map[string]any{
		"copy": "关闭弹窗", "start_at": now.Add(-time.Hour).Format(time.RFC3339),
		"end_at": now.Add(time.Hour).Format(time.RFC3339), "priority": 9, "target": "",
		"enabled": true, "frequency": "every_enter",
	})
	appList = list(t, ts, "", "/api/app/v1/banners")
	ok = false
	for _, b := range appList {
		if int64(b["id"].(float64)) == id {
			ok = true
			if b["frequency"] != "every_enter" {
				t.Fatalf("every enter: %#v", b)
			}
		}
	}
	if !ok {
		t.Fatalf("enabled banner missing: %#v", appList)
	}
}

func TestAdminCampaignTimeWindow(t *testing.T) {
	_, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	id := fmt.Sprintf("ops_camp_%d", time.Now().UnixNano())
	pastStart := time.Now().Add(-48 * time.Hour).Format(time.RFC3339)
	pastEnd := time.Now().Add(-24 * time.Hour).Format(time.RFC3339)
	must(t, ts, admin.access, http.MethodPost, "/api/admin/v1/copy/campaigns", map[string]any{
		"campaign_id": id, "title": "过期活动", "detail_title": "过期活动", "detail_body": "正文",
		"status": "ongoing", "enabled": true, "start_at": pastStart, "end_at": pastEnd,
	})
	listBody := listOne(t, ts, "", "/api/app/v1/campaigns")
	for _, raw := range listBody["items"].([]any) {
		item := raw.(map[string]any)
		if item["id"] == id {
			t.Fatalf("expired campaign listed: %#v", item)
		}
	}
	if msg, _ := call(t, ts, "", http.MethodGet, "/api/app/v1/campaigns/"+id, nil); msg != "活动不存在" {
		t.Fatalf("detail outside window: %s", msg)
	}
	must(t, ts, admin.access, http.MethodDelete, "/api/admin/v1/copy/campaigns/"+id, nil)
	adminList := listOne(t, ts, admin.access, "/api/admin/v1/copy/campaigns")
	for _, raw := range adminList["items"].([]any) {
		item := raw.(map[string]any)
		if item["campaign_id"] == id {
			t.Fatalf("deleted campaign still listed: %#v", item)
		}
	}
	if msg, _ := call(t, ts, admin.access, http.MethodDelete, "/api/admin/v1/copy/campaigns/"+id, nil); msg != "活动不存在" {
		t.Fatalf("delete missing: %s", msg)
	}
}

func TestAdminCampaignPlatformLinks(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	restoreSlot := func() {
		_, _ = store.Exec(context.Background(), `UPDATE campaigns SET placement='home_popup' WHERE placement='participation_slot' AND campaign_id<>'membership_benefit'`)
		_, _ = store.Exec(context.Background(), `UPDATE campaigns SET placement='participation_slot', status='ongoing', enabled=true WHERE campaign_id='membership_benefit'`)
	}
	restoreSlot()
	t.Cleanup(restoreSlot)
	id := fmt.Sprintf("ops_link_%d", time.Now().UnixNano())
	if msg, _ := call(t, ts, admin.access, http.MethodPost, "/api/admin/v1/copy/campaigns", map[string]any{
		"campaign_id": id, "title": "跳转活动", "detail_title": "跳转活动", "detail_body": "正文",
		"status": "ongoing", "enabled": true, "placement": "participation_slot",
		"jump_type": "web_link", "web_url": "https://example.com/campaign",
	}); msg != "参与活动位已有活动" {
		t.Fatalf("second slot: %s", msg)
	}
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/copy/campaigns", map[string]any{
		"campaign_id": "membership_benefit", "placement": "home_popup",
	})
	must(t, ts, admin.access, http.MethodPost, "/api/admin/v1/copy/campaigns", map[string]any{
		"campaign_id": id, "title": "跳转活动", "detail_title": "跳转活动", "detail_body": "正文",
		"status": "ongoing", "enabled": true, "placement": "participation_slot",
		"jump_type": "web_link", "web_url": "https://example.com/campaign",
	})
	listBody := listOne(t, ts, "", "/api/app/v1/campaigns")
	var card map[string]any
	for _, raw := range listBody["items"].([]any) {
		item := raw.(map[string]any)
		if item["id"] == id {
			card = item
		}
	}
	if card == nil || card["jump_type"] != "web_link" || card["web_url"] != "https://example.com/campaign" || card["ios_page"] != nil {
		t.Fatalf("list links: %#v", card)
	}
	detail := listOne(t, ts, "", "/api/app/v1/campaigns/"+id)
	if detail["web_url"] != card["web_url"] || detail["participation_method"] != nil {
		t.Fatalf("detail links: %#v", detail)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPut, "/api/admin/v1/copy/campaigns", map[string]any{
		"campaign_id": id, "title": "跳转活动", "jump_type": "web_link", "web_url": "javascript:alert(1)",
	}); msg != "跳转链接不正确" {
		t.Fatalf("bad link: %s", msg)
	}
	if msg, _ := call(t, ts, admin.access, http.MethodPut, "/api/admin/v1/copy/campaigns", map[string]any{
		"campaign_id": id, "jump_type": "app_page", "ios_page": "https://example.com",
	}); msg != "页面名不正确" {
		t.Fatalf("page name: %s", msg)
	}
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/copy/campaigns", map[string]any{
		"campaign_id": id, "title": "跳转活动", "jump_type": "app_page", "ios_page": "MembershipDetail", "android_page": "membership_detail",
	})
	detail = listOne(t, ts, "", "/api/app/v1/campaigns/"+id)
	if detail["jump_type"] != "app_page" || detail["web_url"] != nil || detail["ios_page"] != "MembershipDetail" {
		t.Fatalf("app page: %#v", detail)
	}
}

func TestAdminUserStatsDailyAndRegion(t *testing.T) {
	_, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	_ = register(t, ts, fmt.Sprintf("ops-stats-%d@tata.local", time.Now().UnixNano()))
	stats := listOne(t, ts, admin.access, "/api/admin/v1/users/stats?days=7")
	daily, _ := stats["daily_new"].([]any)
	if len(daily) != 7 {
		t.Fatalf("daily_new len=%d %#v", len(daily), stats["daily_new"])
	}
	if stats["region"] == nil || stats["grain"] != "day" {
		t.Fatalf("missing region or grain: %#v", stats)
	}
	week := listOne(t, ts, admin.access, "/api/admin/v1/users/stats?days=7&grain=week")
	month := listOne(t, ts, admin.access, "/api/admin/v1/users/stats?days=7&grain=month")
	if week["grain"] != "week" || month["grain"] != "month" {
		t.Fatalf("grain: week=%v month=%v", week["grain"], month["grain"])
	}
	if sumStatCounts(daily) != sumStatCounts(week["daily_new"].([]any)) || sumStatCounts(daily) != sumStatCounts(month["daily_new"].([]any)) {
		t.Fatalf("period totals day=%d week=%v month=%v", sumStatCounts(daily), week["daily_new"], month["daily_new"])
	}
	if len(week["daily_new"].([]any)) == 0 || len(week["daily_new"].([]any)) > 2 {
		t.Fatalf("week buckets: %#v", week["daily_new"])
	}
	if msg, _ := call(t, ts, admin.access, http.MethodGet, "/api/admin/v1/users/stats?grain=year", nil); msg != "统计粒度不正确" {
		t.Fatalf("bad grain: %s", msg)
	}
}

func sumStatCounts(raw []any) int {
	n := 0
	for _, item := range raw {
		n += int(item.(map[string]any)["count"].(float64))
	}
	return n
}

func TestPrivateIPRegionUnknown(t *testing.T) {
	if !isPrivateOrLocalIP("127.0.0.1") || !isPrivateOrLocalIP("192.168.1.1") || !isPrivateOrLocalIP("10.0.0.8") {
		t.Fatal("private detect")
	}
	if isPrivateOrLocalIP("8.8.8.8") {
		t.Fatal("public IP treated private")
	}
}

func TestLookupPublicIPRegion(t *testing.T) {
	province, city, ok := lookupIPRegion(t.Context(), "111.167.108.205")
	if !ok || province != "天津市" || city != "天津市" {
		t.Fatalf("region=%q %q ok=%v", province, city, ok)
	}
	province, city, ok = lookupIPRegion(t.Context(), "49.71.145.113")
	if !ok || province != "江苏省" || city != "泰州市" {
		t.Fatalf("region=%q %q ok=%v", province, city, ok)
	}
}

func TestAdminIAPRevenueShape(t *testing.T) {
	_, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	rev := listOne(t, ts, admin.access, "/api/admin/v1/iap/revenue?grain=day")
	for _, key := range []string{"revenue_minor", "paying_users", "new_users", "pay_rate", "by_sku", "series", "notes"} {
		if rev[key] == nil {
			t.Fatalf("missing %s: %#v", key, rev)
		}
	}
}
