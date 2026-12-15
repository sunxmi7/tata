package tata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Pixso 1034:13493 / 661：十二宫 12 张人生领域，不是月份。
// 含义与《年度运势解读规则 1.0.0》的领域口径一致，生成时以这里的 position_meaning 为准。
var yearlyHousePositions = []position{
	{1, "自我", "自我认知、个人状态与外在表现。看自我认识、内在状态、个人表达及面对环境的方式。不得扩展到其他生活领域。"},
	{2, "财富", "金钱、收入、资源与物质安全感。看资源管理、财务观念、物质积累、投入与支出。不得写成具体收入金额。"},
	{3, "沟通", "表达、学习、交流与信息获取。看沟通方式、学习状态、信息处理及日常交流。"},
	{4, "家庭", "家庭、居住环境与家庭关系。看家庭氛围、居住安排、家庭责任及稳定支持。"},
	{5, "创造", "创造力、兴趣、娱乐与自我表达。看兴趣发展、创作表现、个人愉悦感及表达空间。"},
	{6, "日常", "日常事务、生活习惯、工作流程与身心照料。看作息、日常安排、事务管理、精力分配及生活秩序。不得写成疾病诊断。"},
	{7, "伴侣", "伴侣关系、一对一关系与合作。看亲密关系、双方相处、独立性、合作及关系边界。不得写成对方的真实想法。"},
	{8, "深层", "深层关系、共享资源、转变与心理深处。看共享资源、深层变化、面对不确定性及内在转化。"},
	{9, "远行", "远行、进修、视野拓展与跨地域经历。看学习深造、旅行、迁移、认知拓展及长期视野。"},
	{10, "事业", "职业发展、社会角色与事业目标。看职业方向、发展空间、责任、成就及社会角色。不得断言必然升职。"},
	{11, "社群", "朋友、社交圈、团队与长期愿景。看社交连接、群体支持、团队关系及长期目标。"},
	{12, "潜意识", "内在情绪、潜在模式与隐藏压力。看内在需求、潜在动力、隐性压力及内在模式。"},
}

// Pixso 661:207：四季 4 张春夏秋冬，不是六个生活领域。
var yearlySeasonPositions = []position{
	{1, "春", "1–3月。年初启动、方向调整、开始阶段。这是阶段节奏，不是新的生活领域。"},
	{2, "夏", "4–6月。发展过程、精力投入、阶段表现。这是阶段节奏，不是新的生活领域。"},
	{3, "秋", "7–9月。阶段成果、压力变化、必要调整。这是阶段节奏，不是新的生活领域。"},
	{4, "冬", "10–12月。年末收尾、整合、总结与恢复。这是阶段节奏，不是新的生活领域。"},
}

type yearlyRow struct {
	unlocked     bool
	source       string
	unlockedAt   sql.NullTime
	birthDate    string
	birthTime    string
	birthPlace   string
	gender       string
	profileAt    sql.NullTime
	rhythmJSON   string
	domainJSON   string
	report       string
	reportStatus string
	failReason   sql.NullString
	generatedAt  sql.NullTime
	updatedAt    time.Time
}

// yearlyUsageStatus is the App/Admin unified usage field for the yearly entitlement record.
// locked = not yet accepted; otherwise mirrors report_status (pending/generating/ready/failed).
func yearlyUsageStatus(unlocked bool, reportStatus string) string {
	if !unlocked {
		return "locked"
	}
	switch reportStatus {
	case "generating", "ready", "failed":
		return reportStatus
	default:
		return "pending"
	}
}

func (a *App) appYearlyProfile(w http.ResponseWriter, r *http.Request) error {
	uid, year, err := a.yearlyActor(r)
	if err != nil {
		return err
	}
	var req struct {
		BirthDate  string `json:"birth_date"`
		BirthTime  string `json:"birth_time"`
		BirthPlace string `json:"birth_place"`
		Gender     string `json:"gender"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	birth, err := parseYearlyBirthDate(req.BirthDate)
	if err != nil {
		return err
	}
	birthTime, err := parseYearlyBirthTime(req.BirthTime)
	if err != nil {
		return err
	}
	birthPlace, err := parseYearlyBirthPlace(req.BirthPlace)
	if err != nil {
		return err
	}
	gender, err := normalizeGender(req.Gender)
	if err != nil {
		return err
	}
	if err := a.requireYearlyUnlocked(r.Context(), uid, year); err != nil {
		return err
	}
	if _, err := a.Store.Exec(r.Context(), `UPDATE app_users SET
		birth_date=COALESCE(NULLIF($1,''), birth_date),
		birth_time=COALESCE(NULLIF($2,''), birth_time),
		birth_place=COALESCE(NULLIF($3,''), birth_place),
		gender=COALESCE(NULLIF($4,''), gender)
		WHERE id=$5`, birth, birthTime, birthPlace, gender, uid); err != nil {
		return err
	}
	if gender == "" {
		_ = a.Store.QueryRow(r.Context(), `SELECT COALESCE(gender,'') FROM app_users WHERE id=$1`, uid).Scan(&gender)
	}
	if err := a.ensureYearlyRow(r.Context(), uid, year, ""); err != nil {
		return err
	}
	if _, err := a.Store.Exec(r.Context(), `UPDATE yearly_reports SET birth_date=$1, birth_time=$2, birth_place=$3, gender=$4, profile_at=now()
		WHERE user_id=$5 AND year=$6`, birth, birthTime, birthPlace, gender, uid, year); err != nil {
		return err
	}
	view, err := a.buildYearlyReport(r.Context(), uid, year, r)
	if err != nil {
		return err
	}
	writeOK(w, view)
	return nil
}

func (a *App) appYearlyRhythm(w http.ResponseWriter, r *http.Request) error {
	return a.yearlyDraw(w, r, "rhythm")
}

func (a *App) appYearlyDomains(w http.ResponseWriter, r *http.Request) error {
	return a.yearlyDraw(w, r, "domains")
}

func (a *App) yearlyDraw(w http.ResponseWriter, r *http.Request, kind string) error {
	uid, year, err := a.yearlyActor(r)
	if err != nil {
		return err
	}
	var req struct {
		Mode    string `json:"mode"`
		Numbers []int  `json:"numbers"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := a.requireYearlyUnlocked(r.Context(), uid, year); err != nil {
		return err
	}
	if err := a.ensureYearlyRow(r.Context(), uid, year, ""); err != nil {
		return err
	}
	row, err := a.loadYearlyRow(r.Context(), uid, year)
	if err != nil {
		return err
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		if len(req.Numbers) > 0 {
			mode = "pick"
		} else {
			mode = "normal"
		}
	}
	if mode != "normal" && mode != "pick" {
		return biz("抽牌方式不正确")
	}
	var positions []position
	var existingRaw string
	switch kind {
	case "rhythm":
		positions = yearlyHousePositions
		existingRaw = row.rhythmJSON
	case "domains":
		if err := checkYearlySpread(mustDraw(row.rhythmJSON), yearlyHousePositions, map[int]bool{}); err != nil {
			return biz("请先抽完十二宫牌阵")
		}
		positions = yearlySeasonPositions
		existingRaw = row.domainJSON
	default:
		return biz("抽牌步骤不正确")
	}
	existing, err := loadYearlyDrawn(existingRaw)
	if err != nil {
		return err
	}
	if len(existing) >= len(positions) {
		if kind == "rhythm" {
			return biz("十二宫牌已固定")
		}
		return biz("四季牌已固定")
	}
	seen := map[int]bool{}
	for _, card := range existing {
		seen[card.CardID] = true
	}
	remaining := positions[len(existing):]
	var drawn []drawnCard
	if mode == "pick" {
		n := len(req.Numbers)
		if n < 1 || n > len(remaining) {
			return biz("灵数个数超过剩余牌位")
		}
		drawn, err = drawCardsNumerologySkipping(remaining[:n], req.Numbers, seen)
	} else {
		drawn, err = drawCardsSkipping(remaining[:1], seen)
	}
	if err != nil {
		if err.Error() == "这张牌已经用过" {
			return biz("同一套牌不能重复")
		}
		return err
	}
	cards := append(existing, drawn...)
	col := "rhythm_cards"
	if kind == "domains" {
		col = "domain_cards"
	}
	if _, err := a.Store.Exec(r.Context(), `UPDATE yearly_reports SET `+col+`=$1 WHERE user_id=$2 AND year=$3`, mustJSON(cards), uid, year); err != nil {
		return err
	}
	view, err := a.buildYearlyReport(r.Context(), uid, year, r)
	if err != nil {
		return err
	}
	writeOK(w, view)
	return nil
}

func (a *App) appYearlyGenerate(w http.ResponseWriter, r *http.Request) error {
	if wantsSSE(r) {
		return a.appYearlyGenerateStream(w, r)
	}
	uid, year, err := a.yearlyActor(r)
	if err != nil {
		return err
	}
	var req struct{}
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := a.requireYearlyUnlocked(r.Context(), uid, year); err != nil {
		return err
	}
	if err := a.ensureYearlyRow(r.Context(), uid, year, ""); err != nil {
		return err
	}
	row, err := a.loadYearlyRow(r.Context(), uid, year)
	if err != nil {
		return err
	}
	if row.reportStatus == "ready" && strings.TrimSpace(row.report) != "" {
		view, err := a.buildYearlyReport(r.Context(), uid, year, r)
		if err != nil {
			return err
		}
		writeOK(w, view)
		return nil
	}
	if err := yearlyDrawReady(row); err != nil {
		return err
	}
	if err := a.chargeYearlyGenerate(r.Context(), uid, year); err != nil {
		return err
	}
	if _, err := a.ensureYearlyJob(r.Context(), uid, year, row); err != nil {
		return err
	}
	view, err := a.buildYearlyReport(r.Context(), uid, year, r)
	if err != nil {
		return err
	}
	writeOK(w, view)
	return nil
}

func (a *App) yearlyActor(r *http.Request) (int64, int, error) {
	uid, err := a.requireAppUser(r)
	if err != nil {
		return 0, 0, err
	}
	year, err := pathID(r)
	if err != nil {
		return 0, 0, err
	}
	if year < 2000 || year > 2100 {
		return 0, 0, biz("年份不正确")
	}
	return uid, int(year), nil
}

func (a *App) requireYearlyUnlocked(ctx context.Context, uid int64, year int) error {
	yearSub, err := a.hasYearSubscription(ctx, uid)
	if err != nil {
		return err
	}
	if yearSub {
		return nil
	}
	row, err := a.loadYearlyRow(ctx, uid, year)
	if err != nil {
		return err
	}
	if row.unlocked {
		return nil
	}
	return biz("年卡未开通，请通过内购单独解锁")
}

func (a *App) chargeYearlyGenerate(ctx context.Context, uid int64, year int) error {
	member, err := hasActiveMembership(ctx, a.Store, uid)
	if err != nil {
		return err
	}
	if !member {
		row, err := a.loadYearlyRow(ctx, uid, year)
		if err != nil {
			return err
		}
		if row.unlocked {
			return nil
		}
		return biz("年卡未开通，请通过内购单独解锁")
	}
	key := fmt.Sprintf("yearly:%d:%d", uid, year)
	tx, err := a.Store.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var existing string
	err = tx.QueryRow(ctx, `SELECT entitlement FROM quota_charges WHERE user_id=$1 AND charge_key=$2`, uid, key).Scan(&existing)
	if err == nil {
		return tx.Commit(ctx)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	decision, err := chargeMemberQuota(ctx, tx, chargeOpts{
		UserID: uid, ReadingID: 0, ChargeKey: key, Cycle: cycleOf(time.Now()),
		ResumeAction: resumeHold, PoolOnly: true,
	})
	if err != nil {
		return err
	}
	if !decision.Continue {
		_ = tx.Commit(ctx)
		if decision.Message != "" {
			return biz(decision.Message)
		}
		return biz(paywallNeedQuota)
	}
	return tx.Commit(ctx)
}

func (a *App) ensureYearlyRow(ctx context.Context, uid int64, year int, source string) error {
	yearSub, err := a.hasYearSubscription(ctx, uid)
	if err != nil {
		return err
	}
	if source == "" {
		member, err := hasActiveMembership(ctx, a.Store, uid)
		if err != nil {
			return err
		}
		switch {
		case yearSub:
			source = "year_subscription"
		case member:
			source = "membership"
		default:
			source = "purchase"
		}
	}
	// unlocked_at is formal acceptance time; COALESCE keeps the first write.
	_, err = a.Store.Exec(ctx, `INSERT INTO yearly_reports(user_id, year, unlocked, unlock_source, unlocked_at)
		VALUES ($1,$2,TRUE,$3,now())
		ON CONFLICT (user_id, year) DO UPDATE SET
			unlocked=TRUE,
			unlock_source=CASE WHEN yearly_reports.unlock_source IN ('','membership') THEN EXCLUDED.unlock_source ELSE yearly_reports.unlock_source END,
			unlocked_at=COALESCE(yearly_reports.unlocked_at, now())`, uid, year, source)
	return err
}

func (a *App) loadYearlyRow(ctx context.Context, uid int64, year int) (yearlyRow, error) {
	var row yearlyRow
	err := a.Store.QueryRow(ctx, `SELECT unlocked, unlock_source, unlocked_at, COALESCE(birth_date,''), COALESCE(birth_time,''), COALESCE(birth_place,''), COALESCE(gender,''), profile_at,
		COALESCE(rhythm_cards,''), COALESCE(domain_cards,''), COALESCE(report,''), COALESCE(report_status,'pending'), fail_reason, generated_at, updated_at
		FROM yearly_reports WHERE user_id=$1 AND year=$2`, uid, year).Scan(
		&row.unlocked, &row.source, &row.unlockedAt, &row.birthDate, &row.birthTime, &row.birthPlace, &row.gender, &row.profileAt,
		&row.rhythmJSON, &row.domainJSON, &row.report, &row.reportStatus, &row.failReason, &row.generatedAt, &row.updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return yearlyRow{reportStatus: "pending"}, nil
	}
	return row, err
}

func (a *App) attachYearlyFlow(ctx context.Context, r *http.Request, uid int64, year int, view map[string]any) error {
	row, err := a.loadYearlyRow(ctx, uid, year)
	if err != nil {
		return err
	}
	// 查询只读库。进程重启后协程没了，超过供应商超时再加 15 秒没有新进展，就按已经写下的任务重新拉起来。
	if row.reportStatus == "generating" {
		_, _ = a.ensureYearlyJob(ctx, uid, year, row)
	}
	var userBirth, userTime, userPlace, userGender sql.NullString
	_ = a.Store.QueryRow(ctx, `SELECT birth_date, birth_time, birth_place, gender FROM app_users WHERE id=$1`, uid).Scan(&userBirth, &userTime, &userPlace, &userGender)
	birth := row.birthDate
	if birth == "" {
		birth = strings.TrimSpace(userBirth.String)
	}
	birthTime := row.birthTime
	if birthTime == "" {
		birthTime = strings.TrimSpace(userTime.String)
	}
	birthPlace := row.birthPlace
	if birthPlace == "" {
		birthPlace = strings.TrimSpace(userPlace.String)
	}
	gender := row.gender
	if gender == "" {
		gender = strings.TrimSpace(userGender.String)
	}
	profileDone := row.profileAt.Valid
	houses := a.yearlyCardsView(ctx, r, row.rhythmJSON)
	seasons := a.yearlyCardsView(ctx, r, row.domainJSON)
	unlocked, _ := view["unlocked"].(bool)
	if unlocked && !row.unlocked {
		// Member virtual unlock must still have been persisted by buildYearlyReport.
		row.unlocked = true
	}
	step := yearlyStep(unlocked, len(houses), len(seasons), row.reportStatus)
	view["step"] = step
	view["usage_status"] = yearlyUsageStatus(unlocked, row.reportStatus)
	view["unlocked_at"] = nullTime(row.unlockedAt)
	view["profile"] = map[string]any{
		"birth_date":  nullableConfig(birth),
		"birth_time":  nullableConfig(birthTime),
		"birth_place": nullableConfig(birthPlace),
		"gender":      nullableConfig(gender),
		"completed":   profileDone,
	}
	view["rhythm_cards"] = houses
	view["domain_cards"] = seasons
	view["house_cards"] = houses
	view["season_cards"] = seasons
	view["report"] = nullableConfig(row.report)
	view["report_status"] = row.reportStatus
	view["generated_at"] = nullTime(row.generatedAt)
	if !row.updatedAt.IsZero() {
		view["updated_at"] = row.updatedAt
	}
	view["fail_reason"] = localizeString(ctx, nullString(row.failReason))
	view["steps"] = []map[string]any{
		{"key": "rhythm", "title": T(ctx, "抽取十二宫牌阵"), "done": len(houses) == 12, "required": 12, "drawn": len(houses)},
		{"key": "domains", "title": T(ctx, "抽取四季牌阵"), "done": len(seasons) == 4, "required": 4, "drawn": len(seasons)},
		{"key": "generate", "title": T(ctx, "生成年度报告"), "done": row.reportStatus == "ready"},
	}
	detail, ready := decodeYearlyDetail(row.report)
	applyYearlyDetail(ctx, houses, seasons, detail, ready)
	view["theme_title"] = nil
	view["theme_body"] = nil
	view["keywords"] = nil
	view["advice"] = nil
	view["letter"] = nil
	if ready {
		view["theme_title"] = detail.ThemeTitle
		view["theme_subtitle"] = emptyAsNil(detail.ThemeSubtitle)
		view["overview_title"] = emptyAsNil(detail.OverviewTitle)
		view["theme_body"] = detail.ThemeBody
		view["keywords"] = detail.Keywords
		view["advice"] = detail.Advice
		title := detail.LetterTitle
		if title == "" {
			title = "写给这一年的你"
		}
		view["letter"] = map[string]any{
			"title":      T(ctx, title),
			"paragraphs": detail.Letter,
			"sign":       fmt.Sprintf("TATA · %d", year),
		}
		view["share_summary"] = detail.ShareSummary
		view["share_blessing"] = detail.ShareBlessing
		if detail.Energy.CardID != 0 {
			view["energy"] = map[string]any{
				"card_id": detail.Energy.CardID, "name": T(ctx, detail.Energy.Name),
				"orientation": detail.Energy.Orientation, "keywords": detail.Energy.Keywords,
			}
		}
	}
	return nil
}

func yearlyStep(unlocked bool, houseN, seasonN int, reportStatus string) string {
	if !unlocked {
		return "locked"
	}
	if houseN < 12 {
		return "rhythm"
	}
	if seasonN < 4 {
		return "domains"
	}
	if reportStatus == "ready" {
		return "ready"
	}
	if reportStatus == "generating" {
		return "generating"
	}
	return "generate"
}

func (a *App) yearlyCardsView(ctx context.Context, r *http.Request, raw string) []map[string]any {
	if strings.TrimSpace(raw) == "" {
		return []map[string]any{}
	}
	var cards []map[string]any
	if json.Unmarshal([]byte(raw), &cards) != nil {
		return []map[string]any{}
	}
	cfg := a.cardConfig(ctx)
	for _, card := range cards {
		name, _ := card["name"].(string)
		card["card_thumbnail"] = absoluteAssetAny(r, resolveCardThumbnail(cfg, name))
		if name != "" {
			card["name"] = localizeCardName(ctx, cfg, name)
		}
		if pos, ok := card["position_name"].(string); ok && pos != "" {
			if en, months, known := seasonFace(pos); known {
				card["name_en"] = en
				card["months"] = T(ctx, months)
			}
			card["position_name"] = T(ctx, pos)
		}
	}
	return cards
}

func parseYearlyBirthDate(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", biz("请填写出生日期")
	}
	t, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return "", biz("出生日期格式应为 YYYY-MM-DD")
	}
	today := beijingNow()
	if t.After(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, today.Location())) {
		return "", biz("出生日期不能是未来")
	}
	if t.Year() < 1900 {
		return "", biz("出生日期不正确")
	}
	return t.Format("2006-01-02"), nil
}

func parseYearlyBirthTime(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", biz("请填写出生时间")
	}
	if t, err := time.Parse("15:04", raw); err == nil {
		return t.Format("15:04"), nil
	}
	if t, err := time.Parse("15:04:05", raw); err == nil {
		return t.Format("15:04"), nil
	}
	return "", biz("出生时间格式应为 HH:MM")
}

func parseYearlyBirthPlace(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", biz("请填写出生地点")
	}
	n := utf8.RuneCountInString(raw)
	if n > 80 {
		return "", biz("出生地点过长")
	}
	return raw, nil
}

func yearlyDrawReady(row yearlyRow) error {
	if strings.TrimSpace(row.rhythmJSON) == "" {
		return biz("请先抽完十二宫牌阵")
	}
	if strings.TrimSpace(row.domainJSON) == "" {
		return biz("请先抽完四季牌阵")
	}
	return validateYearlyCards(row.rhythmJSON, row.domainJSON)
}

// validateYearlyCards stops generation when the saved 12 houses and 4 seasons
// are incomplete, mis-bound, missing orientation, duplicated inside one spread,
// or disagree on card id and name. The same card may appear in both spreads.
func validateYearlyCards(houseJSON, seasonJSON string) error {
	houses, err := parseYearlyDrawn(houseJSON)
	if err != nil {
		return err
	}
	seasons, err := parseYearlyDrawn(seasonJSON)
	if err != nil {
		return err
	}
	if err := checkYearlySpread(houses, yearlyHousePositions, map[int]bool{}); err != nil {
		return err
	}
	return checkYearlySpread(seasons, yearlySeasonPositions, map[int]bool{})
}

func loadYearlyDrawn(raw string) ([]drawnCard, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	return parseYearlyDrawn(raw)
}

func mustDraw(raw string) []drawnCard {
	cards, err := loadYearlyDrawn(raw)
	if err != nil {
		return nil
	}
	return cards
}

func parseYearlyDrawn(raw string) ([]drawnCard, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, biz("牌面数据不完整")
	}
	var cards []drawnCard
	if err := json.Unmarshal([]byte(raw), &cards); err != nil {
		return nil, biz("牌面数据异常")
	}
	return cards, nil
}

func checkYearlySpread(cards []drawnCard, positions []position, seen map[int]bool) error {
	if len(cards) != len(positions) {
		return biz("牌面数据不完整")
	}
	for i, pos := range positions {
		card := cards[i]
		if card.Position != pos.Index || strings.TrimSpace(card.PositionName) != pos.Name {
			return biz("牌位绑定错误")
		}
		if card.Orientation != "upright" && card.Orientation != "reversed" {
			return biz("正逆位缺失")
		}
		def, ok := cardByID(card.CardID)
		if !ok || def.Name != strings.TrimSpace(card.Name) {
			return biz("牌面数据异常")
		}
		if seen[card.CardID] {
			return biz("牌面数据异常")
		}
		seen[card.CardID] = true
	}
	return nil
}

func buildYearlyPrompt(year int, houseJSON, seasonJSON string) string {
	var b strings.Builder
	b.WriteString("只根据下列已经校验的 16 张牌生成 yearly-report-json。不要输出思考过程、规则说明或工作备注。\n")
	fmt.Fprintf(&b, "年份：%d\n", year)
	b.WriteString(formatYearlySpread("十二宫（按第一宫到第十二宫）", houseJSON, yearlyHousePositions))
	b.WriteString(formatYearlySpread("四季（春、夏、秋、冬）", seasonJSON, yearlySeasonPositions))
	if block := formatMajorMeaningsBlock(houseJSON); block != "" {
		b.WriteString(block)
	}
	if block := formatMajorMeaningsBlock(seasonJSON); block != "" {
		b.WriteString(block)
	}
	return b.String()
}

func formatYearlySpread(title, cardsJSON string, positions []position) string {
	cards, err := parseYearlyDrawn(cardsJSON)
	var b strings.Builder
	b.WriteString(title)
	b.WriteString("：\n")
	if err != nil || len(cards) != len(positions) {
		fmt.Fprintf(&b, "牌面：%s\n", cardsJSON)
		return b.String()
	}
	for i, pos := range positions {
		card := cards[i]
		fmt.Fprintf(&b, "%d. %s：%s / %s %s card_id=%d\n",
			pos.Index, pos.Name, pos.Meaning, strings.TrimSpace(card.Name), orientationLabel(card.Orientation), card.CardID)
	}
	return b.String()
}
