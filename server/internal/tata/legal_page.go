package tata

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	legalBoldPattern = regexp.MustCompile(`\*\*(.+?)\*\*`)
	legalURLPattern  = regexp.MustCompile(`https?://[^\s<]+`)
)

func (a *App) privacyPage(w http.ResponseWriter, r *http.Request) {
	a.writeLegalPage(w, r, legalDocPrivacy)
}

func (a *App) userAgreementPage(w http.ResponseWriter, r *http.Request) {
	a.writeLegalPage(w, r, legalDocAgreement)
}

func (a *App) writeLegalPage(w http.ResponseWriter, r *http.Request, kind string) {
	lang := legalPageLanguage(r)
	title := legalPageTitle(kind, lang)
	body := legalMarkdownHTML(legalBody(kind, lang))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(legalPageHTML(kind, lang, title, body)))
}

// legalPageLanguage 给商店审核用的公开页：默认简体中文，避免浏览器语言把审核页切成英文。
// 切换语言用 ?lang=zh-Hans|zh-Hant|en|ja|ko。
func legalPageLanguage(r *http.Request) string {
	if r == nil {
		return defaultAppLanguage
	}
	if q := strings.TrimSpace(r.URL.Query().Get("lang")); q != "" {
		if tag := normalizeAppLanguageTag(q); tag != "" {
			return tag
		}
	}
	return defaultAppLanguage
}

func legalPageTitle(kind, lang string) string {
	titles := map[string]map[string]string{
		legalDocPrivacy: {
			"zh-Hans": "塔塔Tarot隐私政策",
			"zh-Hant": "塔塔Tarot隱私政策",
			"en":      "TATA Privacy Policy",
			"ja":      "TATA プライバシーポリシー",
			"ko":      "TATA 개인정보 처리방침",
		},
		legalDocAgreement: {
			"zh-Hans": "塔塔Tarot用户服务协议",
			"zh-Hant": "塔塔Tarot用戶服務協議",
			"en":      "TATA Terms of Service",
			"ja":      "TATA 利用規約",
			"ko":      "TATA 이용약관",
		},
	}
	if byLang, ok := titles[kind]; ok {
		if title := byLang[lang]; title != "" {
			return title
		}
		return byLang[defaultAppLanguage]
	}
	return "塔塔Tarot"
}

func legalPageHTML(kind, lang, title, body string) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"")
	b.WriteString(html.EscapeString(legalHTMLLang(lang)))
	b.WriteString("\">\n<head>\n<meta charset=\"UTF-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">\n")
	b.WriteString("<title>")
	b.WriteString(html.EscapeString(title))
	b.WriteString("</title>\n<style>")
	b.WriteString("html,body{background:#fff;color:#222}")
	b.WriteString("body{font-family:-apple-system,BlinkMacSystemFont,\"PingFang SC\",\"Hiragino Sans GB\",\"Noto Sans CJK SC\",\"Helvetica Neue\",Arial,\"Microsoft YaHei\",sans-serif;line-height:1.75;padding:24px 20px 48px;max-width:720px;margin:0 auto;word-wrap:break-word}")
	b.WriteString("h1{font-size:22px;line-height:1.4;margin:0 0 16px;color:#111}")
	b.WriteString("h2{font-size:17px;line-height:1.45;margin:1.4em 0 .55em;color:#111}")
	b.WriteString("p{margin:0 0 .9em}")
	b.WriteString("ul{margin:0 0 .9em;padding-left:1.3em}")
	b.WriteString("li{margin:.2em 0}")
	b.WriteString("a{color:#1a73e8}")
	b.WriteString(".langs{display:flex;flex-wrap:wrap;gap:8px 12px;margin:0 0 20px;font-size:13px}")
	b.WriteString(".langs a{color:#555;text-decoration:none}")
	b.WriteString(".langs a.current{color:#111;font-weight:600}")
	b.WriteString(".switch{margin:0 0 18px;font-size:14px}")
	b.WriteString("</style>\n</head>\n<body>\n")
	b.WriteString("<h1>")
	b.WriteString(html.EscapeString(title))
	b.WriteString("</h1>\n")
	b.WriteString(legalLangNav(kind, lang))
	b.WriteString(legalDocSwitch(kind, lang))
	b.WriteString("<article>\n")
	b.WriteString(body)
	b.WriteString("\n</article>\n</body>\n</html>\n")
	return b.String()
}

func legalHTMLLang(lang string) string {
	switch lang {
	case "zh-Hant":
		return "zh-TW"
	case "en":
		return "en"
	case "ja":
		return "ja"
	case "ko":
		return "ko"
	default:
		return "zh-CN"
	}
}

func legalLangNav(kind, lang string) string {
	path := "/agreement/privacy"
	if kind == legalDocAgreement {
		path = "/agreement/user"
	}
	items := []struct{ code, label string }{
		{"zh-Hans", "简体中文"},
		{"zh-Hant", "繁體中文"},
		{"en", "English"},
		{"ja", "日本語"},
		{"ko", "한국어"},
	}
	var b strings.Builder
	b.WriteString("<nav class=\"langs\">")
	for _, item := range items {
		b.WriteString("<a href=\"")
		b.WriteString(path)
		b.WriteString("?lang=")
		b.WriteString(item.code)
		b.WriteString("\"")
		if item.code == lang {
			b.WriteString(" class=\"current\"")
		}
		b.WriteString(">")
		b.WriteString(html.EscapeString(item.label))
		b.WriteString("</a>")
	}
	b.WriteString("</nav>\n")
	return b.String()
}

func legalDocSwitch(kind, lang string) string {
	otherPath := "/agreement/user"
	otherLabel := legalPageTitle(legalDocAgreement, lang)
	if kind == legalDocAgreement {
		otherPath = "/agreement/privacy"
		otherLabel = legalPageTitle(legalDocPrivacy, lang)
	}
	return "<p class=\"switch\"><a href=\"" + otherPath + "?lang=" + html.EscapeString(lang) + "\">" + html.EscapeString(otherLabel) + "</a></p>\n"
}

func legalMarkdownHTML(src string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var b strings.Builder
	inList := false
	closeList := func() {
		if inList {
			b.WriteString("</ul>\n")
			inList = false
		}
	}
	for i, raw := range lines {
		line := strings.TrimRight(raw, " \t")
		if strings.TrimSpace(line) == "" {
			if inList && legalNextIsListItem(lines, i+1) {
				continue
			}
			closeList()
			continue
		}
		if strings.HasPrefix(line, "- ") {
			if !inList {
				b.WriteString("<ul>\n")
				inList = true
			}
			b.WriteString("<li>")
			b.WriteString(legalInlineHTML(strings.TrimSpace(strings.TrimPrefix(line, "- "))))
			b.WriteString("</li>\n")
			continue
		}
		closeList()
		trimmed := strings.TrimSpace(line)
		if heading, ok := legalHeadingText(trimmed); ok {
			b.WriteString("<h2>")
			b.WriteString(legalInlineHTML(heading))
			b.WriteString("</h2>\n")
			continue
		}
		b.WriteString("<p>")
		b.WriteString(legalInlineHTML(trimmed))
		b.WriteString("</p>\n")
	}
	closeList()
	return b.String()
}

func legalHeadingText(line string) (string, bool) {
	if strings.HasPrefix(line, "**") && strings.HasSuffix(line, "**") && strings.Count(line, "**") == 2 {
		return strings.TrimSpace(line[2 : len(line)-2]), true
	}
	// 简体隐私政策里「2.7 时光胶囊」没有加粗，但仍是小节标题。
	if utf8.RuneCountInString(line) <= 30 && !strings.ContainsAny(line, "。！？") {
		if legalSectionHeading(line) {
			return line, true
		}
	}
	return "", false
}

func legalSectionHeading(line string) bool {
	dot := strings.IndexByte(line, '.')
	if dot <= 0 || dot > 2 {
		return false
	}
	for i := 0; i < dot; i++ {
		if line[i] < '0' || line[i] > '9' {
			return false
		}
	}
	rest := line[dot+1:]
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	return n > 0 && n < len(rest) && rest[n] == ' '
}

func legalNextIsListItem(lines []string, start int) bool {
	for _, raw := range lines[start:] {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		return strings.HasPrefix(line, "- ")
	}
	return false
}

func legalInlineHTML(s string) string {
	s = strings.NewReplacer(`\(`, "(", `\)`, ")", `\.`, ".").Replace(s)
	escaped := html.EscapeString(s)
	escaped = legalBoldPattern.ReplaceAllString(escaped, "<strong>$1</strong>")
	return legalURLPattern.ReplaceAllStringFunc(escaped, func(raw string) string {
		trimmed := strings.TrimRight(raw, ".,;:!?。，；：、）)」』\"'")
		tail := raw[len(trimmed):]
		return `<a href="` + trimmed + `" rel="noopener noreferrer">` + trimmed + `</a>` + tail
	})
}
