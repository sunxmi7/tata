package tata

import (
	"context"
	_ "embed"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

const (
	regionStatusPending  = "pending"
	regionStatusResolved = "resolved"
	regionStatusUnknown  = "unknown"
)

//go:embed ip2region_v4.xdb
var ip2regionV4 []byte

// lookupIPRegion resolves a public IP to province/city. Tests may stub this.
var lookupIPRegion = defaultLookupIPRegion

var (
	ipRegionOnce sync.Once
	ipRegionDB   *xdb.Searcher
	ipRegionErr  error
	ipRegionMu   sync.Mutex
)

func ipRegionSearcher() (*xdb.Searcher, error) {
	ipRegionOnce.Do(func() {
		ipRegionDB, ipRegionErr = xdb.NewWithBuffer(xdb.IPv4, ip2regionV4)
	})
	return ipRegionDB, ipRegionErr
}

func normalizeRegisterPlatform(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ios", "iphone", "apple":
		return "ios"
	case "android":
		return "android"
	default:
		return ""
	}
}

func registerPlatformFrom(r *http.Request, body string) string {
	if strings.TrimSpace(body) == "" && r != nil {
		body = r.Header.Get("X-Platform")
	}
	return normalizeRegisterPlatform(body)
}

func (a *App) captureRegisterPlatform(r *http.Request, uid int64, created bool, body string) {
	if !created || uid <= 0 || r == nil {
		return
	}
	platform := registerPlatformFrom(r, body)
	if platform == "" {
		return
	}
	_, _ = a.Store.Exec(r.Context(), `UPDATE app_users SET register_platform=$1
		WHERE id=$2 AND COALESCE(register_platform,'')=''`, platform, uid)
}

func (a *App) captureRegisterIP(r *http.Request, uid int64, created bool) {
	if !created || uid <= 0 || r == nil {
		return
	}
	ip := clientIP(r)
	_, _ = a.Store.Exec(r.Context(), `UPDATE app_users SET register_ip=$1, region_status=$2
		WHERE id=$3 AND COALESCE(register_ip,'')=''`, ip, regionStatusPending, uid)
	go a.resolveUserRegion(uid)
}

func (a *App) resolveUserRegion(uid int64) {
	if uid <= 0 || a.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var ip, status string
	err := a.Store.QueryRow(ctx, `SELECT COALESCE(register_ip,''), COALESCE(region_status,'') FROM app_users WHERE id=$1`, uid).Scan(&ip, &status)
	if err != nil {
		return
	}
	ip = strings.TrimSpace(ip)
	if ip == "" || isPrivateOrLocalIP(ip) {
		if status == regionStatusUnknown {
			return
		}
		_, _ = a.Store.Exec(ctx, `UPDATE app_users SET region_province='', region_city='', region_status=$1 WHERE id=$2`,
			regionStatusUnknown, uid)
		return
	}
	if _, err := ipRegionSearcher(); err != nil {
		return
	}
	province, city, ok := lookupIPRegion(ctx, ip)
	if !ok {
		if status == regionStatusUnknown {
			return
		}
		_, _ = a.Store.Exec(ctx, `UPDATE app_users SET region_province='', region_city='', region_status=$1 WHERE id=$2`,
			regionStatusUnknown, uid)
		return
	}
	_, _ = a.Store.Exec(ctx, `UPDATE app_users SET region_province=$1, region_city=$2, region_status=$3 WHERE id=$4`,
		province, city, regionStatusResolved, uid)
}

// BackfillRegisterRegions fills province/city for accounts that already have a public register IP.
// Private addresses stay unknown. Returns how many accounts were written as resolved.
func (a *App) BackfillRegisterRegions(ctx context.Context) (int, error) {
	if a == nil || a.Store == nil {
		return 0, nil
	}
	rows, err := a.Store.Query(ctx, `SELECT id FROM app_users
		WHERE COALESCE(region_province,'')='' AND COALESCE(register_ip,'')<>''
		  AND region_status IN ('', $1, $2)
		ORDER BY id`, regionStatusPending, regionStatusUnknown)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	resolved := 0
	for _, id := range ids {
		a.resolveUserRegion(id)
		var status string
		if err := a.Store.QueryRow(ctx, `SELECT COALESCE(region_status,'') FROM app_users WHERE id=$1`, id).Scan(&status); err != nil {
			return resolved, err
		}
		if status == regionStatusResolved {
			resolved++
		}
	}
	return resolved, nil
}

func (a *App) adminBackfillUserRegions(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	n, err := a.BackfillRegisterRegions(r.Context())
	if err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "backfill", "user_region", "", fmtID(int64(n)))
	writeOK(w, map[string]any{"processed": n})
	return nil
}

func isPrivateOrLocalIP(raw string) bool {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return true
	}
	return false
}

func defaultLookupIPRegion(ctx context.Context, ip string) (province, city string, ok bool) {
	_ = ctx
	searcher, err := ipRegionSearcher()
	if err != nil || searcher == nil {
		return "", "", false
	}
	ipRegionMu.Lock()
	raw, err := searcher.Search(strings.TrimSpace(ip))
	ipRegionMu.Unlock()
	if err != nil {
		return "", "", false
	}
	return parseIPRegion(raw)
}

func parseIPRegion(raw string) (province, city string, ok bool) {
	parts := strings.Split(raw, "|")
	if len(parts) < 3 {
		return "", "", false
	}
	province = regionPart(parts[1])
	city = regionPart(parts[2])
	if province == "" && city == "" {
		return "", "", false
	}
	return province, city, true
}

func regionPart(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" {
		return ""
	}
	return raw
}
