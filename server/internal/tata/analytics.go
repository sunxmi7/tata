package tata

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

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

func normalizeRegisterChannel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "douyin", "tiktok", "抖音":
		return "douyin"
	case "xiaohongshu", "xhs", "red", "小红书":
		return "xiaohongshu"
	case "wechat", "weixin", "微信":
		return "wechat"
	case "organic", "自然":
		return "organic"
	default:
		return ""
	}
}

func (a *App) captureRegisterOrigin(ctx context.Context, uid int64, created bool, platform, channel string) {
	if !created || uid <= 0 {
		return
	}
	platform = normalizeRegisterPlatform(platform)
	channel = normalizeRegisterChannel(channel)
	if platform == "" && channel == "" {
		return
	}
	_, _ = a.Store.Exec(ctx, `UPDATE app_users SET
		register_platform=CASE WHEN register_platform='' THEN $1 ELSE register_platform END,
		register_channel=CASE WHEN register_channel='' THEN $2 ELSE register_channel END
		WHERE id=$3`, platform, channel, uid)
}

func originFrom(r *http.Request, platform, channel string) (string, string) {
	if strings.TrimSpace(platform) == "" && r != nil {
		platform = r.Header.Get("X-Platform")
	}
	if strings.TrimSpace(channel) == "" && r != nil {
		channel = r.Header.Get("X-Channel")
	}
	return platform, channel
}

func validAnalyticsPage(page string) bool {
	switch page {
	case "home", "explore", "campaign", "banner":
		return true
	default:
		return false
	}
}

func (a *App) appAnalytics(w http.ResponseWriter, r *http.Request) error {
	uid, err := a.appActor(r)
	if err != nil {
		return err
	}
	var req struct {
		Events []struct {
			Name   string `json:"name"`
			Page   string `json:"page"`
			Target string `json:"target"`
		} `json:"events"`
	}
	if err := decode(r, &req); err != nil {
		return biz("请求字段不正确")
	}
	if len(req.Events) == 0 || len(req.Events) > 50 {
		return biz("事件数量不正确")
	}
	for _, ev := range req.Events {
		name := strings.TrimSpace(ev.Name)
		page := strings.TrimSpace(ev.Page)
		target := strings.TrimSpace(ev.Target)
		if name != "view" && name != "click" {
			return biz("事件名称不正确")
		}
		if !validAnalyticsPage(page) {
			return biz("事件页面不正确")
		}
		if utf8.RuneCountInString(target) > 64 {
			return biz("事件对象过长")
		}
		if _, err := a.Store.Exec(r.Context(), `INSERT INTO analytics_events(user_id, name, page, target) VALUES ($1,$2,$3,$4)`,
			uid, name, page, target); err != nil {
			return err
		}
	}
	writeOK(w, map[string]any{"accepted": len(req.Events)})
	return nil
}

type entryStat struct {
	Page       string
	Target     string
	Views      int
	Clicks     int
	ViewUsers  int
	ClickUsers int
	Bounce     int
}

func (a *App) entryStats(ctx context.Context, start, end time.Time) ([]entryStat, error) {
	rows, err := a.Store.Query(ctx, `
		SELECT page, target,
			count(*) FILTER (WHERE name='view')::int,
			count(*) FILTER (WHERE name='click')::int,
			count(DISTINCT user_id) FILTER (WHERE name='view')::int,
			count(DISTINCT user_id) FILTER (WHERE name='click')::int
		FROM analytics_events
		WHERE created_at >= $1 AND created_at < $2
		GROUP BY page, target
		ORDER BY page, target`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []entryStat{}
	for rows.Next() {
		var item entryStat
		if err := rows.Scan(&item.Page, &item.Target, &item.Views, &item.Clicks, &item.ViewUsers, &item.ClickUsers); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	brows, err := a.Store.Query(ctx, `
		SELECT page, target, count(*)::int
		FROM (
			SELECT page, target, user_id
			FROM analytics_events
			WHERE name='view' AND created_at >= $1 AND created_at < $2 AND user_id IS NOT NULL
			GROUP BY page, target, user_id
		) viewers
		WHERE NOT EXISTS (
			SELECT 1 FROM analytics_events c
			WHERE c.name='click' AND c.user_id=viewers.user_id AND c.page=viewers.page AND c.target=viewers.target
			  AND c.created_at >= $1 AND c.created_at < $2
		)
		GROUP BY page, target`, start, end)
	if err != nil {
		return nil, err
	}
	defer brows.Close()
	bounce := map[string]int{}
	for brows.Next() {
		var page, target string
		var n int
		if err := brows.Scan(&page, &target, &n); err != nil {
			return nil, err
		}
		bounce[page+"\n"+target] = n
	}
	if err := brows.Err(); err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Bounce = bounce[list[i].Page+"\n"+list[i].Target]
	}
	return list, nil
}

func entryLabel(page, target string) string {
	name := map[string]string{"home": "首页", "explore": "探索", "campaign": "活动", "banner": "弹窗"}[page]
	if name == "" {
		name = page
	}
	if target == "" {
		return name
	}
	return name + " / " + target
}

func entryView(item entryStat) map[string]any {
	return map[string]any{
		"page": item.Page, "target": item.Target, "label": entryLabel(item.Page, item.Target),
		"views": item.Views, "clicks": item.Clicks,
		"view_users": item.ViewUsers, "click_users": item.ClickUsers,
		"click_rate":   percentOf(item.ClickUsers, item.ViewUsers),
		"bounce_users": item.Bounce,
		"bounce_rate":  percentOf(item.Bounce, item.ViewUsers),
	}
}

func (a *App) adminAnalytics(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	start, end, _, err := parseStatsRange(r)
	if err != nil {
		return err
	}
	list, err := a.entryStats(r.Context(), start, end)
	if err != nil {
		return err
	}
	items := make([]map[string]any, 0, len(list))
	for _, item := range list {
		items = append(items, entryView(item))
	}
	ranked := append([]map[string]any{}, items...)
	for i := 0; i < len(ranked); i++ {
		for j := i + 1; j < len(ranked); j++ {
			if ranked[j]["click_rate"].(float64) > ranked[i]["click_rate"].(float64) {
				ranked[i], ranked[j] = ranked[j], ranked[i]
			}
		}
	}
	writeOK(w, map[string]any{
		"from": start.Format("2006-01-02"), "to": end.AddDate(0, 0, -1).Format("2006-01-02"),
		"updated_at": beijingNow().Format(time.RFC3339),
		"entries":    items,
		"ranking":    ranked,
		"notes": []string{
			"曝光和点击来自 App POST /analytics，没有上报就是 0",
			"点击率 = 点击人数 / 曝光人数",
			"跳出率 = 只曝光未点击的人数 / 曝光人数",
		},
	})
	return nil
}

func (a *App) adminExportAnalytics(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	start, end, _, err := parseStatsRange(r)
	if err != nil {
		return err
	}
	list, err := a.entryStats(r.Context(), start, end)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, item := range list {
		view := entryView(item)
		rows = append(rows, []string{
			view["label"].(string),
			itoa(view["views"].(int)), itoa(view["clicks"].(int)),
			itoa(view["view_users"].(int)), itoa(view["click_users"].(int)),
			formatPercent(view["click_rate"].(float64)),
			itoa(view["bounce_users"].(int)), formatPercent(view["bounce_rate"].(float64)),
		})
	}
	q := r.URL.Query()
	q.Set("format", "xlsx")
	r.URL.RawQuery = q.Encode()
	return writeTable(w, r, "entries.csv", []string{"入口", "曝光次数", "点击次数", "曝光人数", "点击人数", "点击率%", "跳出人数", "跳出率%"}, rows)
}

func (a *App) adminExportUserStats(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	start, end, days, err := parseStatsRange(r)
	if err != nil {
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
	retention, err := a.retentionSeries(r.Context(), start, end, days)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(dailyNew))
	for i := range dailyNew {
		rows = append(rows, []string{
			dailyNew[i]["date"].(string),
			itoa(dailyNew[i]["count"].(int)),
			itoa(dailyActive[i]["count"].(int)),
			itoa(retention[i]["new_users"].(int)),
			itoa(retention[i]["retained"].(int)),
			formatPercent(retention[i]["rate"].(float64)),
		})
	}
	q := r.URL.Query()
	q.Set("format", "xlsx")
	r.URL.RawQuery = q.Encode()
	return writeTable(w, r, "user_stats.csv", []string{"日期", "新增", "日活", "当日新增", "次日留存人数", "次日留存率%"}, rows)
}

func (a *App) bannerEventCounts(ctx context.Context) (map[string]entryStat, error) {
	rows, err := a.Store.Query(ctx, `
		SELECT target,
			count(*) FILTER (WHERE name='view')::int,
			count(*) FILTER (WHERE name='click')::int
		FROM analytics_events
		WHERE page='banner'
		GROUP BY target`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]entryStat{}
	for rows.Next() {
		var item entryStat
		if err := rows.Scan(&item.Target, &item.Views, &item.Clicks); err != nil {
			return nil, err
		}
		out[item.Target] = item
	}
	return out, rows.Err()
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

func formatPercent(n float64) string {
	return strconv.FormatFloat(n, 'f', 1, 64)
}
