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

// 十二宫 12 张人生领域，不是月份。生成时以这里的 position_meaning 为准，口径按《塔塔年度运势牌阵解读规则》V1.14。
var yearlyHousePositions = []position{
	{1, "自我", "自我认知、个人表现、整体状态。看自我认识、个人表现和这一年的整体状态。不得扩到其他生活领域。"},
	{2, "财富", "金钱、资源、消费、价值感。看资源、消费和价值感。不得写成具体收入或投资结果。"},
	{3, "沟通", "表达、学习、沟通与信息交流。看表达方式、学习状态和日常交流。"},
	{4, "家庭", "家庭关系、居住环境、内在安全感。看家庭关系、居住安排和内在安全感。"},
	{5, "创造", "兴趣、创造力、娱乐与情感表达。看兴趣、创作、娱乐和情感表达。"},
	{6, "日常", "工作习惯、生活秩序、身心状态。看事务安排、生活秩序和精力。不得写成疾病诊断。"},
	{7, "伴侣", "亲密关系、伴侣与合作关系。看亲密关系、双方相处和合作边界。不得写成对方的真实想法。"},
	{8, "深层", "共享资源、深层关系与转变。看共享责任、深层变化和内在转化。"},
	{9, "远行", "学习进修、旅行、探索与信念。看学习、旅行、视野和长期信念。"},
	{10, "事业", "职业发展、社会角色与长期目标。看职业方向、社会角色和长期目标。不得断言必然升职。"},
	{11, "社群", "朋友、社群、人际支持与长期愿望。看朋友、社群支持和长期愿望。"},
	{12, "潜意识", "内在世界、隐藏模式与自我成长。看内在需求、隐藏模式和自我成长。"},
}

// 四季 5 张：春夏秋冬后压轴核心。V1.14 起五个独立牌池：春权杖、夏圣杯、秋宝剑、冬星币、核心大阿尔卡纳。
// 组内天然不重复，可与十二宫同牌。抽牌顺序春、夏、秋、冬、核心。已生成的旧四季 4 张或混池 5 张报告仍可回看。
var yearlySeasonPositions = []position{
	{1, "春", "1–3月。权杖牌池。看行动、推进方式和精力分配。不代表一定开始或积极。"},
	{2, "夏", "4–6月。圣杯牌池。看感受、关系和内心回响。不代表一定成长。"},
	{3, "秋", "7–9月。宝剑牌池。看判断、取舍和沟通边界。不代表一定收获。"},
	{4, "冬", "10–12月。星币牌池。看现实落地、积累和阶段盘点。不代表一定沉淀。"},
	{5, "核心", "全年主轴。大阿尔卡纳牌池。揭示这一年始终在底层运转的心理底色与核心课题。不代表某一个月份。"},
}

const yearlySeasonNeed = 5
const yearlySeasonLegacy = 4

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
		Mode    string          `json:"mode"`
		Numbers []int           `json:"numbers"`
		Cards   json.RawMessage `json:"cards"`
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
	// 新客户端抽满后一次提交 cards。有这个字段就只校验保存，不走随机抽牌。
	if yearlyCardsFieldPresent(req.Cards) {
		return a.yearlyDrawClientCards(w, r, uid, year, kind, strings.TrimSpace(req.Mode), req.Cards)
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
	if kind == "domains" && yearlySeasonCardsReplaceable(existing, row.reportStatus) {
		return bizCode("yearly_cards_pool", "已保存的四季牌不符合牌池，请重新提交 5 张牌")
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
	if kind == "domains" {
		n := 1
		if mode == "pick" {
			n = len(req.Numbers)
			if n < 1 || n > len(remaining) {
				return biz("灵数个数超过剩余牌位")
			}
		}
		drawn = make([]drawnCard, 0, n)
		for i := 0; i < n; i++ {
			number := 0
			if mode == "pick" {
				number = req.Numbers[i]
			}
			card, drawErr := drawYearlySeasonCard(remaining[i], number, mode == "pick")
			if drawErr != nil {
				return drawErr
			}
			drawn = append(drawn, card)
		}
	} else if mode == "pick" {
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

// yearlyClientCard is one face the App already flipped. Number follows the
// existing 1–78 numerology order. Position and orientation are the client's.
type yearlyClientCard struct {
	Number      int    `json:"number"`
	Position    int    `json:"position"`
	Orientation string `json:"orientation"`
}

func yearlyCardsFieldPresent(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

// acceptYearlyClientCards checks a full spread and builds the stored cards.
// Names and position names come from the server. Orientation is kept as sent.
// A validation error is returned before any write.
func acceptYearlyClientCards(raw json.RawMessage, positions []position) ([]drawnCard, error) {
	var cards []yearlyClientCard
	if err := json.Unmarshal(raw, &cards); err != nil {
		return nil, bizCode("yearly_cards_invalid", "牌面数据异常")
	}
	n := len(positions)
	if len(cards) != n {
		if n == 12 {
			return nil, bizCode("yearly_cards_count", "十二宫必须提交 12 张牌")
		}
		return nil, bizCode("yearly_cards_count", "四季必须提交 5 张牌")
	}
	all := deck()
	seenNum := map[int]bool{}
	seenPos := map[int]bool{}
	out := make([]drawnCard, n)
	for _, card := range cards {
		if card.Number < 1 || card.Number > 78 {
			return nil, bizCode("yearly_cards_number", "灵数须为 1 到 78 的整数")
		}
		if seenNum[card.Number] {
			return nil, bizCode("yearly_cards_duplicate", "灵数不能重复")
		}
		seenNum[card.Number] = true
		ori := strings.TrimSpace(card.Orientation)
		if ori != "upright" && ori != "reversed" {
			return nil, bizCode("yearly_cards_orientation", "正逆位不正确")
		}
		if card.Position < 1 || card.Position > n || seenPos[card.Position] {
			return nil, bizCode("yearly_cards_position", "牌位必须从 1 连续排列且不能重复")
		}
		seenPos[card.Position] = true
		def := all[card.Number-1]
		pos := positions[card.Position-1]
		out[card.Position-1] = drawnCard{
			Position:     pos.Index,
			PositionName: pos.Name,
			CardID:       def.ID,
			Name:         def.Name,
			Orientation:  ori,
			Number:       card.Number,
		}
	}
	if n == yearlySeasonNeed {
		if err := checkYearlySeasonPools(out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// decideYearlyClientCards says whether to write the submitted spread.
// An identical full set is reused. A different full set is rejected.
// A partial old draw is completed only when every saved card still matches.
func decideYearlyClientCards(kind string, existing, submitted []drawnCard) (bool, error) {
	if len(existing) == 0 {
		return true, nil
	}
	if len(existing) >= len(submitted) {
		if len(existing) == len(submitted) && yearlySameDraw(existing, submitted) {
			return false, nil
		}
		if kind == "rhythm" {
			return false, bizCode("yearly_cards_fixed", "十二宫牌已固定")
		}
		return false, bizCode("yearly_cards_fixed", "四季牌已固定")
	}
	if yearlyPartialMatches(existing, submitted) {
		return true, nil
	}
	return false, bizCode("yearly_cards_partial", "已有抽牌进度，不能覆盖已保存的牌面")
}

func yearlySameDraw(existing, submitted []drawnCard) bool {
	if len(existing) != len(submitted) {
		return false
	}
	return yearlyPartialMatches(existing, submitted)
}

func yearlyPartialMatches(existing, submitted []drawnCard) bool {
	byPos := make(map[int]drawnCard, len(submitted))
	for _, card := range submitted {
		byPos[card.Position] = card
	}
	for _, card := range existing {
		got, ok := byPos[card.Position]
		if !ok || got.CardID != card.CardID || got.Orientation != card.Orientation {
			return false
		}
	}
	return true
}

func (a *App) yearlyDrawClientCards(w http.ResponseWriter, r *http.Request, uid int64, year int, kind, mode string, raw json.RawMessage) error {
	if mode != "" && mode != "normal" && mode != "pick" {
		return biz("抽牌方式不正确")
	}
	var positions []position
	col := "rhythm_cards"
	switch kind {
	case "rhythm":
		positions = yearlyHousePositions
	case "domains":
		positions = yearlySeasonPositions
		col = "domain_cards"
	default:
		return biz("抽牌步骤不正确")
	}
	submitted, err := acceptYearlyClientCards(raw, positions)
	if err != nil {
		return err
	}
	tx, err := a.Store.Begin(r.Context())
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	var rhythmJSON, domainJSON, reportStatus string
	err = tx.QueryRow(r.Context(), `SELECT COALESCE(rhythm_cards,''), COALESCE(domain_cards,''), COALESCE(report_status,'pending')
		FROM yearly_reports WHERE user_id=$1 AND year=$2 FOR UPDATE`, uid, year).Scan(&rhythmJSON, &domainJSON, &reportStatus)
	if err != nil {
		return err
	}
	if kind == "domains" {
		if err := checkYearlySpread(mustDraw(rhythmJSON), yearlyHousePositions, map[int]bool{}); err != nil {
			return biz("请先抽完十二宫牌阵")
		}
	}
	existingRaw := rhythmJSON
	if kind == "domains" {
		existingRaw = domainJSON
	}
	existing, err := loadYearlyDrawn(existingRaw)
	if err != nil {
		return err
	}
	save, err := decideYearlyClientCards(kind, existing, submitted)
	if kind == "domains" && yearlySeasonCardsReplaceable(existing, reportStatus) {
		save, err = true, nil
	}
	if err != nil {
		return err
	}
	if save {
		if _, err := tx.Exec(r.Context(), `UPDATE yearly_reports SET `+col+`=$1 WHERE user_id=$2 AND year=$3`, mustJSON(submitted), uid, year); err != nil {
			return err
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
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
	// Year subscription includes yearly report generation; unlock is free and
	// the generate call does not spend the member quota pool (flat or token).
	yearSub, err := a.hasYearSubscription(ctx, uid)
	if err != nil {
		return err
	}
	if yearSub {
		return nil
	}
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
	seasonNeed := yearlySeasonRequired(len(seasons), row.reportStatus)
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
	view["season_pools"] = yearlySeasonPoolViews()
	view["steps"] = []map[string]any{
		{"key": "rhythm", "title": T(ctx, "抽取十二宫牌阵"), "done": len(houses) == 12, "required": 12, "drawn": len(houses)},
		{"key": "domains", "title": T(ctx, "抽取四季牌阵"), "done": yearlySeasonsReady(len(seasons), row.reportStatus), "required": seasonNeed, "drawn": len(seasons)},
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
		view["mainline_quote"] = emptyAsNil(detail.MainlineQuote)
		view["advice"] = detail.Advice
		if core := yearlySeasonCoreView(seasons, detail); core != nil {
			view["season_core"] = core
			view["annual_card"] = map[string]any{
				"tarot_name":  core["name"],
				"orientation": core["orientation"],
				"card_id":     core["card_id"],
			}
		}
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

func yearlySeasonsReady(seasonN int, reportStatus string) bool {
	if seasonN >= yearlySeasonNeed {
		return true
	}
	return seasonN == yearlySeasonLegacy && reportStatus == "ready"
}

func yearlySeasonRequired(seasonN int, reportStatus string) int {
	if yearlySeasonsReady(seasonN, reportStatus) && seasonN == yearlySeasonLegacy {
		return yearlySeasonLegacy
	}
	return yearlySeasonNeed
}

func yearlyStep(unlocked bool, houseN, seasonN int, reportStatus string) string {
	if !unlocked {
		return "locked"
	}
	if houseN < 12 {
		return "rhythm"
	}
	if !yearlySeasonsReady(seasonN, reportStatus) {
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
		yearlyAttachPool(card)
		if name != "" {
			card["name"] = localizeCardName(ctx, cfg, name)
		}
		if pos, ok := card["position_name"].(string); ok && pos != "" {
			if en, months, known := seasonFace(pos); known {
				card["name_en"] = en
				if months != "" {
					card["months"] = T(ctx, months)
				}
			}
			if pos == "核心" {
				card["position_subtitle"] = T(ctx, "全年主轴")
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
	seasons, err := loadYearlyDrawn(row.domainJSON)
	if err != nil {
		return err
	}
	if len(seasons) != yearlySeasonNeed {
		return biz("请先抽完四季牌阵")
	}
	return validateYearlyCards(row.rhythmJSON, row.domainJSON)
}

// validateYearlyCards stops generation when the saved 12 houses and seasons
// are incomplete, mis-bound, missing orientation, duplicated inside one spread,
// or disagree on card id and name. The same card may appear in both spreads.
// New draws use 5 season cards. A report already generated from 4 season cards stays readable.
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
	if err := checkYearlySpread(seasons, yearlySeasonSpread(seasons), map[int]bool{}); err != nil {
		return err
	}
	return checkYearlySeasonPools(seasons)
}

func yearlySeasonSpread(cards []drawnCard) []position {
	if len(cards) == yearlySeasonLegacy {
		return yearlySeasonPositions[:yearlySeasonLegacy]
	}
	return yearlySeasonPositions
}

func yearlyCoreCard(cards []drawnCard) (drawnCard, bool) {
	if len(cards) < yearlySeasonNeed {
		return drawnCard{}, false
	}
	return cards[yearlySeasonNeed-1], true
}

func yearlySeasonCoreView(seasons []map[string]any, detail yearlyDetail) map[string]any {
	var src map[string]any
	for _, card := range seasons {
		if cardPosition(card) == yearlySeasonNeed {
			src = card
			break
		}
	}
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src)+4)
	for k, v := range src {
		out[k] = v
	}
	if detail.SeasonCore.ThemeTitle != "" {
		out["theme_title"] = detail.SeasonCore.ThemeTitle
	}
	if detail.SeasonCore.MainReading != "" {
		out["main_reading"] = detail.SeasonCore.MainReading
	}
	if detail.SeasonCore.CoreKeyword != "" {
		out["core_keyword"] = detail.SeasonCore.CoreKeyword
	}
	if detail.SeasonCore.ActionAdvice != "" {
		out["action_advice"] = detail.SeasonCore.ActionAdvice
	}
	return out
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
	seasonCards, _ := parseYearlyDrawn(seasonJSON)
	total := 12 + len(seasonCards)
	if total == 0 {
		total = 17
	}
	fmt.Fprintf(&b, "只根据下列已经校验的 %d 张牌生成 yearly-report-json。不要输出思考过程、规则说明或工作备注。\n", total)
	fmt.Fprintf(&b, "年份：%d\n", year)
	b.WriteString(formatYearlySpread("十二宫（按第一宫到第十二宫）", houseJSON, yearlyHousePositions))
	b.WriteString(formatYearlySpread("四季（春、夏、秋、冬、核心）", seasonJSON, yearlySeasonSpread(seasonCards)))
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
		pool := yearlyPoolFull78
		if seasonPool, ok := yearlySeasonPoolByPosition(pos.Index); ok && (pos.Name == "春" || pos.Name == "夏" || pos.Name == "秋" || pos.Name == "冬" || pos.Name == "核心") {
			pool = seasonPool.CardPool
		}
		fmt.Fprintf(&b, "%d. %s：%s / %s %s card_id=%d card_pool=%s\n",
			pos.Index, pos.Name, pos.Meaning, strings.TrimSpace(card.Name), orientationLabel(card.Orientation), card.CardID, pool)
	}
	return b.String()
}
