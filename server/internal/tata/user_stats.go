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
	start, end, days, err := parseStatsRange(r)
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

	dailyNew, err := a.userDailySeries(r.Context(), start, days, `
		SELECT to_char((created_at AT TIME ZONE 'Asia/Shanghai')::date, 'YYYY-MM-DD') AS d, count(*)::int
		FROM app_users
		WHERE merged_into IS NULL AND created_at >= $1 AND created_at < $2
		GROUP BY 1`, end)
	if err != nil {
		return err
	}
	dailyActive, err := a.userDailySeries(r.Context(), start, days, `
		SELECT to_char((created_at AT TIME ZONE 'Asia/Shanghai')::date, 'YYYY-MM-DD') AS d, count(DISTINCT user_id)::int
		FROM readings
		WHERE deleted_at IS NULL AND user_id IS NOT NULL AND created_at >= $1 AND created_at < $2
		GROUP BY 1`, end)
	if err != nil {
		return err
	}
	platformNew, err := a.labeledCounts(r.Context(), start, end, `
		SELECT COALESCE(NULLIF(register_platform,''),'unknown'), count(*)::int
		FROM app_users
		WHERE merged_into IS NULL AND created_at >= $1 AND created_at < $2
		GROUP BY 1`, []string{"ios", "android", "unknown"}, map[string]string{"ios": "iOS", "android": "Android", "unknown": "未知"})
	if err != nil {
		return err
	}
	channelNew, err := a.labeledCounts(r.Context(), start, end, `
		SELECT COALESCE(NULLIF(register_channel,''),'unknown'), count(*)::int
		FROM app_users
		WHERE merged_into IS NULL AND created_at >= $1 AND created_at < $2
		GROUP BY 1`, []string{"douyin", "xiaohongshu", "wechat", "organic", "unknown"}, map[string]string{
		"douyin": "抖音", "xiaohongshu": "小红书", "wechat": "微信", "organic": "自然", "unknown": "未知",
	})
	if err != nil {
		return err
	}
	retention, err := a.retentionSeries(r.Context(), start, end, days)
	if err != nil {
		return err
	}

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
		"daily_active": dailyActive,
		"platform_new": platformNew,
		"channel_new":  channelNew,
		"retention":    retention,
		"from":         start.Format("2006-01-02"),
		"to":           end.AddDate(0, 0, -1).Format("2006-01-02"),
		"updated_at":   now.Format(time.RFC3339),
		"notes": []string{
			"画像统计未注销用户（含历史已合并账号）",
			"日新增、分端、渠道按 Asia/Shanghai 的 created_at，且未合并",
			"注册地区按 IP 回填省份，失败归「未知」",
			"日活是当日有占卜记录的去重用户",
			"次日留存是当日新增里、次日有占卜记录的人数；当天的留存要到明天才完整",
			"渠道和端只在注册当次写入，空记为未知",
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

func (a *App) userDailySeries(ctx context.Context, start time.Time, days int, query string, end time.Time) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, query, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byDate := map[string]int{}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			return nil, err
		}
		byDate[d] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, days)
	for i := 0; i < days; i++ {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		out = append(out, map[string]any{"date": day, "count": byDate[day]})
	}
	return out, nil
}

func (a *App) labeledCounts(ctx context.Context, start, end time.Time, query string, order []string, labels map[string]string) (map[string]any, error) {
	rows, err := a.Store.Query(ctx, query, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	total := 0
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, err
		}
		if _, ok := labels[key]; !ok {
			key = "unknown"
		}
		counts[key] += n
		total += n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(order))
	for _, key := range order {
		items = append(items, map[string]any{
			"key": key, "label": labels[key], "count": counts[key], "percent": percentOf(counts[key], total),
		})
	}
	return map[string]any{"total": total, "items": items}, nil
}

func (a *App) retentionSeries(ctx context.Context, start, end time.Time, days int) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, `
		WITH cohort AS (
			SELECT id, (created_at AT TIME ZONE 'Asia/Shanghai')::date AS d
			FROM app_users
			WHERE merged_into IS NULL AND created_at >= $1 AND created_at < $2
		),
		active AS (
			SELECT DISTINCT user_id, (created_at AT TIME ZONE 'Asia/Shanghai')::date AS d
			FROM readings
			WHERE deleted_at IS NULL AND user_id IS NOT NULL
		)
		SELECT to_char(c.d, 'YYYY-MM-DD'), count(*)::int, count(a.user_id)::int
		FROM cohort c
		LEFT JOIN active a ON a.user_id = c.id AND a.d = c.d + 1
		GROUP BY c.d`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byDate := map[string][2]int{}
	for rows.Next() {
		var d string
		var neu, kept int
		if err := rows.Scan(&d, &neu, &kept); err != nil {
			return nil, err
		}
		byDate[d] = [2]int{neu, kept}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, days)
	for i := 0; i < days; i++ {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		pair := byDate[day]
		out = append(out, map[string]any{
			"date": day, "new_users": pair[0], "retained": pair[1], "rate": percentOf(pair[1], pair[0]),
		})
	}
	return out, nil
}
