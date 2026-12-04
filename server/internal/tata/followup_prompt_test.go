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
	if !strings.Contains(system, "不是补抽理由") || !strings.Contains(system, followupRedrawLimitText()) {
		t.Fatalf("system missing redraw gate")
	}
	if strings.Contains(system, "出生日期") {
		t.Fatal("followup system mentions birth data")
	}
}

func followupRedrawLimitText() string {
	return "一次只建议一张"
}
