package tata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// enqueueMembership parks one purchased period behind the live term and any
// periods already waiting. Buying again appends; it does not replace the queue.
// receiptBound means purchaseEnd is the store receipt's own expiry. Apple uses
// that instant and does not stretch the period out to a full SKU length.
// Alipay and redeem pass false and still append one configured period.
// The bool is false when the receipt does not last past the coverage already
// lined up, so the caller leaves the live membership unchanged.
func enqueueMembership(ctx context.Context, tx Tx, subID, uid int64, skuKind string, skuID, orderID int64, grant sql.NullInt64, purchaseEnd time.Time, sku *iapSKU, receiptBound bool) (time.Time, bool, error) {
	if orderID > 0 {
		var existing time.Time
		err := tx.QueryRow(ctx, `SELECT expires_at FROM subscription_queue WHERE order_id=$1`, orderID).Scan(&existing)
		if err == nil {
			return existing, true, syncQueuedHead(ctx, tx, subID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, false, err
		}
	}
	var base time.Time
	err := tx.QueryRow(ctx, `SELECT COALESCE(
		(SELECT expires_at FROM subscription_queue WHERE subscription_id=$1 ORDER BY expires_at DESC, id DESC LIMIT 1),
		(SELECT expires_at FROM subscriptions WHERE id=$1)
	)`, subID).Scan(&base)
	if err != nil {
		return time.Time{}, false, err
	}
	var end time.Time
	if receiptBound {
		if !purchaseEnd.After(base) {
			return base, false, nil
		}
		end = purchaseEnd
	} else {
		end = nextMembershipEnd(base, purchaseEnd, sku)
	}
	var skuRef any
	if skuID > 0 {
		skuRef = skuID
	}
	var orderRef any
	if orderID > 0 {
		orderRef = orderID
	}
	var quota any
	if grant.Valid && grant.Int64 > 0 {
		quota = int(grant.Int64)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO subscription_queue(
		subscription_id, user_id, sku_kind, sku_id, order_id, quota, starts_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		subID, uid, skuKind, skuRef, orderRef, quota, base.UTC(), end.UTC()); err != nil {
		return time.Time{}, false, err
	}
	if err = syncQueuedHead(ctx, tx, subID); err != nil {
		return time.Time{}, false, err
	}
	return end, true, nil
}

func syncQueuedHead(ctx context.Context, tx Tx, subID int64) error {
	var kind string
	var orderID, quota sql.NullInt64
	var exp time.Time
	err := tx.QueryRow(ctx, `SELECT sku_kind, order_id, quota, expires_at FROM subscription_queue
		WHERE subscription_id=$1 ORDER BY expires_at, id LIMIT 1`, subID).Scan(&kind, &orderID, &quota, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.Exec(ctx, `UPDATE subscriptions
			SET pending_expires_at=NULL, pending_quota=NULL, pending_order_id=NULL, pending_sku_kind=''
			WHERE id=$1`, subID)
		return err
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE subscriptions
		SET pending_expires_at=$1, pending_quota=$2, pending_order_id=$3, pending_sku_kind=$4
		WHERE id=$5`, exp, quota, orderID, kind, subID)
	return err
}

func rebaseMembershipQueue(ctx context.Context, tx Tx, subID int64) error {
	var base time.Time
	if err := tx.QueryRow(ctx, `SELECT expires_at FROM subscriptions WHERE id=$1`, subID).Scan(&base); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, starts_at, expires_at FROM subscription_queue
		WHERE subscription_id=$1 ORDER BY expires_at, id FOR UPDATE`, subID)
	if err != nil {
		return err
	}
	type item struct {
		id         int64
		start, end time.Time
	}
	var items []item
	for rows.Next() {
		var it item
		if err = rows.Scan(&it.id, &it.start, &it.end); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, it := range items {
		dur := it.end.Sub(it.start)
		if dur <= 0 {
			dur = time.Second
		}
		next := base.Add(dur)
		if _, err = tx.Exec(ctx, `UPDATE subscription_queue SET starts_at=$1, expires_at=$2 WHERE id=$3`, base.UTC(), next.UTC(), it.id); err != nil {
			return err
		}
		base = next
	}
	return syncQueuedHead(ctx, tx, subID)
}

// dropQueuedOrder removes one parked purchase and closes the gap behind it.
func dropQueuedOrder(ctx context.Context, tx Tx, orderID int64) (int64, int64, bool, error) {
	var subID, uid int64
	err := tx.QueryRow(ctx, `SELECT subscription_id, user_id FROM subscription_queue WHERE order_id=$1`, orderID).Scan(&subID, &uid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, err
	}
	if err = tx.QueryRow(ctx, `SELECT id FROM subscriptions WHERE id=$1 FOR UPDATE`, subID).Scan(&subID); err != nil {
		return 0, 0, false, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM subscription_queue WHERE order_id=$1`, orderID); err != nil {
		return 0, 0, false, err
	}
	if err = rebaseMembershipQueue(ctx, tx, subID); err != nil {
		return 0, 0, false, err
	}
	return subID, uid, true, nil
}

func membershipQueueCount(ctx context.Context, tx Tx, subID int64) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM subscription_queue WHERE subscription_id=$1`, subID).Scan(&n)
	return n, err
}

func loadMembershipQueue(ctx context.Context, q rowQuery, uid int64) ([]any, error) {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT COALESCE(json_agg(json_build_object(
			'sku_kind', q.sku_kind,
			'expires_at', q.expires_at
		) ORDER BY q.expires_at, q.id), '[]'::json)
		FROM subscription_queue q
		JOIN subscriptions s ON s.id = q.subscription_id
		WHERE s.user_id=$1 AND s.status='active' AND s.expires_at > now()`, uid).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var items []map[string]any
	if err = json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	return out, nil
}
