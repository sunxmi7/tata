package tata

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLegalMarkdownHTML(t *testing.T) {
	got := legalMarkdownHTML("**隐私政策**\n\n见 https://tarot.himoou.com/ 。\n\n- 邮箱：himoou@163.com\n\n- 官网\n\n2.7 时光胶囊\n\n\\(1\\) 说明\n\n<script>alert(1)</script>")
	for _, want := range []string{
		"<h2>隐私政策</h2>",
		`<a href="https://tarot.himoou.com/" rel="noopener noreferrer">https://tarot.himoou.com/</a>`,
		"<li>邮箱：himoou@163.com</li>",
		"<li>官网</li>",
		"<h2>2.7 时光胶囊</h2>",
		"<p>(1) 说明</p>",
		"&lt;script&gt;alert(1)&lt;/script&gt;",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "<script>") || strings.Contains(got, "**") {
		t.Fatalf("unsafe or raw markdown left: %s", got)
	}
	if strings.Count(got, "<ul>") != 1 {
		t.Fatalf("blank lines split the list: %s", got)
	}
}

func TestLegalPublicPages(t *testing.T) {
	ts := httptest.NewServer((&App{}).Handler())
	t.Cleanup(ts.Close)

	privacy := getHTML(t, ts.URL+"/agreement/privacy")
	if !strings.Contains(privacy, "<title>塔塔Tarot隐私政策</title>") {
		t.Fatalf("privacy title: %s", privacy[:min(200, len(privacy))])
	}
	if !strings.Contains(privacy, "欢迎使用塔塔Tarot") || strings.Contains(privacy, "欢迎使用塔塔。") {
		t.Fatal("privacy page app name does not match 塔塔Tarot")
	}
	if !strings.Contains(privacy, "为生成来信，我们会将您提交的问题和抽牌结果传输至千问进行处理。") {
		t.Fatal("privacy page missing current Time Capsule sentence")
	}
	if strings.Count(privacy, "Android ID（AndroidID）") < 2 {
		t.Fatal("privacy page missing Android ID disclosure in sections 2.3 and 4(5)")
	}
	if !strings.Contains(privacy, "设备 ID 仅在实现上述目的所必要的期间内保存") || !strings.Contains(privacy, "https://www.umeng.com/page/policy") {
		t.Fatal("privacy page lost retention text or Umeng policy link")
	}
	if strings.Contains(privacy, "当前不向千问传输") || strings.Contains(privacy, "**隐私政策**") {
		t.Fatal("privacy page still has old sentence or raw markdown")
	}

	en := getHTML(t, ts.URL+"/agreement/privacy?lang=en")
	if !strings.Contains(en, "<title>TATA Privacy Policy</title>") || !strings.Contains(en, "To generate the letter, we transmit the question and card-draw results you submit to Qwen for processing.") {
		t.Fatal("english privacy page mismatch")
	}

	// 商店审核页默认中文，不跟浏览器 Accept-Language 走。
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/agreement/privacy", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Language", "en")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "塔塔Tarot隐私政策") {
		t.Fatalf("default privacy lang status=%d", res.StatusCode)
	}

	agree := getHTML(t, ts.URL+"/agreement/user")
	if !strings.Contains(agree, "<title>塔塔Tarot用户服务协议</title>") || !strings.Contains(agree, "用户服务协议") {
		t.Fatal("user agreement page mismatch")
	}
	if !strings.Contains(agree, "欢迎使用塔塔Tarot") {
		t.Fatal("user agreement page app name does not match 塔塔Tarot")
	}

	for _, lang := range []string{"zh-Hans", "zh-Hant", "en", "ja", "ko"} {
		page := getHTML(t, ts.URL+"/agreement/privacy?lang="+lang)
		if strings.Count(page, "AndroidID") < 2 {
			t.Fatalf("%s privacy page missing AndroidID in sections 2.3 and 4(5)", lang)
		}
		if !strings.Contains(page, "https://www.umeng.com/page/policy") {
			t.Fatalf("%s privacy page lost Umeng policy link", lang)
		}
	}
}

func getHTML(t *testing.T, url string) string {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s status %d", url, res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("%s content-type %s", url, ct)
	}
	return string(body)
}
