package tata

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

const (
	bailianVendorName = "阿里云百炼"
	bailianModel      = "deepseek-v4.1-flash-1017"
	// 忙时高档，和 model_prices 的口径一致：只存一档，不区分峰谷。单位是微元。
	bailianInputPerMTok  int64 = 2_000_000
	bailianCachePerMTok  int64 = 40_000
	bailianOutputPerMTok int64 = 8_000_000
)

// 业务空间 ID 会进主机名，只允许字母、数字和连字符。
var bailianWorkspaceID = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// BailianConfig 是配置文件里的百炼 DeepSeek。两个字段都空着时不改现有绑定。
type BailianConfig struct {
	WorkspaceID string
	APIKey      string
	Model       string
}

func (c BailianConfig) Ready() bool {
	return strings.TrimSpace(c.APIKey) != "" && strings.TrimSpace(c.WorkspaceID) != ""
}

func (c BailianConfig) ModelName() string {
	if m := strings.TrimSpace(c.Model); m != "" {
		return m
	}
	return bailianModel
}

func (c BailianConfig) baseURL() (string, error) {
	id := strings.TrimSpace(c.WorkspaceID)
	if !bailianWorkspaceID.MatchString(id) {
		return "", fmt.Errorf("百炼 workspaceId 无效")
	}
	return "https://" + id + ".cn-beijing.maas.aliyuncs.com/compatible-mode/v1", nil
}

// SyncBailian 在密钥和业务空间都填了之后，把本地五个任务绑到百炼 DeepSeek。
// 没填则什么都不改，继续用库里现有的供应商。
func (a *App) SyncBailian(ctx context.Context, cfg BailianConfig) error {
	if !cfg.Ready() {
		return nil
	}
	base, err := cfg.baseURL()
	if err != nil {
		return err
	}
	model := cfg.ModelName()
	enc, err := a.Store.encrypt(strings.TrimSpace(cfg.APIKey))
	if err != nil {
		return err
	}
	timeout := 60
	var id int64
	err = a.Store.QueryRow(ctx, `SELECT id FROM vendors WHERE name=$1 ORDER BY id LIMIT 1`, bailianVendorName).Scan(&id)
	if err != nil {
		err = a.Store.QueryRow(ctx, `INSERT INTO vendors(name, base_url, api_key_enc, models, timeout_sec, enabled)
			VALUES ($1,$2,$3,$4,$5,TRUE) RETURNING id`,
			bailianVendorName, base, enc, mustJSON([]string{model}), timeout).Scan(&id)
	} else {
		_, err = a.Store.Exec(ctx, `UPDATE vendors SET base_url=$1, api_key_enc=$2, models=$3, timeout_sec=$4, enabled=TRUE WHERE id=$5`,
			base, enc, mustJSON([]string{model}), timeout, id)
	}
	if err != nil {
		return err
	}
	_, err = a.Store.Exec(ctx, `INSERT INTO model_prices(vendor_id, model_name, currency, input_per_mtok_minor, cache_hit_per_mtok_minor, output_per_mtok_minor, updated_at)
		VALUES ($1,$2,'CNY',$3,$4,$5,now())
		ON CONFLICT (vendor_id, model_name) DO NOTHING`,
		id, model, bailianInputPerMTok, bailianCachePerMTok, bailianOutputPerMTok)
	if err != nil {
		return err
	}
	return a.applyVendorToAllTasks(ctx, id, []string{model})
}
