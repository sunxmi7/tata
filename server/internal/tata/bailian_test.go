package tata

import "testing"

func TestBailianConfigStaysOffUntilFilled(t *testing.T) {
	if (BailianConfig{}).Ready() {
		t.Fatal("empty config should not switch vendors")
	}
	if (BailianConfig{WorkspaceID: "llm-demo"}).Ready() {
		t.Fatal("workspace without key should not switch")
	}
	if (BailianConfig{APIKey: "sk-test"}).Ready() {
		t.Fatal("key without workspace should not switch")
	}
	cfg := BailianConfig{WorkspaceID: "llm-demo", APIKey: "sk-test"}
	if !cfg.Ready() {
		t.Fatal("filled config should be ready")
	}
	base, err := cfg.baseURL()
	if err != nil {
		t.Fatal(err)
	}
	want := "https://llm-demo.cn-beijing.maas.aliyuncs.com/compatible-mode/v1"
	if base != want {
		t.Fatalf("base url: %s", base)
	}
	if cfg.ModelName() != bailianModel {
		t.Fatalf("model: %s", cfg.ModelName())
	}
}

func TestBailianWorkspaceIDRejected(t *testing.T) {
	for _, id := range []string{"", "has space", "bad/id", ".lead", "-lead"} {
		if _, err := (BailianConfig{WorkspaceID: id, APIKey: "sk"}).baseURL(); err == nil {
			t.Fatalf("accepted %q", id)
		}
	}
}

func TestBailianThinkingFieldsFollowTheSwitch(t *testing.T) {
	base := "https://llm-demo.cn-beijing.maas.aliyuncs.com/compatible-mode/v1"
	off := bailianThinkingFields(base, false)
	if off["enable_thinking"] != false {
		t.Fatalf("off: %#v", off)
	}
	on := bailianThinkingFields(base, true)
	if on["enable_thinking"] != true {
		t.Fatalf("on: %#v", on)
	}
	if bailianThinkingFields("https://api.deepseek.com", true) != nil {
		t.Fatal("official deepseek should not get enable_thinking")
	}
	if !modelThinkingOn(`{"deepseek-v4.1-flash-1017":true}`, "deepseek-v4.1-flash-1017") {
		t.Fatal("stored true should turn thinking on")
	}
	if modelThinkingOn(`{}`, "deepseek-v4.1-flash-1017") || modelThinkingOn(`{"other":true}`, "qwen-plus") {
		t.Fatal("missing flag should stay off")
	}
	kept := normalizeModelThinking(base, []string{"deepseek-v4.1-flash-1017", "qwen-plus"}, map[string]bool{
		"deepseek-v4.1-flash-1017": true,
		"gone":                     true,
	})
	if !kept["deepseek-v4.1-flash-1017"] || kept["qwen-plus"] || kept["gone"] {
		t.Fatalf("normalized: %#v", kept)
	}
	if len(normalizeModelThinking("https://api.deepseek.com", []string{"deepseek-flash"}, map[string]bool{"deepseek-flash": true})) != 0 {
		t.Fatal("official deepseek should drop thinking flags")
	}
	if !isBailianBase("https://dashscope.aliyuncs.com/compatible-mode/v1") {
		t.Fatal("dashscope host should count as bailian")
	}
}
