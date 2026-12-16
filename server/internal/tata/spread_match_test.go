package tata

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
)

func assertRandomFallbackPair(t *testing.T, items []any) {
	t.Helper()
	if len(items) != 2 {
		t.Fatalf("want 2 fallback spreads: %#v", items)
	}
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)
	if first["recommended"] != true || second["recommended"] != false {
		t.Fatalf("fallback badge: %#v %#v", first, second)
	}
	basic, multi := false, false
	for _, raw := range items {
		count, _ := raw.(map[string]any)["card_count"].(float64)
		switch {
		case count >= 1 && count <= 3:
			basic = true
		case count >= 4:
			multi = true
		}
	}
	if !basic || !multi {
		t.Fatalf("fallback should cover both zones: %#v", items)
	}
}

func pairKey(items []any) string {
	names := make([]string, 0, len(items))
	for _, raw := range items {
		name, _ := raw.(map[string]any)["name"].(string)
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, "|")
}

func TestFillUnmatchedZonesVariesByQuestion(t *testing.T) {
	rows := make([]dbSpreadRow, 0, len(ordinarySpreadSeeds()))
	for i, item := range ordinarySpreadSeeds() {
		rows = append(rows, dbSpreadRow{ID: int64(i + 1), Name: item.Name, Count: item.Cards, Depth: item.Group})
	}
	empty := matchCandidate{}
	basic, multi := fillUnmatchedZones(rows, empty, empty, "最近运势如何")
	againBasic, againMulti := fillUnmatchedZones(rows, empty, empty, "最近运势如何")
	if basic.row.ID != againBasic.row.ID || multi.row.ID != againMulti.row.ID {
		t.Fatal("same question should be stable")
	}
	if !inReadingZone(basic.row.Count, zoneBasic) || !inReadingZone(multi.row.Count, zoneMulti) {
		t.Fatalf("zones: %s %s", basic.row.Name, multi.row.Name)
	}
	otherBasic, otherMulti := fillUnmatchedZones(rows, empty, empty, "下周的整体运势")
	if basic.row.ID == otherBasic.row.ID && multi.row.ID == otherMulti.row.ID {
		t.Fatalf("different questions collapsed: %s / %s", basic.row.Name, multi.row.Name)
	}
	kept := matchCandidate{row: dbSpreadRow{ID: 99, Name: "六张关系牌阵", Count: 6, Depth: "advanced"}, zone: zoneMulti}
	filled, stayed := fillUnmatchedZones(rows, empty, kept, "他对我是什么感觉")
	if stayed.row.ID != 99 || !inReadingZone(filled.row.Count, zoneBasic) {
		t.Fatalf("kept multi=%s filled basic=%s", stayed.row.Name, filled.row.Name)
	}
}

func TestBuildQuestionMatchSnapshotHeuristics(t *testing.T) {
	statusCases := []struct {
		q, intent, structure string
		dual                 bool
		status               string
	}{
		{"!!!", "", "", false, detectionStatusInvalid},
		{"工作运势怎么样", "", "", false, detectionStatusBroad},
		{"我应该接受这份工作吗？", "I01", "S01", false, detectionStatusSpecific},
		{"要不要换工作", "I01", "S01", false, detectionStatusSpecific},
		{"他还会联系我吗", "I01", "S01", false, detectionStatusSpecific},
		{"今晚适合表白吗", "I01", "S01", false, detectionStatusSpecific},
		{"我应该分手吗", "I01", "S01", false, detectionStatusSpecific},
		{"A和B我选哪个", "I11", "S05", true, detectionStatusSpecific},
		{"这段关系的过去现在未来", "I04A", "S02", false, detectionStatusSpecific},
		{"接下来三个月工作会顺利吗", "I04A", "S02", false, detectionStatusSpecific},
		{"我该如何提升职场表现", "I10A", "S04", false, detectionStatusSpecific},
		{"他对我是什么感觉", "I12B", "S06", false, detectionStatusSpecific},
		{"选A还是B比较好", "I11", "S05", true, detectionStatusSpecific},
	}
	for _, tc := range statusCases {
		snap := buildQuestionMatchSnapshot(tc.q)
		if snap.DetectionStatus != tc.status || snap.MainIntent != tc.intent || snap.MainStructure != tc.structure || snap.HasDualOptions != tc.dual {
			t.Fatalf("%q => %#v want status=%s intent=%s structure=%s dual=%v",
				tc.q, snap, tc.status, tc.intent, tc.structure, tc.dual)
		}
	}

	intent, structure, dual := inferIntentStructure("这件事的根源是什么")
	if intent != "I05B" || structure != "S03" || dual {
		t.Fatalf("infer root: %s %s %v", intent, structure, dual)
	}
}

func TestSpreadMatchPicksByIntent(t *testing.T) {
	cfg := embeddedSpreadMatchConfig
	rows := []dbSpreadRow{
		{ID: 1, Name: "单张牌占卜"},
		{ID: 2, Name: "过去·现在·未来"},
		{ID: 3, Name: "时间流"},
		{ID: 11, Name: "问题解决牌阵"},
		{ID: 13, Name: "六张关系牌阵"},
		{ID: 8, Name: "简单十字牌阵"},
	}

	pick := func(intent, structure string) string {
		best, status := cfg.match(questionMatchSnapshot{
			FormalQuestion:  "x",
			DetectionStatus: detectionStatusSpecific,
			MainIntent:      intent,
			MainStructure:   structure,
			IntentRelation:  "single",
		}, rows)
		if status != matchStatusMatched {
			t.Fatalf("%s/%s status=%s", intent, structure, status)
		}
		return best.row.Name
	}
	if got := pick("I01", "S01"); got != "单张牌占卜" {
		t.Fatalf("I01 => %s", got)
	}
	if got := pick("I04A", "S02"); got != "过去·现在·未来" && got != "时间流" {
		t.Fatalf("I04A => %s", got)
	}
	if got := pick("I12B", "S06"); got != "六张关系牌阵" {
		t.Fatalf("I12B => %s", got)
	}
	if got := pick("I10A", "S04"); got != "问题解决牌阵" {
		t.Fatalf("I10A => %s", got)
	}
}

func TestSpreadMatchPrefersListedSpreadOverAlias(t *testing.T) {
	cfg := embeddedSpreadMatchConfig
	snap := buildQuestionMatchSnapshot("接下来一个月，我的生活重心应该放在哪里？")
	if snap.MainIntent != "I04A" || snap.MainStructure != "S02" {
		t.Fatalf("snapshot: %#v", snap)
	}
	rows := []dbSpreadRow{
		{ID: 1, Name: "时间流", Count: 3},
		{ID: 9, Name: "过去·现在·未来", Count: 3, Depth: "quick"},
		{ID: 8, Name: "简单十字牌阵", Count: 4, Depth: "advanced"},
	}
	best, status := cfg.match(snap, rows)
	if status != matchStatusMatched || best.row.Name != "过去·现在·未来" {
		t.Fatalf("alias won over catalog: status=%s name=%s", status, best.row.Name)
	}
	onlyAlias := []dbSpreadRow{{ID: 1, Name: "时间流", Count: 3}}
	best, status = cfg.match(snap, onlyAlias)
	if status != matchStatusMatched || best.row.Name != "时间流" {
		t.Fatalf("sole alias: status=%s name=%s", status, best.row.Name)
	}
}

func TestHistoryResumeRetargetsHiddenTimeFlow(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "hiddenspread")
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"question": "接下来一个月，我的生活重心应该放在哪里？", "type": "normal", "source": "preset",
	})
	rid := asID(reading["id"])
	hidden := ensureTimeFlow(t, store)
	var canon int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM spreads WHERE name='过去·现在·未来' AND theme_key='' AND depth_group<>'' AND enabled=true ORDER BY id LIMIT 1`).Scan(&canon); err != nil {
		t.Fatal(err)
	}
	if hidden == canon {
		t.Fatal("time flow and catalog spread collapsed")
	}
	selected := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread", rid), map[string]any{
		"spread_id": hidden, "draw_mode": "normal",
	})
	if asID(selected["spread_id"]) != hidden {
		t.Fatalf("select keeps the submitted spread, got %v", selected["spread_id"])
	}
	detail := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d", rid))
	if asID(detail["spread_id"]) != canon {
		t.Fatalf("detail spread_id=%v want %d", detail["spread_id"], canon)
	}
	var stored int64
	if err := store.QueryRow(t.Context(), `SELECT spread_id FROM readings WHERE id=$1`, rid).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != canon {
		t.Fatalf("stored spread_id=%d want %d", stored, canon)
	}
	found := false
	for _, item := range appSpreadItems(t, ts, token) {
		if asID(item["id"]) == canon {
			found = true
		}
		if asID(item["id"]) == hidden {
			t.Fatalf("alias leaked into GET /spreads: %#v", item)
		}
	}
	if !found {
		t.Fatal("catalog twin missing from GET /spreads")
	}
	if _, err := store.Exec(t.Context(), `UPDATE readings SET spread_id=$1, spread_name='时间流' WHERE id=$2`, hidden, rid); err != nil {
		t.Fatal(err)
	}
	list := listOne(t, ts, token, "/api/app/v1/readings?limit=20")
	items, _ := list["items"].([]any)
	seen := false
	for _, raw := range items {
		row := raw.(map[string]any)
		if asID(row["id"]) != rid {
			continue
		}
		seen = true
		if asID(row["spread_id"]) != canon {
			t.Fatalf("list spread_id=%v", row["spread_id"])
		}
	}
	if !seen {
		t.Fatal("reading missing from history")
	}
}

func TestMatchBothZonesRequiresBasicAndMulti(t *testing.T) {
	cfg := embeddedSpreadMatchConfig
	rows := []dbSpreadRow{
		{ID: 1, Name: "单张牌占卜", Count: 1},
		{ID: 8, Name: "简单十字牌阵", Count: 4},
		{ID: 13, Name: "六张关系牌阵", Count: 6},
	}
	basic, multi, status := cfg.matchBothZones(questionMatchSnapshot{
		FormalQuestion:  "我应该接受这份工作吗？",
		DetectionStatus: detectionStatusSpecific,
		MainIntent:      "I01",
		MainStructure:   "S01",
		IntentRelation:  "single",
	}, rows)
	if status != matchStatusMatched || basic.row.Name != "单张牌占卜" || multi.row.Name != "简单十字牌阵" {
		t.Fatalf("I01 both zones: status=%s basic=%s multi=%s", status, basic.row.Name, multi.row.Name)
	}

	_, _, incomplete := cfg.matchBothZones(questionMatchSnapshot{
		FormalQuestion:  "他对我是什么感觉",
		DetectionStatus: detectionStatusSpecific,
		MainIntent:      "I12B",
		MainStructure:   "S06",
		IntentRelation:  "single",
	}, rows)
	if incomplete != matchStatusConfigIncomplete {
		t.Fatalf("I12B only maps to multi: status=%s", incomplete)
	}
}

func TestSpreadMatchRejectsPendingRuntimeI11(t *testing.T) {
	cfg := embeddedSpreadMatchConfig
	rows := []dbSpreadRow{
		{ID: 5, Name: "选择A·选择B·综合建议"},
		{ID: 17, Name: "七张双路径选择牌阵"},
		{ID: 1, Name: "单张牌占卜"},
	}
	_, status := cfg.match(questionMatchSnapshot{
		FormalQuestion:  "A还是B",
		DetectionStatus: detectionStatusSpecific,
		MainIntent:      "I11",
		MainStructure:   "S05",
		HasDualOptions:  true,
		IntentRelation:  "single",
	}, rows)
	if status != matchStatusNoMatchMainIntent {
		t.Fatalf("pending I11-C should not admit: %s", status)
	}
}

func TestRecommendLocalMatchAPI(t *testing.T) {
	store, ts := newMergeServer(t)
	withoutDetectBinding(t, store)
	token, _ := registerUser(t, ts, store, "spreadmatch")

	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "我应该接受这份工作吗？", "type": "normal"})
	payload := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", asID(reading["id"])), map[string]any{})
	items, _ := payload["recommended_spreads"].([]any)
	if payload["match_status"] != matchStatusMatched || len(items) != 2 {
		t.Fatalf("specific recommend: %#v", payload)
	}
	badge, other := items[0].(map[string]any), items[1].(map[string]any)
	if badge["recommended"] != true || other["recommended"] != false {
		t.Fatalf("only one badge allowed: %#v %#v", badge, other)
	}
	if badge["name"] != "单张牌占卜" {
		t.Fatalf("I01 basic should win badge: %#v", badge)
	}
	if badge["category"] != zoneBasic || other["category"] != zoneMulti {
		t.Fatalf("zones: %#v %#v", badge, other)
	}
	if payload["mapping_status"] != "draft_v1" || payload["main_intent"] != "I01" || payload["main_structure"] != "S01" {
		t.Fatalf("snapshot fields: %#v", payload)
	}
	if payload["reason"] != "local_match" && payload["reason"] != "no_entitlement" {
		t.Fatalf("reason: %#v", payload["reason"])
	}

	trend := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "接下来三个月，我的财务状况会有什么变化？", "type": "normal"})
	trendRec := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", asID(trend["id"])), map[string]any{})
	trendItems, _ := trendRec["recommended_spreads"].([]any)
	if trendRec["match_status"] != matchStatusMatched || trendRec["main_intent"] != "I04A" || len(trendItems) != 2 {
		t.Fatalf("finance trend recommend: %#v", trendRec)
	}
	trendBadge, trendOther := trendItems[0].(map[string]any), trendItems[1].(map[string]any)
	if trendBadge["recommended"] != true || trendOther["recommended"] != false {
		t.Fatalf("trend should badge one spread: %#v %#v", trendBadge, trendOther)
	}
	if trendBadge["category"] == trendOther["category"] {
		t.Fatalf("trend zones should differ: %#v %#v", trendBadge, trendOther)
	}

	broad := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "最近运势如何", "type": "normal"})
	broadRec := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", asID(broad["id"])), map[string]any{})
	if broadRec["match_status"] != matchStatusInputNotMatchable {
		t.Fatalf("broad should be INPUT_NOT_MATCHABLE: %#v", broadRec)
	}
	broadItems, _ := broadRec["recommended_spreads"].([]any)
	assertRandomFallbackPair(t, broadItems)
	again := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", asID(broad["id"])), map[string]any{})
	againItems, _ := again["recommended_spreads"].([]any)
	if pairKey(againItems) != pairKey(broadItems) {
		t.Fatalf("same question should stay stable: %#v vs %#v", broadItems, againItems)
	}

	week := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "下周的整体运势", "type": "normal"})
	weekRec := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", asID(week["id"])), map[string]any{})
	if weekRec["match_status"] != matchStatusInputNotMatchable {
		t.Fatalf("week fortune should stay broad: %#v", weekRec["match_status"])
	}
	weekItems, _ := weekRec["recommended_spreads"].([]any)
	assertRandomFallbackPair(t, weekItems)
	if pairKey(weekItems) == pairKey(broadItems) {
		t.Fatalf("different questions collapsed to the same pair: %#v", weekItems)
	}

	untyped := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "我最近的工作怎么样？", "type": "normal"})
	untypedRec := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", asID(untyped["id"])), map[string]any{})
	if untypedRec["detection_status"] != detectionStatusSpecific || untypedRec["main_intent"] != "" {
		t.Fatalf("keyword miss should not pretend I01: %#v", untypedRec)
	}
	untypedItems, _ := untypedRec["recommended_spreads"].([]any)
	assertRandomFallbackPair(t, untypedItems)

	invalid := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "????", "type": "normal"})
	invalidRec := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/recommend", asID(invalid["id"])), map[string]any{})
	if invalidRec["match_status"] != matchStatusInputNotMatchable {
		t.Fatalf("invalid should be INPUT_NOT_MATCHABLE: %#v", invalidRec)
	}
	_ = http.StatusOK
}

func TestSpreadChoicesBroadUsesFallbackPair(t *testing.T) {
	store, ts := newMergeServer(t)
	withoutDetectBinding(t, store)
	token, _ := registerUser(t, ts, store, "choicesfallback")
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "下周的整体运势", "type": "normal"})
	choices := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread-choices", asID(reading["id"])))
	msgs, _ := choices["messages"].([]any)
	spreads, _ := msgs[0].(map[string]any)["spreads"].([]any)
	if len(spreads) != 2 {
		t.Fatalf("broad choices should be the fallback pair: %#v", spreads)
	}
	assertRandomFallbackPair(t, spreads)
}

func TestExploreSpreadChoicesUsesThemeSpreads(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "explorechoices")
	var themeSpreadID int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM spreads WHERE theme_key='yes_or_no' AND enabled=true ORDER BY id LIMIT 1`).Scan(&themeSpreadID); err != nil {
		t.Fatal(err)
	}
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"type": "explore", "source": "explore", "theme_key": "yes_or_no",
	})
	rid := asID(reading["id"])
	choices := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread-choices", rid))
	msgs, _ := choices["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages: %#v", choices)
	}
	choose := msgs[0].(map[string]any)
	if choose["draw_modes"] == nil || choose["draw_mode_label"] == nil {
		t.Fatalf("explore should expose draw_modes: %#v", choose)
	}
	if choose["title"] != "先确认牌阵和张数，再选择抽牌方式。" {
		t.Fatalf("explore title: %#v", choose["title"])
	}
	spreads, _ := choose["spreads"].([]any)
	if len(spreads) == 0 {
		t.Fatalf("empty explore spreads: %#v", choose)
	}
	found := false
	for _, raw := range spreads {
		row := raw.(map[string]any)
		if asID(row["id"]) == themeSpreadID {
			found = true
		}
		// Must not leak normal (theme_key='') catalog ids that selectSpread rejects.
		if name, _ := row["name"].(string); name == "时间流" || name == "单张牌占卜" {
			t.Fatalf("explore choices leaked normal spread: %#v", row)
		}
	}
	if !found {
		t.Fatalf("missing yes_or_no spread %d: %#v", themeSpreadID, spreads)
	}
	must(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", rid), map[string]any{
		"spread_id": themeSpreadID,
	})
}

func TestSelectSpreadBlankDrawModeTreatedAsOmitted(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "blankdrawmode")
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"question": "他还会联系我吗", "source": "preset",
	})
	rid := asID(reading["id"])
	var spreadID int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM spreads WHERE theme_key='' AND enabled=true AND card_count=1 ORDER BY id LIMIT 1`).Scan(&spreadID); err != nil {
		t.Fatal(err)
	}
	// Blank must not return「抽牌方式不正确」; logged-in normal still needs a real mode.
	msg, _ := call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", rid), map[string]any{
		"spread_id": spreadID, "draw_mode": "",
	})
	if msg == "抽牌方式不正确" {
		t.Fatalf("blank draw_mode should be omitted, got %q", msg)
	}
	if msg != "请先选择抽牌方式" {
		t.Fatalf("want 请先选择抽牌方式, got %q", msg)
	}
	msg, _ = call(t, ts, token, http.MethodPost, fmt.Sprintf("/api/app/v1/readings/%d/spread", rid), map[string]any{
		"spread_id": spreadID, "draw_mode": "   ",
	})
	if msg == "抽牌方式不正确" {
		t.Fatalf("whitespace draw_mode should be omitted, got %q", msg)
	}
}

func TestExploreSelectSpreadAllowsNumerology(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "explorenumerology")
	var themeSpreadID int64
	if err := store.QueryRow(t.Context(), `SELECT id FROM spreads WHERE theme_key='yes_or_no' AND enabled=true ORDER BY id LIMIT 1`).Scan(&themeSpreadID); err != nil {
		t.Fatal(err)
	}
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{
		"type": "explore", "source": "explore", "theme_key": "yes_or_no",
	})
	rid := asID(reading["id"])
	got := create(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread", rid), map[string]any{
		"spread_id": themeSpreadID, "draw_mode": "numerology",
	})
	if got["draw_mode"] != "numerology" {
		t.Fatalf("draw_mode: %#v", got["draw_mode"])
	}
	if got["status"] != "SPREAD_SELECTED" {
		t.Fatalf("status: %#v", got["status"])
	}
	if got["continue"] != "numerology" {
		t.Fatalf("continue: %#v want numerology", got["continue"])
	}
	if got["stage"] != "pending_numerology" {
		t.Fatalf("stage: %#v", got["stage"])
	}
}

func TestSpreadChoicesOverlaysLocalRecommend(t *testing.T) {
	store, ts := newMergeServer(t)
	token, _ := registerUser(t, ts, store, "choicesmatch")
	reading := create(t, ts, token, "/api/app/v1/readings", map[string]any{"question": "我应该接受这份工作吗？", "type": "normal"})
	rid := asID(reading["id"])
	choices := listOne(t, ts, token, fmt.Sprintf("/api/app/v1/readings/%d/spread-choices", rid))
	msgs, _ := choices["messages"].([]any)
	if len(msgs) == 0 {
		t.Fatalf("no messages: %#v", choices)
	}
	choose := msgs[0].(map[string]any)
	spreads, _ := choose["spreads"].([]any)
	if len(spreads) != 2 {
		t.Fatalf("MATCHED should return exactly two zone picks: %#v", choose)
	}
	first := spreads[0].(map[string]any)
	second := spreads[1].(map[string]any)
	if first["name"] != "单张牌占卜" || first["recommended"] != true {
		t.Fatalf("matched first: %#v", first)
	}
	if second["recommended"] != false {
		t.Fatalf("second must not carry badge: %#v", second)
	}
	if first["positions"] == nil {
		t.Fatalf("positions missing: %#v", first)
	}
	if choose["more_spreads"] != nil {
		t.Fatalf("more_spreads should be omitted; full catalog is GET /spreads: %#v", choose["more_spreads"])
	}
	if choices["deck"] == nil && choices["deck_back_url"] == nil {
		t.Fatalf("deck back missing: %#v", choices)
	}
	recCount := 0
	for _, raw := range spreads {
		if raw.(map[string]any)["recommended"] == true {
			recCount++
		}
	}
	if recCount != 1 {
		t.Fatalf("recommended count=%d spreads=%#v", recCount, spreads)
	}
}
