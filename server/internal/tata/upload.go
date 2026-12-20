package tata

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

// UploadConfig 对应 config.yaml 的 upload。driver=local 写本机；driver=oss 传到阿里云 OSS。
type UploadConfig struct {
	Driver   string
	LocalDir string
	// AccelPrefix 非空且本地存储时，下载改由 Nginx 按 internal 路径发文件。
	// 必须先配好对应 location，否则客户端会拿到空响应。
	AccelPrefix string
	OSS         OSSConfig
}

type OSSConfig struct {
	Endpoint        string
	Bucket          string
	AccessKeyId     string
	AccessKeySecret string
	Prefix          string
	PublicBaseURL   string
}

// Uploader 按配置把图片落到本地或 OSS。putOSS 仅测试注入。
type Uploader struct {
	cfg     UploadConfig
	putOSS  func(key, contentType string, data []byte) error
	cacheMu sync.Mutex
}

func NewUploader(cfg UploadConfig) *Uploader {
	return &Uploader{cfg: cfg}
}

func (u *Uploader) Driver() string {
	if u == nil {
		return "local"
	}
	d := strings.ToLower(strings.TrimSpace(u.cfg.Driver))
	if d == "" {
		return "local"
	}
	return d
}

func (u *Uploader) OSSReady() bool {
	if u == nil {
		return false
	}
	o := u.cfg.OSS
	return strings.TrimSpace(o.Endpoint) != "" &&
		strings.TrimSpace(o.Bucket) != "" &&
		strings.TrimSpace(o.AccessKeyId) != "" &&
		strings.TrimSpace(o.AccessKeySecret) != ""
}

func (u *Uploader) AccelPrefix() string {
	if u == nil {
		return ""
	}
	prefix := strings.TrimSpace(u.cfg.AccelPrefix)
	if prefix == "" || u.Driver() != "local" {
		return ""
	}
	if !strings.HasPrefix(prefix, "/") || strings.Contains(prefix, "..") {
		return ""
	}
	return strings.TrimRight(prefix, "/")
}

func (u *Uploader) localDir() string {
	if u != nil {
		if dir := strings.TrimSpace(u.cfg.LocalDir); dir != "" {
			return dir
		}
	}
	return filepath.Join(os.TempDir(), "tata-uploads")
}

func (u *Uploader) Save(r *http.Request, stored string, data []byte, contentType string) (string, error) {
	switch u.Driver() {
	case "local":
		return u.saveLocal(r, stored, data)
	case "oss":
		return u.saveOSS(stored, data, contentType)
	default:
		return "", biz("上传方式不正确")
	}
}

func (u *Uploader) saveLocal(r *http.Request, stored string, data []byte) (string, error) {
	path := filepath.Join(u.localDir(), filepath.FromSlash(stored))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return publicAssetURL(r, stored), nil
}

func (u *Uploader) saveOSS(stored string, data []byte, contentType string) (string, error) {
	if u.putOSS == nil && !u.OSSReady() {
		return "", biz("OSS 未配置")
	}
	key := ossObjectKey(u.cfg.OSS.Prefix, stored)
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}
	put := u.putOSS
	if put == nil {
		put = u.putOSSReal
	}
	if err := put(key, ct, data); err != nil {
		log.Printf("oss put: %v", err)
		return "", biz("上传到 OSS 失败")
	}
	return ossPublicURL(u.cfg.OSS, key), nil
}

func (u *Uploader) putOSSReal(key, contentType string, data []byte) error {
	return u.putOSSBytes(key, contentType, data, false)
}

func (u *Uploader) putOSSBytes(key, contentType string, data []byte, private bool) error {
	client, err := oss.New(strings.TrimSpace(u.cfg.OSS.Endpoint), strings.TrimSpace(u.cfg.OSS.AccessKeyId), strings.TrimSpace(u.cfg.OSS.AccessKeySecret))
	if err != nil {
		return err
	}
	bucket, err := client.Bucket(strings.TrimSpace(u.cfg.OSS.Bucket))
	if err != nil {
		return err
	}
	opts := []oss.Option{oss.ContentType(contentType)}
	if private {
		opts = append(opts, oss.ObjectACL(oss.ACLPrivate))
	}
	return bucket.PutObject(key, bytes.NewReader(data), opts...)
}

// SavePrivate stores an object that must not be handed out as a public URL.
// Local files stay under localDir. OSS objects are uploaded with a private ACL.
func (u *Uploader) SavePrivate(stored string, data []byte, contentType string) error {
	if strings.Contains(stored, "..") {
		return biz("上传路径不正确")
	}
	switch u.Driver() {
	case "local":
		_, err := u.saveLocal(nil, stored, data)
		return err
	case "oss":
		if u.putOSS == nil && !u.OSSReady() {
			return biz("OSS 未配置")
		}
		key := ossObjectKey(u.cfg.OSS.Prefix, stored)
		ct := strings.TrimSpace(contentType)
		if ct == "" {
			ct = "application/octet-stream"
		}
		if u.putOSS != nil {
			return u.putOSS(key, ct, data)
		}
		if err := u.putOSSBytes(key, ct, data, true); err != nil {
			log.Printf("oss put private: %v", err)
			return biz("上传到 OSS 失败")
		}
		return nil
	default:
		return biz("上传方式不正确")
	}
}

// Open reads a previously stored object. Callers must close the reader.
func (u *Uploader) Open(stored string) (io.ReadCloser, error) {
	f, _, err := u.OpenDownload(stored)
	return f, err
}

// OpenDownload returns a local file that http.ServeContent can seek.
// OSS objects are copied to a local cache first so Range requests do not
// re-fetch the whole object from the bucket.
func (u *Uploader) OpenDownload(stored string) (*os.File, os.FileInfo, error) {
	path, err := u.materialize(stored)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func (u *Uploader) materialize(stored string) (string, error) {
	if strings.TrimSpace(stored) == "" || strings.Contains(stored, "..") {
		return "", os.ErrNotExist
	}
	switch u.Driver() {
	case "local":
		path := filepath.Join(u.localDir(), filepath.FromSlash(stored))
		if _, err := os.Stat(path); err != nil {
			return "", err
		}
		return path, nil
	case "oss":
		return u.cacheOSS(stored)
	default:
		return "", biz("上传方式不正确")
	}
}

func (u *Uploader) cacheOSS(stored string) (string, error) {
	if !u.OSSReady() {
		return "", biz("OSS 未配置")
	}
	cache := filepath.Join(u.localDir(), ".dl-cache", filepath.FromSlash(stored))
	u.cacheMu.Lock()
	defer u.cacheMu.Unlock()
	size, _, err := u.ossStat(stored)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(cache); err == nil && info.Size() == size {
		return cache, nil
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(cache), "dl-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	body, err := u.openOSS(stored)
	if err != nil {
		return "", err
	}
	defer body.Close()
	if _, err := io.Copy(tmp, body); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, cache); err != nil {
		return "", err
	}
	ok = true
	return cache, nil
}

func (u *Uploader) ossBucket() (*oss.Bucket, error) {
	client, err := oss.New(strings.TrimSpace(u.cfg.OSS.Endpoint), strings.TrimSpace(u.cfg.OSS.AccessKeyId), strings.TrimSpace(u.cfg.OSS.AccessKeySecret))
	if err != nil {
		return nil, err
	}
	return client.Bucket(strings.TrimSpace(u.cfg.OSS.Bucket))
}

func (u *Uploader) openOSS(stored string) (io.ReadCloser, error) {
	bucket, err := u.ossBucket()
	if err != nil {
		return nil, err
	}
	return bucket.GetObject(ossObjectKey(u.cfg.OSS.Prefix, stored))
}

func (u *Uploader) ossStat(stored string) (int64, time.Time, error) {
	bucket, err := u.ossBucket()
	if err != nil {
		return 0, time.Time{}, err
	}
	props, err := bucket.GetObjectMeta(ossObjectKey(u.cfg.OSS.Prefix, stored))
	if err != nil {
		return 0, time.Time{}, err
	}
	size, err := strconv.ParseInt(strings.TrimSpace(props.Get("Content-Length")), 10, 64)
	if err != nil {
		return 0, time.Time{}, err
	}
	mod := time.Time{}
	if raw := strings.TrimSpace(props.Get("Last-Modified")); raw != "" {
		if parsed, perr := http.ParseTime(raw); perr == nil {
			mod = parsed
		}
	}
	return size, mod, nil
}

// Delete removes a stored object. A missing local file is not an error.
func (u *Uploader) Delete(stored string) error {
	stored = strings.TrimSpace(stored)
	if stored == "" || strings.Contains(stored, "..") {
		return nil
	}
	switch u.Driver() {
	case "local":
		err := os.Remove(filepath.Join(u.localDir(), filepath.FromSlash(stored)))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		_ = os.Remove(filepath.Join(u.localDir(), ".dl-cache", filepath.FromSlash(stored)))
		return nil
	case "oss":
		if !u.OSSReady() {
			return biz("OSS 未配置")
		}
		client, err := oss.New(strings.TrimSpace(u.cfg.OSS.Endpoint), strings.TrimSpace(u.cfg.OSS.AccessKeyId), strings.TrimSpace(u.cfg.OSS.AccessKeySecret))
		if err != nil {
			return err
		}
		bucket, err := client.Bucket(strings.TrimSpace(u.cfg.OSS.Bucket))
		if err != nil {
			return err
		}
		if err := bucket.DeleteObject(ossObjectKey(u.cfg.OSS.Prefix, stored)); err != nil {
			return err
		}
		_ = os.Remove(filepath.Join(u.localDir(), ".dl-cache", filepath.FromSlash(stored)))
		return nil
	default:
		return biz("上传方式不正确")
	}
}

func ossObjectKey(prefix, stored string) string {
	p := strings.Trim(strings.ReplaceAll(strings.TrimSpace(prefix), "\\", "/"), "/")
	if p == "" {
		return stored
	}
	return p + "/" + stored
}

func ossPublicURL(cfg OSSConfig, key string) string {
	base := strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/")
	if base != "" {
		return base + "/" + key
	}
	endpoint := strings.TrimSpace(cfg.Endpoint)
	endpoint = strings.TrimPrefix(endpoint, "https://")
	endpoint = strings.TrimPrefix(endpoint, "http://")
	endpoint = strings.TrimRight(endpoint, "/")
	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" || endpoint == "" {
		return "/" + key
	}
	return "https://" + bucket + "." + endpoint + "/" + key
}
