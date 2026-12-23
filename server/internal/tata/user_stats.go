package tata

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const statsUnspecified = "未填写"
const statsUnselected = "未选择"

var genderStatLabels = []string{"女性", "男性", "其他", "不愿透露", statsUnspecified}

var ageStatLabels = []string{
	"15以下", "15-18", "19-22", "23-24", "25-30", "31-35", "36-40", "41-50", "51以上", statsUnspecified,
}

func ageBucket(birth string, now time.Time) string {
	birth = strings.TrimSpace(birth)
	if birth == "" {
		return statsUnspecified
	}
	t, err := time.ParseInLocation("2006-01-02", birth, now.Location())
	if err != nil {
		return statsUnspecified
	}
	age := now.Year() - t.Year()
	if now.Month() < t.Month() || (now.Month() == t.Month() && now.Day() < t.Day()) {
		age--
	}
	if age < 0 {
		return statsUnspecified
	}
	switch {
	case age < 15:
		return "15以下"
	case age <= 18:
		return "15-18"
	case age <= 22:
		return "19-22"
	case age <= 24:
		return "23-24"
	case age <= 30:
		return "25-30"
	case age <= 35:
		return "31-35"
	case age <= 40:
		return "36-40"
	case age <= 50:
		return "41-50"
	default:
		return "51以上"
	}
}

func genderBucket(raw string) string {
	switch strings.TrimSpace(raw) {
	case "女性", "男性", "其他", "不愿透露":
		return strings.TrimSpace(raw)
	default:
		return statsUnspecified
	}
}

func statItems(order []string, counts map[string]int, total int) []map[string]any {
	out := make([]map[string]any, 0, len(order))
	for _, label := range order {
		n := counts[label]
		out = append(out, map[string]any{
			"label":   label,
			"count":   n,
			"percent": percentOf(n, total),
		})
	}
	return out
}

func percentOf(n, total int) float64 {
	if total <= 0 || n <= 0 {
		return 0
	}
	return math.Round(float64(n)*1000/float64(total)) / 10
}

func (a *App) adminUserStats(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	start, end, _, err := parseStatsRange(r)
	if err != nil {
		return err
	}
	grain, err := statsGrain(r)
	if err != nil {
		return err
	}

	rows, err := a.Store.Query(r.Context(), `SELECT COALESCE(gender,''), COALESCE(birth_date,''), COALESCE(explore_preferences,'[]'),
		COALESCE(region_province,'')
		FROM app_users WHERE cancelled_at IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()

	now := beijingNow()
	genderCounts := map[string]int{}
	ageCounts := map[string]int{}
	exploreCounts := map[string]int{}
	regionCounts := map[string]int{}
	totalUsers := 0
	exploreTotal := 0

	for rows.Next() {
		var gender, birth, prefs, province string
		if err := rows.Scan(&gender, &birth, &prefs, &province); err != nil {
			return err
		}
		totalUsers++
		genderCounts[genderBucket(gender)]++
		ageCounts[ageBucket(birth, now)]++
		regionLabel := strings.TrimSpace(province)
		if regionLabel == "" {
			regionLabel = "未知"
		}
		regionCounts[regionLabel]++
		selected := parseExplorePreferences(prefs)
		if len(selected) == 0 {
			exploreCounts[statsUnselected]++
			exploreTotal++
			continue
		}
		for _, item := range selected {
			exploreCounts[item]++
			exploreTotal++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	dailyNew, err := a.newUserSeries(r.Context(), start, end, grain)
	if err != nil {
		return err
	}
	platformNew := platformNewTotals(dailyNew)

	regionOrder := make([]string, 0, len(regionCounts))
	for label := range regionCounts {
		if label != "未知" {
			regionOrder = append(regionOrder, label)
		}
	}
	sort.Strings(regionOrder)
	regionOrder = append(regionOrder, "未知")

	exploreOrder := append(append([]string{}, explorePreferenceOptions...), statsUnselected)
	writeOK(w, map[string]any{
		"total_users":  totalUsers,
		"gender":       map[string]any{"total": totalUsers, "items": statItems(genderStatLabels, genderCounts, totalUsers)},
		"age":          map[string]any{"total": totalUsers, "items": statItems(ageStatLabels, ageCounts, totalUsers)},
		"explore":      map[string]any{"total": exploreTotal, "items": statItems(exploreOrder, exploreCounts, exploreTotal)},
		"region":       map[string]any{"total": totalUsers, "items": statItems(regionOrder, regionCounts, totalUsers)},
		"daily_new":    dailyNew,
		"platform_new": platformNew,
		"grain":        grain,
		"from":         start.Format("2006-01-02"),
		"to":           end.AddDate(0, 0, -1).Format("2006-01-02"),
		"updated_at":   now.Format(time.RFC3339),
		"notes": []string{
			"画像统计未注销用户（含历史已合并账号）",
			"新增按 Asia/Shanghai 的 created_at，且未合并；可按日、周、月。周从周一开始，不足一整周或整月只计所选日期内",
			"注册地区按 IP 回填省份，失败归「未知」",
			"iOS、Android 新增是注册成功的端；没传端算未知。不是友盟激活",
			"日活、留存、渠道包看友盟",
		},
	})
	return nil
}

func parseStatsRange(r *http.Request) (start, end time.Time, days int, err error) {
	loc, locErr := time.LoadLocation("Asia/Shanghai")
	if locErr != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	now := beijingNow().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	fromRaw := strings.TrimSpace(r.URL.Query().Get("from"))
	toRaw := strings.TrimSpace(r.URL.Query().Get("to"))
	if fromRaw != "" || toRaw != "" {
		if fromRaw == "" || toRaw == "" {
			return time.Time{}, time.Time{}, 0, biz("请同时填写开始和结束日期")
		}
		start, err = time.ParseInLocation("2006-01-02", fromRaw, loc)
		if err != nil {
			return time.Time{}, time.Time{}, 0, biz("开始日期不正确")
		}
		endDay, perr := time.ParseInLocation("2006-01-02", toRaw, loc)
		if perr != nil {
			return time.Time{}, time.Time{}, 0, biz("结束日期不正确")
		}
		if endDay.Before(start) {
			return time.Time{}, time.Time{}, 0, biz("结束日期不能早于开始日期")
		}
		days = int(endDay.Sub(start).Hours()/24) + 1
		if days > 366 {
			return time.Time{}, time.Time{}, 0, biz("日期范围不能超过 366 天")
		}
		return start, endDay.AddDate(0, 0, 1), days, nil
	}
	days = 30
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		n, nerr := strconv.Atoi(raw)
		if nerr != nil || n <= 0 {
			return time.Time{}, time.Time{}, 0, biz("天数不正确")
		}
		if n > 366 {
			n = 366
		}
		days = n
	}
	start = today.AddDate(0, 0, -(days - 1))
	return start, today.AddDate(0, 0, 1), days, nil
}

func statsGrain(r *http.Request) (string, error) {
	grain := strings.TrimSpace(r.URL.Query().Get("grain"))
	if grain == "" {
		grain = "day"
	}
	switch grain {
	case "day", "week", "month":
		return grain, nil
	default:
		return "", biz("统计粒度不正确")
	}
}

func (a *App) newUserSeries(ctx context.Context, start, end time.Time, grain string) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, `
		SELECT to_char(date_trunc($3, created_at AT TIME ZONE 'Asia/Shanghai'), 'YYYY-MM-DD') AS d,
			count(*)::int,
			count(*) FILTER (WHERE register_platform='ios')::int,
			count(*) FILTER (WHERE register_platform='android')::int,
			count(*) FILTER (WHERE register_platform NOT IN ('ios','android'))::int
		FROM app_users
		WHERE merged_into IS NULL AND created_at >= $1 AND created_at < $2
		GROUP BY 1`, start, end, grain)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type platformCounts struct{ total, ios, android, unknown int }
	byDate := map[string]platformCounts{}
	for rows.Next() {
		var d string
		var n, ios, android, unknown int
		if err := rows.Scan(&d, &n, &ios, &android, &unknown); err != nil {
			return nil, err
		}
		byDate[d] = platformCounts{total: n, ios: ios, android: android, unknown: unknown}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for cursor := statsBucketStart(start, grain); cursor.Before(end); cursor = statsNextBucket(cursor, grain) {
		key := cursor.Format("2006-01-02")
		item := byDate[key]
		out = append(out, map[string]any{
			"date": key, "count": item.total, "ios": item.ios, "android": item.android, "unknown": item.unknown,
		})
		if len(out) > 400 {
			break
		}
	}
	return out, nil
}

func platformNewTotals(series []map[string]any) map[string]any {
	var ios, android, unknown int
	for _, item := range series {
		ios += item["ios"].(int)
		android += item["android"].(int)
		unknown += item["unknown"].(int)
	}
	return map[string]any{"ios": ios, "android": android, "unknown": unknown}
}

func statsBucketStart(t time.Time, grain string) time.Time {
	loc := t.Location()
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	switch grain {
	case "month":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
	case "week":
		wd := int(t.Weekday())
		if wd == 0 {
			wd = 7
		}
		return t.AddDate(0, 0, 1-wd)
	default:
		return t
	}
}

func statsNextBucket(t time.Time, grain string) time.Time {
	switch grain {
	case "month":
		return t.AddDate(0, 1, 0)
	case "week":
		return t.AddDate(0, 0, 7)
	default:
		return t.AddDate(0, 0, 1)
	}
}
