package tata

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// IAP verifies one catalog. Membership and quota packs credit quota_balance.
// Yearly unlock writes yearly_reports. Deck kinds write user_deck_unlocks.
// Price and grant amounts are nullable; this file never invents amounts.

const (
	iapPlatformAppStore = "app_store"
	iapPlatformPlay     = "play"
	iapBucketSub        = "subscription"
	iapBucketPack       = "consumable"
	iapBucketQuota      = "quota"
	iapVerifyVerified   = "verified"
	iapVerifyFailed     = "failed"
	iapCreditNone       = "none"
	iapCreditCredited   = "credited"
	iapCreditUnconfig   = "amount_unconfigured"
	iapCreditExpired    = "skipped_expired"
	iapCreditDeferred   = "deferred"
	iapSourceVerify     = "verify"
	iapSourceRestore    = "restore"

	iapKindMonth        = "month_subscription"
	iapKindYear         = "year_subscription"
	iapKindQuotaPack    = "quota_pack"
	iapKindYearlyUnlock = "yearly_unlock"
)

type iapVerifyRequest struct {
	Platform              string  `json:"platform"`
	ProductID             string  `json:"product_id"`
	TransactionID         string  `json:"transaction_id"`
	OriginalTransactionID string  `json:"original_transaction_id"`
	Receipt               string  `json:"receipt"`
	ExpiresAt             *string `json:"expires_at"`
	PurchasedAt           *string `json:"purchased_at"`
	OrderUUID             string  `json:"order_uuid"`
	Environment           string  `json:"environment"` // Sandbox | Production
}

type iapCreateOrderRequest struct {
	SkuCode    string `json:"sku_code"`
	ProductID  string `json:"product_id"`
	Channel    string `json:"channel"` // 默认 apple_iap；alipay 二期
	DeckCode   string `json:"deck_code"`
	ReportYear int    `json:"report_year"`
}

type iapRestoreRequest struct {
	Platform  string             `json:"platform"`
	Purchases []iapVerifyRequest `json:"purchases"`
}

type iapPurchase struct {
	Platform              string
	ProductID             string
	TransactionID         string
	OriginalTransactionID string
	Receipt               string
	ExpiresAt             *time.Time
	PurchasedAt           *time.Time
	Source                string
	OrderUUID             string
	Environment           string
	Channel               string
	Authority             string
	FromNotification      bool
	// AutoRenew is an Apple auto-renewal (transactionReason RENEWAL or DID_RENEW).
	// It moves expires_at forward. A member buying another period does not set this
	// and still waits in the queue.
	AutoRenew bool
}

type iapSKU struct {
	ID          int64
	Code        string
	Kind        string
	Grant       sql.NullInt64
	Actual      sql.NullInt64
	PeriodUnit  string
	PeriodCount sql.NullInt64
	Enabled     bool
	PriceMinor  sql.NullInt64
	Currency    sql.NullString
	DisplayName string
}

// quotaPool is the amount written into quota_balance and spent as usage.
// actual_quota is that pool. quota_grant is the approximate reading count the
// app shows, and is credited only when actual_quota is unset.
func quotaPool(actual, grant sql.NullInt64) (int, bool) {
	if actual.Valid && actual.Int64 > 0 {
		return int(actual.Int64), true
	}
	if grant.Valid && grant.Int64 > 0 {
		return int(grant.Int64), true
	}
	return 0, false
}

func quotaPoolValue(actual, grant sql.NullInt64) sql.NullInt64 {
	n, ok := quotaPool(actual, grant)
	if !ok {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(n), Valid: true}
}

type rowQuery interface {
	QueryRow(ctx context.Context, query string, args ...any) *sql.Row
}

func (a *App) appIAPVerify(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能验单")
	}
	var req iapVerifyRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	purchase, err := req.purchase(iapSourceVerify)
	if err != nil {
		return err
	}
	out, err := a.verifyPurchase(r.Context(), uid, purchase)
	if err != nil {
		var be *bizError
		if errors.As(err, &be) && (be.code == "apple_not_found" || be.code == "apple_retryable") {
			writeOK(w, map[string]any{
				"grant_result":   grantResultPending,
				"order_uuid":     purchase.OrderUUID,
				"transaction_id": purchase.TransactionID,
				"product_id":     purchase.ProductID,
				"environment":    purchase.Environment,
				"verify_status":  "pending",
				"credit_status":  iapCreditNone,
				"message":        be.msg,
			})
			return nil
		}
		return err
	}
	a.attachEntitlements(r.Context(), uid, out)
	writeOK(w, out)
	return nil
}

func (a *App) appIAPRestore(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能恢复购买")
	}
	var req iapRestoreRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	hook, required, err := loadIAPSettings(r.Context(), a.Store)
	if err != nil {
		return err
	}
	if !hook {
		return biz("恢复购买钩子已关闭")
	}
	if len(req.Purchases) == 0 {
		return biz("没有可恢复的交易")
	}
	if len(req.Purchases) > 20 {
		return biz("一次恢复的交易过多")
	}
	results := make([]any, 0, len(req.Purchases))
	for _, item := range req.Purchases {
		if strings.TrimSpace(item.Platform) == "" {
			item.Platform = req.Platform
		}
		purchase, err := item.purchase(iapSourceRestore)
		if err != nil {
			results = append(results, map[string]any{
				"transaction_id":  item.TransactionID,
				"verify_status":   iapVerifyFailed,
				"credit_status":   iapCreditNone,
				"grant_result":    grantResultFailed,
				"restore_outcome": restoreFailed,
				"message":         err.Error(),
			})
			continue
		}
		out, err := a.verifyPurchase(r.Context(), uid, purchase)
		if err != nil {
			outcome, msg := classifyPurchaseErr(err)
			grant := grantResultFailed
			if outcome == restoreNoRecord || outcome == restoreRetryable {
				grant = grantResultPending
			}
			results = append(results, map[string]any{
				"transaction_id":  purchase.TransactionID,
				"verify_status":   iapVerifyFailed,
				"credit_status":   iapCreditNone,
				"grant_result":    grant,
				"restore_outcome": outcome,
				"message":         msg,
			})
			continue
		}
		out["restore_outcome"] = restoreOutcomeOf(out)
		a.attachEntitlements(r.Context(), uid, out)
		results = append(results, out)
	}
	body := map[string]any{
		"restore_hook_enabled":        hook,
		"restore_required_first_pack": required,
		"results":                     results,
	}
	writeOK(w, body)
	return nil
}

func (a *App) appIAPEntitlements(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能查看权益")
	}
	if err := expireQuotaLots(r.Context(), a.Store, uid); err != nil {
		return err
	}
	out, err := quotaView(r.Context(), a.Store, uid)
	if err != nil {
		return err
	}
	writeOK(w, out)
	return nil
}

func (a *App) appIAPSKUs(w http.ResponseWriter, r *http.Request) error {
	kind, err := parseIAPKindQuery(r)
	if err != nil {
		return err
	}
	list, err := a.listIAPSKUs(r.Context(), true, kind)
	if err != nil {
		return err
	}
	uid, _ := a.appActor(r)
	member := false
	yearSub := false
	review := false
	if uid > 0 {
		member, err = hasActiveMembership(r.Context(), a.Store, uid)
		if err != nil {
			return err
		}
		yearSub, err = a.hasYearSubscription(r.Context(), uid)
		if err != nil {
			return err
		}
		review, err = isReviewUser(r.Context(), a.Store, uid)
		if err != nil {
			return err
		}
	}
	filtered := make([]map[string]any, 0, len(list))
	for _, item := range list {
		k, _ := item["kind"].(string)
		if isDeckKind(k) {
			continue
		}
		if k == iapKindQuotaPack && !member {
			continue
		}
		// 年卡免费解锁年运，目录里不卖 yearly_unlock。月卡和非会员都能看到并购买。
		if k == iapKindYearlyUnlock && yearSub && !review {
			continue
		}
		item["unit"] = "quota"
		item["display_label"] = T(r.Context(), displayLabelQuota)
		filtered = append(filtered, item)
	}
	writeOK(w, filtered)
	return nil
}

func (a *App) appIAPConfig(w http.ResponseWriter, r *http.Request) error {
	out, err := iapConfigView(r.Context(), a.Store, a)
	if err != nil {
		return err
	}
	writeOK(w, out)
	return nil
}

// appIAPCreateOrder 支付前建 pending 单，返回 order_uuid + product_id。强制先 create 再 purchase（短期仍兼容无 uuid 的 verify）。
func (a *App) appIAPCreateOrder(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能下单")
	}
	var req iapCreateOrderRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	channel := strings.TrimSpace(req.Channel)
	if channel == "" {
		channel = iapChannelApple
	}
	switch channel {
	case iapChannelApple:
	case iapChannelAlipay:
		// 一次性 APP 支付；代扣不在本期
	case iapChannelPlay:
		return biz("请使用 App Store 渠道建单")
	default:
		return biz("支付渠道不正确")
	}
	var cancelled *time.Time
	var merged *int64
	err = a.Store.QueryRow(r.Context(), `SELECT cancelled_at, merged_into FROM app_users WHERE id=$1`, uid).Scan(&cancelled, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return biz("用户不存在")
	}
	if err != nil {
		return err
	}
	if cancelled != nil {
		return biz("账号已注销")
	}
	if merged != nil {
		return biz("账号已合并到其他账号")
	}

	plan, err := a.resolveCreateSKU(r.Context(), req, channel)
	if err != nil {
		return err
	}
	orderUUID, err := newOrderUUID()
	if err != nil {
		return err
	}
	platform := platformForChannel(channel)
	source := iapSourceCreate
	if channel == iapChannelAlipay {
		source = "alipay"
	}
	var reportYear any
	if plan.ReportYear != nil {
		reportYear = *plan.ReportYear
	}
	var orderID int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO iap_orders(
		user_id, uuid, channel, status, sku_id, sku_code, sku_kind,
		platform, product_id, store_transaction_id, verify_status, credit_status, source,
		amount_minor, currency, verify_authority, deck_code, deck_codes, report_year)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'','pending','none',$10,$11,$12,'',$13,$14,$15)
		RETURNING id`,
		uid, orderUUID, channel, iapStatusPending, plan.SKU.ID, plan.SKU.Code, plan.SKU.Kind,
		platform, plan.ProductID, source, plan.Amount, plan.Currency,
		plan.DeckCode, mustJSON(plan.DeckCodes), reportYear).Scan(&orderID)
	if err != nil {
		return err
	}
	var yearOut any
	if plan.ReportYear != nil {
		yearOut = *plan.ReportYear
	}
	writeOK(w, map[string]any{
		"order_id":       orderID,
		"order_uuid":     orderUUID,
		"product_id":     plan.ProductID,
		"channel":        channel,
		"status":         iapStatusPending,
		"sku_code":       plan.SKU.Code,
		"sku_kind":       plan.SKU.Kind,
		"amount_minor":   plan.Amount,
		"currency":       plan.Currency,
		"deck_code":      plan.DeckCode,
		"deck_codes":     plan.DeckCodes,
		"report_year":    yearOut,
		"purchase_ready": true,
	})
	return nil
}

func (a *App) resolveCreateSKU(ctx context.Context, req iapCreateOrderRequest, channel string) (*createPlan, error) {
	code := strings.TrimSpace(req.SkuCode)
	productID := strings.TrimSpace(req.ProductID)
	deckCode := strings.TrimSpace(req.DeckCode)
	if code == "" && productID == "" {
		return nil, biz("请传 sku_code 或 product_id")
	}
	const cols = `id, code, kind, quota_grant, actual_quota, enabled,
			app_store_product_id, price_amount_minor, price_currency, period_unit, period_count, display_name, COALESCE(deck_codes,'[]')`
	type candidate struct {
		sku        iapSKU
		appProduct sql.NullString
		price      sql.NullInt64
		currency   sql.NullString
		periodUnit string
		periodCnt  sql.NullInt64
		name       string
		deckCodes  string
	}
	scan := func(row *sql.Row) (candidate, error) {
		var c candidate
		err := row.Scan(&c.sku.ID, &c.sku.Code, &c.sku.Kind, &c.sku.Grant, &c.sku.Actual, &c.sku.Enabled,
			&c.appProduct, &c.price, &c.currency, &c.periodUnit, &c.periodCnt, &c.name, &c.deckCodes)
		return c, err
	}
	var picked candidate
	if code != "" {
		c, err := scan(a.Store.QueryRow(ctx, `SELECT `+cols+` FROM iap_skus WHERE code=$1`, code))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, biz("商品未映射")
		}
		if err != nil {
			return nil, err
		}
		picked = c
	} else {
		rows, err := a.Store.Query(ctx, `SELECT `+cols+` FROM iap_skus WHERE app_store_product_id=$1 ORDER BY id`, productID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var list []candidate
		for rows.Next() {
			var c candidate
			if err := rows.Scan(&c.sku.ID, &c.sku.Code, &c.sku.Kind, &c.sku.Grant, &c.sku.Actual, &c.sku.Enabled,
				&c.appProduct, &c.price, &c.currency, &c.periodUnit, &c.periodCnt, &c.name, &c.deckCodes); err != nil {
				return nil, err
			}
			list = append(list, c)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		list = dropBundledDeckYear(list, func(c candidate) string { return c.sku.Kind })
		if len(list) == 0 {
			return nil, biz("商品未映射")
		}
		if len(list) == 1 {
			picked = list[0]
		} else {
			if deckCode == "" {
				return nil, biz("请指定牌组")
			}
			matched := false
			for _, c := range list {
				if c.sku.Kind == "deck_single" && stringIn(deckCodeList(c.deckCodes), deckCode) {
					picked = c
					matched = true
					break
				}
			}
			if !matched {
				return nil, biz("牌组不在该商品中")
			}
		}
	}
	sku := picked.sku
	if !sku.Enabled {
		return nil, biz("商品未启用")
	}
	if sku.Kind == "deck_year" {
		return nil, biz("年度畅享包含在年卡中，请购买年卡")
	}
	sku.PeriodUnit = picked.periodUnit
	sku.PeriodCount = picked.periodCnt
	sku.PriceMinor = picked.price
	sku.Currency = picked.currency
	sku.DisplayName = picked.name
	codes := deckCodeList(picked.deckCodes)
	pid := strings.TrimSpace(picked.appProduct.String)
	if channel == iapChannelApple {
		if pid == "" {
			return nil, biz("商品未配置 App Store 商品号")
		}
		if productID != "" && productID != pid {
			return nil, biz("商品号与 SKU 不一致")
		}
		if !applePurchaseReady(sku.Kind, sku.Enabled, pid, picked.price, picked.currency, quotaPoolValue(sku.Actual, sku.Grant), codes) {
			return nil, biz("商品未完整配置，不能发起购买")
		}
	} else {
		if pid == "" {
			pid = sku.Code
		}
		if productID != "" {
			pid = productID
		}
	}
	if channel == iapChannelAlipay && !picked.price.Valid {
		return nil, biz("商品未配置价格，无法支付宝下单")
	}
	plan := &createPlan{SKU: &sku, ProductID: pid, DeckCodes: codes}
	if picked.price.Valid {
		plan.Amount = picked.price.Int64
	}
	if picked.currency.Valid {
		plan.Currency = picked.currency.String
	}
	switch sku.Kind {
	case "deck_single":
		if deckCode == "" {
			if len(codes) == 1 {
				deckCode = codes[0]
			}
		}
		if deckCode == "" {
			return nil, biz("请指定牌组")
		}
		if len(codes) > 0 && !stringIn(codes, deckCode) {
			return nil, biz("牌组不在该商品中")
		}
		if _, ok, err := a.enabledDeck(ctx, deckCode); err != nil {
			return nil, err
		} else if !ok {
			return nil, biz("牌组不存在")
		}
		plan.DeckCode = deckCode
		plan.DeckCodes = []string{deckCode}
	case "deck_bundle":
		if len(codes) == 0 {
			return nil, biz("这个商品没有包含牌组")
		}
		plan.DeckCodes = append([]string{}, codes...)
	case iapKindYearlyUnlock:
		year := beijingNow().Year()
		if req.ReportYear != 0 {
			if req.ReportYear < 2000 || req.ReportYear > 2100 {
				return nil, biz("报告年份不正确")
			}
			year = req.ReportYear
		}
		plan.ReportYear = &year
	}
	if plan.DeckCodes == nil {
		plan.DeckCodes = []string{}
	}
	return plan, nil
}

func (a *App) adminListIAPOrders(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	filter, err := buildIAPOrderFilter(r)
	if err != nil {
		return err
	}
	page, err := parseAdminPage(r)
	if err != nil {
		return err
	}
	var total int
	if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM iap_orders o`+filter.where, filter.args...).Scan(&total); err != nil {
		return err
	}
	args := append(append([]any{}, filter.args...), page.Limit, page.Offset)
	q := `SELECT o.id, o.user_id, o.uuid, o.channel, o.status, o.sku_code, o.sku_kind,
		o.platform, o.product_id, o.store_transaction_id, o.original_transaction_id,
		o.verify_status, o.credit_status, o.credited_quota,
		o.period_start, o.period_end, o.source, o.verify_message, o.created_at, o.verified_at,
		o.environment, o.verify_authority,
		s.status, s.expires_at, s.sku_kind,
		o.price_amount_minor, o.price_currency, sk.price_amount_minor, sk.price_currency,
		o.paid_at, COALESCE(sk.display_name,''), COALESCE(u.name,''), COALESCE(u.avatar_url,'')
		FROM iap_orders o
		LEFT JOIN subscriptions s ON s.id = o.subscription_id
		LEFT JOIN iap_skus sk ON sk.id = o.sku_id
		LEFT JOIN app_users u ON u.id = o.user_id` + filter.where +
		fmt.Sprintf(" ORDER BY o.id DESC LIMIT $%d OFFSET $%d", len(filter.args)+1, len(filter.args)+2)
	rows, err := a.Store.Query(r.Context(), q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		item, err := scanAdminIAPOrderRow(r, rows)
		if err != nil {
			return err
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeAdminPage(w, list, total, page.Limit, page.Offset)
	return nil
}

func (a *App) adminExportIAPOrders(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, false)
	if err != nil {
		return err
	}
	filter, err := buildIAPOrderFilter(r)
	if err != nil {
		return err
	}
	args := append(append([]any{}, filter.args...), 10000)
	q := `SELECT o.id, o.user_id, o.sku_code, o.sku_kind, o.platform, o.verify_status, o.credit_status,
		o.created_at, o.verified_at, o.price_amount_minor, o.price_currency, sk.price_amount_minor, sk.price_currency
		FROM iap_orders o
		LEFT JOIN iap_skus sk ON sk.id = o.sku_id` + filter.where +
		fmt.Sprintf(" ORDER BY o.id DESC LIMIT $%d", len(filter.args)+1)
	rows, err := a.Store.Query(r.Context(), q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	csvRows := [][]string{}
	for rows.Next() {
		var id, uid int64
		var skuCode, skuKind, platform, verifyStatus, creditStatus string
		var created time.Time
		var verified sql.NullTime
		var orderPrice, skuPrice sql.NullInt64
		var orderCur, skuCur sql.NullString
		if err := rows.Scan(&id, &uid, &skuCode, &skuKind, &platform, &verifyStatus, &creditStatus,
			&created, &verified, &orderPrice, &orderCur, &skuPrice, &skuCur); err != nil {
			return err
		}
		item := map[string]any{}
		attachIAPOrderPrice(item, orderPrice, orderCur, skuPrice, skuCur)
		csvRows = append(csvRows, []string{
			strconv.FormatInt(id, 10), strconv.FormatInt(uid, 10), skuCode, skuKind, platform,
			verifyStatus, creditStatus, created.Format(time.RFC3339), nullCSV(nullTime(verified)),
			nullCSV(item["price_amount_minor"]), nullCSV(item["price_currency"]),
			fmt.Sprint(item["price_estimated"]),
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "export", "iap_order", "", fmt.Sprintf("rows=%d", len(csvRows)))
	return writeTable(w, r, "iap_orders.csv", []string{
		"id", "user_id", "sku_code", "sku_kind", "platform", "verify_status", "credit_status",
		"created_at", "verified_at", "price_amount_minor", "price_currency", "price_estimated",
	}, csvRows)
}

func (a *App) adminListIAPSKUs(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	kind, err := parseIAPKindQuery(r)
	if err != nil {
		return err
	}
	list, err := a.listIAPSKUs(r.Context(), false, kind)
	if err != nil {
		return err
	}
	writeOK(w, list)
	return nil
}

type iapSKUBody struct {
	Code              string    `json:"code"`
	Kind              string    `json:"kind"`
	DisplayName       string    `json:"display_name"`
	AppStoreProductID string    `json:"app_store_product_id"`
	PlayProductID     string    `json:"play_product_id"`
	PriceAmountMinor  *int64    `json:"price_amount_minor"`
	PriceCurrency     string    `json:"price_currency"`
	QuotaGrant        *int      `json:"quota_grant"`
	ActualQuota       *int      `json:"actual_quota"`
	PeriodCount       *int      `json:"period_count"`
	Copy              string    `json:"copy"`
	DeckCodes         *[]string `json:"deck_codes"`
	CoversFuture      *bool     `json:"covers_future"`
	IsRecommended     *bool     `json:"is_recommended"`
	Enabled           *bool     `json:"enabled"`
}

func (a *App) adminCreateIAPSKU(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req iapSKUBody
	if err := decode(r, &req); err != nil {
		return err
	}
	row, err := validateIAPSKUBody(req, true)
	if err != nil {
		return err
	}
	deckCodes, coversFuture, err := a.resolveDeckBinding(r.Context(), row.kind, req.DeckCodes, req.CoversFuture, "[]", false)
	if err != nil {
		return err
	}
	var id int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO iap_skus(
		code, kind, display_name, app_store_product_id, play_product_id,
		price_amount_minor, price_currency, quota_grant, actual_quota, period_unit, period_count, copy, deck_codes, covers_future, is_recommended, enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING id`,
		row.code, row.kind, row.name, row.appID, row.playID,
		row.price, row.currency, row.grant, row.actual, row.periodUnit, row.periodCount, row.copy, deckCodes, coversFuture, row.recommended, row.enabled).Scan(&id)
	if err != nil {
		return mapIAPSKUWriteErr(err)
	}
	a.Store.audit(r.Context(), act.id, "create", "iap_sku", fmtID(id), row.code)
	item, err := a.loadIAPSKU(r.Context(), id)
	if err != nil {
		return err
	}
	writeOK(w, item)
	return nil
}

func (a *App) adminUpdateIAPSKU(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var req iapSKUBody
	if err := decode(r, &req); err != nil {
		return err
	}
	var existingKind, existingCodes string
	var existingFuture bool
	err = a.Store.QueryRow(r.Context(), `SELECT kind, deck_codes, covers_future FROM iap_skus WHERE id=$1`, id).Scan(&existingKind, &existingCodes, &existingFuture)
	if errors.Is(err, sql.ErrNoRows) {
		return biz("商品不存在")
	}
	if err != nil {
		return err
	}
	if req.Kind != "" && req.Kind != existingKind {
		return biz("商品类型不能修改")
	}
	req.Kind = existingKind
	row, err := validateIAPSKUBody(req, false)
	if err != nil {
		return err
	}
	deckCodes, coversFuture, err := a.resolveDeckBinding(r.Context(), existingKind, req.DeckCodes, req.CoversFuture, existingCodes, existingFuture)
	if err != nil {
		return err
	}
	tag, err := a.Store.Exec(r.Context(), `UPDATE iap_skus SET
		display_name=$1, app_store_product_id=$2, play_product_id=$3,
		price_amount_minor=$4, price_currency=$5, quota_grant=$6, actual_quota=$7,
		period_count=$8, copy=$9, deck_codes=$10, covers_future=$11, is_recommended=$12, enabled=$13, updated_at=now()
		WHERE id=$14`,
		row.name, row.appID, row.playID, row.price, row.currency, row.grant, row.actual, row.periodCount, row.copy, deckCodes, coversFuture, row.recommended, row.enabled, id)
	if err != nil {
		return mapIAPSKUWriteErr(err)
	}
	if tag.RowsAffected() == 0 {
		return biz("商品不存在")
	}
	a.Store.audit(r.Context(), act.id, "update", "iap_sku", fmtID(id), row.name)
	item, err := a.loadIAPSKU(r.Context(), id)
	if err != nil {
		return err
	}
	writeOK(w, item)
	return nil
}

type iapSKUWrite struct {
	code, kind, name, periodUnit, copy                         string
	appID, playID, currency, price, grant, actual, periodCount any
	recommended, enabled                                       bool
}

func validateIAPSKUBody(req iapSKUBody, creating bool) (iapSKUWrite, error) {
	kind := strings.TrimSpace(req.Kind)
	if creating && !validIAPKind(kind) {
		return iapSKUWrite{}, biz("商品类型不正确")
	}
	name := strings.TrimSpace(req.DisplayName)
	if name == "" || runeLen(name) > 64 {
		return iapSKUWrite{}, biz("商品名称不正确")
	}
	copyText := strings.TrimSpace(req.Copy)
	if runeLen(copyText) > 2000 {
		return iapSKUWrite{}, biz("商品文案过长")
	}
	out := iapSKUWrite{
		kind: kind, name: name, copy: copyText,
		recommended: req.IsRecommended != nil && *req.IsRecommended,
		enabled:     req.Enabled == nil || *req.Enabled,
	}
	if creating {
		code := strings.TrimSpace(req.Code)
		if !validIAPCode(code) {
			return iapSKUWrite{}, biz("商品编码不正确")
		}
		out.code = code
		out.periodUnit = iapPeriod(kind)
	}
	if (req.QuotaGrant != nil || req.ActualQuota != nil) && !grantsQuota(kind) {
		return iapSKUWrite{}, biz("这个商品不入账额度")
	}
	out.appID = emptyAsNil(strings.TrimSpace(req.AppStoreProductID))
	out.playID = emptyAsNil(strings.TrimSpace(req.PlayProductID))
	if req.PriceAmountMinor != nil {
		if *req.PriceAmountMinor <= 0 {
			return iapSKUWrite{}, biz("价格须为正整数（分）")
		}
		currency := strings.TrimSpace(req.PriceCurrency)
		if currency == "" {
			currency = "CNY"
		}
		if currency != "CNY" && currency != "USD" {
			return iapSKUWrite{}, biz("货币只支持 CNY 或 USD")
		}
		out.price = *req.PriceAmountMinor
		out.currency = currency
	}
	if req.QuotaGrant != nil {
		if *req.QuotaGrant <= 0 {
			return iapSKUWrite{}, biz("大约解读次数须为正整数")
		}
		out.grant = *req.QuotaGrant
	}
	if req.ActualQuota != nil {
		if *req.ActualQuota <= 0 {
			return iapSKUWrite{}, biz("实际额度须为正整数")
		}
		out.actual = *req.ActualQuota
	}
	if req.PeriodCount != nil {
		if *req.PeriodCount <= 0 {
			return iapSKUWrite{}, biz("周期数量须为正整数")
		}
		out.periodCount = *req.PeriodCount
	}
	return out, nil
}

func validIAPKind(kind string) bool {
	switch kind {
	case iapKindMonth, iapKindYear, iapKindQuotaPack, iapKindYearlyUnlock:
		return true
	}
	return isDeckKind(kind)
}

func validIAPCode(code string) bool {
	if len(code) < 2 || len(code) > 64 {
		return false
	}
	for _, r := range code {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func parseIAPKindQuery(r *http.Request) (string, error) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind == "" {
		return "", nil
	}
	if !validIAPKind(kind) {
		return "", biz("商品类型不正确")
	}
	return kind, nil
}

func mapIAPSKUWriteErr(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "iap_skus_code") || strings.Contains(msg, "iap_skus_pkey") {
		return biz("商品编码已存在")
	}
	if strings.Contains(msg, "iap_skus_app_store_product_id") {
		return biz("App Store 商品号已占用")
	}
	if strings.Contains(msg, "iap_skus_play_product_id") {
		return biz("Play 商品号已占用")
	}
	return err
}

func (a *App) loadIAPSKU(ctx context.Context, id int64) (map[string]any, error) {
	list, err := a.listIAPSKUs(ctx, false, "")
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		if item["id"] == id {
			return item, nil
		}
	}
	return nil, biz("商品不存在")
}

func (a *App) adminIAPQuota(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	raw := strings.TrimSpace(r.URL.Query().Get("user_id"))
	userID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || userID <= 0 {
		return biz("用户 id 不正确")
	}
	view, err := quotaView(r.Context(), a.Store, userID)
	if err != nil {
		return err
	}
	quota, err := loadQuotaBalance(r.Context(), a.Store, userID)
	if err != nil {
		return err
	}
	view["quota_remaining"] = quota
	view["balance"] = quota
	rows, err := a.Store.Query(r.Context(), `SELECT id, bucket, delta, balance_after, order_id, store_transaction_id, reason, created_at
		FROM quota_ledger WHERE user_id=$1 ORDER BY id DESC LIMIT 50`, userID)
	if err != nil {
		return err
	}
	defer rows.Close()
	ledger := []map[string]any{}
	for rows.Next() {
		var rowID int64
		var orderID sql.NullInt64
		var bucket, txn, reason string
		var delta, after int
		var created time.Time
		if err := rows.Scan(&rowID, &bucket, &delta, &after, &orderID, &txn, &reason, &created); err != nil {
			return err
		}
		ledger = append(ledger, map[string]any{
			"id": rowID, "bucket": bucket, "delta": delta, "balance_after": after,
			"order_id": nullInt(orderID), "store_transaction_id": txn, "reason": reason, "created_at": created,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	view["user_id"] = userID
	view["ledger"] = ledger
	writeOK(w, view)
	return nil
}

func (a *App) adminIAPConfig(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	out, err := iapConfigView(r.Context(), a.Store, a)
	if err != nil {
		return err
	}
	writeOK(w, out)
	return nil
}

func (req iapVerifyRequest) purchase(source string) (iapPurchase, error) {
	expires, err := parseRFC3339Ptr(req.ExpiresAt)
	if err != nil {
		return iapPurchase{}, err
	}
	purchased, err := parseRFC3339Ptr(req.PurchasedAt)
	if err != nil {
		return iapPurchase{}, err
	}
	env, err := normalizeAppleEnv(req.Environment)
	if err != nil {
		return iapPurchase{}, err
	}
	return iapPurchase{
		Platform:              req.Platform,
		ProductID:             req.ProductID,
		TransactionID:         req.TransactionID,
		OriginalTransactionID: req.OriginalTransactionID,
		Receipt:               req.Receipt,
		ExpiresAt:             expires,
		PurchasedAt:           purchased,
		Source:                source,
		OrderUUID:             strings.TrimSpace(req.OrderUUID),
		Environment:           env,
	}, nil
}

func (a *App) verifyPurchase(ctx context.Context, uid int64, in iapPurchase) (map[string]any, error) {
	in.Platform = strings.TrimSpace(in.Platform)
	in.ProductID = strings.TrimSpace(in.ProductID)
	in.TransactionID = strings.TrimSpace(in.TransactionID)
	in.OriginalTransactionID = strings.TrimSpace(in.OriginalTransactionID)
	in.Receipt = strings.TrimSpace(in.Receipt)
	in.OrderUUID = strings.TrimSpace(in.OrderUUID)
	in.Environment = strings.TrimSpace(in.Environment)
	if in.Source != iapSourceVerify && in.Source != iapSourceRestore {
		in.Source = iapSourceVerify
	}
	if in.Platform == "" {
		in.Platform = iapPlatformAppStore
	}
	if in.Platform != iapPlatformAppStore && in.Platform != iapPlatformPlay {
		return nil, biz("平台不正确")
	}
	if in.Channel == "" {
		in.Channel = channelForPlatform(in.Platform)
	}
	if in.TransactionID == "" || len(in.TransactionID) > 128 {
		return nil, biz("交易号不正确")
	}
	// 只按 App Store Server API 确认过的交易入账。Play 没有验单实现，苹果验单未开启时同样拒绝。
	// 通知回调的 JWS 未验签，也必须回查苹果，不能直接采信回调内容。
	if in.Platform == iapPlatformPlay {
		return nil, biz("暂不支持 Play 验单")
	}
	if a.AppleStore == nil || !a.AppleStore.RealVerifyEnabled() {
		return nil, biz("苹果 IAP 未配置")
	}
	appleTxn, err := a.AppleStore.GetTransaction(ctx, in.TransactionID, in.Environment)
	if err != nil {
		return nil, mapAppleVerifyErr(err)
	}
	if bid := a.AppleStore.BundleID(); bid != "" && appleTxn.BundleID != "" && appleTxn.BundleID != bid {
		return nil, biz("苹果交易 Bundle ID 不匹配")
	}
	if appleTxn.RevocationDate != nil {
		return nil, biz("苹果交易已撤销")
	}
	in.ProductID = appleTxn.ProductID
	in.OriginalTransactionID = appleTxn.OriginalTransactionID
	in.Environment = appleTxn.Environment
	in.Authority = iapAuthorityAPI
	in.ExpiresAt = appleTxn.ExpiresDate
	in.PurchasedAt = nil
	if !appleTxn.PurchaseDate.IsZero() {
		in.PurchasedAt = &appleTxn.PurchaseDate
	}
	in.AutoRenew = strings.EqualFold(appleTxn.TransactionReason, "RENEWAL")
	if in.FromNotification {
		owner, err := a.findUserForAppleTxn(ctx, appleTxn)
		if err != nil {
			return nil, err
		}
		if owner != uid {
			return nil, biz("通知与苹果交易不一致")
		}
		in.OrderUUID = strings.TrimSpace(appleTxn.AppAccountToken)
	}
	// StoreKit 2 的 signedTransaction 常超过 8192。苹果已确认交易后只存标记，避免验单被「票据过长」拒掉。
	if in.Receipt == "" || len(in.Receipt) > 8192 {
		in.Receipt = "app_store_api:" + in.TransactionID
	}
	if in.ProductID == "" || len(in.ProductID) > 128 {
		return nil, biz("商品不正确")
	}
	if in.OriginalTransactionID == "" {
		in.OriginalTransactionID = in.TransactionID
	}
	if len(in.OriginalTransactionID) > 128 {
		return nil, biz("原始交易号不正确")
	}
	if in.Receipt == "" {
		return nil, biz("票据为空")
	}
	if len(in.Receipt) > 8192 {
		return nil, biz("票据过长")
	}
	var cancelled *time.Time
	var merged *int64
	err = a.Store.QueryRow(ctx, `SELECT cancelled_at, merged_into FROM app_users WHERE id=$1`, uid).Scan(&cancelled, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, biz("用户不存在")
	}
	if err != nil {
		return nil, err
	}
	if cancelled != nil {
		return nil, biz("账号已注销")
	}
	if merged != nil {
		return nil, biz("账号已合并到其他账号")
	}

	unlock, err := a.lockIAP(in.Platform, in.TransactionID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	sum := sha256.Sum256([]byte(in.Receipt))
	receiptHash := hex.EncodeToString(sum[:])
	tx, err := a.Store.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = creditDueAutoRenewals(ctx, tx, uid); err != nil {
		return nil, err
	}

	var orderID int64
	if in.OrderUUID != "" {
		var already bool
		orderID, already, err = a.attachPendingOrder(ctx, tx, uid, in, receiptHash)
		if err != nil {
			return nil, err
		}
		if already {
			snap, err := iapOrderSnapshot(ctx, tx, orderID, true)
			if err != nil {
				return nil, err
			}
			if err := tx.Commit(ctx); err != nil {
				return nil, err
			}
			return snap, nil
		}
	} else {
		orderUUID, uerr := newOrderUUID()
		if uerr != nil {
			return nil, uerr
		}
		err = tx.QueryRow(ctx, `INSERT INTO iap_orders(
			user_id, uuid, channel, status, platform, product_id, store_transaction_id, original_transaction_id,
			verify_status, credit_status, source, receipt_sha256, environment, verify_authority)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending','none',$9,$10,$11,$12)
			ON CONFLICT (platform, store_transaction_id) WHERE (store_transaction_id <> '') DO NOTHING
			RETURNING id`,
			uid, orderUUID, in.Channel, iapStatusPending, in.Platform, in.ProductID, in.TransactionID, in.OriginalTransactionID,
			in.Source, receiptHash, in.Environment, in.Authority).Scan(&orderID)
		if errors.Is(err, sql.ErrNoRows) {
			var owner int64
			var status string
			err = tx.QueryRow(ctx, `SELECT id, user_id, verify_status FROM iap_orders
				WHERE platform=$1 AND store_transaction_id=$2 FOR UPDATE`, in.Platform, in.TransactionID).Scan(&orderID, &owner, &status)
			if err != nil {
				return nil, err
			}
			if owner != uid {
				return nil, bizCode("cross_account", "交易号已使用")
			}
			if status == iapVerifyVerified {
				snap, err := iapOrderSnapshot(ctx, tx, orderID, true)
				if err != nil {
					return nil, err
				}
				if err := tx.Commit(ctx); err != nil {
					return nil, err
				}
				return snap, nil
			}
		} else if err != nil {
			return nil, err
		}
	}

	ful, err := loadOrderFulfillment(ctx, tx, orderID)
	if err != nil {
		return nil, err
	}
	sku, err := resolveVerifySKU(ctx, tx, in.Platform, in.ProductID, ful.SKUCode, ful.DeckCode)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if sku == nil || !sku.Enabled {
		msg := "商品未映射"
		var attached *iapSKU
		if sku != nil && !sku.Enabled {
			msg = "商品未启用"
			attached = sku
		}
		if err := finishIAPOrder(ctx, tx, orderID, iapOrderWrite{
			VerifyStatus: iapVerifyFailed, CreditStatus: iapCreditNone, Message: msg, SKU: attached,
			Status: iapStatusFailed, Environment: in.Environment, Authority: in.Authority, Channel: in.Channel,
		}); err != nil {
			return nil, err
		}
		return commitIAPSnapshot(ctx, tx, uid, orderID, in, false)
	}
	if (sku.Grant.Valid && sku.Grant.Int64 < 0) || (sku.Actual.Valid && sku.Actual.Int64 <= 0) {
		if err := finishIAPOrder(ctx, tx, orderID, iapOrderWrite{
			VerifyStatus: iapVerifyFailed, CreditStatus: iapCreditNone, Message: "入账额度无效", SKU: sku,
			Status: iapStatusFailed, Environment: in.Environment, Authority: in.Authority, Channel: in.Channel,
		}); err != nil {
			return nil, err
		}
		return commitIAPSnapshot(ctx, tx, uid, orderID, in, false)
	}

	membership := sku.Kind == iapKindMonth || sku.Kind == iapKindYear
	var periodEnd *time.Time
	if membership {
		if in.ExpiresAt == nil {
			if err := finishIAPOrder(ctx, tx, orderID, iapOrderWrite{
				VerifyStatus: iapVerifyFailed, CreditStatus: iapCreditNone, Message: "订阅有效期缺失", SKU: sku,
				Status: iapStatusFailed, Environment: in.Environment, Authority: in.Authority, Channel: in.Channel,
			}); err != nil {
				return nil, err
			}
			return commitIAPSnapshot(ctx, tx, uid, orderID, in, false)
		}
		end := in.ExpiresAt.UTC()
		periodEnd = &end
	}
	periodStart := now
	if in.PurchasedAt != nil {
		periodStart = in.PurchasedAt.UTC()
	}

	write := iapOrderWrite{
		VerifyStatus: iapVerifyVerified,
		CreditStatus: iapCreditCredited,
		SKU:          sku,
		PeriodStart:  &periodStart,
		PeriodEnd:    periodEnd,
		Status:       iapStatusPaid,
		Environment:  in.Environment,
		Authority:    in.Authority,
		Channel:      in.Channel,
		PaidAt:       &now,
	}
	if membership {
		status := "active"
		if !periodEnd.After(now) {
			status = "expired"
			write.CreditStatus = iapCreditExpired
		}
		subID, held, err := upsertIAPSubscription(ctx, tx, uid, sku, in, periodStart, *periodEnd, status, orderID)
		var uncovered *membershipUnextended
		if errors.As(err, &uncovered) {
			write.SubscriptionID = &uncovered.subID
			write.CreditStatus = iapCreditNone
			write.Message = uncovered.Error()
			held = false
			err = nil
		}
		if err != nil {
			return nil, err
		}
		write.SubscriptionID = &subID
		if uncovered != nil {
			write.SubscriptionID = &uncovered.subID
		}
		if held {
			write.CreditStatus = iapCreditDeferred
			write.Message = "下一期尚未开始"
			if start, end, ok := queuedMembershipWindow(ctx, tx, subID, orderID, periodEnd); ok {
				write.PeriodStart = &start
				write.PeriodEnd = &end
			}
		} else if in.AutoRenew && uncovered == nil && periodStart.After(now) {
			// The renewal's expiry is already the current expires_at. Quota waits
			// until that period's purchase date so it does not stack on the live grant.
			write.CreditStatus = iapCreditDeferred
			write.Message = "额度将于新一期开始后发放"
		}
		// A stacked year starts with the deferred term. An immediate upgrade opens the pass now.
		// A receipt that does not outlast the current coverage must not shorten the pass.
		if sku.Kind == iapKindYear && !held && uncovered == nil {
			end := *periodEnd
			if end.After(now) {
				if err := syncYearDeckPass(ctx, tx, uid, end); err != nil {
					return nil, err
				}
			} else if err := clampYearDeckPass(ctx, tx, uid, end); err != nil {
				return nil, err
			}
		}
	}
	if sku.Kind == iapKindYearlyUnlock {
		if write.CreditStatus == iapCreditCredited {
			year := ful.ReportYear
			if year <= 0 {
				year = beijingNow().Year()
			}
			if err := creditYearlyUnlock(ctx, tx, uid, year); err != nil {
				return nil, err
			}
		}
	} else if sku.Kind == iapKindQuotaPack {
		if write.CreditStatus == iapCreditCredited {
			member, err := hasActiveMembership(ctx, tx, uid)
			if err != nil {
				return nil, err
			}
			if !member {
				write.VerifyStatus = iapVerifyFailed
				write.CreditStatus = iapCreditNone
				write.Message = "仅会员可购买额度补充包"
			} else if grant, ok := quotaPool(sku.Actual, sku.Grant); !ok {
				write.CreditStatus = iapCreditUnconfig
			} else {
				write.Credited = &grant
				oid := orderID
				if _, err := creditQuota(ctx, tx, uid, grant, &oid, in.TransactionID, "iap_quota_pack"); err != nil {
					return nil, err
				}
			}
		}
	} else if isDeckKind(sku.Kind) {
		if write.CreditStatus == iapCreditCredited {
			product, err := loadDeckProductByCode(ctx, tx, sku.Code)
			if err != nil {
				return nil, err
			}
			msg, err := grantFrozenDecks(ctx, tx, uid, product, ful)
			if err != nil {
				return nil, err
			}
			if msg != "" {
				write.VerifyStatus = iapVerifyFailed
				write.CreditStatus = iapCreditNone
				write.Message = msg
			}
		}
	} else if _, ok := quotaPool(sku.Actual, sku.Grant); write.CreditStatus == iapCreditCredited && !ok {
		write.CreditStatus = iapCreditUnconfig
	} else if write.CreditStatus == iapCreditCredited {
		grant, _ := quotaPool(sku.Actual, sku.Grant)
		write.Credited = &grant
		oid := orderID
		if _, err := creditQuota(ctx, tx, uid, grant, &oid, in.TransactionID, quotaReason(in.Source, sku.Kind)); err != nil {
			return nil, err
		}
	}
	if err := finishIAPOrder(ctx, tx, orderID, write); err != nil {
		return nil, err
	}
	return commitIAPSnapshot(ctx, tx, uid, orderID, in, false)
}

func mapAppleVerifyErr(err error) error {
	var be *bizError
	if errors.As(err, &be) {
		switch be.msg {
		case "苹果交易不存在":
			return bizCode("apple_not_found", be.msg)
		case "苹果验单请求失败", "苹果验单响应读取失败", "苹果验单响应无效", "苹果交易校验失败":
			return bizCode("apple_retryable", be.msg)
		default:
			return err
		}
	}
	msg := err.Error()
	if strings.Contains(msg, "404") || strings.Contains(msg, "交易不存在") {
		return bizCode("apple_not_found", "苹果交易不存在")
	}
	return bizCode("apple_retryable", "苹果验单失败")
}

func (a *App) attachPendingOrder(ctx context.Context, tx Tx, uid int64, in iapPurchase, receiptHash string) (int64, bool, error) {
	var orderID, owner int64
	var productID, verifyStatus, status, storeTxn string
	err := tx.QueryRow(ctx, `SELECT id, user_id, product_id, verify_status, status, store_transaction_id FROM iap_orders
		WHERE uuid=$1 FOR UPDATE`, in.OrderUUID).Scan(&orderID, &owner, &productID, &verifyStatus, &status, &storeTxn)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, biz("订单不存在")
	}
	if err != nil {
		return 0, false, err
	}
	if owner != uid {
		return 0, false, biz("订单不属于当前用户")
	}
	if verifyStatus == iapVerifyVerified {
		if storeTxn != "" && storeTxn != in.TransactionID {
			return 0, false, biz("订单已绑定其他交易")
		}
		return orderID, true, nil
	}
	if status != "" && status != iapStatusPending && status != iapStatusFailed {
		return 0, false, biz("订单状态不可支付")
	}
	if productID != "" && productID != in.ProductID {
		return 0, false, biz("订单商品与苹果交易不一致")
	}
	var existingID, existingOwner int64
	var existingVerify string
	err = tx.QueryRow(ctx, `SELECT id, user_id, verify_status FROM iap_orders
		WHERE platform=$1 AND store_transaction_id=$2`, in.Platform, in.TransactionID).Scan(&existingID, &existingOwner, &existingVerify)
	if err == nil {
		if existingID != orderID {
			if existingOwner != uid {
				return 0, false, bizCode("cross_account", "交易号已使用")
			}
			return existingID, existingVerify == iapVerifyVerified, nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	src := in.Source
	if src == iapSourceCreate {
		src = iapSourceVerify
	}
	_, err = tx.Exec(ctx, `UPDATE iap_orders SET
		store_transaction_id=$1, original_transaction_id=$2, product_id=$3,
		channel=$4, environment=$5, verify_authority=$6, receipt_sha256=$7,
		source=$8, verify_status='pending', status=$9, updated_at=now()
		WHERE id=$10`,
		in.TransactionID, in.OriginalTransactionID, in.ProductID,
		in.Channel, in.Environment, in.Authority, receiptHash,
		src, iapStatusPending, orderID)
	return orderID, false, err
}

func commitIAPSnapshot(ctx context.Context, tx Tx, uid, orderID int64, in iapPurchase, idempotent bool) (map[string]any, error) {
	snap, err := iapOrderSnapshot(ctx, tx, orderID, idempotent)
	if err != nil {
		return nil, err
	}
	detail, err := json.Marshal(map[string]any{
		"order_id": orderID, "verify_status": snap["verify_status"], "credit_status": snap["credit_status"],
		"sku_kind": snap["sku_kind"], "transaction_id": in.TransactionID, "source": in.Source,
	})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_log(operator_id, action, object_type, object_id, detail, actor_kind)
		VALUES ($1,$2,'iap_order',$3,$4,'app_user')`, uid, "iap_"+in.Source, fmtID(orderID), string(detail)); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return snap, nil
}

type iapOrderWrite struct {
	VerifyStatus   string
	CreditStatus   string
	Message        string
	SKU            *iapSKU
	Credited       *int
	PeriodStart    *time.Time
	PeriodEnd      *time.Time
	SubscriptionID *int64
	Status         string
	Environment    string
	Authority      string
	Channel        string
	PaidAt         *time.Time
	GrantResult    string
}

func finishIAPOrder(ctx context.Context, tx Tx, orderID int64, w iapOrderWrite) error {
	var skuID any
	code, kind := "", ""
	var price any
	currency := ""
	if w.SKU != nil {
		skuID = w.SKU.ID
		code, kind = w.SKU.Code, w.SKU.Kind
		var amount sql.NullInt64
		var cur sql.NullString
		_ = tx.QueryRow(ctx, `SELECT price_amount_minor, price_currency FROM iap_skus WHERE id=$1`, w.SKU.ID).Scan(&amount, &cur)
		if amount.Valid {
			price = amount.Int64
			currency = strings.TrimSpace(cur.String)
			if currency == "" {
				currency = "CNY"
			}
		}
	}
	var credited any
	if w.Credited != nil {
		credited = *w.Credited
	}
	var verifiedAt any
	if w.VerifyStatus == iapVerifyVerified {
		verifiedAt = time.Now().UTC()
	}
	var subID any
	if w.SubscriptionID != nil {
		subID = *w.SubscriptionID
	}
	status := w.Status
	if status == "" {
		if w.VerifyStatus == iapVerifyVerified {
			status = iapStatusPaid
		} else if w.VerifyStatus == iapVerifyFailed {
			status = iapStatusFailed
		}
	}
	grant := w.GrantResult
	if grant == "" {
		grant = deriveGrantResult(w.VerifyStatus, w.CreditStatus, false)
	}
	_, err := tx.Exec(ctx, `UPDATE iap_orders SET
		sku_id=$1, sku_code=$2, sku_kind=$3,
		verify_status=$4, credit_status=$5, credited_quota=$6,
		period_start=$7, period_end=$8, subscription_id=$9,
		verify_message=$10, verified_at=$11,
		price_amount_minor=COALESCE($12, price_amount_minor),
		price_currency=CASE WHEN $12 IS NULL THEN price_currency ELSE $13 END,
		status=CASE WHEN $14='' THEN status ELSE $14 END,
		environment=CASE WHEN $15='' THEN environment ELSE $15 END,
		verify_authority=CASE WHEN $16='' THEN verify_authority ELSE $16 END,
		channel=CASE WHEN $17='' THEN channel ELSE $17 END,
		paid_at=COALESCE($18, paid_at),
		grant_result=$19,
		updated_at=now()
		WHERE id=$20`,
		skuID, code, kind, w.VerifyStatus, w.CreditStatus, credited,
		w.PeriodStart, w.PeriodEnd, subID, w.Message, verifiedAt, price, currency,
		status, w.Environment, w.Authority, w.Channel, w.PaidAt, grant, orderID)
	return err
}

// membershipUnextended is an Apple receipt whose expiresDate does not last
// past the membership already covered. The live expiry stays put and this
// purchase does not open another period.
type membershipUnextended struct {
	subID int64
}

func (e *membershipUnextended) Error() string { return "票据有效期未超过当前会员" }

func parkMembership(ctx context.Context, tx Tx, subID, uid int64, skuKind string, sku *iapSKU, in iapPurchase, orderID int64, end time.Time) (int64, bool, error) {
	_, queued, err := enqueueMembership(ctx, tx, subID, uid, skuKind, sku.ID, orderID, quotaPoolValue(sku.Actual, sku.Grant), end, sku, in.Platform == iapPlatformAppStore)
	if err != nil {
		return 0, false, err
	}
	if !queued {
		return subID, false, &membershipUnextended{subID: subID}
	}
	return subID, true, nil
}

// extendAutoRenewIfOpen moves an in-effect Apple subscription to the renewal's
// expiresDate. It does not park the renewal. done is false when this chain has
// no open row, so the caller inserts or replaces an expired one.
func extendAutoRenewIfOpen(ctx context.Context, tx Tx, uid int64, skuKind string, sku *iapSKU, in iapPurchase, end time.Time, orderID int64) (int64, bool, error) {
	var id int64
	var status string
	var exp time.Time
	err := tx.QueryRow(ctx, `SELECT id, status, expires_at FROM subscriptions
		WHERE user_id=$1 AND platform=$2 AND store_original_transaction_id=$3
		ORDER BY id LIMIT 1 FOR UPDATE`, uid, in.Platform, in.OriginalTransactionID).Scan(&id, &status, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	now := time.Now().UTC()
	if status != "active" || !exp.After(now) {
		return 0, false, nil
	}
	if !end.After(exp) {
		return id, true, &membershipUnextended{subID: id}
	}
	if _, err = tx.Exec(ctx, `UPDATE subscriptions
		SET sku_kind=$1, status='active', expires_at=$2, sku_id=$3, last_order_id=$4
		WHERE id=$5`, skuKind, end.UTC(), sku.ID, orderID, id); err != nil {
		return 0, false, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM subscription_queue
		WHERE subscription_id=$1 AND expires_at < $2`, id, end.UTC()); err != nil {
		return 0, false, err
	}
	var queued int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM subscription_queue WHERE subscription_id=$1`, id).Scan(&queued); err != nil {
		return 0, false, err
	}
	if queued == 0 {
		if _, err = tx.Exec(ctx, `UPDATE subscriptions
			SET pending_expires_at=NULL, pending_quota=NULL, pending_order_id=NULL, pending_sku_kind=''
			WHERE id=$1`, id); err != nil {
			return 0, false, err
		}
		return id, true, nil
	}
	if err = rebaseMembershipQueue(ctx, tx, id); err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func upsertIAPSubscription(ctx context.Context, tx Tx, uid int64, sku *iapSKU, in iapPurchase, start, end time.Time, status string, orderID int64) (int64, bool, error) {
	skuKind := "month"
	if sku.Kind == "year_subscription" {
		skuKind = "year"
	}
	if in.AutoRenew {
		id, done, err := extendAutoRenewIfOpen(ctx, tx, uid, skuKind, sku, in, end, orderID)
		if done || err != nil {
			return id, false, err
		}
	}
	now := time.Now().UTC()
	var liveID int64
	var liveStatus string
	var liveExp time.Time
	liveErr := tx.QueryRow(ctx, `SELECT id, status, expires_at FROM subscriptions
		WHERE user_id=$1 AND status='active' AND expires_at > $2
		  AND merge_state NOT IN ('superseded','expired')
		ORDER BY CASE sku_kind WHEN 'year' THEN 0 ELSE 1 END, expires_at DESC
		LIMIT 1 FOR UPDATE`, uid, now).Scan(&liveID, &liveStatus, &liveExp)
	if liveErr == nil && status == "active" && liveStatus == "active" && liveExp.After(now) {
		// A member buying another month or year keeps the current term.
		// Each purchase waits behind the periods already lined up.
		return parkMembership(ctx, tx, liveID, uid, skuKind, sku, in, orderID, end)
	}
	if liveErr != nil && !errors.Is(liveErr, sql.ErrNoRows) {
		return 0, false, liveErr
	}
	var id int64
	err := tx.QueryRow(ctx, `SELECT id FROM subscriptions
		WHERE user_id=$1 AND platform=$2 AND store_original_transaction_id=$3
		ORDER BY id LIMIT 1 FOR UPDATE`, uid, in.Platform, in.OriginalTransactionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO subscriptions(
			user_id, sku_kind, status, starts_at, expires_at, sku_id, platform, store_original_transaction_id, last_order_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
			uid, skuKind, status, start, end, sku.ID, in.Platform, in.OriginalTransactionID, orderID).Scan(&id)
		return id, false, err
	}
	if err != nil {
		return 0, false, err
	}
	var curStatus string
	var curExp time.Time
	if err = tx.QueryRow(ctx, `SELECT status, expires_at FROM subscriptions WHERE id=$1`, id).Scan(&curStatus, &curExp); err != nil {
		return 0, false, err
	}
	// A finished period in this subscription chain must not replace a term that
	// is still running. An upgrade retry can resubmit an older, already-expired
	// year transaction that shares the original transaction id.
	if status != "active" && curStatus == "active" && curExp.After(now) {
		return id, false, nil
	}
	if status == "active" && curStatus == "active" && curExp.After(now) {
		return parkMembership(ctx, tx, id, uid, skuKind, sku, in, orderID, end)
	}
	_, err = tx.Exec(ctx, `UPDATE subscriptions
		SET sku_kind=$1, status=$2, expires_at=$3, sku_id=$4, last_order_id=$5,
			pending_expires_at=NULL, pending_quota=NULL, pending_order_id=NULL, pending_sku_kind=''
		WHERE id=$6`, skuKind, status, end, sku.ID, orderID, id)
	return id, false, err
}

// queuedMembershipWindow is the deferred term when a purchase was parked
// behind the current membership instead of starting immediately.
func queuedMembershipWindow(ctx context.Context, tx Tx, subID, orderID int64, purchaseEnd *time.Time) (time.Time, time.Time, bool) {
	var start, end time.Time
	err := tx.QueryRow(ctx, `SELECT starts_at, expires_at FROM subscription_queue
		WHERE subscription_id=$1 AND order_id=$2`, subID, orderID).Scan(&start, &end)
	if err != nil || !end.After(start) {
		return time.Time{}, time.Time{}, false
	}
	// Store-dated renewals keep the receipt window. A term we extended past that
	// receipt uses the stacked window.
	if purchaseEnd != nil && !end.After(purchaseEnd.UTC()) {
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

// nextMembershipEnd is the Alipay and redeem queue end: one configured period
// after the coverage already lined up. Apple does not use this; its queue end
// is the receipt expiresDate.
func nextMembershipEnd(current, purchaseEnd time.Time, sku *iapSKU) time.Time {
	stacked := membershipPendingEnd(current, sku)
	if purchaseEnd.After(stacked) {
		return purchaseEnd
	}
	return stacked
}

func membershipPendingEnd(from time.Time, sku *iapSKU) time.Time {
	n := 1
	if sku != nil && sku.PeriodCount.Valid && sku.PeriodCount.Int64 > 0 {
		n = int(sku.PeriodCount.Int64)
	}
	unit := ""
	if sku != nil {
		unit = strings.TrimSpace(sku.PeriodUnit)
		if unit == "" && sku.Kind == iapKindYear {
			unit = "year"
		}
	}
	if unit == "year" {
		return from.AddDate(n, 0, 0)
	}
	return from.AddDate(0, n, 0)
}

func quotaReason(source, kind string) string {
	if kind == iapKindQuotaPack {
		if source == iapSourceRestore {
			return "iap_restore_pack_grant"
		}
		return "iap_pack_grant"
	}
	if source == iapSourceRestore {
		return "iap_restore_period_refresh"
	}
	return "iap_period_refresh"
}

func loadDeckProductByCode(ctx context.Context, q rowQuery, code string) (deckProduct, error) {
	var p deckProduct
	err := q.QueryRow(ctx, `SELECT code, kind, display_name, COALESCE(price_amount_minor, 0), COALESCE(price_currency, 'CNY'),
		deck_codes, covers_future, deduct_owned, note, enabled, sort_order, COALESCE(app_store_product_id, '')
		FROM iap_skus WHERE code=$1`, code).Scan(
		&p.Code, &p.Kind, &p.Name, &p.Price, &p.Currency, &p.DeckCodes, &p.CoversFuture, &p.DeductOwned, &p.Note, &p.Enabled, &p.Sort, &p.AppStoreID)
	return p, err
}

func iapOrderSnapshot(ctx context.Context, q rowQuery, orderID int64, idempotent bool) (map[string]any, error) {
	var uid int64
	var orderUUID, channel, status, skuCode, skuKind, platform, productID, txn, original string
	var verifyStatus, creditStatus, source, message, env, authority string
	var credited sql.NullInt64
	var periodStart, periodEnd, verifiedAt, paidAt sql.NullTime
	var created time.Time
	var subStatus, subKind sql.NullString
	var subExpires sql.NullTime
	var auto sql.NullBool
	var quotaBal int
	var grantResult, deckCode, deckCodesRaw string
	var reportYear sql.NullInt64
	err := q.QueryRow(ctx, `SELECT o.user_id, o.uuid, o.channel, o.status, o.sku_code, o.sku_kind,
		o.platform, o.product_id, o.store_transaction_id, o.original_transaction_id,
		o.verify_status, o.credit_status, o.credited_quota,
		o.period_start, o.period_end, o.source, o.verify_message, o.created_at, o.verified_at,
		o.environment, o.verify_authority, o.paid_at,
		s.status, s.expires_at, s.sku_kind, s.auto_renew,
		COALESCE(d.quota_balance, 0),
		o.grant_result, o.deck_code, o.deck_codes, o.report_year
		FROM iap_orders o
		LEFT JOIN subscriptions s ON s.id = o.subscription_id
		LEFT JOIN quota_balances d ON d.user_id = o.user_id
		WHERE o.id=$1`, orderID).Scan(&uid, &orderUUID, &channel, &status, &skuCode, &skuKind, &platform, &productID, &txn, &original,
		&verifyStatus, &creditStatus, &credited, &periodStart, &periodEnd, &source, &message, &created, &verifiedAt,
		&env, &authority, &paidAt,
		&subStatus, &subExpires, &subKind, &auto, &quotaBal,
		&grantResult, &deckCode, &deckCodesRaw, &reportYear)
	if err != nil {
		return nil, err
	}
	var subscription any
	if subStatus.Valid {
		subscription = map[string]any{
			"status":     subStatus.String,
			"sku_kind":   nullString(subKind),
			"expires_at": nullTime(subExpires),
			"auto_renew": nullBool(auto),
		}
	}
	if grantResult == "" {
		grantResult = deriveGrantResult(verifyStatus, creditStatus, idempotent)
	}
	if idempotent && verifyStatus == iapVerifyVerified {
		grantResult = grantResultAlready
	}
	var yearOut any
	if reportYear.Valid && reportYear.Int64 > 0 {
		yearOut = reportYear.Int64
	}
	return map[string]any{
		"order_id": orderID, "order_uuid": orderUUID, "user_id": uid, "idempotent": idempotent, "unit": "quota",
		"channel": channel, "status": status,
		"sku_code": skuCode, "sku_kind": skuKind,
		"platform": platform, "product_id": productID,
		"store_transaction_id": txn, "original_transaction_id": original,
		"verify_status": verifyStatus, "credit_status": creditStatus,
		"grant_result":    grantResult,
		"credited_quota":  nullInt(credited),
		"quota_remaining": quotaBal,
		"balance":         quotaBal,
		"period_start":    nullTime(periodStart), "period_end": nullTime(periodEnd),
		"source": source, "verify_message": message,
		"environment": env, "verify_authority": authority, "paid_at": nullTime(paidAt),
		"deck_code": deckCode, "deck_codes": deckCodeList(deckCodesRaw), "report_year": yearOut,
		"subscription": subscription,
	}, nil
}

func quotaView(ctx context.Context, q rowQuery, uid int64) (map[string]any, error) {
	quota, err := loadQuotaBalance(ctx, q, uid)
	if err != nil {
		return nil, err
	}
	kind, exp, auto, member, err := loadActiveMembership(ctx, q, uid)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"is_member":     member,
		"unit":          "quota",
		"display_label": T(ctx, displayLabelQuota),
		"can_buy_pack":  member,
		"membership":    nil,
		"subscription":  nil,
	}
	pendingKind, pendingExp, err := loadPendingUpgrade(ctx, q, uid)
	if err != nil {
		return nil, err
	}
	if review, rerr := isReviewUser(ctx, q, uid); rerr != nil {
		return nil, rerr
	} else if review {
		quota = reviewQuotaDisplay
	}
	if member {
		label := membershipTypeLabel(kind)
		sub := map[string]any{
			"sku_kind": kind, "status": "active", "expires_at": exp, "auto_renew": nullBool(auto),
			"type_label": label,
		}
		if pendingKind != "" {
			sub["pending_sku_kind"] = pendingKind
			sub["pending_expires_at"] = nullTime(pendingExp)
		}
		if queue, qerr := loadMembershipQueue(ctx, q, uid); qerr != nil {
			return nil, qerr
		} else if len(queue) > 0 {
			sub["queue"] = queue
		}
		out["membership"] = sub
		out["subscription"] = sub
		out["quota_remaining"] = quota
		out["balance"] = quota
	}
	return out, nil
}

func loadPendingUpgrade(ctx context.Context, q rowQuery, uid int64) (string, sql.NullTime, error) {
	var kind string
	var exp sql.NullTime
	err := q.QueryRow(ctx, `SELECT pending_sku_kind, pending_expires_at FROM subscriptions
		WHERE user_id=$1 AND status='active' AND expires_at > now()
		  AND pending_sku_kind <> '' AND pending_expires_at IS NOT NULL
		ORDER BY pending_expires_at DESC LIMIT 1`, uid).Scan(&kind, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", sql.NullTime{}, nil
	}
	if err != nil {
		return "", sql.NullTime{}, err
	}
	return kind, exp, nil
}

func (a *App) listIAPSKUs(ctx context.Context, enabledOnly bool, kind string) ([]map[string]any, error) {
	query := `SELECT id, code, kind, display_name, app_store_product_id, play_product_id,
		price_amount_minor, price_currency, quota_grant, actual_quota, period_unit, period_count, copy, note, deck_codes, covers_future, is_recommended, enabled
		FROM iap_skus`
	where := []string{}
	args := []any{}
	if enabledOnly {
		where = append(where, "enabled = TRUE")
	}
	if kind != "" {
		args = append(args, kind)
		where = append(where, fmt.Sprintf("kind=$%d", len(args)))
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += ` ORDER BY CASE kind
		WHEN 'month_subscription' THEN 1
		WHEN 'year_subscription' THEN 2
		WHEN 'quota_pack' THEN 3
		WHEN 'yearly_unlock' THEN 4
		WHEN 'deck_year' THEN 5
		WHEN 'deck_bundle' THEN 6
		WHEN 'deck_single' THEN 7
		WHEN 'deck_addon' THEN 8
		ELSE 9 END, COALESCE(quota_grant, 0), sort_order, id`
	rows, err := a.Store.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tarotistCount := 0
	_ = a.Store.QueryRow(ctx, `SELECT count(*) FROM tarotists WHERE enabled=TRUE`).Scan(&tarotistCount)
	followupLimit, followupReady, _ := loadFollowupLimit(ctx, a.Store)
	list := []map[string]any{}
	for rows.Next() {
		var id int64
		var code, kind, name, periodUnit, copyText, note, deckCodes string
		var appID, playID, currency sql.NullString
		var price, grant, actual, periodCount sql.NullInt64
		var coversFuture, recommended, enabled bool
		if err := rows.Scan(&id, &code, &kind, &name, &appID, &playID, &price, &currency, &grant, &actual, &periodUnit, &periodCount, &copyText, &note, &deckCodes, &coversFuture, &recommended, &enabled); err != nil {
			return nil, err
		}
		codes := deckCodeList(deckCodes)
		productID := ""
		if appID.Valid {
			productID = appID.String
		}
		list = append(list, map[string]any{
			"id": id, "code": code, "kind": kind, "display_name": name,
			"app_store_product_id": nullString(appID), "play_product_id": nullString(playID),
			"price_amount_minor": nullInt(price), "price_currency": nullString(currency),
			"quota_grant": nullInt(grant), "actual_quota": nullInt(actual),
			"period_unit": periodUnit, "period_count": nullInt(periodCount),
			"copy": copyText, "note": note, "deck_codes": codes, "covers_future": coversFuture,
			"is_recommended": recommended,
			"enabled":        enabled, "unit": "quota", "display_label": T(ctx, displayLabelQuota),
			"purchase_ready": applePurchaseReady(kind, enabled, productID, price, currency, quotaPoolValue(actual, grant), codes),
			"benefits":       skuBenefits(ctx, kind, tarotistCount, followupLimit, followupReady, copyText),
		})
	}
	return list, rows.Err()
}

func (a *App) resolveDeckBinding(ctx context.Context, kind string, codes *[]string, future *bool, existingRaw string, existingFuture bool) (string, bool, error) {
	if codes == nil && future == nil {
		if existingRaw == "" {
			existingRaw = "[]"
		}
		return existingRaw, existingFuture, nil
	}
	list := deckCodeList(existingRaw)
	if codes != nil {
		list = normalizeDeckCodes(*codes)
	}
	covers := existingFuture
	if future != nil {
		covers = *future
	}
	if !isDeckKind(kind) {
		if len(list) > 0 {
			return "", false, biz("这个商品不包含牌组")
		}
		if covers {
			return "", false, biz("这个商品不包含以后的牌组")
		}
		return "[]", false, nil
	}
	if kind == "deck_addon" {
		if len(list) > 0 || covers {
			return "", false, biz("后续加购在兑换时指定牌组")
		}
		return "[]", false, nil
	}
	if kind == "deck_single" && len(list) > 1 {
		return "", false, biz("单套商品只能包含一套牌")
	}
	if covers && kind != "deck_year" {
		return "", false, biz("只有年度畅享可以包含以后的牌组")
	}
	if kind != "deck_year" {
		covers = false
	}
	if err := a.assertPaidDecks(ctx, list); err != nil {
		return "", false, err
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return "", false, err
	}
	return string(raw), covers, nil
}

func normalizeDeckCodes(codes []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if _, ok := seen[code]; ok {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	return out
}

func (a *App) assertPaidDecks(ctx context.Context, codes []string) error {
	for _, code := range codes {
		var enabled, unlock bool
		err := a.Store.QueryRow(ctx, `SELECT enabled, unlock_required FROM decks WHERE code=$1`, code).Scan(&enabled, &unlock)
		if errors.Is(err, sql.ErrNoRows) {
			return biz("牌组不存在")
		}
		if err != nil {
			return err
		}
		if !enabled {
			return biz("牌组未启用")
		}
		if !unlock {
			return biz("这套牌组不需要解锁")
		}
	}
	return nil
}

func deckCodeList(raw string) []string {
	var codes []string
	if json.Unmarshal([]byte(raw), &codes) != nil {
		return []string{}
	}
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code != "" {
			out = append(out, code)
		}
	}
	return out
}

func skuBenefits(ctx context.Context, kind string, tarotistCount, followupLimit int, followupReady bool, skuCopy string) []map[string]any {
	if isDeckKind(kind) || kind == iapKindYearlyUnlock || kind == iapKindQuotaPack {
		return []map[string]any{}
	}
	year := kind == "year_subscription"
	followup := map[string]any{"key": "followup", "title": T(ctx, "深入追问"), "count": nil, "included": true, "copy_status": "pending"}
	if followupReady {
		followup["count"] = followupLimit
		followup["copy_status"] = "ready"
	}
	out := []map[string]any{
		{"key": "daily_reading", "title": T(ctx, "每日塔罗解读"), "count": 1, "included": true},
		followup,
		{"key": "tarotists", "title": T(ctx, "塔罗师"), "count": tarotistCount, "included": true},
		{"key": "yearly_report", "title": T(ctx, "年度运势解锁"), "count": nil, "included": year},
	}
	if year {
		perk := map[string]any{"key": "campaign_perk", "title": T(ctx, "专属活动权益"), "count": nil, "included": true, "body": nil, "copy_status": "pending"}
		if body := strings.TrimSpace(skuCopy); body != "" {
			perk["body"] = body
			perk["copy_status"] = "ready"
		}
		out = append(out, perk)
	}
	return out
}

func iapConfigView(ctx context.Context, q rowQuery, a *App) (map[string]any, error) {
	hook, required, err := loadIAPSettings(ctx, q)
	if err != nil {
		return nil, err
	}
	realVerify := a != nil && a.AppleStore != nil && a.AppleStore.RealVerifyEnabled()
	preferSandbox := a != nil && a.AppleStore != nil && a.AppleStore.PreferSandbox()
	alipayReady := a != nil && a.Alipay != nil && a.Alipay.Ready()
	return map[string]any{
		"restore_hook_enabled":        hook,
		"restore_required_first_pack": required,
		"real_verify_enabled":         realVerify,
		"prefer_sandbox":              preferSandbox,
		"alipay_enabled":              alipayReady,
		"channels":                    []string{iapChannelApple, iapChannelAlipay, iapChannelPlay},
		"note":                        "苹果渠道是 App Store 内购。支付宝是 Android 一次性 APP 支付。",
	}, nil
}

func loadIAPSettings(ctx context.Context, q rowQuery) (bool, bool, error) {
	var hook, required bool
	err := q.QueryRow(ctx, `SELECT restore_hook_enabled, restore_required_first_pack FROM iap_settings WHERE id=1`).Scan(&hook, &required)
	if errors.Is(err, sql.ErrNoRows) {
		return true, false, nil
	}
	return hook, required, err
}

type iapOrderListFilter struct {
	where string
	args  []any
}

func buildIAPOrderFilter(r *http.Request) (iapOrderListFilter, error) {
	f := iapOrderListFilter{where: " WHERE 1=1", args: []any{}}
	add := func(cond string, v any) {
		f.args = append(f.args, v)
		f.where += fmt.Sprintf(" AND %s $%d", cond, len(f.args))
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("user_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return iapOrderListFilter{}, biz("用户 id 不正确")
		}
		add("o.user_id =", id)
	}
	verify := strings.TrimSpace(r.URL.Query().Get("verify_status"))
	switch verify {
	case "", "pending", iapVerifyVerified, iapVerifyFailed:
		if verify != "" {
			add("o.verify_status =", verify)
		}
	default:
		return iapOrderListFilter{}, biz("验单状态不正确")
	}
	if platform := strings.TrimSpace(r.URL.Query().Get("platform")); platform != "" {
		if platform != iapPlatformAppStore && platform != iapPlatformPlay {
			return iapOrderListFilter{}, biz("平台不正确")
		}
		add("o.platform =", platform)
	}
	if sku := strings.TrimSpace(r.URL.Query().Get("sku_code")); sku != "" {
		add("o.sku_code =", sku)
	}
	if channel := strings.TrimSpace(r.URL.Query().Get("channel")); channel != "" {
		switch channel {
		case iapChannelApple, iapChannelAlipay, iapChannelPlay:
			add("o.channel =", channel)
		default:
			return iapOrderListFilter{}, biz("支付渠道不正确")
		}
	}
	from, to, err := inclusiveAdminTimeRange(r)
	if err != nil {
		return iapOrderListFilter{}, err
	}
	if from != nil {
		add("o.created_at >=", *from)
	}
	if to != nil {
		add("o.created_at <=", *to)
	}
	return f, nil
}

func scanAdminIAPOrderRow(r *http.Request, rows *sql.Rows) (map[string]any, error) {
	var id, uid int64
	var orderUUID, channel, status, skuCode, skuKind, platform, productID, txn, original string
	var verifyStatus, creditStatus, source, message, env, authority string
	var skuName, nickname, avatar string
	var credited sql.NullInt64
	var periodStart, periodEnd, verifiedAt, paidAt sql.NullTime
	var created time.Time
	var subStatus, subKind sql.NullString
	var subExpires sql.NullTime
	var orderPrice, skuPrice sql.NullInt64
	var orderCur, skuCur sql.NullString
	if err := rows.Scan(&id, &uid, &orderUUID, &channel, &status, &skuCode, &skuKind, &platform, &productID, &txn, &original,
		&verifyStatus, &creditStatus, &credited, &periodStart, &periodEnd, &source, &message, &created, &verifiedAt,
		&env, &authority,
		&subStatus, &subExpires, &subKind,
		&orderPrice, &orderCur, &skuPrice, &skuCur,
		&paidAt, &skuName, &nickname, &avatar); err != nil {
		return nil, err
	}
	item := map[string]any{
		"id": id, "user_id": uid, "order_uuid": orderUUID, "channel": channel, "status": status,
		"sku_code": skuCode, "sku_kind": skuKind, "sku_name": skuName,
		"platform": platform, "product_id": productID, "store_transaction_id": txn, "original_transaction_id": original,
		"verify_status": verifyStatus, "credit_status": creditStatus, "credited_quota": nullInt(credited),
		"period_start": nullTime(periodStart), "period_end": nullTime(periodEnd),
		"source": source, "verify_message": message, "created_at": created, "verified_at": nullTime(verifiedAt),
		"paid_at":     nullTime(paidAt),
		"environment": env, "verify_authority": authority,
		"subscription_status": nullString(subStatus), "subscription_expires_at": nullTime(subExpires),
		"subscription_sku_kind": nullString(subKind),
		"nickname":              nickname, "name": nickname, "avatar_url": profileAvatarURL(r, avatar),
		"unit": "quota",
	}
	attachIAPOrderPrice(item, orderPrice, orderCur, skuPrice, skuCur)
	return item, nil
}

func scanIAPOrderPriceRow(rows *sql.Rows) (map[string]any, error) {
	var id int64
	var skuCode, verifyStatus, creditStatus, platform string
	var created time.Time
	var orderPrice, skuPrice sql.NullInt64
	var orderCur, skuCur sql.NullString
	if err := rows.Scan(&id, &skuCode, &verifyStatus, &creditStatus, &platform, &created,
		&orderPrice, &orderCur, &skuPrice, &skuCur); err != nil {
		return nil, err
	}
	item := map[string]any{
		"id": id, "sku_code": skuCode, "verify_status": verifyStatus, "credit_status": creditStatus,
		"platform": platform, "created_at": created,
	}
	attachIAPOrderPrice(item, orderPrice, orderCur, skuPrice, skuCur)
	return item, nil
}

func attachIAPOrderPrice(item map[string]any, orderPrice sql.NullInt64, orderCur sql.NullString, skuPrice sql.NullInt64, skuCur sql.NullString) {
	if orderPrice.Valid {
		item["price_amount_minor"] = orderPrice.Int64
		item["price_currency"] = nullString(orderCur)
		item["price_estimated"] = false
		return
	}
	if skuPrice.Valid {
		item["price_amount_minor"] = skuPrice.Int64
		item["price_currency"] = nullString(skuCur)
		item["price_estimated"] = true
		return
	}
	item["price_amount_minor"] = nil
	item["price_currency"] = nil
	item["price_estimated"] = false
}

func iapOrderFilter(r *http.Request) (int64, string, error) {
	userID := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("user_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return 0, "", biz("用户 id 不正确")
		}
		userID = id
	}
	verify := strings.TrimSpace(r.URL.Query().Get("verify_status"))
	switch verify {
	case "", "pending", iapVerifyVerified, iapVerifyFailed:
	default:
		return 0, "", biz("验单状态不正确")
	}
	return userID, verify, nil
}

func (a *App) lockIAP(platform, txn string) (func(), error) {
	if a.Redis == nil {
		return func() {}, nil
	}
	key := "iap:" + platform + ":" + txn
	ok, err := a.Redis.Lock(key, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, biz("验单进行中")
	}
	return func() { _ = a.Redis.Unlock(key) }, nil
}

func parseRFC3339Ptr(raw *string) (*time.Time, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		return nil, biz("时间格式应为 RFC3339")
	}
	return &t, nil
}

func nullInt(v sql.NullInt64) any {
	if !v.Valid {
		return nil
	}
	return v.Int64
}

func nullTime(v sql.NullTime) any {
	if !v.Valid {
		return nil
	}
	return v.Time
}

func nullString(v sql.NullString) any {
	if !v.Valid {
		return nil
	}
	return v.String
}

func nullBool(v sql.NullBool) any {
	if !v.Valid {
		return nil
	}
	return v.Bool
}
