package tata

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTarotistSessionFlow(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": "admin123"})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": fmt.Sprintf("塔罗师会话-%d", time.Now().UnixNano()), "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/tarotist", map[string]any{"vendor_id": vendor["id"], "model": "demo"})
	token, uid := registerUser(t, ts, store, "tarot-session")
	spreadID := ensureTimeFlow(t, store)

	opened := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"type": "tarotist", "tarotist_slug": "zhiwan",
	})
	if opened["continue"] != "talk" || opened["stage"] != "pending_talk" || strings.TrimSpace(fmt.Sprint(opened["question"])) != "" {
		t.Fatalf("opening: %#v", opened)
	}
	id := asID(opened["id"])
	messages, _ := opened["messages"].([]any)
	if len(messages) == 0 || !strings.Contains(fmt.Sprint(messages[0].(map[string]any)["text"]), "慢慢说") {
		t.Fatalf("zhiwan opening: %#v", opened["messages"])
	}
	var snapshot string
	if err := store.QueryRow(t.Context(), `SELECT COALESCE(persona_snapshot,'') FROM readings WHERE id=$1`, id).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(snapshot, "知晚") {
		t.Fatalf("persona snapshot: %s", snapshot)
	}
	if msg, _ := call(t, ts, token, http.MethodGet, fmt.Sprintf("/api/app/v1/readings/%d/spread-choices", id), nil); !strings.Contains(msg, "请先把问题说清楚") {
		t.Fatalf("spread before question: %s", msg)
	}

	resumed := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"type": "tarotist", "tarotist_slug": "mingxu",
	})
	if asID(resumed["id"]) != id || resumed["resumed"] != true {
		t.Fatalf("resume: %#v", resumed)
	}

	vague := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/talk", id), map[string]any{"text": "感情"})
	if vague["continue"] != "talk" || strings.TrimSpace(fmt.Sprint(vague["question"])) != "" {
		t.Fatalf("clarify: %#v", vague)
	}
	if asID(vague["clarify_rounds"]) != 1 {
		t.Fatalf("clarify rounds: %#v", vague)
	}

	confirmed := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/talk", id), map[string]any{"text": "这段关系要不要继续"})
	if confirmed["continue"] != "spread" || confirmed["question"] != "这段关系要不要继续" {
		t.Fatalf("confirm: %#v", confirmed)
	}

	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", id), map[string]any{"spread_id": spreadID})
	done := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/interpret", id), map[string]any{
		"spread_id": spreadID,
		"cards": []any{
			map[string]any{"name": "愚者", "orientation": "upright"},
			map[string]any{"name": "魔术师", "orientation": "reversed"},
			map[string]any{"name": "女祭司", "orientation": "upright"},
		},
	})
	if done["status"] != "COMPLETED" {
		t.Fatalf("interpret: %#v", done)
	}
	if msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/followups", id), map[string]any{"text": "再接一句", "continuation": true}); !strings.Contains(msg, "不能追问") {
		t.Fatalf("trial followup: %s", msg)
	}
	detail := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", id))
	if hasFollowupSuggestion(detail["messages"]) {
		t.Fatalf("trial suggestions: %#v", detail["messages"])
	}

	setMember(t, store, uid, "month")
	setDiamondCost(t, store, 1)
	setQuota(t, store, uid, 20)
	paid := finishTarotistReading(t, ts, token, spreadID, "mingxu", "他为什么不回我")
	paidID := asID(paid["id"])
	paidDetail := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", paidID))
	if !hasFollowupSuggestion(paidDetail["messages"]) {
		t.Fatalf("member suggestions: %#v", paidDetail["messages"])
	}
	again := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/followups", paidID), map[string]any{"text": "我现在最该先确认什么", "continuation": true})
	var answerCount int
	deadline := time.Now().Add(8 * time.Second)
	for {
		if err := store.QueryRow(t.Context(), `SELECT count(*) FROM reading_messages WHERE reading_id=$1 AND role='assistant' AND COALESCE(style,'') NOT IN ('session','followup','redraw') AND turn_id=(SELECT turn_id FROM reading_messages WHERE reading_id=$1 AND role='user' AND content=$2 ORDER BY turn_id DESC LIMIT 1)`, paidID, "我现在最该先确认什么").Scan(&answerCount); err != nil {
			t.Fatal(err)
		}
		if answerCount > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if answerCount != 1 {
		t.Fatalf("tarotist followup should be 1 bubble, got %d %#v", answerCount, again["messages"])
	}

	var sessionTokens, suggestTokens int
	_ = store.QueryRow(t.Context(), `SELECT count(*) FROM ai_usages WHERE reading_id=$1 AND kind='tarotist_session'`, paidID).Scan(&sessionTokens)
	_ = store.QueryRow(t.Context(), `SELECT count(*) FROM ai_usages WHERE reading_id=$1 AND kind='tarotist_suggest'`, paidID).Scan(&suggestTokens)
	if sessionTokens == 0 || suggestTokens == 0 {
		t.Fatalf("token usage session=%d suggest=%d", sessionTokens, suggestTokens)
	}
}

func hasFollowupSuggestion(raw any) bool {
	messages, _ := raw.([]any)
	for _, item := range messages {
		row, _ := item.(map[string]any)
		if row["kind"] == "suggestion" && row["style"] == "followup" {
			return true
		}
	}
	return false
}
