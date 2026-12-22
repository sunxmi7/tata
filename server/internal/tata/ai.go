package tata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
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
	promptRunes := 0
	for _, msg := range req.Messages {
		promptRunes += utf8.RuneCountInString(msg.Content)
		content = msg.Content
	}
	reply := "【演示解读】牌面由业务固定，这里只解读，不改牌。\n" + content
	if structured, ok := demoYearlyReply(content); ok {
		reply = structured
	}
	if structured, ok := demoTarotistSessionReply(content); ok {
		reply = structured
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

// demoUsage 按字符数造一份供应商 usage，让演示供应商也能走出记 token 的路径。
// cached 取输入的五分之一，对应缓存命中更便宜的那一部分。
func demoTarotistSessionReply(content string) (string, bool) {
	name := "知晚"
	switch {
	case strings.Contains(content, "读者：明序"):
		name = "明序"
	case strings.Contains(content, "读者：隐川"):
		name = "隐川"
	case strings.Contains(content, "读者：照野"):
		name = "照野"
	}
	switch {
	case strings.Contains(content, "【塔罗师开场】"):
		switch name {
		case "明序":
			return "先把你想看的事说清楚。你现在最想确认的是什么？", true
		case "隐川":
			return "说你想看的那件事。", true
		case "照野":
			return "别绕。你到底想看什么？", true
		default:
			return "你可以慢慢说。现在最想看清的，是哪一件事？", true
		}
	case strings.Contains(content, "【塔罗师推荐追问】"):
		switch name {
		case "明序":
			return "这件事下一步最该先确认什么？\n哪一个变量最影响这件事？\n如果只做一件事，应该先做什么？", true
		case "隐川":
			return "还缺的那一点是什么？\n这副牌里，哪一张最值得再看？", true
		case "照野":
			return "牌面里最直接的倾向是什么？\n我现在最该停下的是什么？\n接下来一步怎么做才不会绕开问题？", true
		default:
			return "我现在最需要先接住的感受是什么？\n这件事里，我还没看清的事实是什么？\n接下来我可以怎么对待这件事？", true
		}
	case strings.Contains(content, "【塔罗师对话】"):
		if strings.Contains(content, "请对方自己抽牌") {
			switch name {
			case "明序":
				return "牌阵定了。你按这个顺序自己抽牌，抽完我再按牌位看。", true
			case "隐川":
				return "抽牌。", true
			case "照野":
				return "牌阵你确认了。自己抽，抽完我按牌面说。", true
			default:
				return "牌阵已经选好。你慢慢抽，抽完我们再看。", true
			}
		}
		if strings.Contains(content, "已确认问题：") {
			switch name {
			case "明序":
				return "问题已经清楚了。我建议先用这套牌阵来看，层次比较清楚。你确认后再抽牌。", true
			case "隐川":
				return "就看这句。确认后抽牌。", true
			case "照野":
				return "就问这句。你确认，然后自己抽牌。", true
			default:
				return "我们就看这句。我建议用这套牌阵，慢一点把这件事看清。你确认后再抽牌。", true
			}
		}
		if strings.Contains(content, "还看不出在问什么") {
			switch name {
			case "隐川":
				return "还听不出问题。再说一次。", true
			case "照野":
				return "这句看不出你在问什么。重说。", true
			default:
				return "还看不出你想问什么。请再说一次你关心的事。", true
			}
		}
		switch name {
		case "明序":
			return "先确认一下：你到底在问什么？这件事里，哪一个变量最关键？", true
		case "隐川":
			return "还缺一点。你最想看清的是哪一层？", true
		case "照野":
			return "这句还太空。具体一点，你到底想看什么？", true
		default:
			return "我听到了。这件事里，你现在最想看清的是哪一点？", true
		}
	default:
		return "", false
	}
}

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
