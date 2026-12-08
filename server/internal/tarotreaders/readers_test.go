package tarotreaders

import (
	"os"
	"strings"
	"testing"
)

func TestFourReadersMatchRequirements(t *testing.T) {
	readers := All()
	if len(readers) != 4 {
		t.Fatalf("readers: %d", len(readers))
	}
	want := []struct {
		name, slug, phrase, ask string
	}{
		{"知晚", "zhiwan", "先接住情绪，再讲牌", "先问感受，再问事实"},
		{"明序", "mingxu", "先给结构，再解释牌", "先确认问题，再追问一个变量"},
		{"隐川", "yinchuan", "先回答原问题，再补牌面", "只追问一个必要缺口"},
		{"照野", "zhaoye", "直，但不伤人", "把调侃拉回牌面"},
	}
	seen := map[string]string{}
	for i, reader := range readers {
		if reader.Name != want[i].name || reader.Slug != want[i].slug {
			t.Fatalf("order: got %s/%s want %s/%s", reader.Name, reader.Slug, want[i].name, want[i].slug)
		}
		prompt := Compose(reader.Name, reader.SeedPersona, reader.Voice, reader.Banned, reader.AskStyle, "", false)
		seen[reader.Name] = prompt
		for _, phrase := range []string{want[i].phrase, want[i].ask, reader.Voice, reader.Banned, "不得改牌"} {
			if !strings.Contains(prompt, phrase) {
				t.Fatalf("%s missing %q", reader.Name, phrase)
			}
		}
		if strings.Contains(prompt, "应用如何调用") || strings.Contains(prompt, "POST /api") {
			t.Fatalf("%s prompt includes the call contract", reader.Name)
		}
		repo, err := os.ReadFile("../../../skills/tarot/" + reader.Slug + "/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		embedded, err := skillFS.ReadFile("skills/" + reader.Slug + "/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if string(repo) != string(embedded) {
			t.Fatalf("%s skill drifted from skills/tarot", reader.Slug)
		}
	}
	if strings.Contains(seen["隐川"], "先确认问题，再追问一个变量") {
		t.Fatal("隐川 picked up 明序's follow-up")
	}
	if strings.Contains(seen["知晚"], "把调侃拉回牌面") {
		t.Fatal("知晚 picked up 照野's follow-up")
	}
	if _, ok := BySlug("fifth"); ok {
		t.Fatal("unexpected fifth reader")
	}
}

func TestZhaoyeTeaseAndCrisis(t *testing.T) {
	zhaoye, ok := ByName("照野")
	if !ok {
		t.Fatal("照野 missing")
	}
	open := Compose(zhaoye.Name, zhaoye.SeedPersona, zhaoye.Voice, zhaoye.Banned, zhaoye.AskStyle, "他为什么不回消息", false)
	if strings.Contains(open, "用户已要求停止调侃") {
		t.Fatal("tease stop leaked into an ordinary reading")
	}
	if !strings.Contains(open, "一次最多两句") || !strings.Contains(open, "别这样说") {
		t.Fatal("ordinary 照野 prompt lost the tease boundary")
	}
	stopped := Compose(zhaoye.Name, zhaoye.SeedPersona, zhaoye.Voice, zhaoye.Banned, zhaoye.AskStyle, "别这样说", true)
	if !strings.Contains(stopped, "用户已要求停止调侃，本次只认真回答。") {
		t.Fatal("tease-off flag missing")
	}
	crisis := Compose(zhaoye.Name, zhaoye.SeedPersona, zhaoye.Voice, zhaoye.Banned, zhaoye.AskStyle, "我现在很悲伤", false)
	if !strings.Contains(crisis, "收起调侃，改成认真、平和") {
		t.Fatal("crisis tone missing")
	}
	zhiwan, _ := ByName("知晚")
	warm := Compose(zhiwan.Name, zhiwan.SeedPersona, zhiwan.Voice, zhiwan.Banned, zhiwan.AskStyle, "这是危机", false)
	if !strings.Contains(warm, "不要用空泛安慰代替牌面") || !strings.Contains(warm, "不说你活该") {
		t.Fatal("知晚 crisis boundary missing")
	}
}

func TestCustomReaderKeepsDatabasePersona(t *testing.T) {
	prompt := Compose("演示师", "改过的人设", "慢", "不骂人", "问一句", "", false)
	if !strings.Contains(prompt, "改过的人设") || strings.Contains(prompt, "先接住情绪，再讲牌") {
		t.Fatalf("custom reader: %s", prompt)
	}
}

func TestAdminSupplementAppends(t *testing.T) {
	prompt := Compose("明序", "先给结构，再解释牌。也要接住情绪，但不拖。", "再慢一点", "不说绝对会发生", "先确认问题，再追问一个变量", "", false)
	if !strings.Contains(prompt, "语音：再慢一点") {
		t.Fatal("voice override missing")
	}
	if strings.Contains(prompt, "运营补充人设") {
		t.Fatal("seed persona was treated as an override")
	}
}
