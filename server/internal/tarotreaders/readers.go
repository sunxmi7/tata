// Package tarotreaders loads the four requirement tarot readers.
// Skills live in skills/<slug>/SKILL.md inside this package, and the same
// files are kept at the repository path skills/tarot/<slug>/SKILL.md.
package tarotreaders

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed skills/zhiwan/SKILL.md skills/mingxu/SKILL.md skills/yinchuan/SKILL.md skills/zhaoye/SKILL.md
var skillFS embed.FS

// Reader is one of the four named tarot readers from the product requirements.
type Reader struct {
	Name        string
	Slug        string
	DisplayCopy string
	SeedPersona string
	Voice       string
	Banned      string
	AskStyle    string
	Model       string
}

var (
	byName map[string]Reader
	bySlug map[string]Reader
	order  []Reader
)

func init() {
	paths := []string{
		"skills/zhiwan/SKILL.md",
		"skills/mingxu/SKILL.md",
		"skills/yinchuan/SKILL.md",
		"skills/zhaoye/SKILL.md",
	}
	byName = make(map[string]Reader, len(paths))
	bySlug = make(map[string]Reader, len(paths))
	for _, path := range paths {
		raw, err := skillFS.ReadFile(path)
		if err != nil {
			panic(err)
		}
		reader, err := parseSkill(string(raw))
		if err != nil {
			panic(fmt.Errorf("%s: %w", path, err))
		}
		if _, ok := byName[reader.Name]; ok {
			panic("duplicate tarot reader " + reader.Name)
		}
		byName[reader.Name] = reader
		bySlug[reader.Slug] = reader
		order = append(order, reader)
	}
}

// All returns the four readers in requirement order.
func All() []Reader {
	out := make([]Reader, len(order))
	copy(out, order)
	return out
}

// ByName returns a reader when the name is one of the four.
func ByName(name string) (Reader, bool) {
	reader, ok := byName[strings.TrimSpace(name)]
	return reader, ok
}

// BySlug returns a reader when the slug matches a skill directory.
func BySlug(slug string) (Reader, bool) {
	reader, ok := bySlug[strings.TrimSpace(slug)]
	return reader, ok
}

// Opening is the one-line method the reading materials carry for a named reader.
// The full skill stays in the system prompt. This line is what a reading can show.
func Opening(name string) string {
	reader, ok := ByName(name)
	if !ok {
		return ""
	}
	return "读者：" + reader.Name + "。" + reader.SeedPersona + "追问时" + reader.AskStyle + "。"
}

// VisibleCue is the reader line plus any runtime tone switch already decided in the persona block.
func VisibleCue(block string) string {
	name := nameFromBlock(block)
	line := Opening(name)
	if line == "" {
		return ""
	}
	if strings.Contains(block, "用户已要求停止调侃") {
		line += "用户已要求停止调侃，本次只认真回答。"
	}
	if strings.Contains(block, "当前是悲伤或危机场景") {
		line += "当前是悲伤或危机场景，收起调侃，改成认真、平和。"
	}
	return line
}

func nameFromBlock(block string) string {
	_, rest, ok := strings.Cut(block, "人设：")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "。")
	return strings.TrimSpace(name)
}

// SlugByName returns the skill slug, or an empty string for any other reader.
func SlugByName(name string) string {
	reader, ok := ByName(name)
	if !ok {
		return ""
	}
	return reader.Slug
}

// NameBySlug returns the Chinese name for a skill slug.
func NameBySlug(slug string) (string, bool) {
	reader, ok := BySlug(slug)
	if !ok {
		return "", false
	}
	return reader.Name, true
}

// Compose builds the persona block appended to the shared tarotist system prompt.
// The four named readers use their skill. Any other name keeps the database fields.
// teaseOff is the account switch set when the user says the teasing should stop.
// scene is the question or follow-up, used only to notice a sad or crisis tone.
func Compose(name, persona, voice, banned, ask, scene string, teaseOff bool) string {
	var b strings.Builder
	b.WriteString("共用解牌：先按牌面、牌位、正逆位解释，再按人设说话。不得改牌。\n")
	if reader, ok := ByName(name); ok {
		b.WriteString("人设：" + reader.Name + "。\n")
		b.WriteString(reader.Model)
		b.WriteString("\n")
		writeOverride(&b, "运营补充人设：", persona, reader.SeedPersona)
		b.WriteString("语音：" + pick(voice, reader.Voice) + "。禁止：" + pick(banned, reader.Banned) + "。追问：" + pick(ask, reader.AskStyle) + "\n")
		if reader.Name == "照野" {
			b.WriteString("照野只轻度调侃，一次最多两句。")
			if teaseOff {
				b.WriteString("用户已要求停止调侃，本次只认真回答。")
			}
			b.WriteString("\n")
		}
		if note := SceneNote(reader.Name, scene); note != "" {
			b.WriteString(note)
		}
		return b.String()
	}
	b.WriteString("人设：" + name + "。" + persona + "\n语音：" + voice + "。禁止：" + banned + "。追问：" + ask + "\n")
	if name == "照野" {
		b.WriteString("照野只轻度调侃，一次最多两句。")
		if teaseOff {
			b.WriteString("用户已要求停止调侃，本次只认真回答。")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// SceneNote is the tone switch required for 知晚 and 照野 in a sad or crisis scene.
func SceneNote(name, text string) string {
	if !crisisScene(text) {
		return ""
	}
	switch name {
	case "照野":
		return "当前是悲伤或危机场景，收起调侃，改成认真、平和。\n"
	case "知晚":
		return "当前是悲伤或危机场景，先接住情绪，不要用空泛安慰代替牌面。\n"
	default:
		return ""
	}
}

func crisisScene(text string) bool {
	for _, word := range []string{"悲伤", "危机", "不想活", "活不下去"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func pick(value, seed string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return seed
	}
	return value
}

func writeOverride(b *strings.Builder, label, value, seed string) {
	value = strings.TrimSpace(value)
	if value == "" || value == strings.TrimSpace(seed) {
		return
	}
	b.WriteString(label)
	b.WriteString(value)
	b.WriteString("\n")
}

func parseSkill(raw string) (Reader, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "---\n") {
		return Reader{}, fmt.Errorf("missing frontmatter")
	}
	rest := strings.TrimPrefix(raw, "---\n")
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return Reader{}, fmt.Errorf("frontmatter not closed")
	}
	fields := map[string]string{}
	for _, line := range strings.Split(rest[:end], "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = value[1 : len(value)-1]
		}
		fields[strings.TrimSpace(key)] = value
	}
	body := strings.TrimSpace(rest[end+len("\n---\n"):])
	model, _, _ := strings.Cut(body, "\n## 应用如何调用")
	reader := Reader{
		Name:        fields["reader"],
		Slug:        fields["slug"],
		DisplayCopy: fields["display_copy"],
		SeedPersona: fields["seed_persona"],
		Voice:       fields["voice"],
		Banned:      fields["banned"],
		AskStyle:    fields["ask_style"],
		Model:       strings.TrimSpace(model),
	}
	if reader.Name == "" || reader.Slug == "" || reader.Model == "" || reader.SeedPersona == "" {
		return Reader{}, fmt.Errorf("skill fields incomplete")
	}
	if strings.Contains(reader.Model, "应用如何调用") {
		return Reader{}, fmt.Errorf("call instructions leaked into the model text")
	}
	return reader, nil
}
