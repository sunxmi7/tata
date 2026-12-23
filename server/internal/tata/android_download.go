package tata

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

const (
	androidAPKMaxBytes = 300 << 20
	androidAPKType     = "application/vnd.android.package-archive"
	androidDownloadURL = "/dl/android"
)

func apkParseErr(err error) error {
	var max *http.MaxBytesError
	if errors.As(err, &max) || strings.Contains(err.Error(), "request body too large") {
		return biz("安装包过大")
	}
	return biz("文件过大或格式不正确")
}

func (a *App) uploader() *Uploader {
	if a != nil && a.Upload != nil {
		return a.Upload
	}
	return NewUploader(UploadConfig{})
}

func (a *App) adminGetAndroidDownload(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, false)
	if err != nil {
		return err
	}
	view, err := a.loadAndroidDownload(r)
	if err != nil {
		return err
	}
	view["can_write"] = a.operatorCanWriteModule(r.Context(), act, adminModuleContent)
	writeOK(w, view)
	return nil
}

func (a *App) adminPutAndroidDownload(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req struct {
		Enabled *bool  `json:"enabled"`
		StartAt string `json:"start_at"`
		EndAt   string `json:"end_at"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Enabled == nil {
		return biz("请设置开关")
	}
	start, err := parseOptionalInstant(req.StartAt)
	if err != nil {
		return err
	}
	end, err := parseOptionalInstant(req.EndAt)
	if err != nil {
		return err
	}
	if start.Valid && end.Valid && !start.Time.Before(end.Time) {
		return biz("时间范围不正确")
	}
	var stored string
	if err := a.Store.QueryRow(r.Context(), `SELECT stored_key FROM android_download WHERE id=1`).Scan(&stored); err != nil {
		return err
	}
	if *req.Enabled && strings.TrimSpace(stored) == "" {
		return biz("请先上传安装包")
	}
	if _, err := a.Store.Exec(r.Context(), `UPDATE android_download
		SET enabled=$1, start_at=$2, end_at=$3, updated_at=now() WHERE id=1`,
		*req.Enabled, nullTime(start), nullTime(end)); err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "update", "android_download", "1", androidAuditDetail(*req.Enabled, start, end))
	view, err := a.loadAndroidDownload(r)
	if err != nil {
		return err
	}
	view["can_write"] = true
	writeOK(w, view)
	return nil
}

func (a *App) adminUploadAndroidAPK(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, androidAPKMaxBytes+1024)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return apkParseErr(err)
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return biz("请上传 apk 安装包")
	}
	defer f.Close()
	filename := filepath.Base(strings.ReplaceAll(hdr.Filename, `\`, `/`))
	if !strings.HasSuffix(strings.ToLower(filename), ".apk") {
		return biz("请上传 apk 安装包")
	}
	data, err := io.ReadAll(io.LimitReader(f, androidAPKMaxBytes+1))
	if err != nil {
		return biz("读取安装包失败")
	}
	if len(data) == 0 {
		return biz("请上传 apk 安装包")
	}
	if len(data) > androidAPKMaxBytes {
		return biz("安装包过大")
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	key := "android/" + hex.EncodeToString(buf) + ".apk"
	if err := a.uploader().SavePrivate(key, data, androidAPKType); err != nil {
		return err
	}
	var old string
	if err := a.Store.QueryRow(r.Context(), `SELECT stored_key FROM android_download WHERE id=1`).Scan(&old); err != nil {
		_ = a.uploader().Delete(key)
		return err
	}
	if _, err := a.Store.Exec(r.Context(), `UPDATE android_download
		SET filename=$1, stored_key=$2, updated_at=now() WHERE id=1`, filename, key); err != nil {
		_ = a.uploader().Delete(key)
		return err
	}
	if old != "" && old != key {
		if err := a.uploader().Delete(old); err != nil {
			// The public link already points at the new file. A leftover object is not a second download URL.
			_ = err
		}
	}
	a.Store.audit(r.Context(), act.id, "upload", "android_download", "1", filename)
	view, err := a.loadAndroidDownload(r)
	if err != nil {
		return err
	}
	view["can_write"] = true
	writeOK(w, view)
	return nil
}

func (a *App) publicAndroidDownload(w http.ResponseWriter, r *http.Request) {
	var enabled bool
	var start, end sql.NullTime
	var filename, key string
	err := a.Store.QueryRow(r.Context(), `SELECT enabled, start_at, end_at, filename, stored_key FROM android_download WHERE id=1`).
		Scan(&enabled, &start, &end, &filename, &key)
	if err != nil {
		writeAndroidDownloadClosed(w)
		return
	}
	if ok, _ := androidDownloadGate(strings.TrimSpace(key) != "", enabled, start, end, time.Now().UTC()); !ok {
		writeAndroidDownloadClosed(w)
		return
	}
	up := a.uploader()
	file, info, err := up.OpenDownload(key)
	if err != nil {
		writeAndroidDownloadClosed(w)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", androidAPKType)
	w.Header().Set("Content-Disposition", attachmentHeader(filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Accel-Buffering", "no")
	stored := filepath.ToSlash(strings.TrimSpace(key))
	if prefix := up.AccelPrefix(); prefix != "" && stored != "" && !strings.Contains(stored, "..") {
		// Nginx serves the file with sendfile and Range. The gate above still
		// runs on every request, so closing the switch takes effect immediately.
		w.Header().Set("X-Accel-Redirect", prefix+"/"+strings.TrimLeft(stored, "/"))
		w.WriteHeader(http.StatusOK)
		return
	}
	// ServeContent sets Content-Length and answers Range / HEAD, so a dropped
	// mobile download can resume instead of starting the APK again.
	http.ServeContent(w, r, downloadName(filename), info.ModTime(), file)
}

func downloadName(filename string) string {
	filename = filepath.Base(strings.ReplaceAll(filename, `\`, `/`))
	if filename == "" || filename == "." || !strings.HasSuffix(strings.ToLower(filename), ".apk") {
		return "app.apk"
	}
	return filename
}

func (a *App) loadAndroidDownload(r *http.Request) (map[string]any, error) {
	var enabled bool
	var start, end sql.NullTime
	var filename, key string
	var updated time.Time
	err := a.Store.QueryRow(r.Context(), `SELECT enabled, start_at, end_at, filename, stored_key, updated_at
		FROM android_download WHERE id=1`).Scan(&enabled, &start, &end, &filename, &key, &updated)
	if err != nil {
		return nil, err
	}
	hasFile := strings.TrimSpace(key) != ""
	ok, status := androidDownloadGate(hasFile, enabled, start, end, time.Now().UTC())
	return map[string]any{
		"enabled":      enabled,
		"start_at":     nullTime(start),
		"end_at":       nullTime(end),
		"filename":     filename,
		"has_file":     hasFile,
		"downloadable": ok,
		"status":       status,
		"url":          absoluteAssetURL(r, androidDownloadURL),
		"updated_at":   updated,
	}, nil
}

func androidDownloadGate(hasFile, enabled bool, start, end sql.NullTime, now time.Time) (bool, string) {
	if !hasFile {
		return false, "未上传"
	}
	if !enabled {
		return false, "已关闭"
	}
	if start.Valid && now.Before(start.Time) {
		return false, "未到开始"
	}
	if end.Valid && !now.Before(end.Time) {
		return false, "已结束"
	}
	return true, "可下载"
}

func parseOptionalInstant(raw string) (sql.NullTime, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return sql.NullTime{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t, err = time.Parse(time.RFC3339, text)
	}
	if err != nil {
		return sql.NullTime{}, biz("时间格式应为 RFC3339")
	}
	return sql.NullTime{Time: t.UTC(), Valid: true}, nil
}

func androidAuditDetail(enabled bool, start, end sql.NullTime) string {
	on := "false"
	if enabled {
		on = "true"
	}
	return "enabled=" + on + " start=" + instantText(start) + " end=" + instantText(end)
}

func instantText(t sql.NullTime) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(time.RFC3339)
}

func attachmentHeader(filename string) string {
	filename = filepath.Base(strings.ReplaceAll(filename, `\`, `/`))
	if filename == "" || filename == "." || !strings.HasSuffix(strings.ToLower(filename), ".apk") {
		filename = "app.apk"
	}
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": filename}); v != "" {
		return v
	}
	return `attachment; filename="app.apk"`
}

func writeAndroidDownloadClosed(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "<!DOCTYPE html><html lang=\"zh-Hans\"><head><meta charset=\"utf-8\"><title>下载链接已失效</title></head><body>下载链接已失效</body></html>\n")
}
