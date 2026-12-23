package tata

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReportsDemoModeQueryOnlyInTests(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/app/v1/yearly-reports/2026", nil)
	if got := reportsDemoMode(req); got != "" {
		t.Fatalf("tests must ignore reports.demo config, got %q", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/app/v1/yearly-reports/2026?demo=1", nil)
	if got := reportsDemoMode(req); got != "ready" {
		t.Fatalf("demo=1 => ready, got %q", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/app/v1/yearly-reports/2026?demo=locked", nil)
	if got := reportsDemoMode(req); got != "locked" {
		t.Fatalf("demo=locked, got %q", got)
	}
}

func TestDemoYearlyReportIsShortShowcaseNotFullEssay(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/app/v1/yearly-reports/2026?demo=1", nil)
	view := demoYearlyReport(req, 2026, "ready")
	report, _ := view["report"].(string)
	if strings.TrimSpace(report) == "" {
		t.Fatal("demo ready report empty")
	}
	// Showcase copy is intentionally short. If env leaves reports.demo=true,
	// clients only ever see this brief text and call it "truncated".
	if n := utf8.RuneCountInString(report); n > 800 {
		t.Fatalf("demo report unexpectedly long (%d runes); keep showcase short so the bug stays obvious", n)
	}
	if view["report_status"] != "ready" || view["content_invented"] != false {
		t.Fatalf("demo ready shape: %#v", view)
	}
	if view["theme_title"] != "在变化中，找到平衡" {
		t.Fatalf("demo theme: %#v", view["theme_title"])
	}
	pages, _ := view["intro"].(map[string]any)["pages"].([]map[string]any)
	if len(pages) != 3 {
		t.Fatalf("intro pages: %#v", view["intro"])
	}
	seasons, _ := view["season_cards"].([]map[string]any)
	if len(seasons) != 5 || seasons[0]["name_en"] != "SPRING" || seasons[0]["months"] != "1–3月" || seasons[4]["name_en"] != "CORE" {
		t.Fatalf("season face: %#v", seasons)
	}
	if view["overview_title"] == nil || view["season_core"] == nil || view["annual_card"] == nil {
		t.Fatalf("v1.12 demo fields: %#v %#v %#v", view["overview_title"], view["season_core"], view["annual_card"])
	}
}

func TestYearlyReportWithoutDemoQueryUsesRealPath(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "yeardemodoff")
	locked := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	// Real locked path: no invented sell copy, report pending/null — not the demo ready essay.
	if locked["unlocked"] != false {
		t.Fatalf("expected locked real path: %#v", locked)
	}
	if locked["content_status"] != "pending" {
		t.Fatalf("real path must not invent yearly copy: %#v", locked)
	}
	if locked["report_status"] != "pending" {
		t.Fatalf("real path report_status: %#v", locked["report_status"])
	}
	if locked["step"] != "locked" {
		t.Fatalf("real path step: %#v", locked["step"])
	}
	demo := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026?demo=1")
	if demo["report_status"] != "ready" || demo["unlocked"] != true {
		t.Fatalf("explicit ?demo=1 should still return showcase: %#v", demo)
	}
	report, _ := demo["report"].(string)
	if !strings.Contains(report, "十二宫") {
		t.Fatalf("demo report body missing: %q", report)
	}
}
