package tata

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTarotReaderAPIs(t *testing.T) {
	store, ts := newMergeServer(t)
	readers := map[string]map[string]any{}
	for _, row := range list(t, ts, "", "/api/app/v1/tarotists") {
		name, _ := row["name"].(string)
		readers[name] = row
		for _, hidden := range []string{"persona", "voice", "banned", "ask_style"} {
			if _, ok := row[hidden]; ok {
				t.Fatalf("public catalog leaked %s: %#v", hidden, row)
			}
		}
	}
	want := []struct {
		name, slug, display, phrase string
	}{
		{"知晚", "zhiwan", "温和、慢一点", "先接住情绪"},
		{"明序", "mingxu", "清楚、有步骤", "先给结构"},
		{"隐川", "yinchuan", "短、留白", "先回答原问题"},
		{"照野", "zhaoye", "直，但不伤人", "把调侃拉回牌面"},
	}
	for _, reader := range want {
		row := readers[reader.name]
		if row == nil || row["slug"] != reader.slug || row["display_copy"] != reader.display || row["title"] != reader.display {
			t.Fatalf("catalog %s: %#v", reader.name, row)
		}
		if row["blurb"] == "" || row["avatar_url"] == nil && false {
			t.Fatalf("catalog card %s: %#v", reader.name, row)
		}
		if _, ok := row["avatar_url"]; !ok {
			t.Fatalf("avatar_url missing: %#v", row)
		}
	}

	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "没有设备", "type": "tarotist", "tarotist_slug": "zhiwan",
	}); msg != "缺少设备标识" {
		t.Fatalf("missing device: %s", msg)
	}
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "未登录", "type": "tarotist", "tarotist_slug": "zhiwan", "device_id": "handset-tarot-api",
	}); !strings.Contains(msg, "登录后才能体验塔罗师") {
		t.Fatalf("anonymous: %s", msg)
	}
	if msg, _ := call(t, ts, "not-a-token", http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "坏令牌", "type": "tarotist", "tarotist_slug": "zhiwan",
	}); msg != "401" {
		t.Fatalf("bad token: %s", msg)
	}

	token, uid := registerUser(t, ts, store, "tarot-api")
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "没选人", "type": "tarotist",
	}); !strings.Contains(msg, "请选择塔罗师") {
		t.Fatalf("no reader: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "未知短名", "type": "tarotist", "tarotist_slug": "fifth",
	}); !strings.Contains(msg, "请选择塔罗师") {
		t.Fatalf("unknown slug: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "不存在", "type": "tarotist", "tarotist_id": 999999999,
	}); !strings.Contains(msg, "塔罗师不可用") {
		t.Fatalf("missing id: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "对不上", "type": "tarotist", "tarotist_slug": "zhiwan", "tarotist_id": asID(readers["明序"]["id"]),
	}); !strings.Contains(msg, "请选择塔罗师") {
		t.Fatalf("mismatch: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": strings.Repeat("问", 201), "type": "tarotist", "tarotist_slug": "zhiwan",
	}); !strings.Contains(msg, "200") {
		t.Fatalf("long question: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "不要抽牌方式", "type": "tarotist", "tarotist_slug": "zhiwan", "draw_mode": "normal",
	}); !strings.Contains(msg, "抽牌方式不正确") {
		t.Fatalf("create draw mode: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "主题不对", "type": "tarotist", "tarotist_slug": "zhiwan", "theme_key": "career",
	}); !strings.Contains(msg, "主题键不正确") {
		t.Fatalf("theme key: %s", msg)
	}

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	disabledName := fmt.Sprintf("停用师%d", time.Now().UnixNano())
	disabled := create(t, ts, admin.access, "/api/admin/v1/tarotists", map[string]any{
		"name": disabledName, "persona": "停用", "display_copy": "停用", "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, fmt.Sprintf("/api/admin/v1/tarotists/%d", asID(disabled["id"])), map[string]any{
		"name": disabledName, "persona": "停用", "display_copy": "停用", "enabled": false,
	})
	if msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "停用", "type": "tarotist", "tarotist_id": asID(disabled["id"]),
	}); !strings.Contains(msg, "塔罗师不可用") {
		t.Fatalf("disabled: %s", msg)
	}
	for _, row := range list(t, ts, "", "/api/app/v1/tarotists") {
		if row["name"] == disabledName {
			t.Fatalf("disabled reader still public: %#v", row)
		}
	}

	opened := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"question": "这段关系要不要继续", "type": "tarotist", "tarotist_slug": "zhiwan",
	})
	if opened["type"] != "tarotist" || opened["tarotist_slug"] != "zhiwan" || opened["tarotist_name"] != "知晚" || opened["tarotist_display_copy"] != "温和、慢一点" {
		t.Fatalf("opened reader: %#v", opened)
	}
	if asID(opened["tarotist_id"]) != asID(readers["知晚"]["id"]) || opened["entitlement"] != entTrial {
		t.Fatalf("trial open: %#v", opened)
	}
	if opened["skip_detect"] != true || opened["continue"] != "spread" || opened["stage"] != "pending_spread" || opened["conversation_type"] != "moment" || opened["conversation_label"] != "占卜师" {
		t.Fatalf("flow: %#v", opened)
	}
	openedMessages, _ := opened["messages"].([]any)
	if len(openedMessages) == 0 {
		t.Fatalf("opening missing: %#v", opened)
	}
	readingID := asID(opened["id"])
	other, _ := registerUser(t, ts, store, "tarot-other")
	if msg, _ := call(t, ts, other, http.MethodGet, fmt.Sprintf("/api/app/v1/readings/%d", readingID), nil); !strings.Contains(msg, "不属于") {
		t.Fatalf("other user: %s", msg)
	}
	if msg, _ := call(t, ts, "", http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", readingID), map[string]any{}); msg != "401" {
		t.Fatalf("interpret auth: %s", msg)
	}

	choices := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread-choices", readingID))
	messages, _ := choices["messages"].([]any)
	if len(messages) == 0 {
		t.Fatal("no spread choices")
	}
	choice := messages[0].(map[string]any)
	if _, ok := choice["draw_modes"]; ok {
		t.Fatalf("tarotist choices include draw modes: %#v", choice)
	}
	spreads, _ := choice["spreads"].([]any)
	if len(spreads) == 0 {
		t.Fatal("no spreads")
	}
	spreadID := ensureTimeFlow(t, store)
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", readingID), map[string]any{
		"spread_id": spreadID, "draw_mode": "normal",
	}); !strings.Contains(msg, "抽牌方式不正确") {
		t.Fatalf("spread draw mode: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", readingID), map[string]any{
		"cards": []any{map[string]any{"name": "愚者", "orientation": "upright"}},
	}); !strings.Contains(msg, "请先选择牌阵") {
		t.Fatalf("cards before spread: %s", msg)
	}
	selected := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread", readingID), map[string]any{"spread_id": spreadID})
	if selected["status"] != "SPREAD_SELECTED" || selected["continue"] != "shuffle" || selected["draw_mode"] != "" {
		t.Fatalf("selected spread: %#v", selected)
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM bindings WHERE task='tarotist'`); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/interpret", readingID), map[string]any{
		"spread_id": spreadID,
		"cards": []any{
			map[string]any{"name": "愚者", "orientation": "upright"},
			map[string]any{"name": "魔术师", "orientation": "reversed"},
			map[string]any{"name": "女祭司", "orientation": "upright"},
		},
	}); !strings.Contains(msg, "未绑定供应商") {
		t.Fatalf("unbound: %s", msg)
	}
	failed := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", readingID))
	if failed["status"] != "FAILED_RETRYABLE" || failed["stage"] != "failed_retryable" {
		t.Fatalf("retryable: %#v", failed)
	}

	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": fmt.Sprintf("塔罗师演示-%d", time.Now().UnixNano()), "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/tarotist", map[string]any{"vendor_id": vendor["id"], "model": "demo"})

	retried := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/interpret", readingID), nil)
	if retried["status"] != "COMPLETED" || !strings.Contains(fmt.Sprint(retried["interpretation"]), "先接住情绪") {
		t.Fatalf("知晚 answer: %#v", retried["interpretation"])
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", readingID), map[string]any{"continuation": true}); !strings.Contains(msg, "追问不能为空") {
		t.Fatalf("empty followup: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", readingID), map[string]any{"text": "再接一句"}); !strings.Contains(msg, "请标明是否延续原问题") {
		t.Fatalf("missing continuation: %s", msg)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", readingID), map[string]any{"text": "试用里再接一句", "continuation": true}); !strings.Contains(msg, "不能追问") {
		t.Fatalf("trial followup: %s", msg)
	}

	for _, reader := range want[1:] {
		userToken, _ := registerUser(t, ts, store, "tarot-"+reader.slug)
		done := finishTarotistReading(t, ts, userToken, spreadID, reader.slug, reader.name+"怎么看这件事")
		text := fmt.Sprint(done["interpretation"])
		if done["tarotist_slug"] != reader.slug || done["status"] != "COMPLETED" || !strings.Contains(text, reader.phrase) {
			t.Fatalf("%s reading: slug=%v status=%v text=%s", reader.name, done["tarotist_slug"], done["status"], text)
		}
	}

	setMember(t, store, uid, "month")
	setDiamondCost(t, store, 1)
	setQuota(t, store, uid, 20)
	paid := finishTarotistReading(t, ts, token, spreadID, "zhaoye", "他为什么不回我")
	paidID := asID(paid["id"])
	var paidEnt string
	if err := store.QueryRow(t.Context(), `SELECT entitlement FROM quota_charges WHERE reading_id=$1 AND charge_key='play'`, paidID).Scan(&paidEnt); err != nil {
		t.Fatal(err)
	}
	if paidEnt != entQuota || paid["tarotist_slug"] != "zhaoye" || !strings.Contains(fmt.Sprint(paid["interpretation"]), "把调侃拉回牌面") {
		t.Fatalf("paid 照野: entitlement=%s text=%s", paidEnt, paid["interpretation"])
	}
	again := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/followups", paidID), map[string]any{"text": "别这样说", "continuation": true})
	if !strings.Contains(fmt.Sprint(again), "停止调侃") {
		t.Fatalf("照野 followup: %#v", again)
	}
	if _, err := store.Exec(t.Context(), `UPDATE subscriptions SET expires_at=now() - interval '1 day' WHERE user_id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", paidID), map[string]any{"text": "还想再听一句", "continuation": true}); !strings.Contains(msg, "免费用户不能追问") {
		t.Fatalf("free followup: %s", msg)
	}

	listed := list(t, ts, token, "/api/app/v1/readings?type=tarotist")
	seenSlug := map[string]bool{}
	for _, row := range listed {
		if row["type"] != "tarotist" {
			t.Fatalf("list type: %#v", row)
		}
		seenSlug[fmt.Sprint(row["tarotist_slug"])] = true
	}
	if !seenSlug["zhiwan"] || !seenSlug["zhaoye"] {
		t.Fatalf("history slugs: %#v", seenSlug)
	}
	cal := listOne(t, ts, token, "/api/app/v1/calendar?type=tarotist")
	days, _ := cal["days"].([]any)
	if len(days) == 0 {
		t.Fatalf("calendar: %#v", cal)
	}
	if days[0].(map[string]any)["tarotist_name"] == nil {
		t.Fatalf("calendar reader: %#v", days[0])
	}
}

func finishTarotistReading(t *testing.T, ts *httptest.Server, token string, spreadID int64, slug, question string) map[string]any {
	t.Helper()
	opened := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"question": question, "type": "tarotist", "tarotist_slug": slug,
	})
	id := asID(opened["id"])
	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", id), map[string]any{"spread_id": spreadID})
	return create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{
		"spread_id": spreadID,
		"cards": []any{
			map[string]any{"name": "愚者", "orientation": "upright"},
			map[string]any{"name": "魔术师", "orientation": "reversed"},
			map[string]any{"name": "女祭司", "orientation": "upright"},
		},
	})
}
