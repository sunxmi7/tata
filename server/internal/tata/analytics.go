package tata

import (
	"net/http"
	"strconv"
)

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
	rows := make([][]string, 0, len(dailyNew))
	for i := range dailyNew {
		rows = append(rows, []string{
			dailyNew[i]["date"].(string),
			itoa(dailyNew[i]["count"].(int)),
		})
	}
	q := r.URL.Query()
	q.Set("format", "xlsx")
	r.URL.RawQuery = q.Encode()
	return writeTable(w, r, "user_stats.csv", []string{"日期", "新增"}, rows)
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
