package readingflow

import "strings"

// leakPrefixes are work-note openings that must never reach the user (interpret-rules §六).
var leakPrefixes = []string{
	"以下仅根据给定牌面",
	"不修改牌面、不修改牌位",
	"不修改牌面",
	"以下将结合过去、现在、未来",
	"首先分析第一张牌",
	"通过以上分析可以得出",
	"我将根据系统提供的信息",
	"本次解读遵循以下规则",
	"系统提示词",
	"开发者指令",
	"好的，我将为你解读",
	"好的，我来为你解读",
	"根据系统提供的牌面信息",
	"作为塔罗解读助手",
	"Based on the cards provided",
	"I will interpret the cards",
	"Here is the reading",
	"As a tarot reader",
	"According to the system prompt",
	"与えられたカードに基づき",
	"これから鑑定します",
	"システムプロンプト",
	"주어진 카드를 바탕으로",
	"지금부터 해석하겠습니다",
	"시스템 프롬프트",
}

// lengthHintPrefix marks the per-draw length note. It is not a heading: the stripper drops the whole line,
// and the reason check flags it anywhere, because the note is never part of a reading.
const lengthHintPrefix = "篇幅参考（不要写进正文）"

// dropLengthHintLines removes every line carrying the length note, leaving the reading intact.
func dropLengthHintLines(text string) string {
	if !strings.Contains(text, lengthHintPrefix) {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !strings.Contains(line, lengthHintPrefix) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// StripInterpretationLeak removes leading work-note / fence / JSON-shaped prefixes.
// Returns cleaned text; ok=false when nothing usable remains.
func StripInterpretationLeak(text string) (string, bool) {
	trimmed := strings.TrimSpace(dropLengthHintLines(text))
	if trimmed == "" {
		return "", false
	}
	for {
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == "" {
			return "", false
		}
		changed := false
		if strings.HasPrefix(trimmed, "```") {
			if end := strings.Index(trimmed[3:], "```"); end >= 0 {
				trimmed = strings.TrimSpace(trimmed[3+end+3:])
				changed = true
				continue
			}
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			changed = true
			continue
		}
		for _, p := range leakPrefixes {
			if strings.HasPrefix(trimmed, p) {
				rest := strings.TrimSpace(trimmed[len(p):])
				rest = strings.TrimLeft(rest, "：:。；;，,\n\r\t ")
				trimmed = rest
				changed = true
				break
			}
			needle := "\n" + p
			if i := strings.Index(trimmed, needle); i >= 0 && i < 240 {
				trimmed = strings.TrimSpace(trimmed[:i] + trimmed[i+len(needle):])
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, "\"") {
		return "", false
	}
	return trimmed, true
}

// InterpretationLeakReason returns a non-empty reason when output looks like leaked internals.
// Only the opening window is checked for work-note prefixes, to avoid false positives in long body text.
func InterpretationLeakReason(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "empty"
	}
	if strings.Contains(trimmed, lengthHintPrefix) {
		return "internal_instruction_leak"
	}
	head := trimmed
	if rs := []rune(trimmed); len(rs) > 240 {
		head = string(rs[:240])
	}
	for _, p := range leakPrefixes {
		if strings.HasPrefix(head, p) || strings.Contains(head, "\n"+p) {
			return "internal_instruction_leak"
		}
	}
	if strings.HasPrefix(trimmed, "```") {
		return "code_fence"
	}
	if strings.HasPrefix(trimmed, "{") && strings.Contains(head, "\"") {
		return "json_shaped"
	}
	return ""
}
