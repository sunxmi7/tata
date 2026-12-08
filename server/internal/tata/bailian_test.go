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

func TestBailianDeepSeekFieldsOnlyForBailianDeepSeek(t *testing.T) {
	base := "https://llm-demo.cn-beijing.maas.aliyuncs.com/compatible-mode/v1"
	fields := bailianDeepSeekFields(base, "deepseek-v4.1-flash-1017")
	if fields["enable_thinking"] != false {
		t.Fatalf("fields: %#v", fields)
	}
	if bailianDeepSeekFields("https://api.deepseek.com", "deepseek-flash") != nil {
		t.Fatal("official deepseek should not get enable_thinking")
	}
	if bailianDeepSeekFields(base, "qwen-plus") != nil {
		t.Fatal("non-deepseek bailian model should not get enable_thinking")
	}
	if !isBailianBase("https://dashscope.aliyuncs.com/compatible-mode/v1") {
		t.Fatal("dashscope host should count as bailian")
	}
}
