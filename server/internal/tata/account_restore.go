package tata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// 注销会把邮箱、微信、苹果、手机号写入 identity_claims，并清空 app_users 上的这些列。
// 恢复时从最近一条 account_cancel 审计把身份写回去，再删掉对应占坑。
// 设备占坑保留，避免同一设备再领注册赠送。密码注销时已清空，邮箱登录仍走验证码。

type restoredIdentity struct {
	Email  string
	Wechat string
	Apple  string
	Phone  string
}

func (id restoredIdentity) empty() bool {
	return id.Email == "" && id.Wechat == "" && id.Apple == "" && id.Phone == ""
}

func identityFromPtrs(email, wechat, apple, phone *string) restoredIdentity {
	get := func(v *string) string {
		if v == nil {
			return ""
		}
		return strings.TrimSpace(*v)
	}
	return restoredIdentity{Email: get(email), Wechat: get(wechat), Apple: get(apple), Phone: get(phone)}
}

func identityFromCancelAudit(detail string) restoredIdentity {
	var raw map[string]string
	if err := json.Unmarshal([]byte(detail), &raw); err != nil {
		return restoredIdentity{}
	}
	return restoredIdentity{
		Email:  strings.TrimSpace(raw["email"]),
		Wechat: strings.TrimSpace(raw["wechat_openid"]),
		Apple:  strings.TrimSpace(raw["apple_sub"]),
		Phone:  strings.TrimSpace(raw["phone"]),
	}
}

func emptyToNil(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func (a *App) adminRestoreUser(w http.ResponseWriter, r *http.Request) error {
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

	var email, openid, apple, phone *string
	var cancelled *time.Time
	var merged *int64
	err = tx.QueryRow(r.Context(), `SELECT email, wechat_openid, apple_sub, phone, cancelled_at, merged_into FROM app_users WHERE id=$1 FOR UPDATE`, id).
		Scan(&email, &openid, &apple, &phone, &cancelled, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return biz("用户不存在")
	}
	if err != nil {
		return err
	}
	if merged != nil {
		return biz("已合并的账号不能恢复")
	}
	current := identityFromPtrs(email, openid, apple, phone)
	if cancelled == nil && !current.empty() {
		return biz("账号未注销")
	}
	restored, err := cancelIdentityForRestore(r.Context(), tx, id, current)
	if err != nil {
		return err
	}
	if err := identityTaken(r.Context(), tx, id, restored); err != nil {
		return err
	}
	if _, err := tx.Exec(r.Context(), `UPDATE app_users SET cancelled_at=NULL, email=$2, wechat_openid=$3, apple_sub=$4, phone=$5 WHERE id=$1`,
		id, emptyToNil(restored.Email), emptyToNil(restored.Wechat), emptyToNil(restored.Apple), emptyToNil(restored.Phone)); err != nil {
		if identityConflict(err) {
			return biz("该登录身份已被其他账号使用")
		}
		return err
	}
	if err := releaseIdentityClaims(r.Context(), tx, current, restored); err != nil {
		return err
	}
	detail, err := cancelAuditDetail(emptyToNil(restored.Email), emptyToNil(restored.Wechat), emptyToNil(restored.Apple), emptyToNil(restored.Phone))
	if err != nil {
		return err
	}
	if err := writeAudit(r.Context(), tx.Exec, act.id, "account_restore", "app_user", fmtID(id), detail, "operator"); err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"id":            id,
		"email":         emptyToNil(restored.Email),
		"wechat_openid": emptyToNil(restored.Wechat),
		"apple_sub":     emptyToNil(restored.Apple),
		"phone":         emptyToNil(restored.Phone),
	})
	return nil
}

func cancelIdentityForRestore(ctx context.Context, tx Tx, id int64, current restoredIdentity) (restoredIdentity, error) {
	var detail string
	err := tx.QueryRow(ctx, `SELECT detail FROM audit_log WHERE action='account_cancel' AND object_type='app_user' AND object_id=$1 ORDER BY id DESC LIMIT 1`, fmtID(id)).Scan(&detail)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return restoredIdentity{}, err
	}
	fromAudit := restoredIdentity{}
	if err == nil {
		fromAudit = identityFromCancelAudit(detail)
	}
	if !fromAudit.empty() {
		return fromAudit, nil
	}
	if !current.empty() {
		return current, nil
	}
	return restoredIdentity{}, biz("找不到注销前的登录身份，不能恢复")
}

func identityTaken(ctx context.Context, tx Tx, id int64, ident restoredIdentity) error {
	checks := []struct {
		column  string
		value   string
		folded  bool
		message string
	}{
		{"email", ident.Email, true, "该邮箱已被其他账号使用"},
		{"wechat_openid", ident.Wechat, false, "该微信已被其他账号使用"},
		{"apple_sub", ident.Apple, false, "该苹果账号已被其他账号使用"},
		{"phone", ident.Phone, false, "该手机号已被其他账号使用"},
	}
	for _, check := range checks {
		if check.value == "" {
			continue
		}
		q := `SELECT id FROM app_users WHERE id<>$1 AND ` + check.column + `=$2 LIMIT 1`
		if check.folded {
			q = `SELECT id FROM app_users WHERE id<>$1 AND lower(` + check.column + `)=lower($2) LIMIT 1`
		}
		var other int64
		err := tx.QueryRow(ctx, q, id, check.value).Scan(&other)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		return biz(check.message)
	}
	return nil
}

func releaseIdentityClaims(ctx context.Context, tx Tx, idents ...restoredIdentity) error {
	seen := map[string]struct{}{}
	for _, ident := range idents {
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
			key := pair.kind + "\x00" + value
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			if _, err := tx.Exec(ctx, `DELETE FROM identity_claims WHERE kind=$1 AND value=$2`, pair.kind, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func identityConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}
