package tata

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestYearlyFlowTwelvePlusFour(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearflow")
	locked := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if locked["step"] != "locked" || locked["unlocked"] != false {
		t.Fatalf("locked: %#v", locked)
	}
	msg, _ := call(t, ts, token, http.MethodPut, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1991-05-20", "birth_time": "08:30", "birth_place": "上海", "gender": "女性",
	})
	if !strings.Contains(msg, "内购") && !strings.Contains(msg, "请先解锁") {
		t.Fatalf("profile before unlock: %s", msg)
	}

	if _, err := store.Exec(t.Context(), `INSERT INTO subscriptions(user_id, sku_kind, status, starts_at, expires_at)
		VALUES ($1,'year','active',now(), now() + interval '365 days')`, uid); err != nil {
		t.Fatal(err)
	}
	open := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if open["step"] != "rhythm" || open["unlocked"] != true {
		t.Fatalf("after year card: %#v", open)
	}

	msg, _ = call(t, ts, token, http.MethodPut, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "2099-01-01",
	})
	if !strings.Contains(msg, "未来") {
		t.Fatalf("future birth: %s", msg)
	}
	msg, _ = call(t, ts, token, http.MethodPut, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1991-05-20", "gender": "女性",
	})
	if !strings.Contains(msg, "出生时间") {
		t.Fatalf("missing birth time: %s", msg)
	}
	msg, _ = call(t, ts, token, http.MethodPut, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1991-05-20", "birth_time": "08:30",
	})
	if !strings.Contains(msg, "出生地点") {
		t.Fatalf("missing birth place: %s", msg)
	}

	profiled := putOne(t, ts, token, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1991-05-20", "birth_time": "08:30", "birth_place": "上海", "gender": "女性",
	})
	if profiled["step"] != "rhythm" {
		t.Fatalf("after profile: %#v", profiled)
	}
	prof, _ := profiled["profile"].(map[string]any)
	if prof["birth_date"] != "1991-05-20" || prof["birth_time"] != "08:30" || prof["birth_place"] != "上海" || prof["completed"] != true {
		t.Fatalf("profile: %#v", prof)
	}

	nums := make([]int, 12)
	for i := range nums {
		nums[i] = i + 1
	}
	nums[0] = 23
	var rhythm map[string]any
	for _, n := range nums {
		rhythm = create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
			"mode": "pick", "numbers": []int{n},
		})
	}
	if rhythm["step"] != "domains" {
		t.Fatalf("after rhythm: %#v", rhythm["step"])
	}
	rCards := asYearlyCards(t, rhythm["rhythm_cards"])
	hCards := asYearlyCards(t, rhythm["house_cards"])
	if len(rCards) != 12 || rCards[0].PositionName != "自我" || rCards[0].Name != "权杖王牌" || rCards[11].PositionName != "潜意识" {
		t.Fatalf("house cards: %#v", rCards)
	}
	if len(hCards) != 12 || hCards[0].PositionName != "自我" {
		t.Fatalf("house_cards alias: %#v", hCards)
	}
	msg, _ = call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{})
	if !strings.Contains(msg, "已固定") {
		t.Fatalf("redraw rhythm: %s", msg)
	}
	partial := create(t, ts, token, "/api/app/v1/yearly-reports/2026/domains", map[string]any{
		"mode": "pick", "numbers": []int{23, 37},
	})
	if partial["step"] != "domains" || len(asYearlyCards(t, partial["season_cards"])) != 2 {
		t.Fatalf("partial seasons: %#v", partial["step"])
	}
	domains := partial
	msg, _ = call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/domains", map[string]any{
		"mode": "pick", "numbers": []int{23},
	})
	if !strings.Contains(msg, "宝剑") {
		t.Fatalf("cross pool seasons: %s", msg)
	}
	for _, n := range []int{51, 65, 22} {
		domains = create(t, ts, token, "/api/app/v1/yearly-reports/2026/domains", map[string]any{
			"mode": "pick", "numbers": []int{n},
		})
	}
	if domains["step"] != "generate" {
		t.Fatalf("after domains: %#v", domains["step"])
	}
	dCards := asYearlyCards(t, domains["domain_cards"])
	sCards := asYearlyCards(t, domains["season_cards"])
	if len(dCards) != 5 || dCards[0].PositionName != "春" || dCards[3].PositionName != "冬" || dCards[4].PositionName != "核心" {
		t.Fatalf("season cards: %#v", dCards)
	}
	if len(sCards) != 5 || sCards[0].PositionName != "春" {
		t.Fatalf("season_cards alias: %#v", sCards)
	}
	if dCards[0].CardID != rCards[0].CardID || dCards[0].Name != rCards[0].Name {
		t.Fatalf("seasons should reuse a house card: %#v %#v", dCards[0], rCards[0])
	}

	resetDiamondCost(t, store)
	setDiamondCost(t, store, 1)
	setQuota(t, store, uid, 10)
	if _, err := store.Exec(t.Context(), `DELETE FROM bindings WHERE task='interpret'`); err != nil {
		t.Fatal(err)
	}
	msg, _ = call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if !strings.Contains(msg, "未绑定") && !strings.Contains(msg, "解读失败") {
		t.Fatalf("generate without vendor: %s", msg)
	}

	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": "年运演示", "base_url": ts.URL + "/demo/openai/v1", "api_key": "k", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/interpret",
		map[string]any{"vendor_id": vendor["id"], "model": "demo"})

	ready := create(t, ts, token, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	deadline := time.Now().Add(5 * time.Second)
	for ready["report_status"] == "generating" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		ready = listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	}
	if ready["step"] != "ready" || ready["report_status"] != "ready" {
		t.Fatalf("generated: %#v", ready)
	}
	if ready["theme_title"] != "在变化中，找到平衡" {
		t.Fatalf("theme: %#v", ready["theme_title"])
	}
	if ready["overview_title"] == nil || ready["mainline_quote"] == nil {
		t.Fatalf("overview fields: %#v %#v", ready["overview_title"], ready["mainline_quote"])
	}
	core, _ := ready["season_core"].(map[string]any)
	if core["position_name"] != "核心" || core["core_keyword"] != "定调" {
		t.Fatalf("season_core: %#v", ready["season_core"])
	}
	annual, _ := ready["annual_card"].(map[string]any)
	if annual["tarot_name"] == nil || annual["card_id"] == nil {
		t.Fatalf("annual_card: %#v", ready["annual_card"])
	}
	if words, _ := ready["keywords"].([]any); len(words) != 3 {
		t.Fatalf("keywords: %#v", ready["keywords"])
	}
	if h := asYearlyCards(t, ready["house_cards"]); len(h) != 12 || h[9].PositionName != "事业" {
		t.Fatalf("houses after report: %#v", ready["house_cards"])
	} else if summary, _ := ready["house_cards"].([]any)[9].(map[string]any)["summary"].(string); summary == "" {
		t.Fatal("house summary missing")
	}
	again := create(t, ts, token, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if again["step"] != "ready" {
		t.Fatalf("idempotent generate: %#v", again)
	}
}

func TestYearlyPickSubmitsWholeSpread(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearbatch")
	if _, err := store.Exec(t.Context(), `INSERT INTO subscriptions(user_id, sku_kind, status, starts_at, expires_at)
		VALUES ($1,'year','active',now(), now() + interval '365 days')`, uid); err != nil {
		t.Fatal(err)
	}
	putOne(t, ts, token, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1991-05-20", "birth_time": "08:30", "birth_place": "上海", "gender": "女性",
	})
	rhythm := create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "pick", "numbers": []int{42, 14, 5, 51, 77, 69, 57, 67, 33, 72, 13, 8},
	})
	if rhythm["step"] != "domains" {
		t.Fatalf("after one rhythm submit: %#v", rhythm["step"])
	}
	cards := asYearlyCards(t, rhythm["rhythm_cards"])
	if len(cards) != 12 || cards[0].PositionName != "自我" || cards[11].PositionName != "潜意识" {
		t.Fatalf("batched houses: %#v", cards)
	}
	msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "pick", "numbers": []int{1},
	})
	if !strings.Contains(msg, "已固定") {
		t.Fatalf("second rhythm submit: %s", msg)
	}
	domains := create(t, ts, token, "/api/app/v1/yearly-reports/2026/domains", map[string]any{
		"mode": "pick", "numbers": []int{23, 37, 51, 65, 22},
	})
	if domains["step"] != "generate" {
		t.Fatalf("after one season submit: %#v", domains["step"])
	}
	seasons := asYearlyCards(t, domains["season_cards"])
	if len(seasons) != 5 || seasons[0].PositionName != "春" || seasons[0].Name != "权杖王牌" || seasons[3].PositionName != "冬" || seasons[4].PositionName != "核心" {
		t.Fatalf("batched seasons: %#v", seasons)
	}
}

func TestYearlyClientCardsKeepOrientation(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearfaces")
	if _, err := store.Exec(t.Context(), `INSERT INTO subscriptions(user_id, sku_kind, status, starts_at, expires_at)
		VALUES ($1,'year','active',now(), now() + interval '365 days')`, uid); err != nil {
		t.Fatal(err)
	}
	houses := make([]map[string]any, 12)
	for i := 0; i < 12; i++ {
		ori := "upright"
		if i%2 == 1 {
			ori = "reversed"
		}
		houses[i] = map[string]any{"number": i + 1, "position": i + 1, "orientation": ori}
	}
	houses[0]["number"] = 23
	sent := append([]map[string]any{}, houses...)
	for i, j := 0, len(sent)-1; i < j; i, j = i+1, j-1 {
		sent[i], sent[j] = sent[j], sent[i]
	}
	msg, raw := call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/domains", map[string]any{
		"mode": "pick",
		"cards": []map[string]any{
			{"number": 23, "position": 1, "orientation": "upright"},
			{"number": 37, "position": 2, "orientation": "reversed"},
			{"number": 51, "position": 3, "orientation": "upright"},
			{"number": 68, "position": 4, "orientation": "reversed"},
			{"number": 22, "position": 5, "orientation": "upright"},
		},
	})
	if !strings.Contains(msg, "十二宫") {
		t.Fatalf("seasons before houses: %s", msg)
	}
	msg, raw = call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "shuffle", "cards": sent,
	})
	if !strings.Contains(msg, "抽牌方式") {
		t.Fatalf("bad mode: %s", msg)
	}
	empty := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if empty["step"] != "rhythm" || len(asYearlyCards(t, empty["house_cards"])) != 0 {
		t.Fatalf("invalid cards wrote a draw: %#v", empty["step"])
	}

	rhythm := create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "normal", "cards": sent,
	})
	if rhythm["step"] != "domains" {
		t.Fatalf("after client houses: %#v", rhythm["step"])
	}
	cards := asYearlyCards(t, rhythm["house_cards"])
	alias := asYearlyCards(t, rhythm["rhythm_cards"])
	if len(cards) != 12 || len(alias) != 12 || cards[1].Name != "魔术师" || cards[1].Orientation != "reversed" || cards[1].Number != 2 || cards[1].PositionName != "财富" {
		t.Fatalf("house orientation: %#v", cards[1])
	}
	if cards[0].Orientation != "upright" || cards[0].Name != "权杖王牌" {
		t.Fatalf("first house: %#v", cards[0])
	}
	again := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if asYearlyCards(t, again["house_cards"])[1].Orientation != "reversed" {
		t.Fatal("reload flipped the house card")
	}
	same := create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "pick", "cards": houses,
	})
	if asYearlyCards(t, same["house_cards"])[1].Orientation != "reversed" {
		t.Fatal("resubmit changed orientation")
	}
	changed := append([]map[string]any{}, houses...)
	changed[1]["orientation"] = "upright"
	msg, raw = call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "pick", "cards": changed,
	})
	if !strings.Contains(msg, "已固定") || yearlyErrorCode(t, raw) != "yearly_cards_fixed" {
		t.Fatalf("replace houses: %s %s", msg, yearlyErrorCode(t, raw))
	}
	if asYearlyCards(t, listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")["house_cards"])[1].Orientation != "reversed" {
		t.Fatal("rejected submit overwrote the house card")
	}

	msg, raw = call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/domains", map[string]any{
		"mode": "pick",
		"cards": []map[string]any{
			{"number": 23, "position": 1, "orientation": "upright"},
			{"number": 37, "position": 2, "orientation": "reversed"},
			{"number": 51, "position": 3, "orientation": "upright"},
			{"number": 68, "position": 4, "orientation": "reversed"},
		},
	})
	if !strings.Contains(msg, "5 张") || yearlyErrorCode(t, raw) != "yearly_cards_count" {
		t.Fatalf("short seasons: %s %s", msg, yearlyErrorCode(t, raw))
	}
	if len(asYearlyCards(t, listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")["season_cards"])) != 0 {
		t.Fatal("invalid seasons were saved")
	}
	domains := create(t, ts, token, "/api/app/v1/yearly-reports/2026/domains", map[string]any{
		"mode": "pick",
		"cards": []map[string]any{
			{"number": 68, "position": 4, "orientation": "reversed"},
			{"number": 51, "position": 3, "orientation": "upright"},
			{"number": 37, "position": 2, "orientation": "reversed"},
			{"number": 23, "position": 1, "orientation": "upright"},
			{"number": 22, "position": 5, "orientation": "upright"},
		},
	})
	if domains["step"] != "generate" {
		t.Fatalf("after client seasons: %#v", domains["step"])
	}
	seasons := asYearlyCards(t, domains["season_cards"])
	mirror := asYearlyCards(t, domains["domain_cards"])
	if len(seasons) != 5 || len(mirror) != 5 || seasons[1].Name != "圣杯王牌" || seasons[1].Orientation != "reversed" || seasons[3].Name != "星币四" || seasons[3].Orientation != "reversed" || seasons[4].Name != "世界" {
		t.Fatalf("season orientation: %#v", seasons)
	}
	if seasons[0].CardID != cards[0].CardID {
		t.Fatalf("seasons should be allowed to reuse a house card: %#v %#v", seasons[0], cards[0])
	}
	reloaded := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if asYearlyCards(t, reloaded["season_cards"])[3].Orientation != "reversed" {
		t.Fatal("reload flipped the season card")
	}
}

func TestYearlyClientCardsDoNotOverwritePartial(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearpartial")
	if _, err := store.Exec(t.Context(), `INSERT INTO subscriptions(user_id, sku_kind, status, starts_at, expires_at)
		VALUES ($1,'year','active',now(), now() + interval '365 days')`, uid); err != nil {
		t.Fatal(err)
	}
	create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "pick", "numbers": []int{1, 14},
	})
	seq := []int{1, 14, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	full := make([]map[string]any, 12)
	for i, n := range seq {
		full[i] = map[string]any{"number": n, "position": i + 1, "orientation": "upright"}
	}
	full[0]["orientation"] = "reversed"
	msg, raw := call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "pick", "cards": full,
	})
	if !strings.Contains(msg, "不能覆盖") || yearlyErrorCode(t, raw) != "yearly_cards_partial" {
		t.Fatalf("overwrite partial: %s %s", msg, yearlyErrorCode(t, raw))
	}
	kept := asYearlyCards(t, listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")["house_cards"])
	if len(kept) != 2 || kept[0].Name != "愚者" || kept[0].Orientation != "upright" || kept[1].Name != "死神" {
		t.Fatalf("partial cards changed: %#v", kept)
	}
	full[0]["orientation"] = "upright"
	done := create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{
		"mode": "pick", "cards": full,
	})
	cards := asYearlyCards(t, done["house_cards"])
	if done["step"] != "domains" || len(cards) != 12 || cards[0].Orientation != "upright" || cards[1].Name != "死神" || cards[1].Orientation != "upright" || cards[11].Orientation != "upright" {
		t.Fatalf("continue partial: %#v %#v", done["step"], cards)
	}
}

func yearlyErrorCode(t *testing.T, raw []byte) string {
	t.Helper()
	var env struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env.ErrorCode
}

func TestYearlyDeadWorkerResumesFromJob(t *testing.T) {
	store, app, ts := newMergeApp(t)
	token, uid := registerUser(t, ts, store, "yearresume")
	if _, err := store.Exec(t.Context(), `INSERT INTO subscriptions(user_id, sku_kind, status, starts_at, expires_at)
		VALUES ($1,'year','active',now(), now() + interval '365 days')`, uid); err != nil {
		t.Fatal(err)
	}
	drawYearlyRandomFull(t, ts, token)
	if _, err := store.Exec(t.Context(), `UPDATE yearly_reports SET report_status='failed', fail_reason='test leftover' WHERE report_status='generating' AND user_id<>$1`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `DELETE FROM bindings WHERE task='interpret'`); err != nil {
		t.Fatal(err)
	}
	admin := login(t, ts, "/api/admin/v1/auth/login", map[string]string{"username": "admin", "password": testAdminPassword})
	vendor := create(t, ts, admin.access, "/api/admin/v1/vendors", map[string]any{
		"name": "年运续跑演示", "base_url": ts.URL + "/demo/openai/v1", "api_key": "k", "models": []string{"demo"}, "enabled": true,
	})
	must(t, ts, admin.access, http.MethodPut, "/api/admin/v1/bindings/interpret",
		map[string]any{"vendor_id": vendor["id"], "model": "demo"})
	if _, err := store.Exec(t.Context(), `UPDATE yearly_reports SET report_status='generating', report='', fail_reason=NULL, updated_at=now() WHERE user_id=$1 AND year=2026`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO ai_jobs(kind, user_id, yearly_year, status, started_at) VALUES ('yearly',$1,2026,'running',now())`, uid); err != nil {
		t.Fatal(err)
	}
	view := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if view["report_status"] != "generating" {
		t.Fatalf("fresh get resumed: %#v", view["report_status"])
	}
	var jobs int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE user_id=$1 AND kind='yearly' AND yearly_year=2026`, uid).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 {
		t.Fatalf("fresh get started another job: %d", jobs)
	}
	n, err := app.ResumeYearlyJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("startup resume: %d", n)
	}
	deadline := time.Now().Add(8 * time.Second)
	for view["report_status"] != "ready" && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
		view = listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	}
	if view["report_status"] != "ready" {
		t.Fatalf("startup resume did not finish: %#v", view["report_status"])
	}
	if _, err := store.Exec(t.Context(), `UPDATE yearly_reports SET report_status='generating', report='', fail_reason=NULL, updated_at=now()-interval '1 day' WHERE user_id=$1 AND year=2026`, uid); err != nil {
		t.Fatal(err)
	}
	view = listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	deadline = time.Now().Add(8 * time.Second)
	for view["report_status"] != "ready" && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
		view = listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	}
	if view["report_status"] != "ready" {
		t.Fatalf("stale get did not resume: %#v fail=%v", view["report_status"], view["fail_reason"])
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE user_id=$1 AND kind='yearly' AND yearly_year=2026`, uid).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 3 {
		t.Fatalf("jobs after startup and stale get: %d", jobs)
	}
	var interrupted int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM ai_jobs WHERE user_id=$1 AND kind='yearly' AND status='failed' AND error_text='生成中断，可重试'`, uid).Scan(&interrupted); err != nil {
		t.Fatal(err)
	}
	if interrupted < 1 {
		t.Fatalf("interrupted jobs: %d", interrupted)
	}
}

func TestYearlyRhythmRandomDraw(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearrand")
	if _, err := store.Exec(t.Context(), `INSERT INTO subscriptions(user_id, sku_kind, status, starts_at, expires_at)
		VALUES ($1,'year','active',now(), now() + interval '365 days')`, uid); err != nil {
		t.Fatal(err)
	}
	putOne(t, ts, token, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1988-03-08", "birth_time": "14:05", "birth_place": "杭州",
	})
	var drawn map[string]any
	for i := 0; i < 12; i++ {
		drawn = create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{})
	}
	cards := asYearlyCards(t, drawn["rhythm_cards"])
	if len(cards) != 12 || drawn["step"] != "domains" {
		t.Fatalf("random 12: step=%v %#v", drawn["step"], cards)
	}
	if cards[0].PositionName != "自我" || cards[11].PositionName != "潜意识" {
		t.Fatalf("house names: %#v", cards)
	}
	seen := map[int]bool{}
	for _, card := range cards {
		if seen[card.CardID] {
			t.Fatalf("dup card: %#v", cards)
		}
		seen[card.CardID] = true
	}
	var second map[string]any
	for i := 0; i < 5; i++ {
		second = create(t, ts, token, "/api/app/v1/yearly-reports/2026/domains", map[string]any{})
	}
	dCards := asYearlyCards(t, second["domain_cards"])
	if len(dCards) != 5 || second["step"] != "generate" {
		t.Fatalf("random 5: step=%v %#v", second["step"], dCards)
	}
	if dCards[0].PositionName != "春" || dCards[3].PositionName != "冬" || dCards[4].PositionName != "核心" {
		t.Fatalf("season names: %#v", dCards)
	}
	seasonSeen := map[int]bool{}
	for _, card := range dCards {
		if seasonSeen[card.CardID] {
			t.Fatalf("dup season card: %#v", dCards)
		}
		if !yearlyCardInSeasonPool(card.Position, card.CardID) {
			t.Fatalf("season pool: %#v", card)
		}
		seasonSeen[card.CardID] = true
	}
}

func TestYearlyStandalonePurchaseCompletes(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearbuy")
	if _, err := store.Exec(t.Context(), `INSERT INTO yearly_reports(user_id, year, unlocked, unlock_source, unlocked_at)
		VALUES ($1, 2026, TRUE, 'purchase', now())`, uid); err != nil {
		t.Fatal(err)
	}
	open := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if open["unlocked"] != true || open["unlock_source"] != "purchase" || open["standalone_purchase"] != true {
		t.Fatalf("purchased: %#v", open)
	}
	putOne(t, ts, token, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1992-02-02", "birth_time": "09:15", "birth_place": "南京", "gender": "女性",
	})
	drawYearlyRandomFull(t, ts, token)
	if _, err := store.Exec(t.Context(), `DELETE FROM bindings WHERE task='interpret'`); err != nil {
		t.Fatal(err)
	}
	msg, _ := call(t, ts, token, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if strings.Contains(msg, "开通会员") || strings.Contains(msg, "内购") {
		t.Fatalf("purchase still blocked: %s", msg)
	}
	if !strings.Contains(msg, "未绑定") && !strings.Contains(msg, "解读失败") {
		t.Fatalf("generate: %s", msg)
	}
	if quotaOf(t, store, uid) != 0 {
		t.Fatal("standalone generate spent quota")
	}

	memberToken, memberID := registerUser(t, ts, store, "yearmember")
	setMember(t, store, memberID, "month")
	seedGift(t, store, memberID, 1)
	resetDiamondCost(t, store)
	setDiamondCost(t, store, 3)
	visible := list(t, ts, memberToken, "/api/app/v1/iap/skus?kind=yearly_unlock")
	if len(visible) == 0 {
		t.Fatal("month member should see yearly_unlock")
	}
	view := listOne(t, ts, memberToken, "/api/app/v1/yearly-reports/2026")
	if view["unlocked"] != false || view["standalone_purchase"] != true {
		t.Fatalf("month member still buys yearly: %#v", view)
	}
	blocked, _ := call(t, ts, memberToken, http.MethodPut, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1990-01-01", "birth_time": "10:00", "birth_place": "北京",
	})
	if !strings.Contains(blocked, "内购") {
		t.Fatalf("month member unlocked without purchase: %s", blocked)
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO yearly_reports(user_id, year, unlocked, unlock_source, unlocked_at)
		VALUES ($1, 2026, TRUE, 'purchase', now())`, memberID); err != nil {
		t.Fatal(err)
	}
	putOne(t, ts, memberToken, "/api/app/v1/yearly-reports/2026/profile", map[string]any{
		"birth_date": "1990-01-01", "birth_time": "10:00", "birth_place": "北京",
	})
	drawYearlyRandomFull(t, ts, memberToken)
	msg, _ = call(t, ts, memberToken, http.MethodPost, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if !strings.Contains(msg, "额度不足") {
		t.Fatalf("empty pool: %s", msg)
	}
	var left int
	if err := store.QueryRow(t.Context(), `SELECT remaining FROM registration_gifts WHERE user_id=$1`, memberID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Fatalf("yearly used the gift %d", left)
	}
}

func TestYearlyUsageStatusHelpers(t *testing.T) {
	if got := yearlyUsageStatus(false, "ready"); got != "locked" {
		t.Fatalf("locked: %s", got)
	}
	if got := yearlyUsageStatus(true, "pending"); got != "pending" {
		t.Fatalf("pending: %s", got)
	}
	if got := yearlyUsageStatus(true, "generating"); got != "generating" {
		t.Fatalf("generating: %s", got)
	}
	if got := yearlyUsageStatus(true, "ready"); got != "ready" {
		t.Fatalf("ready: %s", got)
	}
	if got := yearlyUsageStatus(true, "failed"); got != "failed" {
		t.Fatalf("failed: %s", got)
	}
	if got := yearlyUsageStatus(true, ""); got != "pending" {
		t.Fatalf("empty report status: %s", got)
	}
}

func TestYearlyMemberGETPersistsAcceptanceAndExposesFields(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearaccept")
	locked := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if locked["usage_status"] != "locked" || locked["unlocked_at"] != nil {
		t.Fatalf("locked usage: %#v", locked)
	}
	var n int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM yearly_reports WHERE user_id=$1 AND year=2026`, uid).Scan(&n); err != nil || n != 0 {
		t.Fatalf("no row before member: n=%d err=%v", n, err)
	}

	if _, err := store.Exec(t.Context(), `INSERT INTO subscriptions(user_id, sku_kind, status, starts_at, expires_at)
		VALUES ($1,'year','active',now(), now() + interval '365 days')`, uid); err != nil {
		t.Fatal(err)
	}
	first := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if first["unlocked"] != true || first["usage_status"] != "pending" {
		t.Fatalf("member first GET: %#v", first)
	}
	at1, _ := first["unlocked_at"].(string)
	if at1 == "" {
		t.Fatalf("unlocked_at missing: %#v", first)
	}
	var unlocked bool
	var unlockedAt string
	if err := store.QueryRow(t.Context(), `SELECT unlocked, unlocked_at::text FROM yearly_reports WHERE user_id=$1 AND year=2026`, uid).
		Scan(&unlocked, &unlockedAt); err != nil || !unlocked || unlockedAt == "" {
		t.Fatalf("row after member GET: unlocked=%v at=%q err=%v", unlocked, unlockedAt, err)
	}

	second := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	at2, _ := second["unlocked_at"].(string)
	if at2 != at1 {
		t.Fatalf("unlocked_at overwritten: %q -> %q", at1, at2)
	}
}

func TestYearlyOncePerYearAndDeleteReadingKeepsQualification(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "yearonce")
	fixed := "2026-01-15T08:00:00Z"
	if _, err := store.Exec(t.Context(), `INSERT INTO yearly_reports(
		user_id, year, unlocked, unlock_source, unlocked_at, profile_at,
		rhythm_cards, domain_cards, report_status, report, generated_at)
		VALUES ($1, 2026, TRUE, 'purchase', $2::timestamptz, $2::timestamptz,
			'[{"card_id":0}]', '[{"card_id":1}]', 'ready', '已生成全文', $2::timestamptz)`, uid, fixed); err != nil {
		t.Fatal(err)
	}
	view := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if view["usage_status"] != "ready" || view["report"] != "已生成全文" {
		t.Fatalf("ready view: %#v", view)
	}
	// Re-generate must reuse the same yearly row (once per natural year).
	again := create(t, ts, token, "/api/app/v1/yearly-reports/2026/generate", map[string]any{})
	if again["report"] != "已生成全文" || again["usage_status"] != "ready" {
		t.Fatalf("regenerate reused: %#v", again)
	}
	var at string
	if err := store.QueryRow(t.Context(), `SELECT unlocked_at::text FROM yearly_reports WHERE user_id=$1 AND year=2026`, uid).Scan(&at); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(at, "2026-01-15") {
		t.Fatalf("acceptance time changed: %q", at)
	}

	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "随便问问", "type": "normal"})
	id := asID(reading["id"])
	must(t, ts, token, http.MethodDelete, fmt.Sprintf("/api/app/v1/readings/%d", id), nil)
	var stillUnlocked bool
	var rows int
	if err := store.QueryRow(t.Context(), `SELECT unlocked FROM yearly_reports WHERE user_id=$1 AND year=2026`, uid).Scan(&stillUnlocked); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM yearly_reports WHERE user_id=$1 AND year=2026`, uid).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if !stillUnlocked || rows != 1 {
		t.Fatalf("delete reading restored/cleared yearly: unlocked=%v rows=%d", stillUnlocked, rows)
	}
	after := listOne(t, ts, token, "/api/app/v1/yearly-reports/2026")
	if after["unlocked"] != true || after["usage_status"] != "ready" {
		t.Fatalf("after delete reading: %#v", after)
	}
}

func drawYearlyRandomFull(t *testing.T, ts *httptest.Server, token string) {
	t.Helper()
	for i := 0; i < 12; i++ {
		create(t, ts, token, "/api/app/v1/yearly-reports/2026/rhythm", map[string]any{})
	}
	for i := 0; i < 5; i++ {
		create(t, ts, token, "/api/app/v1/yearly-reports/2026/domains", map[string]any{})
	}
}

func putOne(t *testing.T, ts *httptest.Server, token, path string, body any) map[string]any {
	t.Helper()
	msg, raw := call(t, ts, token, http.MethodPut, path, body)
	if msg != "" {
		t.Fatalf("PUT %s: %s", path, msg)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

func asYearlyCards(t *testing.T, raw any) []drawnCard {
	t.Helper()
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var cards []drawnCard
	if err := json.Unmarshal(b, &cards); err != nil {
		t.Fatal(err, string(b))
	}
	return cards
}
