package tata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Apple Server Notifications V2（公开回调，无 Bearer）。
// 验签：signedPayload 与 signedTransactionInfo 都必须通过 Apple 根证书验签；
// 带交易的通知还要求 bundleId 与 apple.iap.bundleId 一致，且环境被允许。
// 退款/续订与权益对齐；幂等依赖 transactionId。

type appleNotificationBody struct {
	SignedPayload string `json:"signedPayload"`
}

type appleNotificationPayload struct {
	NotificationType string `json:"notificationType"`
	Subtype          string `json:"subtype"`
	NotificationUUID string `json:"notificationUUID"`
	Data             struct {
		BundleID              string `json:"bundleId"`
		Environment           string `json:"environment"`
		SignedTransactionInfo string `json:"signedTransactionInfo"`
		SignedRenewalInfo     string `json:"signedRenewalInfo"`
	} `json:"data"`
}

func (a *App) appleIAPNotifications(w http.ResponseWriter, r *http.Request) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return biz("通知体无效")
	}
	var req appleNotificationBody
	if err := json.Unmarshal(raw, &req); err != nil || strings.TrimSpace(req.SignedPayload) == "" {
		return biz("通知体无效")
	}
	payloadBytes, err := a.verifyAppleJWS(req.SignedPayload)
	if err != nil {
		return biz("通知验签失败")
	}
	var note appleNotificationPayload
	if err := json.Unmarshal(payloadBytes, &note); err != nil {
		return biz("通知内容无效")
	}
	if strings.TrimSpace(note.Data.SignedTransactionInfo) == "" {
		// TEST 通知等无交易体：确认可达即可
		writeOK(w, map[string]any{
			"handled":           true,
			"notification_type": note.NotificationType,
			"notification_uuid": note.NotificationUUID,
		})
		return nil
	}
	// Apple 用同一套证书为所有开发者签名，验签之外还必须绑定本应用与环境。
	bundleID := ""
	if a.AppleStore != nil {
		bundleID = a.AppleStore.BundleID()
	}
	if bundleID == "" {
		return biz("苹果 IAP 未配置")
	}
	if err := a.checkAppleNotificationScope(bundleID, note.Data.BundleID, note.Data.Environment); err != nil {
		return err
	}
	txnBytes, err := a.verifyAppleJWS(note.Data.SignedTransactionInfo)
	if err != nil {
		return biz("通知验签失败")
	}
	txn, err := parseAppleTransaction(txnBytes)
	if err != nil {
		return err
	}
	if err := a.checkAppleNotificationScope(bundleID, txn.BundleID, txn.Environment); err != nil {
		return err
	}
	result, err := a.handleAppleNotification(r.Context(), note.NotificationType, note.Subtype, txn)
	if err != nil {
		return err
	}
	writeOK(w, result)
	return nil
}

// checkAppleNotificationScope 的环境规则与 appleStoreHosts 一致：preferSandbox=false 时只接受 Production。
func (a *App) checkAppleNotificationScope(wantBundle, bundleID, env string) error {
	if strings.TrimSpace(bundleID) != wantBundle {
		return biz("通知 Bundle ID 不匹配")
	}
	switch strings.TrimSpace(env) {
	case iapEnvProduction:
		return nil
	case iapEnvSandbox:
		if a.AppleStore.PreferSandbox() {
			return nil
		}
	}
	return biz("通知环境不匹配")
}

// handleAppleNotification 只接受 appleIAPNotifications 验签并核对过的交易。
func (a *App) handleAppleNotification(ctx context.Context, nType, subtype string, txn *appleStoreTxn) (map[string]any, error) {
	nType = strings.ToUpper(strings.TrimSpace(nType))
	out := map[string]any{
		"notification_type": nType,
		"subtype":           subtype,
		"transaction_id":    txn.TransactionID,
		"environment":       txn.Environment,
	}
	switch nType {
	case "DID_RENEW", "SUBSCRIBED", "INITIAL_BUY", "OFFER_REDEEMED", "DID_CHANGE_RENEWAL_STATUS":
		if nType == "DID_CHANGE_RENEWAL_STATUS" {
			if err := a.touchSubscriptionAutoRenew(ctx, txn); err != nil {
				return nil, err
			}
			out["action"] = "auto_renew_updated"
			return out, nil
		}
		uid, err := a.findUserForAppleTxn(ctx, txn)
		if err != nil {
			return nil, err
		}
		if uid == 0 {
			out["action"] = "ignored_no_user"
			out["message"] = "无对应用户，等待客户端验单归因"
			return out, nil
		}
		purchase := iapPurchase{
			Platform:              iapPlatformAppStore,
			ProductID:             txn.ProductID,
			TransactionID:         txn.TransactionID,
			OriginalTransactionID: txn.OriginalTransactionID,
			Receipt:               "asn:" + txn.TransactionID,
			ExpiresAt:             txn.ExpiresDate,
			PurchasedAt:           &txn.PurchaseDate,
			Source:                iapSourceVerify,
			Environment:           txn.Environment,
			Channel:               iapChannelApple,
			Authority:             iapAuthorityAPI,
			FromNotification:      true,
			AutoRenew:             nType == "DID_RENEW" || strings.EqualFold(txn.TransactionReason, "RENEWAL"),
			OrderUUID:             strings.TrimSpace(txn.AppAccountToken),
		}
		if txn.PurchaseDate.IsZero() {
			now := time.Now().UTC()
			purchase.PurchasedAt = &now
		}
		snap, err := a.verifyPurchase(ctx, uid, purchase)
		if err != nil {
			return nil, err
		}
		out["action"] = "fulfilled"
		out["order"] = snap
		return out, nil
	case "EXPIRED", "GRACE_PERIOD_EXPIRED":
		if err := a.markSubscriptionExpired(ctx, txn); err != nil {
			return nil, err
		}
		out["action"] = "expired"
		return out, nil
	case "REFUND", "REVOKE":
		if err := a.markAppleRefund(ctx, txn); err != nil {
			return nil, err
		}
		out["action"] = "refunded"
		return out, nil
	default:
		out["action"] = "ignored"
		return out, nil
	}
}

func (a *App) findUserForAppleTxn(ctx context.Context, txn *appleStoreTxn) (int64, error) {
	if token := strings.TrimSpace(txn.AppAccountToken); token != "" {
		var uid int64
		err := a.Store.QueryRow(ctx, `SELECT user_id FROM iap_orders WHERE uuid=$1`, token).Scan(&uid)
		if err == nil {
			return uid, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	return a.findUserByOriginalTxn(ctx, iapPlatformAppStore, txn.OriginalTransactionID)
}

func (a *App) findUserByOriginalTxn(ctx context.Context, platform, original string) (int64, error) {
	var uid int64
	err := a.Store.QueryRow(ctx, `SELECT user_id FROM subscriptions
		WHERE platform=$1 AND store_original_transaction_id=$2
		ORDER BY id DESC LIMIT 1`, platform, original).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		err = a.Store.QueryRow(ctx, `SELECT user_id FROM iap_orders
			WHERE platform=$1 AND original_transaction_id=$2 AND verify_status='verified'
			ORDER BY id DESC LIMIT 1`, platform, original).Scan(&uid)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return uid, err
}

func (a *App) markSubscriptionExpired(ctx context.Context, txn *appleStoreTxn) error {
	end := time.Now().UTC()
	if txn.ExpiresDate != nil {
		end = txn.ExpiresDate.UTC()
	}
	if _, err := a.Store.Exec(ctx, `UPDATE subscriptions SET status='expired', expires_at=$1
		WHERE platform=$2 AND store_original_transaction_id=$3`, end, iapPlatformAppStore, txn.OriginalTransactionID); err != nil {
		return err
	}
	return clampYearDeckPassByOriginal(ctx, a.Store, txn.OriginalTransactionID, end)
}

func (a *App) touchSubscriptionAutoRenew(ctx context.Context, txn *appleStoreTxn) error {
	// 续订状态变更：有 signedRenewalInfo 时更完整；一期仅保活 updated_at。
	_, err := a.Store.Exec(ctx, `UPDATE subscriptions SET status=status
		WHERE platform=$1 AND store_original_transaction_id=$2`, iapPlatformAppStore, txn.OriginalTransactionID)
	return err
}

func (a *App) markAppleRefund(ctx context.Context, txn *appleStoreTxn) error {
	tx, err := a.Store.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var orderID int64
	err = tx.QueryRow(ctx, `SELECT id FROM iap_orders
		WHERE platform=$1 AND store_transaction_id=$2`, iapPlatformAppStore, txn.TransactionID).Scan(&orderID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	orderFound := err == nil
	if orderFound {
		if _, err = tx.Exec(ctx, `UPDATE iap_orders SET status=$1, verify_message='apple_refund', updated_at=now()
			WHERE id=$2`, iapStatusRefunded, orderID); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	if orderFound {
		// Refunding one parked purchase drops only that period. Later purchases
		// move forward. Refunding the live term leaves a still-paid queue in place.
		subID, uid, queued, err := dropQueuedOrder(ctx, tx, orderID)
		if err != nil {
			return err
		}
		if queued {
			left, err := membershipQueueCount(ctx, tx, subID)
			if err != nil {
				return err
			}
			var lastOrder sql.NullInt64
			if err = tx.QueryRow(ctx, `SELECT last_order_id FROM subscriptions WHERE id=$1`, subID).Scan(&lastOrder); err != nil {
				return err
			}
			if left == 0 && lastOrder.Valid {
				var lastStatus string
				qerr := tx.QueryRow(ctx, `SELECT status FROM iap_orders WHERE id=$1`, lastOrder.Int64).Scan(&lastStatus)
				if qerr != nil && !errors.Is(qerr, sql.ErrNoRows) {
					return qerr
				}
				if qerr == nil && lastStatus == iapStatusRefunded {
					if _, err = tx.Exec(ctx, `UPDATE subscriptions SET status='revoked' WHERE id=$1`, subID); err != nil {
						return err
					}
					if err = clampYearDeckPass(ctx, tx, uid, now); err != nil {
						return err
					}
				}
			}
			return tx.Commit(ctx)
		}
		err = tx.QueryRow(ctx, `SELECT user_id FROM subscriptions WHERE last_order_id=$1`, orderID).Scan(&uid)
		if errors.Is(err, sql.ErrNoRows) {
			return tx.Commit(ctx)
		}
		if err != nil {
			return err
		}
		var pendingOrder sql.NullInt64
		var pendingStatus string
		err = tx.QueryRow(ctx, `SELECT s.pending_order_id, COALESCE(o.status, '')
			FROM subscriptions s
			LEFT JOIN iap_orders o ON o.id = s.pending_order_id
			WHERE s.last_order_id=$1`, orderID).Scan(&pendingOrder, &pendingStatus)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && pendingOrder.Valid && pendingStatus != iapStatusRefunded {
			return tx.Commit(ctx)
		}
		if _, err = tx.Exec(ctx, `UPDATE subscriptions SET status='revoked' WHERE last_order_id=$1`, orderID); err != nil {
			return err
		}
		if err = clampYearDeckPass(ctx, tx, uid, now); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if _, err = tx.Exec(ctx, `UPDATE subscriptions SET status='revoked'
		WHERE platform=$1 AND store_original_transaction_id=$2`, iapPlatformAppStore, txn.OriginalTransactionID); err != nil {
		return err
	}
	if err = clampYearDeckPassByOriginal(ctx, tx, txn.OriginalTransactionID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
