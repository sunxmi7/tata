package tata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// DemoHold delays the local demo model so tests can prove a single in-flight generation.
var DemoHold atomic.Int64

func chatURL(base string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

func callChat(ctx context.Context, baseURL, apiKey, model, prompt string, timeoutSec *int) (string, error) {
	timeout := 30 * time.Second
	if timeoutSec != nil && *timeoutSec > 0 {
		timeout = time.Duration(*timeoutSec) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{{
			"role": "user", "content": prompt,
		}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatURL(baseURL), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return "", biz("供应商调用失败")
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Choices) == 0 {
		return "", biz("供应商返回无法解析")
	}
	return parsed.Choices[0].Message.Content, nil
}

func (a *App) demoOpenAI(w http.ResponseWriter, r *http.Request) {
	if d := time.Duration(DemoHold.Load()); d > 0 {
		time.Sleep(d)
	}
	var req struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	content := ""
	joined := ""
	promptRunes := 0
	for _, msg := range req.Messages {
		promptRunes += utf8.RuneCountInString(msg.Content)
		content = msg.Content
		joined += msg.Content + "\n"
	}
	lang := parseOutputLang(joined)
	reply := demoInterpretReply(lang, content)
	if structured, ok := demoYearlyReply(content); ok {
		reply = demoYearlyForLang(structured, lang)
	}
	if detectJSON, ok := demoDetectReply(req.Messages, lang); ok {
		reply = detectJSON
	}
	if quote, ok := demoMonthlyQuote(joined, lang); ok {
		reply = quote
	}
	if letter, ok := demoTimeLetterReply(joined); ok {
		reply = letter
	}
	usage := demoUsage(promptRunes, utf8.RuneCountInString(reply))
	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for _, piece := range chunkRunes(reply, 24) {
			evt := map[string]any{
				"object":  "chat.completion.chunk",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": piece}}},
			}
			b, _ := json.Marshal(evt)
			fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
		}
		usageEvt := map[string]any{
			"object":  "chat.completion.chunk",
			"choices": []any{},
			"usage":   usage,
		}
		b, _ := json.Marshal(usageEvt)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": reply}}},
		"usage":   usage,
	})
}

func demoInterpretReply(lang, content string) string {
	switch modelWriteLang(lang) {
	case "en":
		return "Demo reading. The cards stay fixed; this text only interprets them."
	case "ja":
		return "デモ解読。カードは固定されたまま、ここでは解釈だけを行う。"
	case "ko":
		return "데모 해석. 카드는 고정되어 있고, 여기서는 해석만 한다."
	default:
		return "【演示解读】牌面由业务固定，这里只解读，不改牌。\n" + content
	}
}

func demoTimeLetterReply(prompt string) (string, bool) {
	if !strings.Contains(prompt, "任务：时光胶囊") && !strings.Contains(prompt, "任务：时光来信") {
		return "", false
	}
	return `{"title":"亲爱的我","paragraphs":["这是封存时写下的演示来信。","牌面保持固定，到期后再拆开阅读。"]}`, true
}

func demoMonthlyQuote(prompt, lang string) (string, bool) {
	if !strings.Contains(prompt, "月度寄语") && !strings.Contains(prompt, "monthly-quote") && !strings.Contains(prompt, "写一句寄语") {
		return "", false
	}
	switch modelWriteLang(lang) {
	case "en":
		return "Say what you need clearly, then decide the next step.", true
	case "ja":
		return "必要なことをはっきり伝えてから、次の一歩を決めてください。", true
	case "ko":
		return "필요한 말을 분명히 한 뒤에 다음 걸음을 정하세요.", true
	default:
		return "把需要说清楚，再决定下一步该怎么走。", true
	}
}

func demoYearlyForLang(raw, lang string) string {
	if modelWriteLang(lang) == "zh-Hans" || lang == "zh-Hant" {
		if lang == "zh-Hant" {
			return toTraditional(raw)
		}
		return raw
	}
	// Keep JSON keys and season enums. Replace the demo Chinese sentences with a short target-language line.
	repl := map[string]string{}
	switch modelWriteLang(lang) {
	case "en":
		repl = map[string]string{
			"在变化中，找到平衡":               "Find balance in the change",
			"这一年宜在观察与选择之间，慢慢看清自己的方向。": "This year, watch and choose, and let your direction come into view.",
			"平衡": "Balance", "成长": "Growth", "新生": "Renewal",
			"稳住节奏，看下一步": "Keep the pace and look ahead",
			"深耕积累，稳步成长": "Build steadily and grow",
			"事业上的进展取决于能不能把已有方法用熟，而不是再接更多新任务。": "Progress at work depends on using what you already know, not taking on more new tasks.",
			"定下能开始的方向": "Set a direction you can start",
			"先确认这一季真正要推进的一件事，再投入时间。": "First confirm the one thing this season should move, then give it time.",
			"写给这一年的你":  "For you, this year",
			"把力气用在进行中": "Put the effort into what is already moving",
			"看看成果后再调整": "Look at the results, then adjust",
			"把这一年慢慢收束": "Let this year close slowly",
			"这一年先看清已经松动的部分，再决定把力气放在哪里。":         "See what has already loosened this year, then decide where to put the effort.",
			"这一年宜先看清现状再决定下一步值得留意机会也不要忽略还不稳定的部分": "This year, see the situation first, then decide the next step. Watch the openings, and do not ignore what is still unsettled.",
		}
	case "ja":
		repl = map[string]string{
			"在变化中，找到平衡":               "変化のなかで均衡を見つける",
			"这一年宜在观察与选择之间，慢慢看清自己的方向。": "この一年は、観察と選択のあいだで、自分の方向をゆっくり見極めていく。",
			"平衡": "均衡", "成长": "成長", "新生": "新生",
			"稳住节奏，看下一步": "リズムを保ち、次を見る",
			"深耕积累，稳步成长": "積み重ねて、着実に育つ",
			"事业上的进展取决于能不能把已有方法用熟，而不是再接更多新任务。": "仕事の進みは、今あるやり方を使いこなせるかで決まり、新しい仕事を増やすことではない。",
			"定下能开始的方向": "始められる方向を決める",
			"先确认这一季真正要推进的一件事，再投入时间。": "この季節に本当に進める一件を先に確かめ、それから時間を使う。",
			"写给这一年的你":  "この一年のあなたへ",
			"把力气用在进行中": "進行中のことに力を使う",
			"看看成果后再调整": "成果を見てから整える",
			"把这一年慢慢收束": "この一年をゆっくり収める",
			"这一年先看清已经松动的部分，再决定把力气放在哪里。":         "この一年は、すでに緩んだところを先に見て、力を置く場所を決める。",
			"这一年宜先看清现状再决定下一步值得留意机会也不要忽略还不稳定的部分": "この一年は現状を先に見てから次を決める。機会に目を向け、まだ不安定な部分も見落とさない。",
		}
	case "ko":
		repl = map[string]string{
			"在变化中，找到平衡":               "변화 속에서 균형을 찾다",
			"这一年宜在观察与选择之间，慢慢看清自己的方向。": "올해는 관찰과 선택 사이에서 자신의 방향을 천천히 분명히 하면 좋다.",
			"平衡": "균형", "成长": "성장", "新生": "새로움",
			"稳住节奏，看下一步": "리듬을 지키고 다음을 보다",
			"深耕积累，稳步成长": "쌓아 가며 차분히 성장하다",
			"事业上的进展取决于能不能把已有方法用熟，而不是再接更多新任务。": "일의 진전은 이미 아는 방법을 익숙하게 쓰는지에 달려 있고, 새 일을 더 받는 데 있지 않다.",
			"定下能开始的方向": "시작할 수 있는 방향을 정하다",
			"先确认这一季真正要推进的一件事，再投入时间。": "이번 계절에 정말 밀어야 할 한 가지를 먼저 확인한 뒤 시간을 쓰다.",
			"写给这一年的你":  "올해의 당신에게",
			"把力气用在进行中": "이미 진행 중인 일에 힘을 쓰다",
			"看看成果后再调整": "결과를 본 뒤 조정하다",
			"把这一年慢慢收束": "올해를 천천히 마무리하다",
			"这一年先看清已经松动的部分，再决定把力气放在哪里。":         "올해는 이미 느슨해진 부분을 먼저 보고, 힘을 둘 곳을 정한다.",
			"这一年宜先看清现状再决定下一步值得留意机会也不要忽略还不稳定的部分": "올해는 먼저 상황을 보고 다음을 정한다. 기회를 살피고, 아직 불안정한 부분도 놓치지 않는다.",
		}
	}
	keys := make([]string, 0, len(repl))
	for zh := range repl {
		keys = append(keys, zh)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	var doc any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		out := raw
		for _, zh := range keys {
			out = strings.ReplaceAll(out, zh, repl[zh])
		}
		return out
	}
	doc = rewriteDemoYearlyValue(doc, "", keys, repl, modelWriteLang(lang))
	out, err := json.Marshal(doc)
	if err != nil {
		return raw
	}
	return string(out)
}

func rewriteDemoYearlyValue(v any, key string, keys []string, repl map[string]string, lang string) any {
	switch item := v.(type) {
	case map[string]any:
		for k, child := range item {
			item[k] = rewriteDemoYearlyValue(child, k, keys, repl, lang)
		}
		return item
	case []any:
		for i, child := range item {
			item[i] = rewriteDemoYearlyValue(child, key, keys, repl, lang)
		}
		return item
	case string:
		if key == "season" {
			return item
		}
		out := item
		for _, zh := range keys {
			out = strings.ReplaceAll(out, zh, repl[zh])
		}
		if !hasHan(out) {
			return out
		}
		parts := strings.Split(out, "\n\n")
		for i, part := range parts {
			if hasHan(part) {
				parts[i] = demoYearlyPad(lang)
			}
		}
		return strings.Join(parts, "\n\n")
	default:
		return v
	}
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func demoYearlyPad(lang string) string {
	switch lang {
	case "ja":
		return "この一年は現状を先に見てから次を決める。機会に目を向け、まだ不安定な部分も見落とさない。"
	case "ko":
		return "올해는 먼저 상황을 보고 다음을 정한다. 기회를 살피고, 아직 불안정한 부분도 놓치지 않는다."
	default:
		return "This year, see the situation first, then decide the next step. Watch the openings, and do not ignore what is still unsettled."
	}
}

func demoDetectReply(messages []struct {
	Content string `json:"content"`
}, lang string) (string, bool) {
	hit := false
	question := ""
	joined := ""
	for _, msg := range messages {
		joined += msg.Content + "\n"
		if strings.Contains(msg.Content, "I13A") && strings.Contains(msg.Content, "rewrites") {
			hit = true
		}
		question = msg.Content
	}
	if !hit {
		return "", false
	}
	if lang == "" || lang == defaultAppLanguage {
		lang = parseOutputLang(joined)
	}
	kind, scene, intent := "broad", "life", ""
	rewrites := demoDetectRewrites(lang)
	reason := demoDetectReason(lang, false)
	switch {
	case strings.Contains(question, "工作") || strings.Contains(question, "事业") || strings.Contains(strings.ToLower(question), "job") || strings.Contains(strings.ToLower(question), "work"):
		kind, scene, intent = "specific", "career", "I04A"
		rewrites = nil
		reason = demoDetectReason(lang, true)
	case strings.Contains(question, "感情") || strings.Contains(question, "恋爱"):
		kind, scene, intent = "specific", "relationship", "I13A"
		rewrites = nil
		reason = demoDetectReason(lang, true)
	}
	body, err := json.Marshal(map[string]any{
		"kind": kind, "scene": scene, "intent": intent, "reason": reason, "rewrites": rewrites,
	})
	if err != nil {
		return "", false
	}
	return string(body), true
}

func demoDetectReason(lang string, specific bool) string {
	switch modelWriteLang(lang) {
	case "en":
		if specific {
			return "This question is clear enough to continue."
		}
		return "This question is still broad. A more specific ask will help."
	case "ja":
		if specific {
			return "この質問はこのまま続けられます。"
		}
		return "この質問はまだ広いので、もう少し具体的にするとよい。"
	case "ko":
		if specific {
			return "이 질문은 그대로 이어가도 됩니다."
		}
		return "이 질문은 아직 넓습니다. 더 구체적으로 물으면 좋습니다."
	default:
		if specific {
			return "模型判断这句可以继续问。"
		}
		return "模型判断这句还比较宽，可以问得更具体。"
	}
}

func demoDetectRewrites(lang string) []string {
	switch modelWriteLang(lang) {
	case "en":
		return []string{
			"What one thing should I watch most in the next month?",
			"What do I most need to do about this now?",
			"If I can ask only one result, which one should it be?",
		}
	case "ja":
		return []string{
			"これから一か月、いちばん見るべきことは何ですか？",
			"この件で、今いちばん必要な行動は何ですか？",
			"結果を一つだけ聞くなら、何を聞けばよいですか？",
		}
	case "ko":
		return []string{
			"앞으로 한 달, 가장 살펴야 할 한 가지는 무엇인가요?",
			"이 일에서 지금 가장 필요한 행동은 무엇인가요?",
			"결과 하나만 묻는다면 무엇을 물어야 하나요?",
		}
	default:
		return []string{
			"接下来一个月我最该关注哪一件事？",
			"这件事现在最需要我做什么？",
			"如果只问一个结果，我该问哪一个？",
		}
	}
}

// demoUsage 按字符数造一份供应商 usage，让演示供应商也能走出记 token 的路径。
// cached 取输入的五分之一，对应缓存命中更便宜的那一部分。
func demoUsage(promptRunes, completionRunes int) map[string]any {
	if promptRunes < 1 {
		promptRunes = 1
	}
	if completionRunes < 1 {
		completionRunes = 1
	}
	return map[string]any{
		"prompt_tokens":             promptRunes,
		"completion_tokens":         completionRunes,
		"total_tokens":              promptRunes + completionRunes,
		"prompt_tokens_details":     map[string]any{"cached_tokens": promptRunes / 5},
		"completion_tokens_details": map[string]any{"reasoning_tokens": 0},
	}
}

// chunkRunes 把文本按 rune 切成每段至多 n 个字符，供演示流式分片下发。
func chunkRunes(s string, n int) []string {
	runes := []rune(s)
	var out []string
	for i := 0; i < len(runes); i += n {
		end := i + n
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[i:end]))
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}
