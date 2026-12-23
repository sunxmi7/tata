package tata

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	mrand "math/rand"
	"net/http"
	"net/mail"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	shellContentMax   = 500
	redeemReason      = "redeem"
	notifDefaultTime  = "08:00"
	uploadMaxBytes    = 10 << 20
	uploadNamePattern = 32
)

var feedbackCategories = map[string]bool{
	"使用问题": true,
	"内容建议": true,
	"其他":   true,
}

func (a *App) appExploreTopics(w http.ResponseWriter, r *http.Request) error {
	themeKey := strings.TrimSpace(r.URL.Query().Get("theme_key"))
	q := `SELECT id, name, description, card_count, short_sentence, theme_key, theme_title, theme_subtitle, positions, quick_questions
		FROM spreads WHERE enabled=true AND theme_key<>''`
	args := []any{}
	if themeKey != "" {
		q += ` AND theme_key=$1`
		args = append(args, themeKey)
	}
	q += ` ORDER BY sort_order, id`
	rows, err := a.Store.Query(r.Context(), q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type theme struct {
		Key, Title, Subtitle string
		Spreads              []map[string]any
	}
	order := []string{}
	themes := map[string]*theme{}
	for rows.Next() {
		var id int64
		var name, desc, short, key, title, subtitle, positions, questions string
		var count int
		if err := rows.Scan(&id, &name, &desc, &count, &short, &key, &title, &subtitle, &positions, &questions); err != nil {
			return err
		}
		item, ok := themes[key]
		if !ok {
			item = &theme{Key: key, Title: title, Subtitle: subtitle, Spreads: []map[string]any{}}
			themes[key] = item
			order = append(order, key)
		}
		item.Spreads = append(item.Spreads, map[string]any{
			"id": id, "name": T(r.Context(), name), "card_count": count,
			"short_sentence": T(r.Context(), short), "description": T(r.Context(), desc),
			"positions": localizeJSONFields(r.Context(), json.RawMessage(positions), "name", "meaning"), "quick_questions": localizeJSONStrings(r.Context(), sampleQuickQuestions(questions, 4)),
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if themeKey != "" {
		item := themes[themeKey]
		if item == nil || len(item.Spreads) == 0 {
			return biz("探索主题不存在")
		}
		writeOK(w, map[string]any{
			"theme_key": item.Key, "title": T(r.Context(), item.Title), "subtitle": T(r.Context(), item.Subtitle),
			"spreads": item.Spreads,
		})
		return nil
	}
	out := make([]map[string]any, 0, len(order))
	for _, key := range order {
		item := themes[key]
		out = append(out, map[string]any{
			"theme_key": item.Key, "title": T(r.Context(), item.Title), "subtitle": T(r.Context(), item.Subtitle),
		})
	}
	writeOK(w, map[string]any{"themes": out})
	return nil
}

// sampleQuickQuestions shows four questions from the spread bank on each request.
// Shorter banks are returned whole, in their stored order.
func sampleQuickQuestions(raw string, n int) json.RawMessage {
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil || n <= 0 || len(items) <= n {
		if json.Valid([]byte(raw)) {
			return json.RawMessage(raw)
		}
		return json.RawMessage(`[]`)
	}
	mrand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	b, err := json.Marshal(items[:n])
	if err != nil {
		return json.RawMessage(raw)
	}
	return b
}

func (a *App) appRedeem(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能兑换")
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	rawCode := strings.TrimSpace(req.Code)
	if looksLikeInviteCode(rawCode) {
		if err := a.applyInvite(r.Context(), uid, rawCode, "code"); err != nil {
			return err
		}
		remaining, err := inviteBalance(r.Context(), a.Store, uid)
		if err != nil {
			return err
		}
		writeOK(w, map[string]any{
			"code": rawCode, "kind": "invite", "benefit_name": "邀请奖励", "amount": a.inviteRewardAmount(),
			"unit": "count", "display_label": T(r.Context(), "次"),
			"invite_remaining": remaining,
		})
		return nil
	}
	code := strings.ToUpper(rawCode)
	if code == "" || utf8.RuneCountInString(code) > 64 {
		return biz("兑换码无效")
	}
	tx, err := a.Store.Begin(r.Context())
	if err != nil {
		return err
	}
	defer tx.Rollback(r.Context())
	if err := lockGrantUser(r.Context(), tx, uid); err != nil {
		return err
	}
	member, err := hasActiveMembership(r.Context(), tx, uid)
	if err != nil {
		return err
	}
	if member {
		review, rerr := isReviewUser(r.Context(), tx, uid)
		if rerr != nil {
			return rerr
		}
		if !review {
			return biz("会员结束后可使用兑换码")
		}
	}
	var codeID int64
	var kind, benefit, skuCode, addon string
	var amount int
	var max sql.NullInt64
	var enabled bool
	var expires sql.NullTime
	err = tx.QueryRow(r.Context(), `SELECT id, kind, amount, benefit_name, sku_code, addon_deck_code, max_redemptions, enabled, expires_at
		FROM redeem_codes WHERE code=$1 FOR UPDATE`, code).Scan(&codeID, &kind, &amount, &benefit, &skuCode, &addon, &max, &enabled, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return biz("兑换码无效")
	}
	if err != nil {
		return err
	}
	if !enabled {
		return biz("兑换码无效")
	}
	if expires.Valid && !expires.Time.After(time.Now()) {
		return biz("兑换码已过期")
	}
	var usedByUser int
	if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM redeem_redemptions WHERE code_id=$1 AND user_id=$2`, codeID, uid).Scan(&usedByUser); err != nil {
		return err
	}
	if usedByUser > 0 {
		return biz("兑换码已使用")
	}
	if max.Valid {
		var used int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM redeem_redemptions WHERE code_id=$1`, codeID).Scan(&used); err != nil {
			return err
		}
		if used >= int(max.Int64) {
			return biz("兑换码已使用")
		}
	}
	now := time.Now().UTC()
	out := map[string]any{
		"code": code, "benefit_name": benefit, "kind": kind,
	}
	var ledgerID any
	if skuCode != "" {
		sku, err := loadRedeemSKU(r.Context(), tx, skuCode)
		if err != nil {
			return err
		}
		if err := validateRedeemSKU(sku, addon); err != nil {
			return err
		}
		extra, lid, err := fulfillRedeemSKU(r.Context(), tx, uid, codeID, sku, addon)
		if err != nil {
			return err
		}
		for k, v := range extra {
			out[k] = v
		}
		if lid != nil {
			ledgerID = *lid
		}
	} else if kind == redeemKindTrial {
		if amount <= 0 {
			return biz("兑换码无效")
		}
		end := now.Add(trialMembershipDuration)
		if err := insertTrialMembership(r.Context(), tx, uid, now, end); err != nil {
			return err
		}
		id, err := creditRedeemQuota(r.Context(), tx, uid, amount, codeID)
		if err != nil {
			return err
		}
		ledgerID = id
		out["amount"] = amount
		out["unit"] = "quota"
		out["kind"] = redeemKindTrial
		out["expires_at"] = end
	} else {
		if kind != redeemKindBare || amount <= 0 {
			return biz("兑换码无效")
		}
		id, err := creditRedeemQuota(r.Context(), tx, uid, amount, codeID)
		if err != nil {
			return err
		}
		ledgerID = id
		out["amount"] = amount
		out["unit"] = "quota"
		out["kind"] = redeemKindBare
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO redeem_redemptions(code_id, user_id, quota_ledger_id, created_at)
		VALUES ($1,$2,$3,$4)`, codeID, uid, ledgerID, now); err != nil {
		return err
	}
	if err := tx.Commit(r.Context()); err != nil {
		return err
	}
	quota, _ := loadQuotaBalance(r.Context(), a.Store, uid)
	out["display_label"] = T(r.Context(), displayLabelQuota)
	out["quota_remaining"] = quota
	out["balance"] = quota
	if _, ok := out["unit"]; !ok && out["kind"] == redeemKindBare {
		out["unit"] = "quota"
	}
	writeOK(w, out)
	return nil
}

func creditRedeemQuota(ctx context.Context, tx Tx, uid int64, amount int, codeID int64) (int64, error) {
	txn := "redeem:" + fmtID(codeID) + ":" + fmtID(uid)
	if _, err := creditQuota(ctx, tx, uid, amount, nil, txn, redeemReason); err != nil {
		return 0, err
	}
	var ledgerID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM quota_ledger WHERE user_id=$1 AND store_transaction_id=$2 ORDER BY id DESC LIMIT 1`, uid, txn).Scan(&ledgerID); err != nil {
		return 0, err
	}
	return ledgerID, nil
}

func (a *App) appWalletLedger(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能查看余额流水")
	}
	quota, err := loadQuotaBalance(r.Context(), a.Store, uid)
	if err != nil {
		return err
	}
	rows, err := a.Store.Query(r.Context(), `SELECT created_at, reason, delta, balance_after, bucket
		FROM quota_ledger WHERE user_id=$1 ORDER BY id DESC LIMIT 100`, uid)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var created time.Time
		var reason, bucket string
		var amount, balance int
		if err := rows.Scan(&created, &reason, &amount, &balance, &bucket); err != nil {
			return err
		}
		items = append(items, map[string]any{
			"time": created, "type": reason, "amount": amount, "balance": balance,
			"note": T(r.Context(), ledgerNote(reason)), "bucket": bucket,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"items": items, "display_label": T(r.Context(), displayLabelQuota), "unit": "quota",
		"quota_remaining": quota, "balance": quota,
	})
	return nil
}

func ledgerNote(reason string) string {
	switch reason {
	case "iap_pack_grant", "iap_restore_pack_grant":
		return "充值入账"
	case "iap_period_refresh", "iap_restore_period_refresh":
		return "会员额度刷新"
	case "quota_spend":
		return "占卜消耗"
	case grantReason:
		return "人工补发"
	case redeemReason:
		return "兑换码"
	default:
		return reason
	}
}

func (a *App) appUploads(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能上传")
	}
	return a.writeUpload(w, r, true)
}

func (a *App) adminUploads(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, true); err != nil {
		return err
	}
	return a.writeUpload(w, r, false)
}

func (a *App) writeUpload(w http.ResponseWriter, r *http.Request, app bool) error {
	// 头像走 App 上传且 folder 缺省或 misc，不设大小上限。其余目录和管理端仍是 10MB。
	maxBytes := uploadMaxBytes
	if app && avatarUploadQuery(r) {
		maxBytes = 0
	}
	filename, contentType, data, err := readUpload(r, maxBytes)
	if err != nil {
		return err
	}
	ext, err := uploadExt(filename, contentType)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return biz("请选择图片")
	}
	folder, err := parseUploadFolder(r)
	if err != nil {
		return err
	}
	if (folder != "misc" || !app) && len(data) > uploadMaxBytes {
		return biz("图片过大")
	}
	name, err := randomHex(16)
	if err != nil {
		return err
	}
	stored := folder + "/" + name + ext
	url, err := a.Upload.Save(r, stored, data, contentType)
	if err != nil {
		return err
	}
	writeOK(w, map[string]any{"url": url})
	return nil
}

func (a *App) serveUpload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == defaultCardThumbnailName {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(defaultCardPNG)
		return
	}
	if name == defaultAvatarName {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(defaultAvatarPNG)
		return
	}
	if !validUploadPath(name) {
		http.NotFound(w, r)
		return
	}
	if protectedCardAssetPath("/uploads/" + name) {
		if !cardAssetAuthorized(r, name) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "private, max-age=300")
	}
	http.ServeFile(w, r, filepath.Join(a.uploadDir(), filepath.FromSlash(name)))
}

func (a *App) uploadDir() string {
	return a.Upload.localDir()
}

func avatarUploadQuery(r *http.Request) bool {
	raw := strings.TrimSpace(r.URL.Query().Get("folder"))
	return raw == "" || raw == "misc"
}

func readUpload(r *http.Request, maxBytes int) (filename, contentType string, data []byte, err error) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		mem := int64(uploadMaxBytes)
		if maxBytes <= 0 {
			mem = 32 << 20
		}
		if err := r.ParseMultipartForm(mem); err != nil {
			return "", "", nil, biz("文件过大或格式不正确")
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			return "", "", nil, biz("请选择图片")
		}
		defer f.Close()
		var raw []byte
		if maxBytes <= 0 {
			raw, err = io.ReadAll(f)
		} else {
			raw, err = io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
		}
		if err != nil {
			return "", "", nil, biz("读取图片失败")
		}
		return hdr.Filename, hdr.Header.Get("Content-Type"), raw, nil
	}
	var req struct {
		Filename      string `json:"filename"`
		ContentType   string `json:"content_type"`
		ContentBase64 string `json:"content_base64"`
	}
	if err := decode(r, &req); err != nil {
		return "", "", nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.ContentBase64))
	if err != nil {
		return "", "", nil, biz("图片内容不正确")
	}
	return req.Filename, req.ContentType, raw, nil
}

func uploadExt(filename, contentType string) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return ext, nil
	}
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/jpeg":
		return ".jpg", nil
	case "image/png":
		return ".png", nil
	case "image/webp":
		return ".webp", nil
	case "image/gif":
		return ".gif", nil
	}
	return "", biz("只支持 jpg、png、webp、gif")
}

var uploadFolders = map[string]bool{
	"spreads":  true,
	"decks":    true,
	"cards":    true,
	"feedback": true,
	"misc":     true,
	"custom":   true,
}

func parseUploadFolder(r *http.Request) (string, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("folder"))
	if raw == "" {
		raw = strings.TrimSpace(r.FormValue("folder"))
	}
	if raw == "" {
		return "misc", nil
	}
	if !uploadFolders[raw] {
		return "", biz("上传目录不正确")
	}
	return raw, nil
}

func validUploadPath(name string) bool {
	if name == defaultCardThumbnailName || name == defaultAvatarName {
		return true
	}
	folder, file, ok := strings.Cut(name, "/")
	if !ok || strings.Contains(file, "/") || !uploadFolders[folder] {
		return false
	}
	if folder == "cards" && seedCardFile(file) {
		return true
	}
	return validUploadName(file)
}

func seedCardFile(name string) bool {
	if !strings.HasPrefix(name, "rider_waite_tarot_") || !strings.HasSuffix(name, ".jpg") {
		return false
	}
	if strings.Contains(name, "..") {
		return false
	}
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validUploadName(name string) bool {
	if strings.Contains(name, "/") || strings.Contains(name, "..") {
		return false
	}
	dot := strings.LastIndex(name, ".")
	if dot != uploadNamePattern {
		return false
	}
	hexPart := name[:dot]
	if len(hexPart) != uploadNamePattern {
		return false
	}
	for _, c := range hexPart {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	switch name[dot:] {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return true
	}
	return false
}

func forwardedFirst(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

// assetPublicBase 是图片的公网根，例如 https://prod.tarot.himoou.com。
// 反代若把 Host 改成 127.0.0.1，请求地址不能拿来给浏览器当图片地址。
var assetPublicBase string

func SetAssetPublicBase(base string) {
	assetPublicBase = strings.TrimRight(strings.TrimSpace(base), "/")
}

func requestBaseURL(r *http.Request) string {
	scheme := "http"
	host := ""
	if r != nil {
		if r.TLS != nil {
			scheme = "https"
		}
		if proto := forwardedFirst(r.Header.Get("X-Forwarded-Proto")); proto != "" {
			scheme = proto
		}
		host = forwardedFirst(r.Header.Get("X-Forwarded-Host"))
		if host == "" {
			host = strings.TrimSpace(r.Host)
		}
	}
	if host == "" {
		host = "127.0.0.1:8080"
	}
	return scheme + "://" + host
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

func assetBaseURL(r *http.Request) string {
	base := requestBaseURL(r)
	if assetPublicBase == "" {
		return base
	}
	u, err := url.Parse(base)
	if err != nil || !isLoopbackHost(u.Hostname()) {
		return base
	}
	return assetPublicBase
}

func rewriteLoopbackAsset(raw string) string {
	if assetPublicBase == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !isLoopbackHost(u.Hostname()) {
		return raw
	}
	base, err := url.Parse(assetPublicBase)
	if err != nil || base.Host == "" {
		return raw
	}
	u.Scheme = base.Scheme
	u.Host = base.Host
	return u.String()
}

// absoluteAssetURL 把 /uploads/... 拼成当前请求的完整地址；已经是 http(s) 的 CDN 地址原样返回。
// 库里如果已经存了 http://127.0.0.1/...，且配置了公网根，读出来时改写成公网地址。
// 牌背和牌面再附上短时签名。
func absoluteAssetURL(r *http.Request, raw string) string {
	return signCardAssetURL(joinAssetURL(r, raw))
}

func joinAssetURL(r *http.Request, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return rewriteLoopbackAsset(raw)
	}
	if r == nil {
		return raw
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return assetBaseURL(r) + raw
}

func absoluteAssetAny(r *http.Request, v any) any {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return v
	}
	return absoluteAssetURL(r, s)
}

func publicAssetURL(r *http.Request, name string) string {
	name = strings.TrimSpace(strings.TrimPrefix(name, "/"))
	if strings.HasPrefix(name, "uploads/") {
		return absoluteAssetURL(r, "/"+name)
	}
	return absoluteAssetURL(r, "/uploads/"+name)
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (a *App) appWishlist(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能提交心愿")
	}
	var req struct {
		Content  string   `json:"content"`
		ImageURL string   `json:"image_url"`
		Images   []string `json:"images"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return biz("请填写心愿内容")
	}
	if runeLen(content) > shellContentMax {
		return biz("内容不能超过 500 字")
	}
	imageURL, err := firstImageURL(req.ImageURL, req.Images)
	if err != nil {
		return err
	}
	var id int64
	if err := a.Store.QueryRow(r.Context(), `INSERT INTO wishlists(user_id, content, image_url) VALUES ($1,$2,$3) RETURNING id`,
		uid, content, imageURL).Scan(&id); err != nil {
		return err
	}
	writeOK(w, map[string]any{"id": id, "message": T(r.Context(), "心愿已提交")})
	return nil
}

func (a *App) appFeedback(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能提交反馈")
	}
	var req struct {
		Category string   `json:"category"`
		Content  string   `json:"content"`
		ImageURL string   `json:"image_url"`
		Images   []string `json:"images"`
		Email    string   `json:"email"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if !feedbackCategories[strings.TrimSpace(req.Category)] {
		return biz("反馈分类不正确")
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return biz("请填写反馈内容")
	}
	if runeLen(content) > shellContentMax {
		return biz("内容不能超过 500 字")
	}
	email := strings.TrimSpace(req.Email)
	if email != "" && !validOptionalEmail(email) {
		return biz("邮箱格式不正确")
	}
	imageURL, err := firstImageURL(req.ImageURL, req.Images)
	if err != nil {
		return err
	}
	var id int64
	if err := a.Store.QueryRow(r.Context(), `INSERT INTO feedback(user_id, category, content, image_url, email) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		uid, strings.TrimSpace(req.Category), content, imageURL, email).Scan(&id); err != nil {
		return err
	}
	writeOK(w, map[string]any{"id": id, "message": T(r.Context(), "反馈已提交")})
	return nil
}

func (a *App) appGetNotificationPrefs(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能查看通知设置")
	}
	view, err := loadNotificationPrefs(r.Context(), a.Store, uid)
	if err != nil {
		return err
	}
	writeOK(w, view)
	return nil
}

func (a *App) appPutNotificationPrefs(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	if uid == 0 {
		return biz("登录后才能保存通知设置")
	}
	var req struct {
		DailyDrawEnabled    *bool  `json:"daily_draw_enabled"`
		DailyDrawTime       string `json:"daily_draw_time"`
		TomorrowDrawEnabled *bool  `json:"tomorrow_draw_enabled"`
		TomorrowDrawTime    string `json:"tomorrow_draw_time"`
		MessagesEnabled     *bool  `json:"messages_enabled"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	cur, err := loadNotificationPrefs(r.Context(), a.Store, uid)
	if err != nil {
		return err
	}
	dailyOn := cur["daily_draw_enabled"].(bool)
	tomorrowOn := cur["tomorrow_draw_enabled"].(bool)
	messagesOn := cur["messages_enabled"].(bool)
	dailyTime := cur["daily_draw_time"].(string)
	tomorrowTime := cur["tomorrow_draw_time"].(string)
	if req.DailyDrawEnabled != nil {
		dailyOn = *req.DailyDrawEnabled
	}
	if req.TomorrowDrawEnabled != nil {
		tomorrowOn = *req.TomorrowDrawEnabled
	}
	if req.MessagesEnabled != nil {
		messagesOn = *req.MessagesEnabled
	}
	if req.DailyDrawTime != "" {
		if err := validClock(req.DailyDrawTime); err != nil {
			return err
		}
		dailyTime = req.DailyDrawTime
	}
	if req.TomorrowDrawTime != "" {
		if err := validClock(req.TomorrowDrawTime); err != nil {
			return err
		}
		tomorrowTime = req.TomorrowDrawTime
	}
	if _, err := a.Store.Exec(r.Context(), `INSERT INTO notification_preferences(user_id, daily_draw_enabled, daily_draw_time, tomorrow_draw_enabled, tomorrow_draw_time, messages_enabled, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())
		ON CONFLICT (user_id) DO UPDATE SET
			daily_draw_enabled=EXCLUDED.daily_draw_enabled,
			daily_draw_time=EXCLUDED.daily_draw_time,
			tomorrow_draw_enabled=EXCLUDED.tomorrow_draw_enabled,
			tomorrow_draw_time=EXCLUDED.tomorrow_draw_time,
			messages_enabled=EXCLUDED.messages_enabled,
			updated_at=now()`,
		uid, dailyOn, dailyTime, tomorrowOn, tomorrowTime, messagesOn); err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"daily_draw_enabled": dailyOn, "daily_draw_time": dailyTime,
		"tomorrow_draw_enabled": tomorrowOn, "tomorrow_draw_time": tomorrowTime,
		"messages_enabled": messagesOn,
	})
	return nil
}

func loadNotificationPrefs(ctx context.Context, q rowQuery, uid int64) (map[string]any, error) {
	var dailyOn, tomorrowOn, messagesOn bool
	var dailyTime, tomorrowTime string
	err := q.QueryRow(ctx, `SELECT daily_draw_enabled, daily_draw_time, tomorrow_draw_enabled, tomorrow_draw_time, messages_enabled
		FROM notification_preferences WHERE user_id=$1`, uid).Scan(&dailyOn, &dailyTime, &tomorrowOn, &tomorrowTime, &messagesOn)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{
			"daily_draw_enabled": false, "daily_draw_time": notifDefaultTime,
			"tomorrow_draw_enabled": false, "tomorrow_draw_time": notifDefaultTime,
			"messages_enabled": true,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"daily_draw_enabled": dailyOn, "daily_draw_time": dailyTime,
		"tomorrow_draw_enabled": tomorrowOn, "tomorrow_draw_time": tomorrowTime,
		"messages_enabled": messagesOn,
	}, nil
}

func validClock(raw string) error {
	if _, err := time.Parse("15:04", strings.TrimSpace(raw)); err != nil {
		return biz("时间格式应为 HH:MM")
	}
	return nil
}

func firstImageURL(single string, images []string) (string, error) {
	candidates := []string{strings.TrimSpace(single)}
	for _, img := range images {
		candidates = append(candidates, strings.TrimSpace(img))
	}
	picked := ""
	for _, img := range candidates {
		if img == "" {
			continue
		}
		if picked == "" {
			picked = img
		}
		if err := optionalAssetURL(img); err != nil {
			return "", err
		}
	}
	return picked, nil
}

func optionalPageName(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if utf8.RuneCountInString(raw) > 128 || strings.Contains(raw, "://") || strings.HasPrefix(strings.ToLower(raw), "http") {
		return biz("页面名不正确")
	}
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_' || r == '-' || r == '.' || r == '/':
		default:
			return biz("页面名不正确")
		}
	}
	return nil
}

func optionalCampaignCopy(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if utf8.RuneCountInString(raw) > 200 {
		return "", biz("文案过长")
	}
	return raw, nil
}

type campaignJump struct {
	jumpType    string
	webURL      string
	iosPage     string
	androidPage string
}

func normalizeCampaignJump(jumpType, web, iosPage, androidPage string) (campaignJump, error) {
	jumpType = strings.TrimSpace(jumpType)
	if jumpType == "" {
		jumpType = "web_link"
	}
	if jumpType != "web_link" && jumpType != "app_page" {
		return campaignJump{}, biz("跳转类型不正确")
	}
	if jumpType == "web_link" {
		web = strings.TrimSpace(web)
		if err := optionalLinkURL(web); err != nil {
			return campaignJump{}, err
		}
		return campaignJump{jumpType: jumpType, webURL: web}, nil
	}
	iosPage = strings.TrimSpace(iosPage)
	androidPage = strings.TrimSpace(androidPage)
	if err := optionalPageName(iosPage); err != nil {
		return campaignJump{}, err
	}
	if err := optionalPageName(androidPage); err != nil {
		return campaignJump{}, err
	}
	return campaignJump{jumpType: jumpType, iosPage: iosPage, androidPage: androidPage}, nil
}

func normalizePlacement(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "home_popup", nil
	}
	if raw != "home_popup" && raw != "participation_slot" {
		return "", biz("活动类型不正确")
	}
	return raw, nil
}

func appJumpFields(jump campaignJump) map[string]any {
	out := map[string]any{
		"jump_type": jump.jumpType, "web_url": nil, "ios_page": nil, "android_page": nil,
	}
	if jump.jumpType == "app_page" {
		out["ios_page"] = emptyAsNil(jump.iosPage)
		out["android_page"] = emptyAsNil(jump.androidPage)
		return out
	}
	out["web_url"] = emptyAsNil(jump.webURL)
	return out
}

func optionalLinkURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if utf8.RuneCountInString(raw) > 1024 {
		return biz("跳转链接过长")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return biz("跳转链接不正确")
	}
	return nil
}

func optionalAssetURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if utf8.RuneCountInString(raw) > 1024 {
		return biz("图片地址过长")
	}
	if strings.HasPrefix(raw, "/uploads/") && validUploadPath(strings.TrimPrefix(raw, "/uploads/")) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return biz("图片地址不正确")
	}
	return nil
}

func validOptionalEmail(raw string) bool {
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(addr.Address, raw)
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func emptyAsNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func accountDisplay(email string, wechat, apple *string) string {
	if strings.TrimSpace(email) != "" {
		return maskEmail(email)
	}
	if wechat != nil && *wechat != "" {
		return "微信已绑定"
	}
	if apple != nil && *apple != "" {
		return "Apple 已绑定"
	}
	return ""
}

const publicIDAlphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ123456789"

func (a *App) ensurePublicID(ctx context.Context, uid int64, current string) (string, error) {
	if strings.TrimSpace(current) != "" {
		return current, nil
	}
	for i := 0; i < 8; i++ {
		id, err := randomPublicID()
		if err != nil {
			return "", err
		}
		tag, err := a.Store.Exec(ctx, `UPDATE app_users SET public_id=$1 WHERE id=$2 AND (public_id IS NULL OR public_id='')`, id, uid)
		if err != nil {
			if strings.Contains(err.Error(), "app_users_public_id") {
				continue
			}
			return "", err
		}
		if tag.RowsAffected() > 0 {
			return id, nil
		}
		var got sql.NullString
		if err := a.Store.QueryRow(ctx, `SELECT public_id FROM app_users WHERE id=$1`, uid).Scan(&got); err != nil {
			return "", err
		}
		if got.Valid && got.String != "" {
			return got.String, nil
		}
	}
	return "", biz("公开 ID 生成失败")
}

func randomPublicID() (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, 6)
	for i, b := range buf {
		out[i] = publicIDAlphabet[int(b)%len(publicIDAlphabet)]
	}
	return string(out), nil
}

func attachReadingPreview(item map[string]any) {
	name := firstCardName(item["cards"])
	item["card_name"] = name
	item["short_text"] = clipText(interpText(item["interpretation"]), 48)
	item["card_thumbnail"] = nil
	status, _ := item["status"].(string)
	if status == "COMPLETED" {
		item["status_label"] = "已解读"
	} else {
		item["status_label"] = "待继续"
	}
}

func maskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		return email
	}
	local := []rune(email[:at])
	if len(local) == 0 {
		return email
	}
	return string(local[0]) + "***" + email[at:]
}

func tarotistTags(raw, copy string) []string {
	var tags []string
	if strings.TrimSpace(raw) != "" && raw != "[]" {
		_ = json.Unmarshal([]byte(raw), &tags)
	}
	if len(tags) == 0 && strings.TrimSpace(copy) != "" {
		for _, part := range strings.Split(copy, "、") {
			part = strings.TrimSpace(part)
			if part != "" {
				tags = append(tags, part)
			}
		}
	}
	if tags == nil {
		return []string{}
	}
	return tags
}

func publicBlurb(blurb, copy string) string {
	if strings.TrimSpace(blurb) != "" {
		return blurb
	}
	return copy
}

func attachDailyHome(item map[string]any, target, drawDate, targetDate string, yi, message, thumbnail any) {
	if target == "" {
		target = "today"
	}
	item["target"] = target
	// Keep persisted draw/target dates on reuse so calendar bucket stays the draw day.
	if bd, _ := item["business_date"].(string); strings.TrimSpace(bd) == "" {
		item["business_date"] = drawDate
	}
	fortune := strings.TrimSpace(targetDate)
	if fortune == "" {
		if td, _ := item["target_date"].(string); strings.TrimSpace(td) != "" {
			fortune = strings.TrimSpace(td)
		} else {
			fortune = drawDate
		}
	}
	if fortune != "" {
		item["target_date"] = fortune
	}
	bucket := drawDate
	if bd, _ := item["business_date"].(string); strings.TrimSpace(bd) != "" {
		bucket = strings.TrimSpace(bd)
	}
	if bucket != "" {
		item["draw_date"] = bucket
	}
	name := firstCardName(item["cards"])
	item["card_name"] = name
	item["short_text"] = clipText(interpText(item["interpretation"]), 48)
	item["yi"] = yi
	item["card_message"] = message
	item["card_thumbnail"] = thumbnail
	item["has_result"] = name != ""
}

type previewCard struct {
	Name        string `json:"name"`
	Orientation string `json:"orientation"`
}

func cardsBytes(v any) []byte {
	switch t := v.(type) {
	case json.RawMessage:
		return t
	case []byte:
		return t
	case string:
		if t == "" {
			return nil
		}
		return []byte(t)
	case *string:
		if t == nil || *t == "" {
			return nil
		}
		return []byte(*t)
	default:
		return nil
	}
}

func parsePreviewCards(v any) []previewCard {
	raw := cardsBytes(v)
	if len(raw) == 0 {
		return nil
	}
	var cards []previewCard
	if json.Unmarshal(raw, &cards) != nil {
		return nil
	}
	return cards
}

func firstCardName(v any) string {
	cards := parsePreviewCards(v)
	if len(cards) == 0 {
		return ""
	}
	return cards[0].Name
}

func firstCardOrientation(v any) string {
	cards := parsePreviewCards(v)
	if len(cards) == 0 {
		return ""
	}
	return cards[0].Orientation
}

func readingTypeLabel(typ string) string {
	switch typ {
	case "daily":
		return "今日一牌"
	case "normal":
		return "普通占卜"
	case "tarotist":
		return "占卜师"
	case "explore":
		return "探索"
	default:
		return ""
	}
}

func attachCalendarPreview(r *http.Request, item map[string]any, cfg map[string]string, tarotistName, tarotistAvatar string) {
	attachReadingPreview(item)
	cards := parsePreviewCards(item["cards"])
	ori := ""
	if len(cards) > 0 {
		ori = cards[0].Orientation
	}
	item["orientation"] = ori
	label := ""
	if ori == "upright" || ori == "reversed" {
		label = orientationLabel(ori)
	}
	item["orientation_label"] = label
	thumbs := make([]any, 0, len(cards))
	for _, c := range cards {
		if u := resolveCardThumbnail(cfg, c.Name); u != nil {
			thumbs = append(thumbs, absoluteAssetAny(r, u))
		}
	}
	item["card_thumbnails"] = thumbs
	name, _ := item["card_name"].(string)
	item["card_thumbnail"] = absoluteAssetAny(r, resolveCardThumbnail(cfg, name))
	typ, _ := item["type"].(string)
	item["type_label"] = readingTypeLabel(typ)
	// Advance-drawn tomorrow fortune displays as 普通占卜 on the draw-day calendar.
	if typ == "daily" {
		if label, _ := item["conversation_label"].(string); label == "普通占卜" {
			item["type_label"] = label
		}
	}
	item["tarotist_name"] = emptyAsNil(tarotistName)
	item["tarotist_avatar"] = emptyAsNil(absoluteAssetURL(r, tarotistAvatar))
	delete(item, "cards")
	delete(item, "interpretation")
	if r != nil {
		localizeReadingCfg(r.Context(), cfg, item)
	}
}

func interpText(v any) string {
	switch t := v.(type) {
	case *string:
		if t != nil {
			return *t
		}
	case string:
		return t
	}
	return ""
}

func clipText(s string, max int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return string(rs[:max])
}
