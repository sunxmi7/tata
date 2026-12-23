package tata

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	grantResultGranted = "granted"
	grantResultAlready = "already_processed"
	grantResultPending = "pending_confirm"
	grantResultFailed  = "failed"

	restoreSuccess      = "success"
	restoreNoRecord     = "no_record"
	restoreRetryable    = "retryable"
	restoreCrossAccount = "cross_account"
	restoreFailed       = "failed"
)

type createPlan struct {
	SKU        *iapSKU
	Amount     any
	Currency   string
	ProductID  string
	DeckCode   string
	DeckCodes  []string
	ReportYear *int
}

type orderFulfillment struct {
	SKUCode    string
	DeckCode   string
	DeckCodes  []string
	ReportYear int
}

type skuQuery interface {
	rowQuery
	Query(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func normalizeAppleEnv(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	switch strings.ToLower(s) {
	case "sandbox":
		return iapEnvSandbox, nil
	case "production":
		return iapEnvProduction, nil
	default:
		return "", biz("environment 不正确")
	}
}

func applePurchaseReady(kind string, enabled bool, productID string, price sql.NullInt64, currency sql.NullString, grant sql.NullInt64, codes []string) bool {
	if !enabled || strings.TrimSpace(productID) == "" || !price.Valid || price.Int64 <= 0 {
		return false
	}
	if currency.Valid {
		if cur := strings.TrimSpace(currency.String); cur != "" && cur != "CNY" {
			return false
		}
	}
	switch kind {
	case iapKindMonth, iapKindYear, iapKindQuotaPack:
		return grant.Valid && grant.Int64 > 0
	case iapKindYearlyUnlock:
		return true
	case "deck_single", "deck_bundle":
		return len(codes) > 0
	default:
		return false
	}
}

func deriveGrantResult(verify, credit string, idempotent bool) string {
	if idempotent && verify == iapVerifyVerified {
		return grantResultAlready
	}
	if verify == iapVerifyFailed {
		return grantResultFailed
	}
	if verify == iapVerifyVerified && (credit == iapCreditCredited || credit == iapCreditDeferred) {
		return grantResultGranted
	}
	if verify == "pending" {
		return grantResultPending
	}
	return grantResultFailed
}

func classifyPurchaseErr(err error) (string, string) {
	var be *bizError
	if errors.As(err, &be) {
		switch be.code {
		case "cross_account":
			return restoreCrossAccount, be.msg
		case "apple_not_found":
			return restoreNoRecord, be.msg
		case "apple_retryable":
			return restoreRetryable, be.msg
		default:
			if be.msg == "交易号已使用" {
				return restoreCrossAccount, be.msg
			}
			return restoreFailed, be.msg
		}
	}
	return restoreRetryable, "内部错误"
}

func restoreOutcomeOf(row map[string]any) string {
	switch row["grant_result"] {
	case grantResultGranted, grantResultAlready:
		return restoreSuccess
	case grantResultPending:
		return restoreRetryable
	default:
		return restoreFailed
	}
}

func loadOrderFulfillment(ctx context.Context, q rowQuery, orderID int64) (orderFulfillment, error) {
	var ful orderFulfillment
	var codes string
	var year sql.NullInt64
	err := q.QueryRow(ctx, `SELECT sku_code, deck_code, deck_codes, report_year FROM iap_orders WHERE id=$1`, orderID).
		Scan(&ful.SKUCode, &ful.DeckCode, &codes, &year)
	if err != nil {
		return ful, err
	}
	ful.DeckCode = strings.TrimSpace(ful.DeckCode)
	ful.DeckCodes = deckCodeList(codes)
	if year.Valid && year.Int64 > 0 {
		ful.ReportYear = int(year.Int64)
	}
	return ful, nil
}

func loadSKUByCode(ctx context.Context, q rowQuery, code string) (*iapSKU, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, nil
	}
	var sku iapSKU
	err := q.QueryRow(ctx, `SELECT id, code, kind, quota_grant, actual_quota, enabled FROM iap_skus WHERE code=$1`, code).
		Scan(&sku.ID, &sku.Code, &sku.Kind, &sku.Grant, &sku.Actual, &sku.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sku, nil
}

func listSKUsByProduct(ctx context.Context, q skuQuery, platform, productID string) ([]*iapSKU, error) {
	query := `SELECT id, code, kind, quota_grant, actual_quota, enabled FROM iap_skus WHERE app_store_product_id=$1 ORDER BY id`
	if platform == iapPlatformPlay {
		query = `SELECT id, code, kind, quota_grant, actual_quota, enabled FROM iap_skus WHERE play_product_id=$1 ORDER BY id`
	}
	rows, err := q.Query(ctx, query, productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*iapSKU
	for rows.Next() {
		sku := &iapSKU{}
		if err := rows.Scan(&sku.ID, &sku.Code, &sku.Kind, &sku.Grant, &sku.Actual, &sku.Enabled); err != nil {
			return nil, err
		}
		list = append(list, sku)
	}
	return list, rows.Err()
}

// dropBundledDeckYear removes deck_year when the year card shares the same App Store product.
// The year card is the purchasable row; deck_year is included with it and is not sold alone.
func dropBundledDeckYear[T any](list []T, kind func(T) string) []T {
	hasYear := false
	for _, item := range list {
		if kind(item) == iapKindYear {
			hasYear = true
			break
		}
	}
	if !hasYear {
		return list
	}
	kept := make([]T, 0, len(list))
	for _, item := range list {
		if kind(item) == "deck_year" {
			continue
		}
		kept = append(kept, item)
	}
	return kept
}

func resolveVerifySKU(ctx context.Context, q skuQuery, platform, productID, orderSKU, deckCode string) (*iapSKU, error) {
	if strings.TrimSpace(orderSKU) != "" {
		sku, err := loadSKUByCode(ctx, q, orderSKU)
		if err != nil || sku != nil {
			return sku, err
		}
	}
	list, err := listSKUsByProduct(ctx, q, platform, productID)
	if err != nil {
		return nil, err
	}
	list = dropBundledDeckYear(list, func(sku *iapSKU) string { return sku.Kind })
	if len(list) == 0 {
		return nil, nil
	}
	if len(list) == 1 {
		return list[0], nil
	}
	deckCode = strings.TrimSpace(deckCode)
	if deckCode != "" {
		for _, sku := range list {
			if sku.Kind != "deck_single" {
				continue
			}
			product, err := loadDeckProductByCode(ctx, q, sku.Code)
			if err != nil {
				return nil, err
			}
			if stringIn(product.codes(), deckCode) {
				return sku, nil
			}
		}
	}
	return nil, biz("请先建单并指定牌组")
}

func stringIn(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func creditYearlyUnlock(ctx context.Context, exec sqlExec, uid int64, year int) error {
	if year <= 0 {
		year = beijingNow().Year()
	}
	_, err := exec.Exec(ctx, `INSERT INTO yearly_reports(user_id, year, unlocked, unlock_source, unlocked_at)
		VALUES ($1,$2,TRUE,'purchase',now())
		ON CONFLICT (user_id, year) DO UPDATE SET unlocked=TRUE, unlock_source='purchase', unlocked_at=COALESCE(yearly_reports.unlocked_at, now())`,
		uid, year)
	return err
}

func grantDeckCodes(ctx context.Context, exec sqlExec, uid int64, source, productCode string, codes []string, ends any) error {
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if _, err := exec.Exec(ctx, `INSERT INTO user_deck_unlocks(user_id, deck_code, source, product_code, ends_at)
			VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (user_id, deck_code) DO UPDATE SET source=EXCLUDED.source, product_code=EXCLUDED.product_code, ends_at=EXCLUDED.ends_at`,
			uid, code, source, productCode, ends); err != nil {
			return err
		}
	}
	return nil
}

// grantFrozenDecks unlocks the deck list stored on the order. A bundle uses the
// list frozen at create-order. A single uses that order's deck_code only.
func grantFrozenDecks(ctx context.Context, exec sqlExec, uid int64, product deckProduct, ful orderFulfillment) (string, error) {
	switch product.Kind {
	case "deck_single":
		code := strings.TrimSpace(ful.DeckCode)
		if code == "" {
			codes := product.codes()
			if len(codes) == 1 {
				code = codes[0]
			}
		}
		if code == "" {
			return "请指定要解锁的牌组", nil
		}
		if codes := product.codes(); len(codes) > 0 && !stringIn(codes, code) {
			return "牌组不在该商品中", nil
		}
		return "", grantDeckCodes(ctx, exec, uid, product.Kind, product.Code, []string{code}, nil)
	case "deck_bundle":
		codes := ful.DeckCodes
		if len(codes) == 0 {
			codes = product.codes()
		}
		if len(codes) == 0 {
			return "这个商品没有包含牌组", nil
		}
		return "", grantDeckCodes(ctx, exec, uid, product.Kind, product.Code, codes, nil)
	default:
		_, msg, err := applyDeckUnlock(ctx, exec, uid, product, ful.DeckCode)
		return msg, err
	}
}

func syncYearDeckPass(ctx context.Context, exec sqlExec, uid int64, ends time.Time) error {
	if uid <= 0 || !ends.After(time.Now().UTC()) {
		return nil
	}
	_, err := exec.Exec(ctx, `INSERT INTO user_deck_unlocks(user_id, deck_code, source, product_code, ends_at)
		VALUES ($1,$2,'year_subscription','sub_year',$3)
		ON CONFLICT (user_id, deck_code) DO UPDATE SET
			source='year_subscription', product_code='sub_year', ends_at=EXCLUDED.ends_at`,
		uid, deckYearUnlockCode, ends.UTC())
	return err
}

func clampYearDeckPass(ctx context.Context, exec sqlExec, uid int64, ends time.Time) error {
	if uid <= 0 {
		return nil
	}
	_, err := exec.Exec(ctx, `UPDATE user_deck_unlocks SET ends_at=$3
		WHERE user_id=$1 AND deck_code=$2 AND source='year_subscription'
		  AND (ends_at IS NULL OR ends_at > $3)`, uid, deckYearUnlockCode, ends.UTC())
	return err
}

func clampYearDeckPassByOriginal(ctx context.Context, exec sqlExec, original string, ends time.Time) error {
	original = strings.TrimSpace(original)
	if original == "" {
		return nil
	}
	_, err := exec.Exec(ctx, `UPDATE user_deck_unlocks u SET ends_at=$1
		FROM subscriptions s
		WHERE s.user_id = u.user_id
		  AND s.platform=$2 AND s.store_original_transaction_id=$3
		  AND u.deck_code=$4 AND u.source='year_subscription'
		  AND (u.ends_at IS NULL OR u.ends_at > $1)`,
		ends.UTC(), iapPlatformAppStore, original, deckYearUnlockCode)
	return err
}

func (a *App) attachEntitlements(ctx context.Context, uid int64, out map[string]any) {
	kind, _ := out["sku_kind"].(string)
	credit, _ := out["credit_status"].(string)
	if credit != iapCreditCredited && credit != iapCreditDeferred {
		return
	}
	switch kind {
	case iapKindMonth, iapKindYear, iapKindQuotaPack:
	default:
		return
	}
	view, err := quotaView(ctx, a.Store, uid)
	if err != nil {
		return
	}
	out["entitlements"] = view
}
