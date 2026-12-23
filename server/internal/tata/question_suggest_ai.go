package tata

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"tata/server/internal/readingflow"
)

const questionSuggestAITimeout = 8 * time.Second

var detectIntentStructure = map[string]string{
	"I01":  "S01",
	"I04A": "S02",
	"I04B": "S02",
	"I05A": "S03",
	"I05B": "S03",
	"I10A": "S04",
	"I11":  "S05",
	"I12B": "S06",
	"I13A": "S06",
}

type aiDetectResult struct {
	Kind      string   `json:"kind"`
	Scene     string   `json:"scene"`
	Intent    string   `json:"intent"`
	Structure string   `json:"structure"`
	Reason    string   `json:"reason"`
	Rewrites  []string `json:"rewrites"`
}

type storedDetectSnapshot struct {
	Question string `json:"question"`
	Lang     string `json:"lang"`
	aiDetectResult
}

// resolveDetect keeps a confident local judgment. When the lexicon is unsure,
// it asks the bound detect model for kind, scene, intent and rewrites.
// A saved snapshot for the same question is reused. Model failure leaves the local result.
// When tokens_per_quota is on, a member detect call settles against the pool;
// members with an empty pool skip the model and keep the local result.
func (a *App) resolveDetect(ctx context.Context, readingID int64, raw, themeKey string) (questionDetectResult, aiDetectResult, bool) {
	det := detectQuestion(raw)
	if strings.TrimSpace(themeKey) != "" {
		return acceptExploreQuestion(det), aiDetectResult{}, false
	}
	intent := ""
	if det.Kind == questionSpecific {
		intent, _, _ = inferIntentStructure(det.Normalized)
	}
	if !questionNeedsModel(det.Normalized, det, intent) {
		return det, aiDetectResult{}, false
	}
	if readingID > 0 {
		if saved, ok := a.loadDetectSnapshot(ctx, readingID, det.Normalized, AppLanguageFromContext(ctx)); ok {
			return applyAIDetect(det, saved), saved, true
		}
	}
	if !a.canCallDetectModel(ctx) {
		return det, aiDetectResult{}, false
	}
	ai, ok := a.aiDetectStructured(ctx, det.Normalized)
	if !ok {
		return det, aiDetectResult{}, false
	}
	if readingID > 0 {
		_ = a.saveDetectSnapshot(ctx, readingID, det.Normalized, AppLanguageFromContext(ctx), ai)
	}
	return applyAIDetect(det, ai), ai, true
}

// canCallDetectModel is false only when token billing is on, the actor is a
// member, and the pool is empty — so we do not spend vendor tokens the user
// cannot pay for. Guests, non-members, and flat-cost mode keep calling.
func (a *App) canCallDetectModel(ctx context.Context) bool {
	bill, _ := ctx.Value(aiBillKey{}).(aiBill)
	if bill.UserID == 0 {
		return true
	}
	if review, err := isReviewUser(ctx, a.Store, bill.UserID); err == nil && review {
		return true
	}
	on, err := tokenBillingOn(ctx, a.Store)
	if err != nil || !on {
		return true
	}
	member, err := hasActiveMembership(ctx, a.Store, bill.UserID)
	if err != nil || !member {
		return true
	}
	if err := expireQuotaLots(ctx, a.Store, bill.UserID); err != nil {
		return false
	}
	bal, err := loadQuotaBalance(ctx, a.Store, bill.UserID)
	if err != nil {
		return false
	}
	return bal > 0
}

func (a *App) aiDetectStructured(ctx context.Context, question string) (aiDetectResult, bool) {
	ctx, cancel := context.WithTimeout(ctx, questionSuggestAITimeout)
	defer cancel()
	bill, _ := ctx.Value(aiBillKey{}).(aiBill)
	extra := aiBill{Kind: "detect"}
	if bill.UserID > 0 && bill.ReadingID > 0 {
		extra.ChargeKey = detectChargeKey()
	}
	ctx = mergeAIBill(ctx, extra)
	_, _, text, err := a.runEinoVars(ctx, "detect", map[string]any{
		"question": question,
		"system":   withOutputLanguage(readingflow.DefaultSystem("detect"), AppLanguageFromContext(ctx)),
	})
	if err != nil {
		return aiDetectResult{}, false
	}
	ai, ok := parseAIDetect(text)
	if !ok {
		return aiDetectResult{}, false
	}
	lang := AppLanguageFromContext(ctx)
	ai.Reason = finalizeGeneratedText(lang, ai.Reason)
	for i, line := range ai.Rewrites {
		ai.Rewrites[i] = finalizeGeneratedText(lang, line)
	}
	return ai, true
}

func parseAIDetect(raw string) (aiDetectResult, bool) {
	raw = strings.TrimSpace(raw)
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return aiDetectResult{}, false
	}
	var parsed aiDetectResult
	if err := json.Unmarshal([]byte(raw[start:end+1]), &parsed); err != nil {
		return aiDetectResult{}, false
	}
	return validateAIDetect(parsed)
}

func validateAIDetect(parsed aiDetectResult) (aiDetectResult, bool) {
	switch questionKind(strings.TrimSpace(parsed.Kind)) {
	case questionSpecific, questionBroad, questionInvalid:
		parsed.Kind = strings.TrimSpace(parsed.Kind)
	default:
		return aiDetectResult{}, false
	}
	parsed.Scene = normalizeDetectScene(parsed.Scene)
	intent := strings.ToUpper(strings.TrimSpace(parsed.Intent))
	if structure, ok := detectIntentStructure[intent]; ok {
		parsed.Intent = intent
		parsed.Structure = structure
	} else {
		parsed.Intent = ""
		parsed.Structure = ""
	}
	parsed.Reason = trimDetectReason(parsed.Reason)
	parsed.Rewrites = cleanDetectRewrites(parsed.Rewrites)
	return parsed, true
}

func normalizeDetectScene(raw string) string {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "relationship", "感情", "恋爱":
		return "relationship"
	case "career", "事业", "工作":
		return "career"
	case "study", "学业", "学习":
		return "study"
	case "growth", "成长":
		return "growth"
	case "social", "人际":
		return "social"
	case "life", "生活":
		return "life"
	default:
		return ""
	}
}

func trimDetectReason(raw string) string {
	raw = strings.Join(strings.Fields(raw), " ")
	runes := []rune(raw)
	if len(runes) > 120 {
		raw = string(runes[:120])
	}
	return strings.TrimSpace(raw)
}

func cleanDetectRewrites(lines []string) []string {
	const want = 3
	out := make([]string, 0, want)
	seen := map[string]bool{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "「」\"'")
		if line == "" || utf8.RuneCountInString(line) < 4 || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
		if len(out) >= want {
			break
		}
	}
	return out
}

func applyAIDetect(det questionDetectResult, ai aiDetectResult) questionDetectResult {
	switch questionKind(ai.Kind) {
	case questionInvalid:
		det.Kind = questionInvalid
		det.Scenes = nil
		if ai.Reason != "" {
			det.DetectText = ai.Reason
		} else {
			det.DetectText = "这个问题还看不出你想问什么。请用一句话写出你关心的事情或选择，再试一次。"
		}
		return det
	case questionBroad:
		det.Kind = questionBroad
	case questionSpecific:
		det.Kind = questionSpecific
	default:
		return det
	}
	if ai.Scene != "" {
		det.Scenes = []string{ai.Scene}
	}
	if ai.Reason != "" {
		det.DetectText = ai.Reason
	} else if det.Kind == questionSpecific {
		det.DetectText = "你的问题已经足够具体，可以直接进入选阵占卜。"
	} else {
		det.DetectText = broadDetectText(det)
	}
	return det
}

func snapFromAI(snap questionMatchSnapshot, ai aiDetectResult) questionMatchSnapshot {
	if ai.Kind == string(questionInvalid) || ai.Kind == string(questionBroad) {
		snap.DetectionStatus = ai.Kind
		snap.MainIntent = ""
		snap.MainStructure = ""
		snap.HasDualOptions = false
		return snap
	}
	snap.DetectionStatus = detectionStatusSpecific
	if ai.Intent != "" {
		snap.MainIntent = ai.Intent
		snap.MainStructure = ai.Structure
		snap.HasDualOptions = ai.Intent == "I11"
	}
	return snap
}

func aiRewriteRows(ai aiDetectResult) []presetRow {
	cat := "建议改写"
	if ai.Scene != "" {
		if title := sceneTitle(ai.Scene); title != "" && title != ai.Scene {
			cat = title
		}
	}
	rows := make([]presetRow, 0, len(ai.Rewrites))
	for _, body := range ai.Rewrites {
		rows = append(rows, presetRow{body: body, category: cat, scene: ai.Scene})
	}
	return rows
}

func (a *App) loadDetectSnapshot(ctx context.Context, readingID int64, question, lang string) (aiDetectResult, bool) {
	var raw string
	if err := a.Store.QueryRow(ctx, `SELECT COALESCE(detect_snapshot,'') FROM readings WHERE id=$1`, readingID).Scan(&raw); err != nil {
		return aiDetectResult{}, false
	}
	if strings.TrimSpace(raw) == "" {
		return aiDetectResult{}, false
	}
	var stored storedDetectSnapshot
	if err := json.Unmarshal([]byte(raw), &stored); err != nil || stored.Question != question {
		return aiDetectResult{}, false
	}
	storedLang := stored.Lang
	if storedLang == "" {
		storedLang = defaultAppLanguage
	}
	if normalizeContentLang(storedLang) != normalizeContentLang(lang) {
		return aiDetectResult{}, false
	}
	return validateAIDetect(stored.aiDetectResult)
}

func (a *App) saveDetectSnapshot(ctx context.Context, readingID int64, question, lang string, ai aiDetectResult) error {
	payload, err := json.Marshal(storedDetectSnapshot{Question: question, Lang: normalizeContentLang(lang), aiDetectResult: ai})
	if err != nil {
		return err
	}
	_, err = a.Store.Exec(ctx, `UPDATE readings SET detect_snapshot=$1 WHERE id=$2`, string(payload), readingID)
	return err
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
