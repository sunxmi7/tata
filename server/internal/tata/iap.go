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
	SkuCode   string `json:"sku_code"`
	ProductID string `json:"product_id"`
	Channel   string `json:"channel"` // 默认 apple_iap；alipay 二期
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
}

type iapSKU struct {
	ID          int64
	Code        string
	Kind        string
	Grant       sql.NullInt64
	PeriodUnit  string
	PeriodCount sql.NullInt64
	Enabled     bool
	PriceMinor  sql.NullInt64
	Currency    sql.NullString
	DisplayName string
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
		return err
	}
	if out["credit_status"] == iapCreditCredited {
		if tasks := a.resumeQuotaAfterCredit(r.Context(), uid); len(tasks) > 0 {
			out["resumed_tasks"] = tasks
			if view, viewErr := quotaView(r.Context(), a.Store, uid); viewErr == nil {
				out["quota_remaining"] = view["quota_remaining"]
				out["balance"] = view["balance"]
			}
		}
	}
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
				"transaction_id": item.TransactionID,
				"verify_status":  iapVerifyFailed,
				"credit_status":  iapCreditNone,
				"message":        err.Error(),
			})
			continue
		}
		out, err := a.verifyPurchase(r.Context(), uid, purchase)
		if err != nil {
			msg := "内部错误"
			var be *bizError
			if errors.As(err, &be) {
				msg = be.msg
			}
			results = append(results, map[string]any{
				"transaction_id": purchase.TransactionID,
				"verify_status":  iapVerifyFailed,
				"credit_status":  iapCreditNone,
				"message":        msg,
			})
			continue
		}
		results = append(results, out)
	}
	body := map[string]any{
		"restore_hook_enabled":        hook,
		"restore_required_first_pack": required,
		"results":                     results,
	}
	credited := false
	for _, item := range results {
		row, ok := item.(map[string]any)
		if ok && row["credit_status"] == iapCreditCredited {
			credited = true
			break
		}
	}
	if credited {
		if tasks := a.resumeQuotaAfterCredit(r.Context(), uid); len(tasks) > 0 {
			body["resumed_tasks"] = tasks
		}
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
	if uid > 0 {
		member, err = hasActiveMembership(r.Context(), a.Store, uid)
		if err != nil {
			return err
		}
		yearSub, err = a.hasYearSubscription(r.Context(), uid)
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
		if k == iapKindYearlyUnlock && yearSub {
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
		return biz("请使用 App Store 渠道建单，或直接验单 play")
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

	sku, amount, currency, productID, err := a.resolveCreateSKU(r.Context(), req, channel)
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
	var orderID int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO iap_orders(
		user_id, uuid, channel, status, sku_id, sku_code, sku_kind,
		platform, product_id, store_transaction_id, verify_status, credit_status, source,
		amount_minor, currency, verify_authority)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'','pending','none',$10,$11,$12,'')
		RETURNING id`,
		uid, orderUUID, channel, iapStatusPending, sku.ID, sku.Code, sku.Kind,
		platform, productID, source, amount, currency).Scan(&orderID)
	if err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"order_id":   orderID,
		"order_uuid": orderUUID,
		"product_id": productID,
		"channel":    channel,
		"status":     iapStatusPending,
		"sku_code":   sku.Code,
		"sku_kind":   sku.Kind,
	})
	return nil
}

func (a *App) resolveCreateSKU(ctx context.Context, req iapCreateOrderRequest, channel string) (*iapSKU, any, string, string, error) {
	code := strings.TrimSpace(req.SkuCode)
	productID := strings.TrimSpace(req.ProductID)
	if code == "" && productID == "" {
		return nil, nil, "", "", biz("请传 sku_code 或 product_id")
	}
	var (
		sku        iapSKU
		appProduct sql.NullString
		price      sql.NullInt64
		currency   sql.NullString
		periodUnit string
		periodCnt  sql.NullInt64
		name       string
		err        error
	)
	const cols = `id, code, kind, quota_grant, enabled,
			app_store_product_id, price_amount_minor, price_currency, period_unit, period_count, display_name`
	if code != "" {
		err = a.Store.QueryRow(ctx, `SELECT `+cols+` FROM iap_skus WHERE code=$1`, code).Scan(
			&sku.ID, &sku.Code, &sku.Kind, &sku.Grant, &sku.Enabled,
			&appProduct, &price, &currency, &periodUnit, &periodCnt, &name)
	} else {
		err = a.Store.QueryRow(ctx, `SELECT `+cols+` FROM iap_skus WHERE app_store_product_id=$1`, productID).Scan(
			&sku.ID, &sku.Code, &sku.Kind, &sku.Grant, &sku.Enabled,
			&appProduct, &price, &currency, &periodUnit, &periodCnt, &name)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, "", "", biz("商品未映射")
	}
	if err != nil {
		return nil, nil, "", "", err
	}
	if !sku.Enabled {
		return nil, nil, "", "", biz("商品未启用")
	}
	sku.PeriodUnit = periodUnit
	sku.PeriodCount = periodCnt
	sku.PriceMinor = price
	sku.Currency = currency
	sku.DisplayName = name
	pid := strings.TrimSpace(appProduct.String)
	if channel == iapChannelApple {
		if pid == "" {
			return nil, nil, "", "", biz("商品未配置 App Store 商品号")
		}
		if productID != "" && productID != pid {
			return nil, nil, "", "", biz("商品号与 SKU 不一致")
		}
	} else {
		// 支付宝等：无商店商品号时用 sku code 作为订单快照
		if pid == "" {
			pid = sku.Code
		}
		if productID != "" {
			pid = productID
		}
	}
	if channel == iapChannelAlipay && !price.Valid {
		return nil, nil, "", "", biz("商品未配置价格，无法支付宝下单")
	}
	var amount any
	cur := ""
	if price.Valid {
		amount = price.Int64
	}
	if currency.Valid {
		cur = currency.String
	}
	return &sku, amount, cur, pid, nil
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
		o.price_amount_minor, o.price_currency, sk.price_amount_minor, sk.price_currency
		FROM iap_orders o
		LEFT JOIN subscriptions s ON s.id = o.subscription_id
		LEFT JOIN iap_skus sk ON sk.id = o.sku_id` + filter.where +
		fmt.Sprintf(" ORDER BY o.id DESC LIMIT $%d OFFSET $%d", len(filter.args)+1, len(filter.args)+2)
	rows, err := a.Store.Query(r.Context(), q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		item, err := scanAdminIAPOrderRow(rows)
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
	return writeCSV(w, "iap_orders.csv", []string{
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
	Code              string `json:"code"`
	Kind              string `json:"kind"`
	DisplayName       string `json:"display_name"`
	AppStoreProductID string `json:"app_store_product_id"`
	PlayProductID     string `json:"play_product_id"`
	PriceAmountMinor  *int64 `json:"price_amount_minor"`
	PriceCurrency     string `json:"price_currency"`
	QuotaGrant        *int   `json:"quota_grant"`
	PeriodCount       *int   `json:"period_count"`
	Copy              string `json:"copy"`
	IsRecommended     *bool  `json:"is_recommended"`
	Enabled           *bool  `json:"enabled"`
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
	var id int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO iap_skus(
		code, kind, display_name, app_store_product_id, play_product_id,
		price_amount_minor, price_currency, quota_grant, period_unit, period_count, copy, is_recommended, enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`,
		row.code, row.kind, row.name, row.appID, row.playID,
		row.price, row.currency, row.grant, row.periodUnit, row.periodCount, row.copy, row.recommended, row.enabled).Scan(&id)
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
	var existingKind string
	err = a.Store.QueryRow(r.Context(), `SELECT kind FROM iap_skus WHERE id=$1`, id).Scan(&existingKind)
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
	tag, err := a.Store.Exec(r.Context(), `UPDATE iap_skus SET
		display_name=$1, app_store_product_id=$2, play_product_id=$3,
		price_amount_minor=$4, price_currency=$5, quota_grant=$6,
		period_count=$7, copy=$8, is_recommended=$9, enabled=$10, updated_at=now()
		WHERE id=$11`,
		row.name, row.appID, row.playID, row.price, row.currency, row.grant, row.periodCount, row.copy, row.recommended, row.enabled, id)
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
	code, kind, name, periodUnit, copy                 string
	appID, playID, currency, price, grant, periodCount any
	recommended, enabled                               bool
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
	if req.QuotaGrant != nil && !grantsQuota(kind) {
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
			return iapSKUWrite{}, biz("入账额度须为正整数")
		}
		out.grant = *req.QuotaGrant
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
		Environment:           strings.TrimSpace(req.Environment),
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
	realVerify := in.Platform == iapPlatformAppStore && a.AppleStore != nil && a.AppleStore.RealVerifyEnabled() && !in.FromNotification
	if realVerify {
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
		if appleTxn.ExpiresDate != nil {
			in.ExpiresAt = appleTxn.ExpiresDate
		}
		if !appleTxn.PurchaseDate.IsZero() {
			in.PurchasedAt = &appleTxn.PurchaseDate
		}
		if in.Receipt == "" {
			in.Receipt = "app_store_api:" + in.TransactionID
		}
	} else if in.Authority == "" {
		if in.FromNotification {
			in.Authority = iapAuthorityAPI
		} else {
			in.Authority = iapAuthorityLocal
		}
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
	err := a.Store.QueryRow(ctx, `SELECT cancelled_at, merged_into FROM app_users WHERE id=$1`, uid).Scan(&cancelled, &merged)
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
				return nil, biz("交易号已使用")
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

	sku, err := findSKU(ctx, tx, in.Platform, in.ProductID)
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
	if sku.Grant.Valid && sku.Grant.Int64 < 0 {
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
		if err != nil {
			return nil, err
		}
		write.SubscriptionID = &subID
		if held {
			write.CreditStatus = iapCreditDeferred
			write.Message = "下一期尚未开始"
		}
	}
	if sku.Kind == iapKindYearlyUnlock {
		if write.CreditStatus == iapCreditCredited {
			year := beijingNow().Year()
			if _, err := tx.Exec(ctx, `INSERT INTO yearly_reports(user_id, year, unlocked, unlock_source, unlocked_at)
				VALUES ($1,$2,TRUE,'purchase',now())
				ON CONFLICT (user_id, year) DO UPDATE SET unlocked=TRUE, unlock_source='purchase', unlocked_at=COALESCE(yearly_reports.unlocked_at, now())`,
				uid, year); err != nil {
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
			} else if !sku.Grant.Valid {
				write.CreditStatus = iapCreditUnconfig
			} else {
				grant := int(sku.Grant.Int64)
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
			_, msg, err := applyDeckUnlock(ctx, tx, uid, product, "")
			if err != nil {
				return nil, err
			}
			if msg != "" {
				write.VerifyStatus = iapVerifyFailed
				write.CreditStatus = iapCreditNone
				write.Message = msg
			}
		}
	} else if write.CreditStatus == iapCreditCredited && !sku.Grant.Valid {
		write.CreditStatus = iapCreditUnconfig
	} else if write.CreditStatus == iapCreditCredited {
		grant := int(sku.Grant.Int64)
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
		return err
	}
	return biz("苹果验单失败")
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
				return 0, false, biz("交易号已使用")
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
		updated_at=now()
		WHERE id=$19`,
		skuID, code, kind, w.VerifyStatus, w.CreditStatus, credited,
		w.PeriodStart, w.PeriodEnd, subID, w.Message, verifiedAt, price, currency,
		status, w.Environment, w.Authority, w.Channel, w.PaidAt, orderID)
	return err
}

func upsertIAPSubscription(ctx context.Context, tx Tx, uid int64, sku *iapSKU, in iapPurchase, start, end time.Time, status string, orderID int64) (int64, bool, error) {
	skuKind := "month"
	if sku.Kind == "year_subscription" {
		skuKind = "year"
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
	now := time.Now().UTC()
	if status == "active" && curStatus == "active" && curExp.After(now) && end.After(curExp) {
		var pending any
		if sku.Grant.Valid && sku.Grant.Int64 > 0 {
			pending = int(sku.Grant.Int64)
		}
		_, err = tx.Exec(ctx, `UPDATE subscriptions
			SET pending_expires_at=$1, pending_quota=$2, pending_order_id=$3, pending_sku_kind=$4
			WHERE id=$5`, end, pending, orderID, skuKind, id)
		return id, true, err
	}
	_, err = tx.Exec(ctx, `UPDATE subscriptions
		SET sku_kind=$1, status=$2, expires_at=$3, sku_id=$4, last_order_id=$5,
			pending_expires_at=NULL, pending_quota=NULL, pending_order_id=NULL, pending_sku_kind=''
		WHERE id=$6`, skuKind, status, end, sku.ID, orderID, id)
	return id, false, err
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

func findSKU(ctx context.Context, q rowQuery, platform, productID string) (*iapSKU, error) {
	query := `SELECT id, code, kind, quota_grant, enabled FROM iap_skus WHERE app_store_product_id=$1`
	if platform == iapPlatformPlay {
		query = `SELECT id, code, kind, quota_grant, enabled FROM iap_skus WHERE play_product_id=$1`
	}
	var sku iapSKU
	err := q.QueryRow(ctx, query, productID).Scan(&sku.ID, &sku.Code, &sku.Kind, &sku.Grant, &sku.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sku, nil
}

func loadDeckProductByCode(ctx context.Context, q rowQuery, code string) (deckProduct, error) {
	var p deckProduct
	err := q.QueryRow(ctx, `SELECT code, kind, display_name, COALESCE(price_amount_minor, 0), COALESCE(price_currency, 'CNY'),
		deck_codes, covers_future, deduct_owned, note, enabled, sort_order
		FROM iap_skus WHERE code=$1`, code).Scan(
		&p.Code, &p.Kind, &p.Name, &p.Price, &p.Currency, &p.DeckCodes, &p.CoversFuture, &p.DeductOwned, &p.Note, &p.Enabled, &p.Sort)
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
	err := q.QueryRow(ctx, `SELECT o.user_id, o.uuid, o.channel, o.status, o.sku_code, o.sku_kind,
		o.platform, o.product_id, o.store_transaction_id, o.original_transaction_id,
		o.verify_status, o.credit_status, o.credited_quota,
		o.period_start, o.period_end, o.source, o.verify_message, o.created_at, o.verified_at,
		o.environment, o.verify_authority, o.paid_at,
		s.status, s.expires_at, s.sku_kind, s.auto_renew,
		COALESCE(d.quota_balance, 0)
		FROM iap_orders o
		LEFT JOIN subscriptions s ON s.id = o.subscription_id
		LEFT JOIN quota_balances d ON d.user_id = o.user_id
		WHERE o.id=$1`, orderID).Scan(&uid, &orderUUID, &channel, &status, &skuCode, &skuKind, &platform, &productID, &txn, &original,
		&verifyStatus, &creditStatus, &credited, &periodStart, &periodEnd, &source, &message, &created, &verifiedAt,
		&env, &authority, &paidAt,
		&subStatus, &subExpires, &subKind, &auto, &quotaBal)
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
	return map[string]any{
		"order_id": orderID, "order_uuid": orderUUID, "user_id": uid, "idempotent": idempotent, "unit": "quota",
		"channel": channel, "status": status,
		"sku_code": skuCode, "sku_kind": skuKind,
		"platform": platform, "product_id": productID,
		"store_transaction_id": txn, "original_transaction_id": original,
		"verify_status": verifyStatus, "credit_status": creditStatus,
		"credited_quota":  nullInt(credited),
		"quota_remaining": quotaBal,
		"balance":         quotaBal,
		"period_start":    nullTime(periodStart), "period_end": nullTime(periodEnd),
		"source": source, "verify_message": message,
		"environment": env, "verify_authority": authority, "paid_at": nullTime(paidAt),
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
	if member {
		label := "月度会员"
		if kind == "year" {
			label = "年度会员"
		}
		sub := map[string]any{
			"sku_kind": kind, "status": "active", "expires_at": exp, "auto_renew": nullBool(auto),
			"type_label": label,
		}
		out["membership"] = sub
		out["subscription"] = sub
		out["quota_remaining"] = quota
		out["balance"] = quota
	}
	return out, nil
}

func (a *App) listIAPSKUs(ctx context.Context, enabledOnly bool, kind string) ([]map[string]any, error) {
	query := `SELECT id, code, kind, display_name, app_store_product_id, play_product_id,
		price_amount_minor, price_currency, quota_grant, period_unit, period_count, copy, note, deck_codes, covers_future, is_recommended, enabled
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
		var price, grant, periodCount sql.NullInt64
		var coversFuture, recommended, enabled bool
		if err := rows.Scan(&id, &code, &kind, &name, &appID, &playID, &price, &currency, &grant, &periodUnit, &periodCount, &copyText, &note, &deckCodes, &coversFuture, &recommended, &enabled); err != nil {
			return nil, err
		}
		list = append(list, map[string]any{
			"id": id, "code": code, "kind": kind, "display_name": name,
			"app_store_product_id": nullString(appID), "play_product_id": nullString(playID),
			"price_amount_minor": nullInt(price), "price_currency": nullString(currency),
			"quota_grant": nullInt(grant),
			"period_unit": periodUnit, "period_count": nullInt(periodCount),
			"copy": copyText, "note": note, "deck_codes": deckCodeList(deckCodes), "covers_future": coversFuture,
			"is_recommended": recommended,
			"enabled":        enabled, "unit": "quota", "display_label": T(ctx, displayLabelQuota),
			"benefits": skuBenefits(ctx, kind, tarotistCount, followupLimit, followupReady, copyText),
		})
	}
	return list, rows.Err()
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
		"note":                        "苹果支付指 App Store IAP，不是 Apple Pay。支付宝为 Android APP 一次性支付（无代扣）。",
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
	from, to, err := parseTimeRange(r, "from", "to")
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

func scanAdminIAPOrderRow(rows *sql.Rows) (map[string]any, error) {
	var id, uid int64
	var orderUUID, channel, status, skuCode, skuKind, platform, productID, txn, original string
	var verifyStatus, creditStatus, source, message, env, authority string
	var credited sql.NullInt64
	var periodStart, periodEnd, verifiedAt sql.NullTime
	var created time.Time
	var subStatus, subKind sql.NullString
	var subExpires sql.NullTime
	var orderPrice, skuPrice sql.NullInt64
	var orderCur, skuCur sql.NullString
	if err := rows.Scan(&id, &uid, &orderUUID, &channel, &status, &skuCode, &skuKind, &platform, &productID, &txn, &original,
		&verifyStatus, &creditStatus, &credited, &periodStart, &periodEnd, &source, &message, &created, &verifiedAt,
		&env, &authority,
		&subStatus, &subExpires, &subKind,
		&orderPrice, &orderCur, &skuPrice, &skuCur); err != nil {
		return nil, err
	}
	item := map[string]any{
		"id": id, "user_id": uid, "order_uuid": orderUUID, "channel": channel, "status": status,
		"sku_code": skuCode, "sku_kind": skuKind,
		"platform": platform, "product_id": productID, "store_transaction_id": txn, "original_transaction_id": original,
		"verify_status": verifyStatus, "credit_status": creditStatus, "credited_quota": nullInt(credited),
		"period_start": nullTime(periodStart), "period_end": nullTime(periodEnd),
		"source": source, "verify_message": message, "created_at": created, "verified_at": nullTime(verifiedAt),
		"environment": env, "verify_authority": authority,
		"subscription_status": nullString(subStatus), "subscription_expires_at": nullTime(subExpires),
		"subscription_sku_kind": nullString(subKind),
		"unit":                  "quota",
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
