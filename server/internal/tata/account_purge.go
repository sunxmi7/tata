package tata

import (
	"context"
	"net/http"
	"strings"
)

// 管理端物理删除。范围与手工清理脚本一致：目标账号，以及 merged_into 指向它的账号。
// 注销后登录身份已经从用户行上清掉，所以还要按注销审计放开邮箱、微信、苹果、手机号占坑。
// 访问日志和模型调用日志只追加、不能删。设备占坑保留。

func (a *App) adminPurgeUser(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	tx, err := a.Store.Begin(r.Context())
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())

	ids, err := purgeAppUsers(r.Context(), tx, id)
	if err != nil {
		return err
	}
	detail := "ids=" + joinIDs(ids)
	if err := writeAudit(r.Context(), tx.Exec, act.id, "account_purge", "app_user", fmtID(id), detail, "operator"); err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	for _, uid := range ids {
		a.dropSessions("app", uid)
	}
	writeOK(w, map[string]any{"id": id, "deleted_ids": ids})
	return nil
}

func purgeAppUsers(ctx context.Context, tx Tx, id int64) ([]int64, error) {
	if _, err := tx.Exec(ctx, `
CREATE TEMP TABLE _purge_users ON COMMIT DROP AS
WITH RECURSIVE picked AS (
  SELECT id FROM app_users WHERE id = $1
  UNION
  SELECT u.id FROM app_users u JOIN picked t ON u.merged_into = t.id
)
SELECT DISTINCT id FROM picked`, id); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM app_users WHERE id IN (SELECT id FROM _purge_users) ORDER BY id FOR UPDATE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		ids = append(ids, uid)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, biz("用户不存在")
	}

	if _, err := tx.Exec(ctx, `
CREATE TEMP TABLE _purge_idents ON COMMIT DROP AS
SELECT 'email'::text AS kind, lower(email) AS value
FROM app_users
WHERE id IN (SELECT id FROM _purge_users) AND email IS NOT NULL AND email <> ''
UNION
SELECT 'wechat', lower(wechat_openid)
FROM app_users
WHERE id IN (SELECT id FROM _purge_users) AND wechat_openid IS NOT NULL AND wechat_openid <> ''
UNION
SELECT 'apple', lower(apple_sub)
FROM app_users
WHERE id IN (SELECT id FROM _purge_users) AND apple_sub IS NOT NULL AND apple_sub <> ''
UNION
SELECT 'phone', lower(phone)
FROM app_users
WHERE id IN (SELECT id FROM _purge_users) AND phone IS NOT NULL AND phone <> ''
UNION
SELECT lower(kind), lower(value)
FROM retained_identities
WHERE user_id IN (SELECT id FROM _purge_users)
   OR source_user_id IN (SELECT id FROM _purge_users)`); err != nil {
		return nil, err
	}
	if err := addCancelAuditIdents(ctx, tx, ids); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
CREATE TEMP TABLE _purge_readings ON COMMIT DROP AS
SELECT id FROM readings WHERE user_id IN (SELECT id FROM _purge_users)`); err != nil {
		return nil, err
	}

	steps := []string{
		`UPDATE app_users SET custom_deck_id = NULL WHERE id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM custom_deck_faces WHERE deck_id IN (SELECT id FROM custom_decks WHERE user_id IN (SELECT id FROM _purge_users))`,
		`DELETE FROM custom_decks WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM reading_messages WHERE reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM quota_charges WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM quota_paywall WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM quota_use WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM daily_free_uses WHERE user_id IN (SELECT id FROM _purge_users) OR source_user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM ledger_lot_draws WHERE ledger_id IN (SELECT id FROM ledger WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings))`,
		`DELETE FROM ledger WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM ai_usages WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM ai_jobs WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM readings WHERE id IN (SELECT id FROM _purge_readings) OR user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM device_experiences WHERE user_id IN (SELECT id FROM _purge_users) OR reading_id IN (SELECT id FROM _purge_readings)`,
		`DELETE FROM invite_grants WHERE user_id IN (SELECT id FROM _purge_users) OR relationship_id IN (SELECT id FROM invite_rewards WHERE inviter_id IN (SELECT id FROM _purge_users) OR invitee_id IN (SELECT id FROM _purge_users))`,
		`DELETE FROM invite_rewards WHERE inviter_id IN (SELECT id FROM _purge_users) OR invitee_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM rewards WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM daily_free_balance WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM quota_lots WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM quota_ledger WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM quota_balances WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM subscription_queue WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM subscriptions WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM iap_orders WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM admin_grants WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM redeem_redemptions WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM wishlists WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM feedback WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM notification_preferences WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM push_devices WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM app_message_reads WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM app_messages WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM monthly_report_saves WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM monthly_report_quotes WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM yearly_reports WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM time_letters WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM user_deck_unlocks WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM user_devices WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM registration_gifts WHERE user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM retained_identities WHERE user_id IN (SELECT id FROM _purge_users) OR source_user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM account_merge_requests WHERE primary_user_id IN (SELECT id FROM _purge_users) OR secondary_user_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM refresh_tokens WHERE audience = 'app' AND subject_id IN (SELECT id FROM _purge_users)`,
		`DELETE FROM identity_claims c USING _purge_idents i
		 WHERE c.kind = i.kind AND c.value = i.value
		   AND NOT EXISTS (
		     SELECT 1 FROM app_users u
		     WHERE u.id NOT IN (SELECT id FROM _purge_users)
		       AND (
		         (c.kind = 'email' AND lower(u.email) = c.value)
		         OR (c.kind = 'wechat' AND lower(u.wechat_openid) = c.value)
		         OR (c.kind = 'apple' AND lower(u.apple_sub) = c.value)
		         OR (c.kind = 'phone' AND lower(u.phone) = c.value)
		       )
		   )`,
		`DELETE FROM app_users WHERE id IN (SELECT id FROM _purge_users)`,
	}
	for _, stmt := range steps {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func addCancelAuditIdents(ctx context.Context, tx Tx, ids []int64) error {
	var details []string
	for _, id := range ids {
		rows, err := tx.Query(ctx, `
SELECT detail FROM audit_log
WHERE action = 'account_cancel' AND object_type = 'app_user' AND object_id = $1`, fmtID(id))
		if err != nil {
			return err
		}
		for rows.Next() {
			var detail string
			if err := rows.Scan(&detail); err != nil {
				rows.Close()
				return err
			}
			details = append(details, detail)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	for _, detail := range details {
		ident := identityFromCancelAudit(detail)
		pairs := []struct{ kind, value string }{
			{"email", ident.Email},
			{"wechat", ident.Wechat},
			{"apple", ident.Apple},
			{"phone", ident.Phone},
		}
		for _, pair := range pairs {
			value := strings.ToLower(strings.TrimSpace(pair.value))
			if value == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO _purge_idents(kind, value)
SELECT $1, $2
WHERE NOT EXISTS (SELECT 1 FROM _purge_idents WHERE kind = $1 AND value = $2)`, pair.kind, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmtID(id)
	}
	return strings.Join(parts, ",")
}
