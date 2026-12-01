package tata

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const questionSuggestAITimeout = 8 * time.Second

func (a *App) aiDetectReason(ctx context.Context, question string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, questionSuggestAITimeout)
	defer cancel()
	ctx = mergeAIBill(ctx, aiBill{Kind: "detect"})
	_, _, text, err := a.runEino(ctx, "detect", question)
	text = strings.TrimSpace(text)
	if err != nil || text == "" {
		return "", false
	}
	return text, true
}

func (a *App) aiRewriteSuggestions(ctx context.Context, question string) ([]presetRow, bool) {
	ctx, cancel := context.WithTimeout(ctx, questionSuggestAITimeout)
	defer cancel()
	ctx = mergeAIBill(ctx, aiBill{Kind: "rewrite"})
	_, _, text, err := a.runEino(ctx, "rewrite", question)
	if err != nil {
		return nil, false
	}
	picked := parseRewriteSuggestions(text)
	if len(picked) == 0 {
		return nil, false
	}
	return picked, true
}

func parseRewriteSuggestions(raw string) []presetRow {
	const want = 3
	out := make([]presetRow, 0, want)
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeftFunc(line, func(r rune) bool {
			return unicode.IsDigit(r) || r == '.' || r == '、' || r == ')' || r == '）' || r == '-' || r == '•' || r == '*' || unicode.IsSpace(r)
		})
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "「」\"'")
		if line == "" || utf8.RuneCountInString(line) < 4 || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, presetRow{body: line, category: "建议改写"})
		if len(out) >= want {
			break
		}
	}
	return out
}
