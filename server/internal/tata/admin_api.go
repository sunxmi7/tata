package tata

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func (a *App) adminLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Username == "" {
		writeErr(w, r, http.StatusOK, "请求字段不正确")
		return
	}
	var id int64
	var hash, role string
	var disabled bool
	err := a.Store.QueryRow(r.Context(), `SELECT id, password_hash, role, disabled FROM operators WHERE username=$1`, req.Username).Scan(&id, &hash, &role, &disabled)
	if err != nil || disabled || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		a.recordAuth(r.Context(), "operator", 0, "login_fail", req.Username, "")
		writeErr(w, r, http.StatusOK, "用户名或密码错误")
		return
	}
	a.recordAuth(r.Context(), "operator", id, "login", fmtID(id), req.Username)
	access, err := a.signAccess("admin", id, role)
	if err != nil {
		writeErr(w, r, http.StatusOK, "内部错误")
		return
	}
	refresh, err := a.issueRefresh(r.Context(), "admin", id)
	if err != nil {
		writeErr(w, r, http.StatusOK, "内部错误")
		return
	}
	name := "管理员"
	if role == "readonly" {
		name = "只读"
	}
	perms, err := a.loadOperatorPerms(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusOK, "内部错误")
		return
	}
	writeOK(w, map[string]any{
		"accessToken": access, "refreshToken": refresh,
		"id": id, "username": req.Username, "realName": name, "roles": operatorMenuRoles(role, perms),
	})
}

func (a *App) adminLogout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refreshToken"`
	}
	_ = decode(r, &req)
	operatorID := int64(0)
	if sub, _, err := a.parseAccess(r, "admin"); err == nil {
		operatorID = sub
		a.dropSessions("admin", sub)
	}
	if req.RefreshToken != "" {
		if operatorID == 0 {
			var aud string
			var sub int64
			err := a.Store.QueryRow(r.Context(), `SELECT audience, subject_id FROM refresh_tokens WHERE id=$1`, req.RefreshToken).Scan(&aud, &sub)
			if err == nil && aud == "admin" {
				operatorID = sub
			}
		}
		_, _ = a.Store.Exec(r.Context(), `UPDATE refresh_tokens SET revoked=true WHERE id=$1`, req.RefreshToken)
	}
	objectID := ""
	if operatorID > 0 {
		objectID = fmtID(operatorID)
	}
	a.recordAuth(r.Context(), "operator", operatorID, "logout", objectID, "admin")
	writeOK(w, true)
}

func (a *App) adminRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decode(r, &req); err != nil || req.RefreshToken == "" {
		writeErr(w, r, http.StatusUnauthorized, "刷新令牌无效")
		return
	}
	var aud string
	var sub int64
	var exp time.Time
	var revoked bool
	err := a.Store.QueryRow(r.Context(), `SELECT audience, subject_id, expires_at, revoked FROM refresh_tokens WHERE id=$1`, req.RefreshToken).Scan(&aud, &sub, &exp, &revoked)
	if err != nil || aud != "admin" || revoked || time.Now().After(exp) {
		writeErr(w, r, http.StatusUnauthorized, "刷新令牌无效")
		return
	}
	var role, hash string
	var disabled bool
	if err := a.Store.QueryRow(r.Context(), `SELECT role, disabled, password_hash FROM operators WHERE id=$1`, sub).Scan(&role, &disabled, &hash); err != nil || disabled || hash == retiredPasswordHash {
		writeErr(w, r, http.StatusUnauthorized, "账号已停用")
		return
	}
	access, err := a.signAccess("admin", sub, role)
	if err != nil {
		writeErr(w, r, http.StatusOK, "内部错误")
		return
	}
	writeOK(w, access)
}

func (a *App) adminInfo(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, false)
	if err != nil {
		return err
	}
	var username, role string
	if err := a.Store.QueryRow(r.Context(), `SELECT username, role FROM operators WHERE id=$1`, act.id).Scan(&username, &role); err != nil {
		return err
	}
	perms, err := a.loadOperatorPerms(r.Context(), act.id)
	if err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"id": act.id, "username": username, "realName": username,
		"roles": operatorMenuRoles(role, perms), "homePath": operatorHomePath(role, perms),
		"desc": role, "token": "",
	})
	return nil
}

func (a *App) adminCodes(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, false)
	if err != nil {
		return err
	}
	perms, err := a.loadOperatorPerms(r.Context(), act.id)
	if err != nil {
		return err
	}
	writeOK(w, operatorAccessCodes(act.role, perms))
	return nil
}

func (a *App) adminMenu(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, false)
	if err != nil {
		return err
	}
	perms, err := a.loadOperatorPerms(r.Context(), act.id)
	if err != nil {
		return err
	}
	type item struct {
		Name string         `json:"name"`
		Path string         `json:"path"`
		Meta map[string]any `json:"meta"`
	}
	type spec struct {
		item
		module string
		admin  bool
	}
	all := []spec{
		{item{"Stats", "/stats", map[string]any{"title": "统计", "order": 0}}, adminModuleStats, false},
		{item{"Spread", "/spread", map[string]any{"title": "牌阵", "order": 1}}, adminModuleContent, false},
		{item{"Card", "/cards", map[string]any{"title": "牌目录", "order": 2}}, adminModuleContent, false},
		{item{"Deck", "/deck", map[string]any{"title": "牌组", "order": 3}}, adminModuleContent, false},
		{item{"Tarotist", "/tarotist", map[string]any{"title": "塔罗师", "order": 4}}, adminModuleContent, false},
		{item{"Vendor", "/vendor", map[string]any{"title": "模型供应商", "order": 5}}, adminModuleAI, false},
		{item{"Quota", "/quota", map[string]any{"title": "额度参数", "order": 6}}, adminModuleAI, false},
		{item{"Copy", "/copy", map[string]any{"title": "配置文案", "order": 7}}, adminModuleContent, false},
		{item{"Campaign", "/campaign", map[string]any{"title": "活动", "order": 7}}, adminModuleContent, false},
		{item{"Banner", "/banner", map[string]any{"title": "弹窗", "order": 8}}, adminModuleContent, false},
		{item{"AppLaunch", "/app-launch", map[string]any{"title": "App 上线", "order": 8}}, adminModuleContent, false},
		{item{"Reading", "/reading", map[string]any{"title": "占卜记录", "order": 9}}, adminModuleRecords, false},
		{item{"Ledger", "/ledger", map[string]any{"title": "额度流水", "order": 10}}, adminModuleRecords, false},
		{item{"Operator", "/operator", map[string]any{"title": "操作员", "order": 11}}, "", true},
		{item{"Users", "/users", map[string]any{"title": "用户账号", "order": 12}}, adminModuleAccounts, false},
		{item{"Onboarding", "/onboarding", map[string]any{"title": "新人引导", "order": 12}}, adminModuleAccounts, false},
		{item{"Calendar", "/calendar", map[string]any{"title": "日历", "order": 13}}, adminModuleRecords, false},
		{item{"Messages", "/messages", map[string]any{"title": "追问消息", "order": 14}}, adminModuleRecords, false},
		{item{"Wishlists", "/wishlists", map[string]any{"title": "功能心愿单", "order": 14}}, adminModuleRecords, false},
		{item{"Feedback", "/feedback", map[string]any{"title": "反馈意见", "order": 14}}, adminModuleRecords, false},
		{item{"Audit", "/audit", map[string]any{"title": "审计日志", "order": 15}}, adminModuleAccounts, false},
		{item{"IAPOrders", "/iap-orders", map[string]any{"title": "IAP 订单", "order": 16}}, adminModulePay, false},
		{item{"IAPSkus", "/iap-skus", map[string]any{"title": "价位", "order": 17}}, adminModulePay, false},
		{item{"Grant", "/grant", map[string]any{"title": "人工补发", "order": 18}}, adminModulePay, false},
		{item{"Membership", "/membership", map[string]any{"title": "会员", "order": 18}}, adminModulePay, false},
		{item{"RedeemCodes", "/redeem-codes", map[string]any{"title": "兑换码", "order": 19}}, adminModulePay, false},
		{item{"Invites", "/invites", map[string]any{"title": "邀请关系", "order": 20}}, adminModulePay, false},
		{item{"RegistrationGifts", "/registration-gifts", map[string]any{"title": "注册赠送", "order": 21}}, adminModulePay, false},
		{item{"QuotaLots", "/quota-lots", map[string]any{"title": "额度批次", "order": 22}}, adminModulePay, false},
		{item{"YearlyQualifications", "/yearly-qualifications", map[string]any{"title": "年运资格", "order": 23}}, adminModulePay, false},
	}
	items := []item{}
	for _, row := range all {
		if row.admin {
			if act.role == "admin" {
				items = append(items, row.item)
			}
			continue
		}
		if act.role == "admin" {
			items = append(items, row.item)
			continue
		}
		if _, ok := perms[row.module]; ok {
			items = append(items, row.item)
		}
	}
	writeOK(w, items)
	return nil
}

type spreadBody struct {
	Name           string     `json:"name"`
	NameEN         *string    `json:"name_en"`
	Description    string     `json:"description"`
	CardCount      int        `json:"card_count"`
	Positions      []position `json:"positions"`
	QuickQuestions *[]string  `json:"quick_questions"`
	Enabled        *bool      `json:"enabled"`
	Charged        *bool      `json:"charged"`
	Recommended    *bool      `json:"recommended"`
	Thumbnail      *string    `json:"thumbnail"`
	ThemeKey       *string    `json:"theme_key"`
	ThemeTitle     *string    `json:"theme_title"`
	ThemeSubtitle  *string    `json:"theme_subtitle"`
	ShortSentence  *string    `json:"short_sentence"`
	DepthGroup     *string    `json:"depth_group"`
	QuotaPriced    *bool      `json:"quota_priced"`
	QuotaCost      *int       `json:"quota_cost"`
}

func spreadQuestionsJSON(v *[]string) string {
	if v == nil {
		return "[]"
	}
	items := make([]string, 0, len(*v))
	for _, q := range *v {
		q = strings.TrimSpace(q)
		if q != "" {
			items = append(items, q)
		}
	}
	return mustJSON(items)
}

func (b spreadBody) enabled() bool {
	return b.Enabled == nil || *b.Enabled
}
func (b spreadBody) charged() bool { return b.Charged != nil && *b.Charged }

func spreadText(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

func spreadNullText(v *string) any {
	if v == nil {
		return nil
	}
	return strings.TrimSpace(*v)
}

func (a *App) adminListSpreads(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	rows, err := a.Store.Query(r.Context(), `SELECT id, name, name_en, description, card_count, positions, quick_questions, enabled, charged, recommended, thumbnail,
		theme_key, theme_title, theme_subtitle, short_sentence, depth_group, quota_cost, sort_order
		FROM spreads ORDER BY recommended DESC, sort_order, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var id int64
		var name, nameEN, desc, pos, questions, thumb, themeKey, themeTitle, themeSub, short, depth string
		var count, sort int
		var enabled, charged, recommended bool
		var quota sql.NullInt64
		if err := rows.Scan(&id, &name, &nameEN, &desc, &count, &pos, &questions, &enabled, &charged, &recommended, &thumb, &themeKey, &themeTitle, &themeSub, &short, &depth, &quota, &sort); err != nil {
			return err
		}
		if strings.TrimSpace(questions) == "" {
			questions = "[]"
		}
		list = append(list, map[string]any{
			"id": id, "name": name, "name_en": nameEN, "description": desc, "card_count": count,
			"positions": json.RawMessage(pos), "quick_questions": json.RawMessage(questions),
			"enabled": enabled, "charged": charged, "recommended": recommended,
			"thumbnail": nullableConfig(thumb), "preview": spreadDiagramURL(thumb),
			"theme_key": themeKey, "theme_title": themeTitle, "theme_subtitle": themeSub, "short_sentence": short,
			"depth_group": depth, "depth_label": depthLabel(depth), "sort_order": sort,
			"quota_cost": quotaCostValue(quota), "quota_priced": quota.Valid, "price_ledger": quotaLedger(quota),
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeOK(w, list)
	return nil
}

func (a *App) adminCreateSpread(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req spreadBody
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validateSpread(req); err != nil {
		return err
	}
	group, err := spreadDepth(req.DepthGroup)
	if err != nil {
		return err
	}
	quota, err := spreadQuota(req.QuotaPriced, req.QuotaCost, sql.NullInt64{})
	if err != nil {
		return err
	}
	var id int64
	rec := req.Recommended != nil && *req.Recommended
	thumb := ""
	if req.Thumbnail != nil {
		thumb = strings.TrimSpace(*req.Thumbnail)
	}
	err = a.Store.QueryRow(r.Context(), `INSERT INTO spreads(name, name_en, description, card_count, positions, quick_questions, enabled, charged, recommended, thumbnail, theme_key, theme_title, theme_subtitle, short_sentence, depth_group, quota_cost)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING id`,
		req.Name, spreadText(req.NameEN), req.Description, req.CardCount, mustJSON(req.Positions), spreadQuestionsJSON(req.QuickQuestions),
		req.enabled(), req.charged(), rec, thumb,
		spreadText(req.ThemeKey), spreadText(req.ThemeTitle), spreadText(req.ThemeSubtitle), spreadText(req.ShortSentence),
		group, quota).Scan(&id)
	if err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "create", "spread", fmtID(id), req.Name)
	writeOK(w, map[string]any{"id": id})
	return nil
}

func validateSpread(req spreadBody) error {
	if req.Name == "" || req.CardCount < 1 || len(req.Positions) != req.CardCount {
		return biz("牌阵名称、牌数和牌位不一致")
	}
	return nil
}

func (a *App) adminUpdateSpread(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var req spreadBody
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validateSpread(req); err != nil {
		return err
	}
	var oldCount int
	var oldPos, oldQuestions, oldThumb, oldDepth string
	var oldRec, oldCharged bool
	var oldQuota sql.NullInt64
	err = a.Store.QueryRow(r.Context(), `SELECT card_count, positions, quick_questions, recommended, thumbnail, depth_group, quota_cost, charged FROM spreads WHERE id=$1`, id).Scan(&oldCount, &oldPos, &oldQuestions, &oldRec, &oldThumb, &oldDepth, &oldQuota, &oldCharged)
	if err != nil {
		return biz("牌阵不存在")
	}
	if oldCount != req.CardCount || oldPos != mustJSON(req.Positions) {
		var n int
		if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM readings WHERE spread_id=$1`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return biz("牌阵已被占卜使用，不能修改牌数或牌位")
		}
	}
	rec := oldRec
	if req.Recommended != nil {
		rec = *req.Recommended
	}
	charged := oldCharged
	if req.Charged != nil {
		charged = *req.Charged
	}
	thumb := oldThumb
	if req.Thumbnail != nil {
		thumb = strings.TrimSpace(*req.Thumbnail)
	}
	depth := oldDepth
	if req.DepthGroup != nil {
		depth, err = spreadDepth(req.DepthGroup)
		if err != nil {
			return err
		}
	}
	quota, err := spreadQuota(req.QuotaPriced, req.QuotaCost, oldQuota)
	if err != nil {
		return err
	}
	questions := oldQuestions
	if strings.TrimSpace(questions) == "" {
		questions = "[]"
	}
	if req.QuickQuestions != nil {
		questions = spreadQuestionsJSON(req.QuickQuestions)
	}
	tag, err := a.Store.Exec(r.Context(), `UPDATE spreads SET name=$1, name_en=COALESCE($2, name_en), description=$3, card_count=$4, positions=$5, quick_questions=$6, enabled=$7, charged=$8, recommended=$9, thumbnail=$10,
		theme_key=COALESCE($11, theme_key), theme_title=COALESCE($12, theme_title), theme_subtitle=COALESCE($13, theme_subtitle), short_sentence=COALESCE($14, short_sentence),
		depth_group=$15, quota_cost=$16
		WHERE id=$17`,
		req.Name, spreadNullText(req.NameEN), req.Description, req.CardCount, mustJSON(req.Positions), questions, req.enabled(), charged, rec, thumb,
		spreadNullText(req.ThemeKey), spreadNullText(req.ThemeTitle), spreadNullText(req.ThemeSubtitle), spreadNullText(req.ShortSentence),
		depth, quota, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("牌阵不存在")
	}
	a.Store.audit(r.Context(), act.id, "update", "spread", fmtID(id), req.Name)
	writeOK(w, true)
	return nil
}

func (a *App) adminDeleteSpread(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var n int
	if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM readings WHERE spread_id=$1`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return biz("牌阵已被引用，只能停用")
	}
	tag, err := a.Store.Exec(r.Context(), `DELETE FROM spreads WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("牌阵不存在")
	}
	a.Store.audit(r.Context(), act.id, "delete", "spread", fmtID(id), "")
	writeOK(w, true)
	return nil
}

func (a *App) adminListTarotists(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	rows, err := a.Store.Query(r.Context(), `SELECT id, name, persona, display_copy, voice, banned, ask_style, enabled FROM tarotists ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var id int64
		var name, persona, copy, voice, banned, ask string
		var enabled bool
		if err := rows.Scan(&id, &name, &persona, &copy, &voice, &banned, &ask, &enabled); err != nil {
			return err
		}
		list = append(list, map[string]any{"id": id, "name": name, "persona": persona, "display_copy": copy, "voice": voice, "banned": banned, "ask_style": ask, "enabled": enabled})
	}
	writeOK(w, list)
	return nil
}

func (a *App) adminCreateTarotist(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req struct {
		Name        string `json:"name"`
		Persona     string `json:"persona"`
		DisplayCopy string `json:"display_copy"`
		Voice       string `json:"voice"`
		Banned      string `json:"banned"`
		AskStyle    string `json:"ask_style"`
		Enabled     *bool  `json:"enabled"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Name == "" {
		return biz("名称必填")
	}
	enabled := req.Enabled == nil || *req.Enabled
	var id int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO tarotists(name, persona, display_copy, voice, banned, ask_style, enabled) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		req.Name, req.Persona, req.DisplayCopy, req.Voice, req.Banned, req.AskStyle, enabled).Scan(&id)
	if err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "create", "tarotist", fmtID(id), req.Name)
	writeOK(w, map[string]any{"id": id})
	return nil
}

func (a *App) adminUpdateTarotist(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var req struct {
		Name        string `json:"name"`
		Persona     string `json:"persona"`
		DisplayCopy string `json:"display_copy"`
		Voice       string `json:"voice"`
		Banned      string `json:"banned"`
		AskStyle    string `json:"ask_style"`
		Enabled     *bool  `json:"enabled"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Name == "" {
		return biz("名称必填")
	}
	enabled := req.Enabled == nil || *req.Enabled
	tag, err := a.Store.Exec(r.Context(), `UPDATE tarotists SET name=$1, persona=$2, display_copy=$3, voice=COALESCE(NULLIF($4,''), voice), banned=COALESCE(NULLIF($5,''), banned), ask_style=COALESCE(NULLIF($6,''), ask_style), enabled=$7 WHERE id=$8`,
		req.Name, req.Persona, req.DisplayCopy, req.Voice, req.Banned, req.AskStyle, enabled, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("塔罗师不存在")
	}
	a.Store.audit(r.Context(), act.id, "update", "tarotist", fmtID(id), "人设已更新")
	writeOK(w, true)
	return nil
}

func (a *App) adminQuota(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	cost, configured, err := loadQuotaCost(r.Context(), a.Store)
	if err != nil {
		return err
	}
	var quotaCost any
	if configured {
		quotaCost = cost
	}
	followupLimit, followupReady, err := loadFollowupLimit(r.Context(), a.Store)
	if err != nil {
		return err
	}
	var followup any
	if followupReady {
		followup = followupLimit
	}
	dailyFree, err := loadDailyFreeCount(r.Context(), a.Store)
	if err != nil {
		return err
	}
	dailySlot, err := loadDailySlotCount(r.Context(), a.Store)
	if err != nil {
		return err
	}
	reg, err := loadRegistrationSettings(r.Context(), a.Store)
	if err != nil {
		return err
	}
	var grantDelay any
	if reg.DelayMinutes.Valid {
		grantDelay = reg.DelayMinutes.Int64
	}
	tokensPerQuota, tokensReady, err := loadTokensPerQuota(r.Context(), a.Store)
	if err != nil {
		return err
	}
	var tokens any
	if tokensReady {
		tokens = tokensPerQuota
	}
	writeOK(w, map[string]any{
		"reset_at":                         "北京时间 08:00",
		"daily_free_count":                 dailyFree,
		"daily_slot_count":                 dailySlot,
		"shared_scope":                     "会员先扣额度池。池子为 0 时，注册赠送和邀请按白名单使用。免费用户还可在 3 张及以内用兑换免费次数。不再发放每日免费。",
		"failure_policy":                   "已扣不退",
		"editable":                         false,
		"daily_free_editable":              false,
		"daily_slot_editable":              false,
		"followup_limit":                   followup,
		"followup_limit_editable":          true,
		"quota_cost":                       quotaCost,
		"quota_cost_configured":            configured,
		"quota_cost_editable":              true,
		"registration_grant_delay_minutes": grantDelay,
		"registration_valid_days":          reg.ValidDays,
		"registration_grant_count":         reg.GrantCount,
		"registration_spread_ids":          reg.SpreadIDs,
		"tokens_per_quota":                 tokens,
		"tokens_per_quota_editable":        true,
		"quota_spend_order":                "quota",
		"free_label":                       "次数",
		"paid_label":                       "额度",
	})
	return nil
}

func (a *App) adminUpdateQuota(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, true); err != nil {
		return err
	}
	raw := map[string]json.RawMessage{}
	if err := decode(r, &raw); err != nil {
		return err
	}
	if _, ok := raw["reset_at"]; ok {
		return biz("重置时刻不可修改")
	}
	changed := false
	if _, ok := raw["daily_free_count"]; ok {
		return biz("每日免费已下线")
	}
	if _, ok := raw["daily_slot_count"]; ok {
		return biz("今日一牌次数已下线")
	}
	if limitRaw, ok := raw["followup_limit"]; ok {
		if string(limitRaw) == "null" {
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET followup_limit=NULL, updated_at=now() WHERE id=1`); err != nil {
				return err
			}
		} else {
			var limit int
			if err := json.Unmarshal(limitRaw, &limit); err != nil || limit <= 0 {
				return biz("追问次数上限须为正整数，或 null 表示不限制")
			}
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET followup_limit=$1, updated_at=now() WHERE id=1`, limit); err != nil {
				return err
			}
		}
		changed = true
	}
	if costRaw, ok := raw["quota_cost"]; ok {
		if string(costRaw) == "null" {
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET quota_cost=NULL, updated_at=now() WHERE id=1`); err != nil {
				return err
			}
		} else {
			var cost int
			if err := json.Unmarshal(costRaw, &cost); err != nil || cost <= 0 {
				return biz("会员单次额度须为正整数，或 null 表示未配置")
			}
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET quota_cost=$1, updated_at=now() WHERE id=1`, cost); err != nil {
				return err
			}
		}
		changed = true
	}
	if delayRaw, ok := raw["registration_grant_delay_minutes"]; ok {
		if string(delayRaw) == "null" {
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET registration_grant_delay_minutes=NULL, updated_at=now() WHERE id=1`); err != nil {
				return err
			}
		} else {
			var minutes int
			if err := json.Unmarshal(delayRaw, &minutes); err != nil || minutes < 0 {
				return biz("注册赠送发放间隔须为不小于 0 的分钟数，或 null 表示不自动发放")
			}
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET registration_grant_delay_minutes=$1, updated_at=now() WHERE id=1`, minutes); err != nil {
				return err
			}
		}
		changed = true
	}
	if daysRaw, ok := raw["registration_valid_days"]; ok {
		var days int
		if err := json.Unmarshal(daysRaw, &days); err != nil || days <= 0 {
			return biz("注册赠送有效天数须为正整数")
		}
		if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET registration_valid_days=$1, updated_at=now() WHERE id=1`, days); err != nil {
			return err
		}
		changed = true
	}
	if countRaw, ok := raw["registration_grant_count"]; ok {
		var n int
		if err := json.Unmarshal(countRaw, &n); err != nil || n <= 0 {
			return biz("注册赠送次数须为正整数")
		}
		if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET registration_grant_count=$1, updated_at=now() WHERE id=1`, n); err != nil {
			return err
		}
		changed = true
	}
	if tokenRaw, ok := raw["tokens_per_quota"]; ok {
		if string(tokenRaw) == "null" {
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET tokens_per_quota=NULL, updated_at=now() WHERE id=1`); err != nil {
				return err
			}
		} else {
			var n int
			if err := json.Unmarshal(tokenRaw, &n); err != nil || n <= 0 {
				return biz("每额度 token 数须为正整数，或 null 表示未启用")
			}
			if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET tokens_per_quota=$1, updated_at=now() WHERE id=1`, n); err != nil {
				return err
			}
		}
		changed = true
	}
	if idsRaw, ok := raw["registration_spread_ids"]; ok {
		var ids []int64
		if string(idsRaw) != "null" {
			if err := json.Unmarshal(idsRaw, &ids); err != nil {
				return biz("注册赠送白名单不正确")
			}
		}
		if ids == nil {
			ids = []int64{}
		}
		if err := validateRegistrationSpreads(r.Context(), a.Store, ids); err != nil {
			return err
		}
		encoded, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		if _, err := a.Store.Exec(r.Context(), `UPDATE quota_settings SET registration_spread_ids=$1, updated_at=now() WHERE id=1`, string(encoded)); err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return biz("没有可修改的额度参数")
	}
	return a.adminQuota(w, r)
}

func (a *App) rejectQuotaWrite(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, true); err != nil {
		return err
	}
	return biz("本期不可修改重置时刻或每日次数")
}

func (a *App) rejectLedgerWrite(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, true); err != nil {
		return err
	}
	return biz("流水不能新增或修改")
}

func (a *App) adminListBanners(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	rows, err := a.Store.Query(r.Context(), `SELECT b.id, b.copy, b.start_at, b.end_at, b.priority, b.target, b.enabled,
		CASE WHEN b.campaign_id<>'' THEN COALESCE(c.image_url,'') ELSE COALESCE(b.image_url,'') END,
		COALESCE(b.frequency,'every_enter'), COALESCE(b.daily_times,1), COALESCE(b.campaign_id,''),
		COALESCE(b.button_zh_hant,''), COALESCE(b.button_en,''), COALESCE(b.button_ja,''), COALESCE(b.button_ko,''),
		COALESCE(c.jump_type,''), COALESCE(c.web_url,''), COALESCE(c.ios_page,''), COALESCE(c.android_page,'')
		FROM banners b
		LEFT JOIN campaigns c ON c.campaign_id=b.campaign_id
		ORDER BY b.priority DESC, b.id DESC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	writeOK(w, scanBanners(r, rows))
	return nil
}

func (a *App) adminCreateBanner(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	b, err := a.readBanner(r)
	if err != nil {
		return err
	}
	var id int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO banners(copy, start_at, end_at, priority, target, enabled, image_url, frequency, campaign_id, button_zh_hant, button_en, button_ja, button_ko, daily_times)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
		b.copy, b.start, b.end, b.priority, b.target, b.enabled, b.imageURL, b.frequency, b.campaignID, b.zhHant, b.en, b.ja, b.ko, b.dailyTimes).Scan(&id)
	if err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "create", "banner", fmtID(id), "")
	if b.push {
		title := b.pushTitle
		if title == "" {
			title = "新活动上线"
		}
		msgID, derr := a.deliverMessage(r.Context(), broadcastIn{
			audience: "all", category: "campaign", title: title, body: b.copy, target: b.target,
		})
		if derr != nil {
			log.Printf("banner %d push failed: %v", id, derr)
		} else {
			a.Store.audit(r.Context(), act.id, "broadcast", "push", fmtID(msgID), title)
		}
	}
	writeOK(w, map[string]any{"id": id})
	return nil
}

func (a *App) adminUpdateBanner(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	b, err := a.readBanner(r)
	if err != nil {
		return err
	}
	tag, err := a.Store.Exec(r.Context(), `UPDATE banners SET copy=$1, start_at=$2, end_at=$3, priority=$4, target=$5,
		enabled=$6, image_url=$7, frequency=$8, campaign_id=$9, button_zh_hant=$10, button_en=$11, button_ja=$12, button_ko=$13, daily_times=$14 WHERE id=$15`,
		b.copy, b.start, b.end, b.priority, b.target, b.enabled, b.imageURL, b.frequency, b.campaignID, b.zhHant, b.en, b.ja, b.ko, b.dailyTimes, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("提示窗不存在")
	}
	a.Store.audit(r.Context(), act.id, "update", "banner", fmtID(id), "")
	writeOK(w, true)
	return nil
}

type bannerIn struct {
	copy       string
	start      time.Time
	end        time.Time
	priority   int
	target     string
	enabled    bool
	imageURL   string
	frequency  string
	dailyTimes int
	push       bool
	pushTitle  string
	campaignID string
	zhHant     string
	en         string
	ja         string
	ko         string
}

func (a *App) readBanner(r *http.Request) (bannerIn, error) {
	var req struct {
		Copy         string `json:"copy"`
		StartAt      string `json:"start_at"`
		EndAt        string `json:"end_at"`
		Priority     int    `json:"priority"`
		Target       string `json:"target"`
		Enabled      *bool  `json:"enabled"`
		ImageURL     string `json:"image_url"`
		Frequency    string `json:"frequency"`
		DailyTimes   *int   `json:"daily_times"`
		Push         bool   `json:"push"`
		PushTitle    string `json:"push_title"`
		CampaignID   string `json:"campaign_id"`
		ButtonZhHant string `json:"button_zh_hant"`
		ButtonEn     string `json:"button_en"`
		ButtonJa     string `json:"button_ja"`
		ButtonKo     string `json:"button_ko"`
	}
	if err := decode(r, &req); err != nil {
		return bannerIn{}, err
	}
	if req.Copy == "" {
		return bannerIn{}, biz("文案必填")
	}
	start, err1 := time.Parse(time.RFC3339, req.StartAt)
	end, err2 := time.Parse(time.RFC3339, req.EndAt)
	if err1 != nil || err2 != nil || !end.After(start) {
		return bannerIn{}, biz("展示时间不正确")
	}
	imageURL := strings.TrimSpace(req.ImageURL)
	if err := optionalAssetURL(imageURL); err != nil {
		return bannerIn{}, err
	}
	freq := strings.TrimSpace(req.Frequency)
	if freq == "" {
		freq = "every_enter"
	}
	if freq != "every_enter" && freq != "daily_once" {
		return bannerIn{}, biz("展示频率不正确")
	}
	times := 1
	if req.DailyTimes != nil {
		times = *req.DailyTimes
	}
	if freq == "daily_once" && (times < 1 || times > 99) {
		return bannerIn{}, biz("每天弹出次数不正确")
	}
	if times < 1 || times > 99 {
		times = 1
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	campaignID := strings.TrimSpace(req.CampaignID)
	if campaignID != "" {
		var placement, campaignImage string
		var campaignStart, campaignEnd sql.NullTime
		err := a.Store.QueryRow(r.Context(), `SELECT placement, COALESCE(image_url,''), start_at, end_at FROM campaigns WHERE campaign_id=$1`, campaignID).
			Scan(&placement, &campaignImage, &campaignStart, &campaignEnd)
		if errors.Is(err, sql.ErrNoRows) {
			return bannerIn{}, biz("活动不存在")
		}
		if err != nil {
			return bannerIn{}, err
		}
		if placement != "home_popup" {
			return bannerIn{}, biz("请选择首页提示窗活动")
		}
		if strings.TrimSpace(campaignImage) == "" {
			return bannerIn{}, biz("请先上传活动图")
		}
		exceptID := int64(0)
		if idRaw := r.PathValue("id"); idRaw != "" {
			exceptID, _ = strconv.ParseInt(idRaw, 10, 64)
		}
		var other int64
		err = a.Store.QueryRow(r.Context(), `SELECT id FROM banners WHERE campaign_id=$1 AND id<>$2`, campaignID, exceptID).Scan(&other)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return bannerIn{}, err
		}
		if err == nil {
			return bannerIn{}, biz("该活动已有提示窗")
		}
		imageURL = campaignImage
		start = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		end = time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
		if campaignStart.Valid {
			start = campaignStart.Time
		}
		if campaignEnd.Valid {
			end = campaignEnd.Time
		}
		if !end.After(start) {
			return bannerIn{}, biz("活动时间不正确")
		}
	}
	return bannerIn{
		copy: req.Copy, start: start, end: end, priority: req.Priority, target: strings.TrimSpace(req.Target),
		enabled: enabled, imageURL: imageURL, frequency: freq, dailyTimes: times,
		push: req.Push, pushTitle: strings.TrimSpace(req.PushTitle),
		campaignID: campaignID, zhHant: strings.TrimSpace(req.ButtonZhHant), en: strings.TrimSpace(req.ButtonEn),
		ja: strings.TrimSpace(req.ButtonJa), ko: strings.TrimSpace(req.ButtonKo),
	}, nil
}

func bannerButtonText(lang, zh, hant, en, ja, ko string) string {
	pick := zh
	switch lang {
	case "zh-Hant":
		pick = hant
	case "en":
		pick = en
	case "ja":
		pick = ja
	case "ko":
		pick = ko
	}
	if strings.TrimSpace(pick) == "" {
		return zh
	}
	return pick
}

func scanBanners(r *http.Request, rows interface {
	Next() bool
	Scan(...any) error
}) []map[string]any {
	list := []map[string]any{}
	for rows.Next() {
		var id int64
		var copy, target, imageURL, frequency, campaignID, zhHant, en, ja, ko, jumpType, webURL, iosPage, androidPage string
		var dailyTimes int
		var start, end time.Time
		var priority int
		var enabled bool
		if err := rows.Scan(&id, &copy, &start, &end, &priority, &target, &enabled, &imageURL, &frequency, &dailyTimes, &campaignID, &zhHant, &en, &ja, &ko, &jumpType, &webURL, &iosPage, &androidPage); err != nil {
			return list
		}
		if frequency == "" {
			frequency = "every_enter"
		}
		item := map[string]any{
			"id": id, "copy": copy, "start_at": start, "end_at": end, "priority": priority, "target": target,
			"enabled": enabled, "image_url": emptyAsNil(absoluteAssetURL(r, imageURL)), "frequency": frequency, "daily_times": dailyTimes,
			"campaign_id":    emptyAsNil(campaignID),
			"button_text":    bannerButtonText(AppLanguageFromContext(r.Context()), copy, zhHant, en, ja, ko),
			"button_zh_hant": zhHant, "button_en": en, "button_ja": ja, "button_ko": ko,
		}
		if campaignID != "" {
			for k, v := range appJumpFields(campaignJump{jumpType: jumpType, webURL: webURL, iosPage: iosPage, androidPage: androidPage}) {
				item[k] = v
			}
		}
		list = append(list, item)
	}
	return list
}

func (a *App) adminListOperators(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	rows, err := a.Store.Query(r.Context(), `SELECT id, username, role, disabled FROM operators ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	perms, err := a.listOperatorPerms(r.Context())
	if err != nil {
		return err
	}
	list := []map[string]any{}
	for rows.Next() {
		var id int64
		var username, role string
		var disabled bool
		if err := rows.Scan(&id, &username, &role, &disabled); err != nil {
			return err
		}
		modules := perms[id]
		if modules == nil {
			modules = []operatorModule{}
		}
		if role == "admin" {
			modules = allAdminModulePerms()
		}
		list = append(list, map[string]any{"id": id, "username": username, "role": role, "disabled": disabled, "modules": modules})
	}
	writeOK(w, list)
	return nil
}

func (a *App) adminCreateOperator(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req struct {
		Username string           `json:"username"`
		Password string           `json:"password"`
		Role     string           `json:"role"`
		Modules  []operatorModule `json:"modules"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Username == "" || req.Password == "" || (req.Role != "admin" && req.Role != "readonly") {
		return biz("操作员字段不正确")
	}
	if req.Modules == nil {
		req.Modules = []operatorModule{}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	var id int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO operators(username, password_hash, role) VALUES ($1,$2,$3) RETURNING id`, req.Username, string(hash), req.Role).Scan(&id)
	if err != nil {
		return biz("用户名已存在")
	}
	if req.Role != "admin" {
		if err := a.replaceOperatorModules(r.Context(), id, req.Modules); err != nil {
			return err
		}
	}
	a.Store.audit(r.Context(), act.id, "create", "operator", fmtID(id), req.Role)
	writeOK(w, map[string]any{"id": id})
	return nil
}

func (a *App) adminUpdateOperator(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var req struct {
		Disabled *bool             `json:"disabled"`
		Modules  *[]operatorModule `json:"modules"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if id == act.id && req.Disabled != nil && *req.Disabled {
		return biz("不能停用自己")
	}
	var role, hash string
	err = a.Store.QueryRow(r.Context(), `SELECT role, password_hash FROM operators WHERE id=$1`, id).Scan(&role, &hash)
	if err != nil {
		return biz("操作员不存在")
	}
	if hash == retiredPasswordHash && (req.Disabled == nil || !*req.Disabled) {
		return biz("该账号已作废，不能重新启用")
	}
	disabled := req.Disabled != nil && *req.Disabled
	tag, err := a.Store.Exec(r.Context(), `UPDATE operators SET disabled=$1 WHERE id=$2`, disabled, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("操作员不存在")
	}
	if req.Modules != nil && role != "admin" {
		if err := a.replaceOperatorModules(r.Context(), id, *req.Modules); err != nil {
			return err
		}
	}
	if disabled {
		_, _ = a.Store.Exec(r.Context(), `UPDATE refresh_tokens SET revoked=true WHERE audience='admin' AND subject_id=$1`, id)
		a.dropSessions("admin", id)
	}
	a.Store.audit(r.Context(), act.id, "update", "operator", fmtID(id), "disabled="+strconv.FormatBool(disabled))
	writeOK(w, true)
	return nil
}
