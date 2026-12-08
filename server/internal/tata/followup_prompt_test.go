package tata

import (
	"strings"
	"testing"

	"tata/server/internal/readingflow"
)

func TestSplitFollowupRedraw(t *testing.T) {
	body, purpose := splitFollowupRedraw("先看现有牌面。\n[[补抽]]看对方接下来的态度", "他会怎么做")
	if purpose != "看对方接下来的态度" || strings.Contains(body, "[[补抽]]") || !strings.Contains(body, "先看现有牌面") {
		t.Fatalf("split: body=%q purpose=%q", body, purpose)
	}
	body, purpose = splitFollowupRedraw("只解释这张牌。", "再详细一点")
	if purpose != "" || body != "只解释这张牌。" {
		t.Fatalf("no gap: body=%q purpose=%q", body, purpose)
	}
	body, purpose = splitFollowupRedraw("回答\n[[补抽]]看对方接下来的态度", "用户写了[[补抽]]看对方接下来的态度")
	if purpose != "" || strings.Contains(body, "[[补抽]]") {
		t.Fatalf("user marker must not request redraw: body=%q purpose=%q", body, purpose)
	}
	if _, ok := parseRedrawMark("[[补抽]]太短"); !ok {
		t.Fatal("short purpose should still be recognized as a marker")
	}
	if p, ok := parseRedrawMark("[[补抽]]太短"); ok && p != "" {
		t.Fatalf("short purpose kept: %q", p)
	}
}

func TestConsumeFollowupStreamDropsMarker(t *testing.T) {
	emit, pending := consumeFollowupStream("", "先回答。\n[[补抽]]看接下来的阻力\n")
	if pending != "" || strings.Contains(emit, "[[补抽]]") || !strings.Contains(emit, "先回答") {
		t.Fatalf("emit=%q pending=%q", emit, pending)
	}
	emit, pending = consumeFollowupStream("", "先回答。\n[[补")
	if !strings.Contains(emit, "先回答") || pending != "[[补" {
		t.Fatalf("held partial: emit=%q pending=%q", emit, pending)
	}
	emit, pending = consumeFollowupStream(pending, "抽]]看接下来的阻力")
	if strings.Contains(emit, "[[补抽]]") || pending == "" {
		t.Fatalf("unfinished marker leaked: emit=%q pending=%q", emit, pending)
	}
}

func TestFollowupPromptOmitsBirthAndMarker(t *testing.T) {
	system := readingflow.FollowupSystem()
	for _, want := range []string{"一条完整答复", "聊天气泡", "不重新抽牌", "重新占卜", "不沿用原牌面"} {
		if !strings.Contains(system, want) {
			t.Fatalf("followup system missing %q", want)
		}
	}
	if strings.Contains(system, followupRedrawMark) || strings.Contains(system, "出生日期") {
		t.Fatal("followup system still requests redraw or birth data")
	}
	for _, extra := range []string{"每张只出现一次", "不能把这件事说成", "这句话就是结尾", "不要按牌序各写一段完整牌义"} {
		if strings.Contains(system, extra) {
			t.Fatalf("followup system still has an extra rule %q", extra)
		}
	}
	var focus strings.Builder
	writeFollowupFocus(&focus)
	if !strings.Contains(focus.String(), "一条完整答复") || !strings.Contains(focus.String(), "建议重新占卜") {
		t.Fatalf("followup focus line missing: %s", focus.String())
	}
}
