package tata

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDetectQuestionKinds(t *testing.T) {
	cases := []struct {
		q    string
		kind questionKind
	}{
		{"", questionInvalid},
		{"！！！", questionInvalid},
		{"12345", questionInvalid},
		{"啊啊啊啊啊", questionInvalid},
		{"我应该接受这份工作吗？", questionSpecific},
		{"他现在对我是什么感觉？", questionSpecific},
		{"这次考试能顺利通过吗？", questionSpecific},
		{"我接下来三个月会有新的工作机会吗？", questionSpecific},
		{"接下来三个月，我的财务状况会有什么变化？", questionSpecific},
		{"我最近的学习状态怎么样？", questionSpecific},
		{"我最近的工作怎么样？", questionSpecific},
		{"工作", questionBroad},
		{"我想问11月份的运势", questionBroad},
		{"最近运势如何", questionBroad},
		{"我和男朋友最近总吵架，还要不要继续", questionSpecific},
	}
	for _, tc := range cases {
		got := detectQuestion(tc.q)
		if got.Kind != tc.kind {
			t.Fatalf("%q: kind=%s want %s text=%s", tc.q, got.Kind, tc.kind, got.DetectText)
		}
		if got.DetectText == "" {
			t.Fatalf("%q: empty detect text", tc.q)
		}
	}
	broad := detectQuestion("我想问11月份的运势")
	if broad.TimeScope == "" || len(broad.Scenes) == 0 || broad.Scenes[0] != "life" {
		t.Fatalf("time/scenes: %+v", broad)
	}
	if broad.DetectText == "你的问题涉及的范围比较广，明确你最关注的方向，可以帮助解读更聚焦，也更容易获得具体的建议。" {
		t.Fatalf("broad detect text stayed generic: %s", broad.DetectText)
	}

	careerFortune := detectQuestion("最近事业运势")
	if careerFortune.Kind != questionBroad || len(careerFortune.Scenes) != 1 || careerFortune.Scenes[0] != "career" {
		t.Fatalf("career+运势 should stay career-only: %+v", careerFortune)
	}
	loveSmooth := detectQuestion("感情会顺利吗")
	if loveSmooth.Kind != questionSpecific || len(loveSmooth.Scenes) != 1 || loveSmooth.Scenes[0] != "relationship" {
		t.Fatalf("感情+顺利 should not add career: %+v", loveSmooth)
	}
	if exploreThemeToScene("career") != "career" || exploreThemeToScene("yes_or_no") != "" {
		t.Fatalf("explore theme mapping")
	}
	intent, structure, dual := inferIntentStructure("接下来三个月，我的财务状况会有什么变化？")
	if intent != "I04A" || structure != "S02" || dual {
		t.Fatalf("finance trend intent: %s %s dual=%v", intent, structure, dual)
	}
	step, stepStructure, _ := inferIntentStructure("如果我主动迈出一步，事情会有什么变化？")
	if step != "I04A" || stepStructure != "S02" {
		t.Fatalf("change without 接下来: %s %s", step, stepStructure)
	}
}

func TestQuestionBanksAreSpecific(t *testing.T) {
	for _, item := range loadSeedContent().Questions {
		if !isSpecificQuestion(item.Body) {
			t.Errorf("preset %s should be specific: %s", item.QuestionID, item.Body)
		}
	}
	for _, spread := range prdExploreSpreads() {
		for _, q := range splitQuestions(spread.Questions) {
			if !isSpecificQuestion(q) {
				t.Errorf("%s/%s should be specific: %s", spread.Key, spread.Name, q)
			}
		}
	}
	for _, q := range []string{"工作", "我想问11月份的运势", "最近事业运势", "最近运势如何", "最近怎么样"} {
		if isSpecificQuestion(q) {
			t.Errorf("%s should stay broad", q)
		}
	}
}

func withoutDetectBinding(t *testing.T, store *Store) {
	t.Helper()
	if _, err := store.Exec(t.Context(), `DELETE FROM bindings WHERE task='detect'`); err != nil {
		t.Fatal(err)
	}
}

func TestQuestionNeedsModel(t *testing.T) {
	needs := func(q string) bool {
		det := detectQuestion(q)
		intent := ""
		if det.Kind == questionSpecific {
			intent, _, _ = inferIntentStructure(det.Normalized)
		}
		return questionNeedsModel(det.Normalized, det, intent)
	}
	if needs("！！！") || needs("我应该接受这份工作吗？") || needs("要不要换工作") || needs("最近事业运势") {
		t.Fatal("confident local judgments should stay local")
	}
	if !needs("我最近的工作怎么样？") || !needs("最近运势如何") || !needs("工作和感情怎么办") {
		t.Fatal("uncertain questions should ask the model")
	}
}

func TestParseAIDetect(t *testing.T) {
	got, ok := parseAIDetect("```json\n{\"kind\":\"specific\",\"scene\":\"事业\",\"intent\":\"i04a\",\"reason\":\"可以问走向。\",\"rewrites\":[]}\n```")
	if !ok || got.Kind != "specific" || got.Scene != "career" || got.Intent != "I04A" || got.Structure != "S02" {
		t.Fatalf("%v %#v", ok, got)
	}
	if _, ok := parseAIDetect("需要修改"); ok {
		t.Fatal("prose is not a detection result")
	}
	if _, ok := parseAIDetect(`{"kind":"maybe","scene":"career"}`); ok {
		t.Fatal("unknown kind should be dropped")
	}
}

func TestQuestionSuggestionsVaryByInput(t *testing.T) {
	store, ts := newMergeServer(t)
	withoutDetectBinding(t, store)

	invalid := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{"question": "！！！"})
	invalidMsgs := messageList(t, invalid)
	if len(invalidMsgs) != 1 || invalidMsgs[0]["style"] != "detect" {
		t.Fatalf("invalid messages: %#v", invalidMsgs)
	}
	if text, _ := invalidMsgs[0]["text"].(string); !strings.Contains(text, "看不出你想问什么") {
		t.Fatalf("invalid detect: %#v", invalidMsgs[0])
	}
	if invalid["reading_id"] != nil {
		t.Fatalf("guest detect should not create reading: %#v", invalid)
	}

	token, uid := registerUser(t, ts, store, "detecthist")
	handDetect := create(t, ts, token, "/api/app/v1/question-suggestions", map[string]any{"question": "我应该接受这份工作吗？"})
	rid := asID(handDetect["reading_id"])
	if rid <= 0 || handDetect["continue"] != "detect" {
		t.Fatalf("logged-in detect reading: %#v", handDetect)
	}
	var listed int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM readings WHERE id=$1 AND user_id=$2 AND skip_detect=false AND status='QUESTION_CREATED'`, rid, uid).Scan(&listed); err != nil || listed != 1 {
		t.Fatalf("detect reading not in history store: listed=%d err=%v", listed, err)
	}
	hist := listOne(t, ts, token, "/api/app/v1/readings?limit=10")
	items, _ := hist["items"].([]any)
	found := false
	for _, raw := range items {
		item := raw.(map[string]any)
		if asID(item["id"]) == rid {
			found = true
			if item["continue"] != "detect" || item["question"] != "我应该接受这份工作吗？" {
				t.Fatalf("history detect item: %#v", item)
			}
		}
	}
	if !found {
		t.Fatalf("detect reading missing from GET /readings: %#v", hist)
	}

	// Confirm after detect: POST /readings reuses the detect draft (same id) and marks detect done.
	finalQ := "我该不该接受这份新工作？"
	created := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": finalQ, "type": "normal"})
	if asID(created["id"]) != rid {
		t.Fatalf("create after detect should reuse draft: detect=%d create=%v", rid, created["id"])
	}
	if created["question"] != finalQ || created["continue"] != "spread" || created["skip_detect"] != true {
		t.Fatalf("reused create payload: %#v", created)
	}
	if created["stage"] != "pending_spread" {
		t.Fatalf("confirm should resume at spread: %#v", created)
	}
	var nOpen int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM readings WHERE user_id=$1 AND type='normal' AND skip_detect=false AND status='QUESTION_CREATED' AND deleted_at IS NULL`, uid).Scan(&nOpen); err != nil || nOpen != 0 {
		t.Fatalf("expected no open detect draft after confirm, got %d err=%v", nOpen, err)
	}

	specific := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{"question": "我应该接受这份工作吗？"})
	specificMsgs := messageList(t, specific)
	if len(specificMsgs) == 0 || specificMsgs[0]["style"] != "detect" {
		t.Fatalf("specific messages: %#v", specificMsgs)
	}
	if text, _ := specificMsgs[0]["text"].(string); text != "你的问题已经足够具体，可以直接进入选阵占卜。" {
		t.Fatalf("specific detect: %#v", specificMsgs[0])
	}

	love := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{"question": "我和他最近怎么样？"})
	career := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{"question": "我最近的工作怎么样？"})
	careerYesNo := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{"question": "最近的事业会顺利吗"})
	loveRec := recommendTexts(t, love)
	careerRec := recommendTexts(t, career)
	if len(loveRec) == 0 || len(careerRec) == 0 {
		t.Fatalf("missing recommendations love=%v career=%v", loveRec, careerRec)
	}
	if sameStringSlice(loveRec, careerRec) {
		t.Fatalf("recommendations identical across topics: %v", loveRec)
	}
	for _, text := range careerRec {
		if strings.Contains(text, "感情") || strings.Contains(text, "关系") || strings.Contains(text, "TA") {
			t.Fatalf("career recommendations crossed into relationship: %v", careerRec)
		}
	}
	for _, text := range loveRec {
		if strings.Contains(text, "工作") || strings.Contains(text, "事业") || strings.Contains(text, "职业") {
			t.Fatalf("love recommendations crossed into career: %v", loveRec)
		}
	}
	// Yes/no career asks stay specific, and still return career-only recommendations.
	if careerYesNoKind := detectQuestion("最近的事业会顺利吗"); careerYesNoKind.Kind != questionSpecific || len(careerYesNoKind.Scenes) == 0 || careerYesNoKind.Scenes[0] != "career" {
		t.Fatalf("career yes/no detect: %+v", careerYesNoKind)
	}
	yesNoRec := recommendTexts(t, careerYesNo)
	if len(yesNoRec) == 0 {
		t.Fatalf("specific career yes/no should still recommend: %#v", careerYesNo)
	}
	for _, text := range yesNoRec {
		if strings.Contains(text, "感情") || strings.Contains(text, "关系") || strings.Contains(text, "TA") {
			t.Fatalf("specific career recommendations crossed into relationship: %v", yesNoRec)
		}
	}

	// Explore only blocks gibberish. A readable question is accepted and not rewritten for being broad.
	locked := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{
		"question": "我和他最近怎么样？", "theme_key": "career",
	})
	if len(recommendTexts(t, locked)) != 0 {
		t.Fatalf("explore should not rewrite a readable question: %#v", locked)
	}
	if status := detectStatus(t, locked); status != string(questionSpecific) {
		t.Fatalf("explore detect status: %s", status)
	}
	wide := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{
		"question": "最近怎么样", "theme_key": "yes_or_no",
	})
	if status := detectStatus(t, wide); status != string(questionSpecific) {
		t.Fatalf("explore should not mark a readable question broad: %s", status)
	}
	gibberish := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{
		"question": "！！！", "theme_key": "yes_or_no",
	})
	if status := detectStatus(t, gibberish); status != string(questionInvalid) {
		t.Fatalf("explore gibberish status: %s", status)
	}
	if msg, _ := call(t, ts, "", http.MethodPost, "/api/app/v1/question-suggestions", map[string]any{
		"question": "最近怎么样", "theme_key": "nope",
	}); msg != "探索主题不存在" {
		t.Fatalf("bad theme_key: %s", msg)
	}

	timed := create(t, ts, "", "/api/app/v1/question-suggestions", map[string]any{"question": "我想问11月份的运势"})
	timedRec := recommendTexts(t, timed)
	if len(timedRec) == 0 {
		t.Fatalf("timed recommendations: %v", timedRec)
	}
	keptTime := false
	for _, text := range timedRec {
		if strings.Contains(text, "11月") {
			keptTime = true
		}
		if strings.Contains(text, "感情") || strings.Contains(text, "关系") || strings.Contains(text, "TA") {
			t.Fatalf("generic fortune timed ask should not pad relationship: %v", timedRec)
		}
	}
	if !keptTime {
		t.Fatalf("time scope lost: %v", timedRec)
	}
}

func TestUncertainQuestionUsesDetectModel(t *testing.T) {
	store, ts := newMergeServer(t)
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": "检测演示", "base_url": ts.URL + "/demo/openai/v1", "api_key": "demo", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/detect", map[string]any{"vendor_id": vendor["id"], "model": "demo"})
	token, _ := registerUser(t, ts, store, "aidetect")

	unsure := create(t, ts, token, "/api/app/v1/question-suggestions", map[string]any{"question": "我最近的工作怎么样？"})
	if text := detectTextOf(t, unsure); text != "模型判断这句可以继续问。" || detectStatus(t, unsure) != string(questionSpecific) {
		t.Fatalf("model detect: %#v", messageList(t, unsure))
	}
	rid := asID(unsure["reading_id"])
	rec := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", rid), map[string]any{})
	if rec["main_intent"] != "I04A" || rec["main_structure"] != "S02" || rec["match_status"] != matchStatusMatched || rec["model_called"] != true {
		t.Fatalf("model intent should drive spread match: %#v", rec)
	}
	again := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", rid), map[string]any{})
	if again["main_intent"] != "I04A" || again["model_called"] != true {
		t.Fatalf("saved snapshot should reuse the model result: %#v", again)
	}

	broad := create(t, ts, token, "/api/app/v1/question-suggestions", map[string]any{"question": "最近运势如何"})
	if detectStatus(t, broad) != string(questionBroad) {
		t.Fatalf("broad status: %#v", messageList(t, broad))
	}
	found := false
	for _, text := range recommendTexts(t, broad) {
		if text == "接下来一个月我最该关注哪一件事？" {
			found = true
		}
	}
	if !found {
		t.Fatalf("model rewrites missing: %#v", recommendTexts(t, broad))
	}

	sure := create(t, ts, token, "/api/app/v1/question-suggestions", map[string]any{"question": "我应该接受这份工作吗？"})
	if text := detectTextOf(t, sure); text != "你的问题已经足够具体，可以直接进入选阵占卜。" {
		t.Fatalf("confident question should stay local: %s", text)
	}
}

func detectTextOf(t *testing.T, payload map[string]any) string {
	t.Helper()
	for _, item := range messageList(t, payload) {
		if item["style"] == "detect" {
			text, _ := item["text"].(string)
			return text
		}
	}
	t.Fatalf("detect message missing: %#v", payload)
	return ""
}

func TestParseRewriteSuggestions(t *testing.T) {
	got := parseRewriteSuggestions("1. 最近工作还顺利吗？\n2. 我该不该换工作？\n- 这份工作还要坚持吗？\n杂音")
	if len(got) != 3 || got[0].body != "最近工作还顺利吗？" || got[2].body != "这份工作还要坚持吗？" {
		t.Fatalf("%#v", got)
	}
}

func detectStatus(t *testing.T, payload map[string]any) string {
	t.Helper()
	for _, item := range messageList(t, payload) {
		if item["style"] == "detect" {
			status, _ := item["detection_status"].(string)
			return status
		}
	}
	t.Fatalf("detect message missing: %#v", payload)
	return ""
}

func recommendTexts(t *testing.T, payload map[string]any) []string {
	t.Helper()
	for _, item := range messageList(t, payload) {
		if item["style"] != "recommend" {
			continue
		}
		opts, _ := item["options"].([]any)
		out := make([]string, 0, len(opts))
		for _, raw := range opts {
			out = append(out, raw.(map[string]any)["text"].(string))
		}
		return out
	}
	return nil
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
