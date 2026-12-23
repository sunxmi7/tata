package tata

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

const contactWechatQRKey = "contact.wechat_qr"

func (a *App) contactWechatQR(ctx context.Context) (string, error) {
	var value string
	err := a.Store.QueryRow(ctx, `SELECT value FROM app_config WHERE key=$1`, contactWechatQRKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (a *App) appContact(w http.ResponseWriter, r *http.Request) error {
	raw, err := a.contactWechatQR(r.Context())
	if err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"wechat_qr_url": emptyAsNil(absoluteAssetURL(r, raw)),
	})
	return nil
}

func (a *App) copyContact(w http.ResponseWriter, r *http.Request) error {
	raw, err := a.contactWechatQR(r.Context())
	if err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"kind":          "contact",
		"wechat_qr_url": emptyAsNil(absoluteAssetURL(r, raw)),
	})
	return nil
}

func (a *App) putCopyContact(r *http.Request, operatorID int64) error {
	var req struct {
		WechatQRURL *string `json:"wechat_qr_url"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.WechatQRURL == nil {
		return biz("请填写微信二维码")
	}
	stored, err := normalizeContactQR(*req.WechatQRURL)
	if err != nil {
		return err
	}
	if err := a.Store.putConfig(r.Context(), contactWechatQRKey, stored); err != nil {
		return err
	}
	a.Store.audit(r.Context(), operatorID, "update", "copy", "contact", stored)
	return nil
}

// normalizeContactQR 接受空串（清空）、/uploads/...，或 http(s) 地址。
// 指向本服务 /uploads/ 的绝对地址只存路径，避免把管理端主机名写进配置。
func normalizeContactQR(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if err := optionalAssetURL(raw); err != nil {
		return "", err
	}
	if raw == "" || strings.HasPrefix(raw, "/uploads/") {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err == nil && strings.HasPrefix(u.Path, "/uploads/") && validUploadPath(strings.TrimPrefix(u.Path, "/uploads/")) {
		return u.Path, nil
	}
	return raw, nil
}
