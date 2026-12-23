package tata

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tata/server/internal/readingflow"
)

type holdTransport struct {
	base http.RoundTripper
}

func (t holdTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if d := time.Duration(DemoHold.Load()); d > 0 && strings.Contains(req.URL.Path, "/demo/openai") {
		time.Sleep(d)
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}

func (a *App) modelSpec(ctx context.Context, task string) (readingflow.ModelSpec, error) {
	vendorID, name, model, base, key, timeout, err := a.binding(ctx, task)
	if err != nil {
		return readingflow.ModelSpec{}, err
	}
	wait := 30 * time.Second
	if timeout != nil && *timeout > 0 {
		wait = time.Duration(*timeout) * time.Second
	}
	spec := readingflow.ModelSpec{
		Vendor:      name,
		VendorID:    vendorID,
		Model:       model,
		BaseURL:     base,
		APIKey:      key,
		Timeout:     wait,
		Transport:   holdTransport{base: http.DefaultTransport},
		ExtraFields: a.bailianFields(ctx, vendorID, base, model),
	}
	if n, ok := ctx.Value(modelMaxTokenKey{}).(int); ok && n > 0 {
		spec.MaxTokens = n
	}
	return spec, nil
}

type modelMaxTokenKey struct{}

func withModelMaxTokens(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, modelMaxTokenKey{}, n)
}

// bailianFields 只给百炼地址带 enable_thinking。不传时百炼默认开思考。
// 官方 DeepSeek 不收这个字段。开关按模型存在 vendors.model_thinking，缺省关闭。
func (a *App) bailianFields(ctx context.Context, vendorID int64, baseURL, model string) map[string]any {
	if !isBailianBase(baseURL) {
		return nil
	}
	on := false
	if vendorID > 0 {
		var raw string
		if err := a.Store.QueryRow(ctx, `SELECT COALESCE(model_thinking,'{}') FROM vendors WHERE id=$1`, vendorID).Scan(&raw); err == nil {
			on = modelThinkingOn(raw, model)
		}
	}
	return bailianThinkingFields(baseURL, on)
}

func bailianThinkingFields(baseURL string, thinking bool) map[string]any {
	if !isBailianBase(baseURL) {
		return nil
	}
	return map[string]any{"enable_thinking": thinking}
}

func modelThinkingOn(raw, model string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return false
	}
	var flags map[string]bool
	if err := json.Unmarshal([]byte(raw), &flags); err != nil {
		return false
	}
	return flags[strings.TrimSpace(model)]
}

func isBailianBase(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "dashscope.aliyuncs.com" || host == "dashscope-intl.aliyuncs.com" || strings.HasSuffix(host, ".maas.aliyuncs.com")
}

func withTaskLanguage(ctx context.Context, task string, vars map[string]any) map[string]any {
	if vars == nil {
		vars = map[string]any{}
	}
	sys, _ := vars["system"].(string)
	if strings.TrimSpace(sys) == "" {
		sys = readingflow.DefaultSystem(task)
	}
	vars["system"] = withOutputLanguage(sys, contentLangFromContext(ctx))
	return vars
}

func (a *App) runEino(ctx context.Context, task, userPrompt string) (string, string, string, error) {
	return a.runEinoVars(ctx, task, map[string]any{"question": userPrompt})
}

func (a *App) runEinoVars(ctx context.Context, task string, vars map[string]any) (string, string, string, error) {
	started := time.Now()
	ctx = ensureTrace(ctx)
	vars = withTaskLanguage(ctx, task, vars)
	user, full := promptTexts(task, vars)
	if err := a.rejectModel(ctx, task, user, full, started); err != nil {
		return "", "", "", err
	}
	spec, err := a.modelSpec(ctx, task)
	if err != nil {
		a.writeModelLog(ctx, task, user, full, "", "通过", "fail", err.Error(), "", "", "", started)
		return "", "", "", err
	}
	box := &llmBox{}
	ctx = withLLMBox(ctx, box)
	spec.Transport = wrapTraceTransport(spec.Transport)
	text, err := readingflow.RunTask(a.watchUsage(ctx), spec, task, vars)
	audit, status, msg := modelOutcome(err)
	a.writeModelLog(ctx, task, user, full, text, audit, status, msg, spec.Vendor, spec.Model, box.get(), started)
	return spec.Vendor, spec.Model, text, err
}

// runEinoStream 流式版本：每个增量片段回调 onChunk，返回拼好的完整文本。
func (a *App) runEinoStream(ctx context.Context, task, userPrompt string, onChunk func(string) error) (string, string, string, error) {
	return a.runEinoStreamVars(ctx, task, map[string]any{"question": userPrompt}, onChunk)
}

func (a *App) runEinoStreamVars(ctx context.Context, task string, vars map[string]any, onChunk func(string) error) (string, string, string, error) {
	started := time.Now()
	ctx = ensureTrace(ctx)
	vars = withTaskLanguage(ctx, task, vars)
	user, full := promptTexts(task, vars)
	if err := a.rejectModel(ctx, task, user, full, started); err != nil {
		return "", "", "", err
	}
	spec, err := a.modelSpec(ctx, task)
	if err != nil {
		a.writeModelLog(ctx, task, user, full, "", "通过", "fail", err.Error(), "", "", "", started)
		return "", "", "", err
	}
	box := &llmBox{}
	ctx = withLLMBox(ctx, box)
	spec.Transport = wrapTraceTransport(spec.Transport)
	text, err := readingflow.RunTaskStream(a.watchUsage(ctx), spec, task, vars, onChunk)
	audit, status, msg := modelOutcome(err)
	a.writeModelLog(ctx, task, user, full, text, audit, status, msg, spec.Vendor, spec.Model, box.get(), started)
	return spec.Vendor, spec.Model, text, err
}

func (a *App) einoChat(ctx context.Context, baseURL, apiKey, model string, timeoutSec *int, thinking bool, system, user string) (string, error) {
	wait := 30 * time.Second
	if timeoutSec != nil && *timeoutSec > 0 {
		wait = time.Duration(*timeoutSec) * time.Second
	}
	started := time.Now()
	ctx = ensureTrace(ctx)
	bill, _ := ctx.Value(aiBillKey{}).(aiBill)
	if bill.Kind == "" {
		ctx = mergeAIBill(ctx, aiBill{Kind: "probe"})
		bill, _ = ctx.Value(aiBillKey{}).(aiBill)
	}
	prompt := system + "\n" + user
	if err := a.rejectModel(ctx, "interpret", prompt, prompt, started); err != nil {
		return "", err
	}
	box := &llmBox{}
	ctx = withLLMBox(ctx, box)
	text, err := readingflow.RunTask(a.watchUsage(ctx), readingflow.ModelSpec{
		Vendor:      bill.Vendor,
		VendorID:    bill.VendorID,
		Model:       model,
		BaseURL:     baseURL,
		APIKey:      apiKey,
		Timeout:     wait,
		Transport:   wrapTraceTransport(holdTransport{base: http.DefaultTransport}),
		ExtraFields: bailianThinkingFields(baseURL, thinking),
	}, "interpret", map[string]any{"question": prompt})
	audit, status, msg := modelOutcome(err)
	a.writeModelLog(ctx, "interpret", prompt, prompt, text, audit, status, msg, bill.Vendor, model, box.get(), started)
	return text, err
}

func (a *App) workflowSpecs(ctx context.Context) map[string]readingflow.ModelSpec {
	specs := map[string]readingflow.ModelSpec{}
	for _, task := range []string{"detect", "rewrite", "recommend", "interpret", "tarotist"} {
		spec, err := a.modelSpec(ctx, task)
		if err != nil {
			continue
		}
		specs[task] = spec
	}
	return specs
}
