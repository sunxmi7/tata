package tata

import (
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const helpQueryMax = 64

const (
	campaignEmptyTitle = "暂时没有可参与的活动"
	campaignEmptyHint  = "稍后再来看看"
	campaignFootnote   = "活动规则与奖励以活动详情页为准"
	campaignEntryOpen  = "查看活动"
	campaignEntryEnded = "活动已结束"
	campaignBadgeEnded = "已结束"

	redeemEmptyTitle  = "暂无兑换记录"
	redeemPendingNote = "记录字段待产品确认。成功权益以实际到账结果为准。"

	rewardEmptyTitle = "暂无奖励记录"

	helpSearchEmptyTitle = "暂时没有找到相关问题"
	helpSearchEmptyHint  = "换个关键词，或向我们反馈"
	helpBodyPending      = "待确认"
)

func (a *App) appRedeemRecords(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能查看兑换记录")
	}
	rows, err := a.Store.Query(r.Context(), `SELECT r.id, r.created_at, c.code, c.benefit_name, c.kind, c.amount, c.sku_code
		FROM redeem_redemptions r
		JOIN redeem_codes c ON c.id = r.code_id
		WHERE r.user_id=$1
		ORDER BY r.id DESC
		LIMIT 100`, uid)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id int64
		var created sql.NullTime
		var code, benefit, kind, skuCode string
		var amount int
		if err := rows.Scan(&id, &created, &code, &benefit, &kind, &amount, &skuCode); err != nil {
			return err
		}
		var at any
		if created.Valid {
			at = created.Time
		}
		unit := ""
		var label any
		if kind == redeemKindBare || kind == iapKindQuotaPack {
			unit = "quota"
			label = T(r.Context(), displayLabelQuota)
		}
		items = append(items, map[string]any{
			"id": id, "created_at": at, "code": code, "benefit_name": benefit,
			"kind": kind, "amount": amount, "sku_code": skuCode,
			"unit": unit, "display_label": label,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"items": items, "empty_title": T(r.Context(), redeemEmptyTitle),
		"placeholder_note": T(r.Context(), redeemPendingNote), "fields_confirmed": false,
	})
	return nil
}

func (a *App) appCampaigns(w http.ResponseWriter, r *http.Request) error {
	now := time.Now()
	rows, err := a.Store.Query(r.Context(), `SELECT campaign_id, title, subtitle, badge, status, enabled, start_at, end_at, COALESCE(image_url,''),
		jump_type, COALESCE(web_url,''), COALESCE(ios_page,''), COALESCE(android_page,'')
		FROM campaigns WHERE placement='participation_slot' AND campaign_id<>'friend_invite'
		ORDER BY sort_order, campaign_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, title, subtitle, badge, status, imageURL, jumpType, webURL, iosPage, androidPage string
		var enabled bool
		var startAt, endAt sql.NullTime
		if err := rows.Scan(&id, &title, &subtitle, &badge, &status, &enabled, &startAt, &endAt, &imageURL, &jumpType, &webURL, &iosPage, &androidPage); err != nil {
			return err
		}
		card := campaignCard(r, id, title, subtitle, badge, status, enabled, startAt, endAt, now)
		card["placement"] = "participation_slot"
		card["image_url"] = emptyAsNil(absoluteAssetURL(r, imageURL))
		for k, v := range appJumpFields(campaignJump{jumpType: jumpType, webURL: webURL, iosPage: iosPage, androidPage: androidPage}) {
			card[k] = v
		}
		items = append(items, card)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"items":       items,
		"empty_title": T(r.Context(), campaignEmptyTitle), "empty_hint": T(r.Context(), campaignEmptyHint),
		"footnote": T(r.Context(), campaignFootnote),
	})
	return nil
}

func campaignOpen(enabled bool, status string, startAt, endAt sql.NullTime, now time.Time) bool {
	if !enabled || status != "ongoing" {
		return false
	}
	if startAt.Valid && now.Before(startAt.Time) {
		return false
	}
	if endAt.Valid && !now.Before(endAt.Time) {
		return false
	}
	return true
}

func campaignCard(r *http.Request, id, title, subtitle, badge, status string, enabled bool, startAt, endAt sql.NullTime, now time.Time) map[string]any {
	entry := campaignEntryOpen
	entryEnabled := true
	if !campaignOpen(enabled, status, startAt, endAt, now) {
		entry = campaignEntryEnded
		entryEnabled = false
		if strings.TrimSpace(badge) == "" {
			badge = campaignBadgeEnded
		}
	}
	return map[string]any{
		"id": id, "title": title, "subtitle": subtitle, "status": status,
		"badge": T(r.Context(), badge), "entry_label": T(r.Context(), entry), "entry_enabled": entryEnabled,
	}
}

func (a *App) appCampaign(w http.ResponseWriter, r *http.Request) error {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "friend_invite" || !validContentID(id) {
		return biz("活动不存在")
	}
	var title, subtitle, detailTitle, detailBody, detailStatus, status, imageURL, jumpType, webURL, iosPage, androidPage string
	var method, condition, rewardText, validityText string
	var enabled bool
	var startAt, endAt sql.NullTime
	err := a.Store.QueryRow(r.Context(), `SELECT title, subtitle, detail_title, detail_body, detail_status, status, enabled, start_at, end_at, COALESCE(image_url,''),
		jump_type, COALESCE(web_url,''), COALESCE(ios_page,''), COALESCE(android_page,''),
		COALESCE(participation_method,''), COALESCE(participation_condition,''), COALESCE(reward_text,''), COALESCE(validity_text,'')
		FROM campaigns WHERE campaign_id=$1`, id).Scan(&title, &subtitle, &detailTitle, &detailBody, &detailStatus, &status, &enabled, &startAt, &endAt, &imageURL, &jumpType, &webURL, &iosPage, &androidPage, &method, &condition, &rewardText, &validityText)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !campaignOpen(enabled, status, startAt, endAt, time.Now())) {
		return biz("活动不存在")
	}
	if err != nil {
		return err
	}
	body := map[string]any{
		"id": id, "title": detailTitle, "list_title": title, "subtitle": subtitle,
		"status": status, "body": detailBody, "body_status": detailStatus,
		"detail_delivered":        detailStatus == "ready",
		"image_url":               emptyAsNil(absoluteAssetURL(r, imageURL)),
		"start_at":                nullTime(startAt),
		"end_at":                  nullTime(endAt),
		"participation_method":    emptyAsNil(method),
		"participation_condition": emptyAsNil(condition),
		"reward_text":             emptyAsNil(rewardText),
		"validity_text":           emptyAsNil(validityText),
	}
	for k, v := range appJumpFields(campaignJump{jumpType: jumpType, webURL: webURL, iosPage: iosPage, androidPage: androidPage}) {
		body[k] = v
	}
	writeOK(w, body)
	return nil
}

func (a *App) appCampaignRewards(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能查看奖励记录")
	}
	items, err := a.campaignRewardItems(r, uid)
	if err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"items": items, "empty_title": T(r.Context(), rewardEmptyTitle),
		"fields_confirmed": true,
	})
	return nil
}

type rewardRow struct {
	at   time.Time
	item map[string]any
}

func (a *App) campaignRewardItems(r *http.Request, uid int64) ([]map[string]any, error) {
	rows := []rewardRow{}
	inviteRows, err := a.Store.Query(r.Context(), `SELECT id, invitee_name, invitee_avatar, amount, created_at
		FROM invite_rewards WHERE inviter_id=$1`, uid)
	if err != nil {
		return nil, err
	}
	defer inviteRows.Close()
	for inviteRows.Next() {
		var id int64
		var name, avatar string
		var amount int
		var created sql.NullTime
		if err := inviteRows.Scan(&id, &name, &avatar, &amount, &created); err != nil {
			return nil, err
		}
		at := time.Time{}
		var atOut any
		if created.Valid {
			at = created.Time
			atOut = created.Time
		}
		rows = append(rows, rewardRow{at: at, item: map[string]any{
			"id": id, "kind": "friend_invite", "title": inviteRewardTitle(r, name),
			"friend_name": inviteFriendName(name),
			"avatar_url":  emptyAsNil(absoluteAssetURL(r, avatar)),
			"amount":      amount, "unit": "count", "amount_label": inviteAmountLabel(r, amount),
			"created_at": atOut,
		}})
	}
	if err := inviteRows.Err(); err != nil {
		return nil, err
	}
	var giftTotal int
	var granted sql.NullTime
	err = a.Store.QueryRow(r.Context(), `SELECT total, granted_at FROM registration_gifts
		WHERE user_id=$1 AND granted_at IS NOT NULL AND reward_blocked=false AND total>0`, uid).Scan(&giftTotal, &granted)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		rows = append(rows, rewardRow{at: granted.Time, item: map[string]any{
			"id": uid, "kind": "newbie", "title": T(r.Context(), "新人体验"),
			"friend_name": nil, "avatar_url": nil,
			"amount": giftTotal, "unit": "count", "amount_label": inviteAmountLabel(r, giftTotal),
			"created_at": granted.Time,
		}})
	}
	redeemRows, err := a.Store.Query(r.Context(), `SELECT r.id, c.benefit_name, c.amount, r.created_at
		FROM redeem_redemptions r JOIN redeem_codes c ON c.id=r.code_id
		WHERE r.user_id=$1 AND c.kind='quota'`, uid)
	if err != nil {
		return nil, err
	}
	defer redeemRows.Close()
	for redeemRows.Next() {
		var id int64
		var name string
		var amount int
		var created sql.NullTime
		if err := redeemRows.Scan(&id, &name, &amount, &created); err != nil {
			return nil, err
		}
		title := strings.TrimSpace(name)
		if title == "" {
			title = T(r.Context(), "活动奖励")
		}
		at := time.Time{}
		var atOut any
		if created.Valid {
			at = created.Time
			atOut = created.Time
		}
		rows = append(rows, rewardRow{at: at, item: map[string]any{
			"id": id, "kind": "campaign", "title": title,
			"friend_name": nil, "avatar_url": nil,
			"amount": amount, "unit": "count", "amount_label": inviteAmountLabel(r, amount),
			"created_at": atOut,
		}})
	}
	if err := redeemRows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].at.After(rows[j].at) })
	if len(rows) > 100 {
		rows = rows[:100]
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, row.item)
	}
	return items, nil
}

func (a *App) appHelpCategories(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.Store.Query(r.Context(), `SELECT category_id, title, articles_status, empty_note
		FROM help_categories ORDER BY sort_order, category_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	categories := []map[string]any{}
	for rows.Next() {
		var id, title, status, note string
		if err := rows.Scan(&id, &title, &status, &note); err != nil {
			return err
		}
		categories = append(categories, map[string]any{
			"id": id, "title": title, "articles_status": status, "empty_note": note,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeOK(w, map[string]any{"categories": categories})
	return nil
}

func (a *App) appHelpArticles(w http.ResponseWriter, r *http.Request) error {
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > helpQueryMax {
		return biz("搜索关键词过长")
	}
	if category != "" && !validContentID(category) {
		return biz("问题分类不正确")
	}
	var categoryNote string
	if category != "" {
		var status, note string
		err := a.Store.QueryRow(r.Context(), `SELECT articles_status, empty_note FROM help_categories WHERE category_id=$1`, category).Scan(&status, &note)
		if errors.Is(err, sql.ErrNoRows) {
			return biz("问题分类不正确")
		}
		if err != nil {
			return err
		}
		if q == "" && status == "pending" {
			categoryNote = note
		}
	}
	rows, err := a.Store.Query(r.Context(), `SELECT a.article_id, a.title, c.category_id, c.title
		FROM help_articles a
		JOIN help_categories c ON c.category_id = a.category_id
		WHERE ($1 = '' OR a.category_id = $1)
		  AND ($2 = '' OR strpos(lower(a.title), lower($2)) > 0)
		ORDER BY c.sort_order, a.sort_order, a.article_id`, category, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, title, categoryID, categoryTitle string
		if err := rows.Scan(&id, &title, &categoryID, &categoryTitle); err != nil {
			return err
		}
		items = append(items, map[string]any{
			"id": id, "title": title, "category_id": categoryID, "category_title": categoryTitle,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	emptyTitle, emptyHint := "", ""
	if q != "" && len(items) == 0 {
		emptyTitle = T(r.Context(), helpSearchEmptyTitle)
		emptyHint = T(r.Context(), helpSearchEmptyHint)
		categoryNote = ""
	}
	if q == "" && len(items) > 0 {
		categoryNote = ""
	}
	writeOK(w, map[string]any{
		"items": items, "query": q,
		"empty_title": emptyTitle, "empty_hint": emptyHint,
		"category_note": categoryNote,
	})
	return nil
}

func (a *App) appHelpArticle(w http.ResponseWriter, r *http.Request) error {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validContentID(id) {
		return biz("问题不存在")
	}
	var title, body, bodyStatus, categoryID, categoryTitle string
	err := a.Store.QueryRow(r.Context(), `SELECT a.title, a.body, a.body_status, c.category_id, c.title
		FROM help_articles a
		JOIN help_categories c ON c.category_id = a.category_id
		WHERE a.article_id=$1`, id).Scan(&title, &body, &bodyStatus, &categoryID, &categoryTitle)
	if errors.Is(err, sql.ErrNoRows) {
		return biz("问题不存在")
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" || body == helpBodyPending {
		body = T(r.Context(), helpBodyPending)
		bodyStatus = "pending"
	}
	writeOK(w, map[string]any{
		"id": id, "title": title, "category_id": categoryID, "category_title": categoryTitle,
		"body": body, "body_status": bodyStatus,
	})
	return nil
}

func validContentID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
