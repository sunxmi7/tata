package tata

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

var tasks = []string{"detect", "rewrite", "recommend", "interpret", "tarotist"}

func knownTask(task string) bool {
	for _, t := range tasks {
		if t == task {
			return true
		}
	}
	return false
}

type vendorBody struct {
	Name          string          `json:"name"`
	BaseURL       string          `json:"base_url"`
	APIKey        string          `json:"api_key"`
	Models        []string        `json:"models"`
	ModelThinking map[string]bool `json:"model_thinking"`
	TimeoutSec    *int            `json:"timeout_sec"`
	Enabled       *bool           `json:"enabled"`
}

func (a *App) adminListVendors(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	rows, err := a.Store.Query(r.Context(), `SELECT id, name, base_url, api_key_enc, models, model_thinking, timeout_sec, enabled FROM vendors ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		item, err := scanVendor(rows)
		if err != nil {
			return err
		}
		list = append(list, item)
	}
	writeOK(w, list)
	return nil
}

type vendorScanner interface {
	Scan(dest ...any) error
}

func scanVendor(sc vendorScanner) (map[string]any, error) {
	var id int64
	var name, base, models, thinking string
	var key []byte
	var timeout *int
	var enabled bool
	if err := sc.Scan(&id, &name, &base, &key, &models, &thinking, &timeout, &enabled); err != nil {
		return nil, err
	}
	if strings.TrimSpace(thinking) == "" {
		thinking = "{}"
	}
	return map[string]any{
		"id": id, "name": name, "base_url": base, "api_key_set": len(key) > 0,
		"models": json.RawMessage(models), "model_thinking": json.RawMessage(thinking),
		"timeout_sec": timeout, "enabled": enabled,
	}, nil
}

func (a *App) adminCreateVendor(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req vendorBody
	if err := decode(r, &req); err != nil {
		return err
	}
	enc, enabled, err := a.prepareVendor(req, nil, false)
	if err != nil {
		return err
	}
	var id int64
	err = a.Store.QueryRow(r.Context(), `INSERT INTO vendors(name, base_url, api_key_enc, models, model_thinking, timeout_sec, enabled) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		req.Name, strings.TrimRight(req.BaseURL, "/"), enc, mustJSON(req.Models), mustJSON(normalizeModelThinking(req.BaseURL, req.Models, req.ModelThinking)), req.TimeoutSec, enabled).Scan(&id)
	if err != nil {
		return err
	}
	detail := "创建供应商"
	if req.APIKey != "" {
		detail = "密钥已设置"
	}
	a.Store.audit(r.Context(), act.id, "create", "vendor", fmtID(id), detail)
	if enabled {
		if err := a.applyVendorToAllTasks(r.Context(), id, req.Models); err != nil {
			return err
		}
	}
	writeOK(w, map[string]any{"id": id})
	return nil
}

func (a *App) prepareVendor(req vendorBody, oldKey []byte, wasEnabled bool) ([]byte, bool, error) {
	if req.Name == "" || len(req.Models) == 0 {
		return nil, false, biz("名称和模型必填")
	}
	if err := validBase(req.BaseURL); err != nil {
		return nil, false, err
	}
	enc := oldKey
	if req.APIKey != "" {
		var err error
		enc, err = a.Store.encrypt(req.APIKey)
		if err != nil {
			return nil, false, err
		}
	}
	enabled := wasEnabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if enabled && len(enc) == 0 {
		return nil, false, biz("启用前必须设置密钥")
	}
	return enc, enabled, nil
}

func (a *App) adminUpdateVendor(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var req vendorBody
	if err := decode(r, &req); err != nil {
		return err
	}
	var old []byte
	var was bool
	var oldTimeout *int
	err = a.Store.QueryRow(r.Context(), `SELECT api_key_enc, enabled, timeout_sec FROM vendors WHERE id=$1`, id).Scan(&old, &was, &oldTimeout)
	if err != nil {
		return biz("供应商不存在")
	}
	enc, enabled, err := a.prepareVendor(req, old, was)
	if err != nil {
		return err
	}
	if was && !enabled {
		var n int
		if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM bindings WHERE vendor_id=$1`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return biz("供应商仍被调用绑定引用，先改绑定再停用")
		}
	}
	timeout := oldTimeout
	if req.TimeoutSec != nil {
		timeout = req.TimeoutSec
	}
	_, err = a.Store.Exec(r.Context(), `UPDATE vendors SET name=$1, base_url=$2, api_key_enc=$3, models=$4, model_thinking=$5, timeout_sec=$6, enabled=$7 WHERE id=$8`,
		req.Name, strings.TrimRight(req.BaseURL, "/"), enc, mustJSON(req.Models), mustJSON(normalizeModelThinking(req.BaseURL, req.Models, req.ModelThinking)), timeout, enabled, id)
	if err != nil {
		return err
	}
	detail := "更新供应商"
	if req.APIKey != "" {
		detail = "密钥已更新"
	}
	a.Store.audit(r.Context(), act.id, "update", "vendor", fmtID(id), detail)
	if enabled {
		if err := a.applyVendorToAllTasks(r.Context(), id, req.Models); err != nil {
			return err
		}
	}
	writeOK(w, true)
	return nil
}

// normalizeModelThinking 只保留百炼地址上、且仍在模型列表里的开启项。其余视为关闭。
func normalizeModelThinking(baseURL string, models []string, raw map[string]bool) map[string]bool {
	out := map[string]bool{}
	if !isBailianBase(baseURL) {
		return out
	}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model != "" && raw[model] {
			out[model] = true
		}
	}
	return out
}

func (a *App) applyVendorToAllTasks(ctx context.Context, vendorID int64, models []string) error {
	model := ""
	for _, item := range models {
		if s := strings.TrimSpace(item); s != "" {
			model = s
			break
		}
	}
	if vendorID <= 0 || model == "" {
		return nil
	}
	for _, task := range tasks {
		if _, err := a.Store.Exec(ctx, `INSERT INTO bindings(task, vendor_id, model, updated_at) VALUES ($1,$2,$3,now())
			ON CONFLICT (task) DO UPDATE SET vendor_id=EXCLUDED.vendor_id, model=EXCLUDED.model, updated_at=now()`,
			task, vendorID, model); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) adminDeleteVendor(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var n int
	if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM bindings WHERE vendor_id=$1`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return biz("供应商仍被调用绑定引用，只能停用")
	}
	tag, err := a.Store.Exec(r.Context(), `DELETE FROM vendors WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("供应商不存在")
	}
	a.Store.audit(r.Context(), act.id, "delete", "vendor", fmtID(id), "")
	writeOK(w, true)
	return nil
}

func (a *App) adminProbeVendor(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var name, base, models, thinking string
	var key []byte
	var timeout *int
	var enabled bool
	err = a.Store.QueryRow(r.Context(), `SELECT name, base_url, api_key_enc, models, model_thinking, timeout_sec, enabled FROM vendors WHERE id=$1`, id).Scan(&name, &base, &key, &models, &thinking, &timeout, &enabled)
	if err != nil {
		return biz("供应商不存在")
	}
	if !enabled {
		return biz("供应商未启用")
	}
	plain, err := a.Store.decrypt(key)
	if err != nil {
		return biz("密钥无法读取")
	}
	var modelList []string
	_ = json.Unmarshal([]byte(models), &modelList)
	if len(modelList) == 0 {
		return biz("没有模型")
	}
	if _, err := a.einoChat(mergeAIBill(r.Context(), aiBill{Kind: "probe", Vendor: name, VendorID: id}), base, plain, modelList[0], timeout, modelThinkingOn(thinking, modelList[0]), "连通性探测", "ping"); err != nil {
		return biz("连通性探测失败")
	}
	a.Store.audit(r.Context(), act.id, "probe", "vendor", fmtID(id), name)
	writeOK(w, map[string]any{"ok": true})
	return nil
}

func (a *App) adminListBindings(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	rows, err := a.Store.Query(r.Context(), `SELECT task, vendor_id, model FROM bindings`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := map[string]map[string]any{}
	for rows.Next() {
		var task, model string
		var vid int64
		if err := rows.Scan(&task, &vid, &model); err != nil {
			return err
		}
		found[task] = map[string]any{"task": task, "vendor_id": vid, "model": model}
	}
	list := []map[string]any{}
	for _, task := range tasks {
		if item, ok := found[task]; ok {
			list = append(list, item)
			continue
		}
		list = append(list, map[string]any{"task": task, "vendor_id": nil, "model": ""})
	}
	writeOK(w, list)
	return nil
}

func (a *App) adminPutBinding(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	task := r.PathValue("task")
	if !knownTask(task) {
		return biz("未知调用")
	}
	var req struct {
		VendorID int64  `json:"vendor_id"`
		Model    string `json:"model"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	var models string
	var enabled bool
	err = a.Store.QueryRow(r.Context(), `SELECT models, enabled FROM vendors WHERE id=$1`, req.VendorID).Scan(&models, &enabled)
	if err != nil || !enabled {
		return biz("供应商不存在或未启用")
	}
	var modelList []string
	_ = json.Unmarshal([]byte(models), &modelList)
	ok := false
	for _, m := range modelList {
		if m == req.Model {
			ok = true
		}
	}
	if !ok {
		return biz("模型不属于该供应商")
	}
	_, err = a.Store.Exec(r.Context(), `INSERT INTO bindings(task, vendor_id, model, updated_at) VALUES ($1,$2,$3,now())
		ON CONFLICT (task) DO UPDATE SET vendor_id=EXCLUDED.vendor_id, model=EXCLUDED.model, updated_at=now()`,
		task, req.VendorID, req.Model)
	if err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "bind", "binding", task, req.Model)
	writeOK(w, true)
	return nil
}

type modelPriceBody struct {
	ModelName            string `json:"model_name"`
	Currency             string `json:"currency"`
	InputPerMtokMinor    *int64 `json:"input_per_mtok_minor"`
	CacheHitPerMtokMinor *int64 `json:"cache_hit_per_mtok_minor"`
	OutputPerMtokMinor   *int64 `json:"output_per_mtok_minor"`
}

func (a *App) adminGetVendorPrices(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var modelsJSON string
	err = a.Store.QueryRow(r.Context(), `SELECT models FROM vendors WHERE id=$1`, id).Scan(&modelsJSON)
	if err != nil {
		return biz("供应商不存在")
	}
	var models []string
	_ = json.Unmarshal([]byte(modelsJSON), &models)
	rows, err := a.Store.Query(r.Context(), `SELECT model_name, currency, input_per_mtok_minor, cache_hit_per_mtok_minor, output_per_mtok_minor, updated_at
		FROM model_prices WHERE vendor_id=$1`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	byModel := map[string]map[string]any{}
	for rows.Next() {
		var name, currency string
		var input, output int64
		var cache *int64
		var updated time.Time
		if err := rows.Scan(&name, &currency, &input, &cache, &output, &updated); err != nil {
			return err
		}
		item := map[string]any{
			"model_name": name, "currency": currency,
			"input_per_mtok_minor": input, "output_per_mtok_minor": output,
			"updated_at": updated,
		}
		if cache != nil {
			item["cache_hit_per_mtok_minor"] = *cache
		} else {
			item["cache_hit_per_mtok_minor"] = nil
		}
		byModel[name] = item
	}
	if err := rows.Err(); err != nil {
		return err
	}
	list := make([]map[string]any, 0, len(models))
	for _, name := range models {
		if item, ok := byModel[name]; ok {
			list = append(list, item)
			continue
		}
		list = append(list, map[string]any{
			"model_name": name, "currency": "CNY",
			"input_per_mtok_minor": nil, "cache_hit_per_mtok_minor": nil, "output_per_mtok_minor": nil,
			"updated_at": nil,
		})
	}
	writeOK(w, list)
	return nil
}

func (a *App) adminPutVendorPrices(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var modelsJSON string
	err = a.Store.QueryRow(r.Context(), `SELECT models FROM vendors WHERE id=$1`, id).Scan(&modelsJSON)
	if err != nil {
		return biz("供应商不存在")
	}
	var models []string
	_ = json.Unmarshal([]byte(modelsJSON), &models)
	allowed := map[string]bool{}
	for _, m := range models {
		allowed[m] = true
	}
	var req struct {
		Prices []modelPriceBody `json:"prices"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if len(req.Prices) == 0 {
		return biz("单价列表不能为空")
	}
	seen := map[string]bool{}
	for _, item := range req.Prices {
		name := strings.TrimSpace(item.ModelName)
		if name == "" {
			return biz("模型名必填")
		}
		if !allowed[name] {
			return biz("模型不属于该供应商")
		}
		if seen[name] {
			return biz("模型单价重复")
		}
		seen[name] = true
		if item.InputPerMtokMinor == nil || item.OutputPerMtokMinor == nil {
			return biz("输入价和输出价必填")
		}
		if *item.InputPerMtokMinor < 0 || *item.OutputPerMtokMinor < 0 {
			return biz("单价不能为负")
		}
		if item.CacheHitPerMtokMinor != nil && *item.CacheHitPerMtokMinor < 0 {
			return biz("单价不能为负")
		}
		currency := strings.TrimSpace(item.Currency)
		if currency == "" {
			currency = "CNY"
		}
		_, err = a.Store.Exec(r.Context(), `INSERT INTO model_prices(vendor_id, model_name, currency, input_per_mtok_minor, cache_hit_per_mtok_minor, output_per_mtok_minor, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,now())
			ON CONFLICT (vendor_id, model_name) DO UPDATE SET
				currency=EXCLUDED.currency,
				input_per_mtok_minor=EXCLUDED.input_per_mtok_minor,
				cache_hit_per_mtok_minor=EXCLUDED.cache_hit_per_mtok_minor,
				output_per_mtok_minor=EXCLUDED.output_per_mtok_minor,
				updated_at=now()`,
			id, name, currency, *item.InputPerMtokMinor, item.CacheHitPerMtokMinor, *item.OutputPerMtokMinor)
		if err != nil {
			return err
		}
	}
	a.Store.audit(r.Context(), act.id, "update", "model_prices", fmtID(id), "更新模型单价")
	writeOK(w, true)
	return nil
}
