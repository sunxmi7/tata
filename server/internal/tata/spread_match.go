package tata

import (
	"context"
	_ "embed"
	"encoding/json"
	"hash/fnv"
	"math/rand/v2"
	"net/http"
	"sort"
	"strings"
)

//go:embed spread_match_config.json
var spreadMatchConfigJSON []byte

const (
	matchStatusMatched           = "MATCHED"
	matchStatusNoMatch           = "NO_MATCH"
	matchStatusNoMatchMainIntent = "NO_MATCH_MAIN_INTENT"
	matchStatusInputNotMatchable = "INPUT_NOT_MATCHABLE"
	matchStatusConfigIncomplete  = "CONFIG_INCOMPLETE"
	detectionStatusInvalid       = "invalid"
	detectionStatusBroad         = "broad"
	detectionStatusSpecific      = "specific"
	coverageDirect               = "D"
	coverageCombined             = "C"
	mappingValidationSupported   = "supported"
	structureMatchYes            = "MATCH"
	structureMatchNo             = "NO_MATCH"
	zoneBasic                    = "basic"
	zoneMulti                    = "multi"
	zoneBasicLabel               = "基础解读"
	zoneMultiLabel               = "多维解读"
)

type intentCoverage struct {
	Coverage string `json:"coverage"`
	Status   string `json:"status"`
}

type spreadCatalogEntry struct {
	Code            string                    `json:"code"`
	Names           []string                  `json:"names"`
	Recommendable   bool                      `json:"recommendable"`
	StructuresMatch []string                  `json:"structures_match"`
	Intents         map[string]intentCoverage `json:"intents"`
}

type spreadMatchConfig struct {
	Version             string               `json:"version"`
	MappingStatus       string               `json:"mapping_status"`
	PriorityStatus      string               `json:"priority_status"`
	PriorityByStructure map[string][]string  `json:"priority_by_structure"`
	Spreads             []spreadCatalogEntry `json:"spreads"`
	byName              map[string]*spreadCatalogEntry
}

type questionMatchSnapshot struct {
	FormalQuestion   string
	DetectionStatus  string
	MainIntent       string
	MainStructure    string
	SecondaryIntents []string
	HasDualOptions   bool
	IntentRelation   string
}

type dbSpreadRow struct {
	ID    int64
	Name  string
	Desc  string
	Short string
	Count int
	Thumb string
	Depth string
	DBRec bool
}

type matchCandidate struct {
	row            dbSpreadRow
	cfg            *spreadCatalogEntry
	mainCoverage   string
	secondaryCount int
	structureMatch string
	priorityRank   int
	zone           string
}

var embeddedSpreadMatchConfig = mustLoadSpreadMatchConfig()

func mustLoadSpreadMatchConfig() *spreadMatchConfig {
	cfg, err := parseSpreadMatchConfig(spreadMatchConfigJSON)
	if err != nil {
		panic("spread_match_config: " + err.Error())
	}
	return cfg
}

func parseSpreadMatchConfig(raw []byte) (*spreadMatchConfig, error) {
	var cfg spreadMatchConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	cfg.byName = map[string]*spreadCatalogEntry{}
	for i := range cfg.Spreads {
		entry := &cfg.Spreads[i]
		for _, name := range entry.Names {
			key := normalizeSpreadName(name)
			if key == "" {
				continue
			}
			cfg.byName[key] = entry
		}
	}
	return &cfg, nil
}

func normalizeSpreadName(name string) string {
	s := strings.TrimSpace(name)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "·", "")
	s = strings.ReplaceAll(s, "•", "")
	s = strings.ReplaceAll(s, "/", "")
	s = strings.ReplaceAll(s, "／", "")
	return strings.ToLower(s)
}

// readingZone maps card_count onto the two select-screen regions from 牌阵检测规则.
func readingZone(cardCount int) (zone, label string) {
	switch {
	case cardCount >= 1 && cardCount <= 3:
		return zoneBasic, zoneBasicLabel
	case cardCount >= 4:
		return zoneMulti, zoneMultiLabel
	default:
		return "", ""
	}
}

func inReadingZone(cardCount int, zone string) bool {
	z, _ := readingZone(cardCount)
	return z != "" && z == zone
}

// buildQuestionMatchSnapshot is the question-detection layer for recommend.
// It reuses detectQuestion for invalid/specific/broad, then applies keyword
// heuristics only for specific questions to emit main_intent / main_structure.
func buildQuestionMatchSnapshot(raw string) questionMatchSnapshot {
	det := detectQuestion(raw)
	snap := questionMatchSnapshot{
		FormalQuestion:  det.Normalized,
		DetectionStatus: string(det.Kind),
		IntentRelation:  "single",
	}
	switch det.Kind {
	case questionInvalid:
		snap.DetectionStatus = detectionStatusInvalid
		return snap
	case questionBroad:
		snap.DetectionStatus = detectionStatusBroad
		return snap
	}
	snap.DetectionStatus = detectionStatusSpecific
	intent, structure, dual := inferIntentStructure(det.Normalized)
	snap.MainIntent = intent
	snap.MainStructure = structure
	snap.HasDualOptions = dual
	return snap
}

// inferIntentStructure is the keyword heuristic layer (question-detection side).
// The matcher only consumes the resulting snapshot fields.
func inferIntentStructure(q string) (intent, structure string, dual bool) {
	lower := strings.ToLower(q)
	switch {
	case hasDualOptionHints(q, lower):
		return "I11", "S05", true
	case containsAny(q, "为什么", "原因", "根源", "起因"):
		if strings.Contains(q, "根源") || strings.Contains(q, "深层") {
			return "I05B", "S03", false
		}
		return "I05A", "S03", false
	case containsAny(q, "怎么办", "如何提升", "怎么提升", "如何改善", "怎么改善", "该怎么", "建议", "应该如何", "该如何", "如何才能", "怎样才能", "怎么才能"):
		return "I10A", "S04", false
	case containsAny(q, "过去现在未来", "过去·现在·未来", "会怎样", "接下来", "未来", "发展趋势", "走向", "变化", "如何发展"):
		if containsAny(q, "结果", "结局", "最终") {
			return "I04B", "S02", false
		}
		return "I04A", "S02", false
	case containsAny(q, "对我什么感觉", "对我是什么感觉", "对我的感觉", "对我的态度", "怎么看我", "怎么想我", "真实态度"):
		return "I12B", "S06", false
	case containsAny(q, "要不要", "该不该", "应不应该", "能不能", "会不会", "能否", "适合吗", "联系我吗", "表白吗", "分手吗", "复合吗") ||
		(strings.HasSuffix(strings.TrimRight(q, "？?！!。．.、 "), "吗") && containsAny(q, "应该", "接受", "辞", "买", "去", "留", "会", "能", "适合", "联系", "表白", "分手", "复合", "值得")):
		return "I01", "S01", false
	case containsAny(strings.ReplaceAll(q, "其他", ""), "关系", "他", "她", "对方", "男友", "女友", "对象", "伴侣", "感情"):
		return "I13A", "S06", false
	default:
		// No keyword hit is not a yes/no question. Leaving intent empty skips the
		// matcher so the select screen can vary the two zones instead of always
		// landing on the I01 pair.
		return "", "", false
	}
}

func hasDualOptionHints(q, lower string) bool {
	if containsAny(q, "选A还是B", "选a还是b", "两个选项", "选项A", "选项B", "A还是B", "a还是b", "选哪个", "哪个更好", "二选一") {
		return true
	}
	if strings.Contains(q, "还是") && containsAny(q, "还是选", "还是去", "还是留", "还是换", "还是继续") {
		return true
	}
	if strings.Contains(lower, "还是") && (strings.Contains(lower, "选") || strings.Count(q, "还是") >= 1) {
		// "A还是B" style without the specific phrases above.
		if strings.Contains(q, "还是") && !strings.Contains(q, "还是不是") {
			left := strings.ContainsAny(q, "ABCDabcd") || containsAny(q, "留", "走", "去", "换", "继续", "辞职", "接受")
			return left
		}
	}
	return false
}

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if w != "" && strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func (cfg *spreadMatchConfig) lookupByName(name string) *spreadCatalogEntry {
	if cfg == nil {
		return nil
	}
	return cfg.byName[normalizeSpreadName(name)]
}

func (cfg *spreadMatchConfig) admitCoverage(entry *spreadCatalogEntry, intent string) (string, bool) {
	if entry == nil || intent == "" {
		return "", false
	}
	cov, ok := entry.Intents[intent]
	if !ok {
		return "", false
	}
	if cov.Status != mappingValidationSupported {
		return "", false
	}
	if cov.Coverage != coverageDirect && cov.Coverage != coverageCombined {
		return "", false
	}
	return cov.Coverage, true
}

func (cfg *spreadMatchConfig) structureMatchStatus(entry *spreadCatalogEntry, structure string) string {
	if entry == nil || structure == "" {
		return structureMatchNo
	}
	for _, s := range entry.StructuresMatch {
		if s == structure {
			return structureMatchYes
		}
	}
	return structureMatchNo
}

func (cfg *spreadMatchConfig) priorityRank(structure, code string) int {
	list := cfg.PriorityByStructure[structure]
	for i, id := range list {
		if id == code {
			return i
		}
	}
	return 999
}

func candidateLess(a, b matchCandidate) bool {
	if a.mainCoverage != b.mainCoverage {
		return a.mainCoverage == coverageDirect && b.mainCoverage != coverageDirect
	}
	if a.secondaryCount != b.secondaryCount {
		return a.secondaryCount > b.secondaryCount
	}
	if a.structureMatch != b.structureMatch {
		return a.structureMatch == structureMatchYes && b.structureMatch != structureMatchYes
	}
	if a.priorityRank != b.priorityRank {
		return a.priorityRank < b.priorityRank
	}
	// 「时间流」这类 depth_group 为空的别名不在 GET /spreads 里。
	// 同名目录牌阵（过去·现在·未来）在册时优先用它，历史续做才能按 spread_id 找到牌阵。
	aListed := strings.TrimSpace(a.row.Depth) != ""
	bListed := strings.TrimSpace(b.row.Depth) != ""
	if aListed != bListed {
		return aListed
	}
	return a.row.ID < b.row.ID
}

func (cfg *spreadMatchConfig) collectCandidates(snap questionMatchSnapshot, rows []dbSpreadRow, zone string) []matchCandidate {
	candidates := make([]matchCandidate, 0, len(rows))
	for _, row := range rows {
		if zone != "" && !inReadingZone(row.Count, zone) {
			continue
		}
		entry := cfg.lookupByName(row.Name)
		if entry == nil || !entry.Recommendable {
			continue
		}
		coverage, ok := cfg.admitCoverage(entry, snap.MainIntent)
		if !ok {
			continue
		}
		// Dual-path layouts (05/17): I11 requires explicit dual-option evidence.
		// Other intents still follow the capability table (e.g. 05 admits I10A D).
		if (entry.Code == "05" || entry.Code == "17") && snap.MainIntent == "I11" && !snap.HasDualOptions {
			continue
		}
		sec := 0
		for _, intent := range snap.SecondaryIntents {
			if _, ok := cfg.admitCoverage(entry, intent); ok {
				sec++
			}
		}
		z, _ := readingZone(row.Count)
		candidates = append(candidates, matchCandidate{
			row:            row,
			cfg:            entry,
			mainCoverage:   coverage,
			secondaryCount: sec,
			structureMatch: cfg.structureMatchStatus(entry, snap.MainStructure),
			priorityRank:   cfg.priorityRank(snap.MainStructure, entry.Code),
			zone:           z,
		})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidateLess(candidates[i], candidates[j])
	})
	return candidates
}

// match keeps a single best pick across the whole catalog (tests / helpers).
func (cfg *spreadMatchConfig) match(snap questionMatchSnapshot, rows []dbSpreadRow) (matchCandidate, string) {
	empty := matchCandidate{}
	if status := matchSnapshotGate(snap); status != "" {
		return empty, status
	}
	cands := cfg.collectCandidates(snap, rows, "")
	if len(cands) == 0 {
		return empty, matchStatusNoMatchMainIntent
	}
	return cands[0], matchStatusMatched
}

// matchBothZones picks one best spread in 基础解读 (1–3) and one in 多维解读 (4+).
// Formal MATCHED only when both zones have a capability-admitted pick.
func (cfg *spreadMatchConfig) matchBothZones(snap questionMatchSnapshot, rows []dbSpreadRow) (basic, multi matchCandidate, status string) {
	empty := matchCandidate{}
	if status := matchSnapshotGate(snap); status != "" {
		return empty, empty, status
	}
	basicCands := cfg.collectCandidates(snap, rows, zoneBasic)
	multiCands := cfg.collectCandidates(snap, rows, zoneMulti)
	basicOK := len(basicCands) > 0
	multiOK := len(multiCands) > 0
	if basicOK {
		basic = basicCands[0]
	}
	if multiOK {
		multi = multiCands[0]
	}
	switch {
	case basicOK && multiOK:
		return basic, multi, matchStatusMatched
	case !basicOK && !multiOK:
		return empty, empty, matchStatusNoMatchMainIntent
	default:
		// Do not fabricate the missing zone; surface config gap for product mapping.
		return basic, multi, matchStatusConfigIncomplete
	}
}

func matchSnapshotGate(snap questionMatchSnapshot) string {
	if snap.DetectionStatus != detectionStatusSpecific {
		return matchStatusInputNotMatchable
	}
	if strings.TrimSpace(snap.FormalQuestion) == "" || snap.MainIntent == "" || snap.MainStructure == "" {
		return matchStatusInputNotMatchable
	}
	if snap.IntentRelation == "independent_multi_topic" {
		return matchStatusInputNotMatchable
	}
	return ""
}

func (a *App) loadOrdinarySpreadsForMatch(ctx context.Context) ([]dbSpreadRow, error) {
	rows, err := a.Store.Query(ctx, `SELECT id, name, description, short_sentence, card_count, recommended, thumbnail, depth_group
		FROM spreads WHERE enabled=true AND theme_key='' ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []dbSpreadRow{}
	for rows.Next() {
		var row dbSpreadRow
		if err := rows.Scan(&row.ID, &row.Name, &row.Desc, &row.Short, &row.Count, &row.DBRec, &row.Thumb, &row.Depth); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func recommendSpreadItem(r *http.Request, cand matchCandidate, badge bool) map[string]any {
	row := cand.row
	zone, label := readingZone(row.Count)
	item := map[string]any{
		"id": row.ID, "name": T(r.Context(), row.Name), "description": T(r.Context(), row.Desc),
		"short_sentence": T(r.Context(), row.Short), "card_count": row.Count, "recommended": badge,
		"thumbnail":   absoluteAssetURL(r, deckPreviewURL(row.Thumb)),
		"depth_group": row.Depth, "depth_label": T(r.Context(), depthLabel(row.Depth)),
		"category": zone, "category_label": T(r.Context(), label),
	}
	if cand.cfg != nil && cand.cfg.Code != "" {
		item["spread_code"] = cand.cfg.Code
	}
	if cand.mainCoverage != "" {
		item["coverage"] = cand.mainCoverage
	}
	return item
}

func (a *App) attachRecommendation(r *http.Request, readingID int64, out map[string]any, allowModel bool) error {
	cfg := embeddedSpreadMatchConfig
	out["recommended_spreads"] = []map[string]any{}
	out["match_status"] = matchStatusNoMatch
	out["mapping_status"] = cfg.MappingStatus
	if cfg.PriorityStatus != "" {
		out["priority_status"] = cfg.PriorityStatus
	}

	question, _ := out["question"].(string)
	snap := buildQuestionMatchSnapshot(question)
	if allowModel {
		if _, ai, used := a.resolveDetect(r.Context(), readingID, question, ""); used {
			snap = snapFromAI(snap, ai)
			out["model_called"] = true
			out["source"] = "model"
		}
	}
	out["detection_status"] = snap.DetectionStatus
	out["main_intent"] = snap.MainIntent
	out["main_structure"] = snap.MainStructure
	if snap.HasDualOptions {
		out["has_dual_options"] = true
	}

	rows, err := a.loadOrdinarySpreadsForMatch(r.Context())
	if err != nil {
		return err
	}

	basic, multi, status := cfg.matchBothZones(snap, rows)
	out["match_status"] = status
	basicReal, multiReal := basic.row.ID > 0, multi.row.ID > 0
	if status != matchStatusMatched {
		basic, multi = fillUnmatchedZones(rows, basic, multi, snap.FormalQuestion)
	}
	if basic.row.ID > 0 && multi.row.ID > 0 {
		first, second := orderRecommendedPair(basic, multi, basicReal, multiReal)
		out["recommended_spreads"] = []map[string]any{
			recommendSpreadItem(r, first, true),
			recommendSpreadItem(r, second, false),
		}
		return nil
	}
	if status == matchStatusConfigIncomplete {
		list := []map[string]any{}
		if basicReal {
			list = append(list, recommendSpreadItem(r, basic, false))
		}
		if multiReal {
			list = append(list, recommendSpreadItem(r, multi, false))
		}
		out["recommended_spreads"] = list
	}
	return nil
}

// fillUnmatchedZones keeps a real zone pick and fills each empty zone with one
// catalog spread. The pick is random across questions and stable for the same
// question, so recommend and spread-choices agree and a refresh does not jump.
func fillUnmatchedZones(rows []dbSpreadRow, basic, multi matchCandidate, question string) (matchCandidate, matchCandidate) {
	if basic.row.ID > 0 && multi.row.ID > 0 {
		return basic, multi
	}
	rng := fallbackRand(question)
	if basic.row.ID == 0 {
		basic = randomZoneCandidate(rows, zoneBasic, rng)
	}
	if multi.row.ID == 0 {
		multi = randomZoneCandidate(rows, zoneMulti, rng)
	}
	return basic, multi
}

func fallbackRand(question string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.TrimSpace(question)))
	return rand.New(rand.NewPCG(h.Sum64(), 0x9e3779b97f4a7c15))
}

func randomZoneCandidate(rows []dbSpreadRow, zone string, rng *rand.Rand) matchCandidate {
	pool := make([]dbSpreadRow, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Depth) == "" || !inReadingZone(row.Count, zone) {
			continue
		}
		pool = append(pool, row)
	}
	if len(pool) == 0 {
		return matchCandidate{}
	}
	row := pool[rng.IntN(len(pool))]
	return matchCandidate{row: row, zone: zone}
}

func orderRecommendedPair(basic, multi matchCandidate, basicReal, multiReal bool) (matchCandidate, matchCandidate) {
	switch {
	case basicReal && !multiReal:
		return basic, multi
	case multiReal && !basicReal:
		return multi, basic
	default:
		if candidateLess(multi, basic) {
			return multi, basic
		}
		return basic, multi
	}
}
