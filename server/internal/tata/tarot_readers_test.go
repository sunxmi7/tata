package tata

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestTarotReaderEntryChoiceAndFlow(t *testing.T) {
	store, app, ts := newMergeApp(t)
	rows := list(t, ts, "", "/api/app/v1/tarotists")
	slugs := map[string]int64{}
	for _, row := range rows {
		name, _ := row["name"].(string)
		slug, _ := row["slug"].(string)
		if _, leaked := row["persona"]; leaked || row["banned"] != nil {
			t.Fatalf("public list leaked persona: %#v", row)
		}
		switch name {
		case "知晚", "明序", "隐川", "照野":
			if slug == "" {
				t.Fatalf("missing slug: %#v", row)
			}
			slugs[slug] = asID(row["id"])
		}
	}
	for _, slug := range []string{"zhiwan", "mingxu", "yinchuan", "zhaoye"} {
		if slugs[slug] == 0 {
			t.Fatalf("slug %s missing from %#v", slug, rows)
		}
	}

	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "要不要继续", "type": "tarotist", "tarotist_slug": "zhiwan", "device_id": "handset-tarot-1",
	}); !strings.Contains(msg, "登录") {
		t.Fatalf("anonymous tarotist: %s", msg)
	}

	token, uid := registerUser(t, ts, store, "tarot-reader")
	created := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"question": "这段关系要不要继续", "type": "tarotist", "tarotist_slug": "mingxu",
	})
	if created["type"] != "tarotist" || asID(created["tarotist_id"]) != slugs["mingxu"] {
		t.Fatalf("chosen reader: %#v", created)
	}
	if created["skip_detect"] != true || created["continue"] != "spread" || created["stage"] != "pending_spread" {
		t.Fatalf("tarotist should go to spread after a specific question: %#v", created)
	}
	choices := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread-choices", asID(created["id"])))
	messages, _ := choices["messages"].([]any)
	if len(messages) == 0 {
		t.Fatal("no spread choices")
	}
	msg, _ := messages[0].(map[string]any)
	if _, ok := msg["draw_modes"]; ok {
		t.Fatalf("tarotist spread offered draw modes: %#v", msg)
	}

	if errMsg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/readings", map[string]any{
		"question": "对不上", "type": "tarotist", "tarotist_slug": "zhiwan", "tarotist_id": slugs["yinchuan"],
	}); !strings.Contains(errMsg, "请选择塔罗师") {
		t.Fatalf("mismatched reader: %s", errMsg)
	}

	var zhaoye int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM tarotists WHERE name='照野'`).Scan(&zhaoye); err != nil {
		t.Fatal(err)
	}
	ordinary := app.personaPrompt(t.Context(), &zhaoye, uid, "他为什么不回消息")
	if !strings.Contains(ordinary, "把调侃拉回牌面") || strings.Contains(ordinary, "用户已要求停止调侃") {
		t.Fatalf("照野 ordinary prompt: %s", ordinary)
	}
	if _, err := store.Exec(t.Context(), `UPDATE app_users SET tease_off=true WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	stopped := app.personaPrompt(t.Context(), &zhaoye, uid, "我很悲伤")
	if !strings.Contains(stopped, "用户已要求停止调侃，本次只认真回答。") || !strings.Contains(stopped, "收起调侃") {
		t.Fatalf("照野 stopped prompt: %s", stopped)
	}
	var zhiwan int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM tarotists WHERE name='知晚'`).Scan(&zhiwan); err != nil {
		t.Fatal(err)
	}
	crisis := app.personaPrompt(t.Context(), &zhiwan, uid, "这是危机")
	if !strings.Contains(crisis, "先接住情绪") || !strings.Contains(crisis, "不要用空泛安慰代替牌面") {
		t.Fatalf("知晚 crisis prompt: %s", crisis)
	}
}
