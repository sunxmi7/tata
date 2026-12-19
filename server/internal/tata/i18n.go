package tata

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"

	"embed"
)

//go:embed i18n/*.json
var i18nFS embed.FS

var i18nCatalogs map[string]map[string]string

func init() {
	i18nCatalogs = map[string]map[string]string{}
	entries, err := fs.ReadDir(i18nFS, "i18n")
	if err != nil {
		panic("i18n: " + err.Error())
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		lang := strings.TrimSuffix(e.Name(), ".json")
		raw, err := i18nFS.ReadFile(path.Join("i18n", e.Name()))
		if err != nil {
			panic("i18n " + lang + ": " + err.Error())
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			panic("i18n " + lang + ": " + err.Error())
		}
		i18nCatalogs[lang] = m
	}
}

// T looks up msgid in the request language catalog.
// zh-Hans uses the Chinese source string. Other languages fall back to zh-Hans, then msgid.
func T(ctx context.Context, msgid string) string {
	return TL(AppLanguageFromContext(ctx), msgid)
}

// TL looks up msgid for an explicit language tag.
func TL(lang, msgid string) string {
	msgid = strings.TrimSpace(msgid)
	if msgid == "" {
		return ""
	}
	if lang == "" {
		lang = defaultAppLanguage
	}
	if s := catalogGet(lang, msgid); s != "" {
		return s
	}
	if lang != defaultAppLanguage {
		if s := catalogGet(defaultAppLanguage, msgid); s != "" {
			return s
		}
	}
	return msgid
}

func catalogGet(lang, msgid string) string {
	m := i18nCatalogs[lang]
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[msgid])
}

func localizeString(ctx context.Context, v any) any {
	s, ok := v.(string)
	if !ok || s == "" {
		return v
	}
	return T(ctx, s)
}

func localizeCardName(ctx context.Context, cfg map[string]string, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return name
	}
	if cfg != nil {
		lang := AppLanguageFromContext(ctx)
		key := ""
		switch lang {
		case "en":
			key = "card." + name + ".name_en"
		case "ja":
			key = "card." + name + ".name_ja"
		case "ko":
			key = "card." + name + ".name_ko"
		case "zh-Hant":
			key = "card." + name + ".name_zh_hant"
		}
		if key != "" {
			if v := strings.TrimSpace(cfg[key]); v != "" {
				return v
			}
		}
	}
	return T(ctx, name)
}

func (a *App) localizeReading(ctx context.Context, item map[string]any) {
	localizeReadingCfg(ctx, a.cardConfig(ctx), item)
}

func localizeReading(ctx context.Context, item map[string]any) {
	localizeReadingCfg(ctx, nil, item)
}

func localizeReadingCfg(ctx context.Context, cfg map[string]string, item map[string]any) {
	if item == nil {
		return
	}
	for _, key := range []string{
		"progress", "status_label", "type_label", "orientation_label",
		"fail_reason", "quota_prompt", "card_name",
		"conversation_label", "stage_label",
	} {
		switch v := item[key].(type) {
		case string:
			if v != "" {
				if key == "card_name" {
					item[key] = localizeCardName(ctx, cfg, v)
				} else {
					item[key] = T(ctx, v)
				}
			}
		case *string:
			if v != nil && *v != "" {
				s := T(ctx, *v)
				if key == "card_name" {
					s = localizeCardName(ctx, cfg, *v)
				}
				item[key] = s
			}
		}
	}
	if raw, ok := item["cards"].(json.RawMessage); ok {
		item["cards"] = localizeJSONFieldsCfg(ctx, cfg, raw, "name", "position_name")
	}
}

func localizeJSONFields(ctx context.Context, raw json.RawMessage, fields ...string) json.RawMessage {
	return localizeJSONFieldsCfg(ctx, nil, raw, fields...)
}

func localizeJSONFieldsCfg(ctx context.Context, cfg map[string]string, raw json.RawMessage, fields ...string) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	walkLocalizeFields(ctx, cfg, v, fields)
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

func walkLocalizeFields(ctx context.Context, cfg map[string]string, v any, fields []string) {
	switch t := v.(type) {
	case []any:
		for _, x := range t {
			walkLocalizeFields(ctx, cfg, x, fields)
		}
	case map[string]any:
		for _, f := range fields {
			if s, ok := t[f].(string); ok && s != "" {
				if f == "name" || f == "card_name" {
					t[f] = localizeCardName(ctx, cfg, s)
				} else {
					t[f] = T(ctx, s)
				}
			}
		}
	}
}

func localizedSpreadName(ctx context.Context, name, nameEN string) string {
	if AppLanguageFromContext(ctx) == "en" {
		if v := strings.TrimSpace(nameEN); v != "" {
			return v
		}
	}
	return T(ctx, name)
}

// localizeServerText translates a server-authored sentence. User wording is left unchanged
// unless the whole string is a catalog key, or it matches a known fill-in template.
func localizeServerText(ctx context.Context, s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if got := T(ctx, s); got != s {
		return got
	}
	if got := localizeFormatted(ctx, s); got != "" {
		return got
	}
	return s
}

var formattedCopy = []struct {
	re  *regexp.Regexp
	key string
	num bool
}{
	{regexp.MustCompile(`^为你推荐 (\d+) 个更清晰的问题$`), "为你推荐 %d 个更清晰的问题", true},
	{regexp.MustCompile(`^请再输入 (\d+) 个数字$`), "请再输入 %d 个数字", true},
	{regexp.MustCompile(`^数字 (\d+) 已被使用，请更换一个数字。$`), "数字 %d 已被使用，请更换一个数字。", true},
	{regexp.MustCompile(`^你的问题偏宽泛。已保留「(.+)」这个时间范围，建议先明确更具体的方向，解读会更聚焦。$`), "你的问题偏宽泛。已保留「%s」这个时间范围，建议先明确更具体的方向，解读会更聚焦。", false},
	{regexp.MustCompile(`^你的问题偏宽泛，目前主要落在「(.+)」。明确更具体的子方向，可以帮助解读更聚焦。$`), "你的问题偏宽泛，目前主要落在「%s」。明确更具体的子方向，可以帮助解读更聚焦。", false},
	{regexp.MustCompile(`^(.+)的感情运势怎么样？$`), "%s的感情运势怎么样？", false},
	{regexp.MustCompile(`^(.+)的工作运势怎么样？$`), "%s的工作运势怎么样？", false},
	{regexp.MustCompile(`^(.+)的学业运势怎么样？$`), "%s的学业运势怎么样？", false},
	{regexp.MustCompile(`^(.+)的人际运势怎么样？$`), "%s的人际运势怎么样？", false},
	{regexp.MustCompile(`^(.+)的整体运势怎么样？$`), "%s的整体运势怎么样？", false},
	{regexp.MustCompile(`^(.+)我在自我成长上最该关注什么？$`), "%s我在自我成长上最该关注什么？", false},
	{regexp.MustCompile(`^本月你多次围绕(.+)进行探索。$`), "本月你多次围绕%s进行探索。", false},
	{regexp.MustCompile(`^本月共(\d+)次相关探索$`), "本月共%d次相关探索", true},
}

func localizeFormatted(ctx context.Context, s string) string {
	for _, item := range formattedCopy {
		m := item.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		if item.num {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				return ""
			}
			return fmt.Sprintf(T(ctx, item.key), n)
		}
		return fmt.Sprintf(T(ctx, item.key), localizeServerText(ctx, m[1]))
	}
	return ""
}

func localizeJSONStrings(ctx context.Context, raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var items []string
	if json.Unmarshal(raw, &items) != nil {
		return raw
	}
	for i, s := range items {
		items[i] = localizeServerText(ctx, s)
	}
	out, err := json.Marshal(items)
	if err != nil {
		return raw
	}
	return out
}

func localizeMapStrings(ctx context.Context, item map[string]any, keys ...string) {
	if item == nil {
		return
	}
	for _, key := range keys {
		if s, ok := item[key].(string); ok && s != "" {
			item[key] = T(ctx, s)
		}
	}
}
