package tata

import (
	"net/http"
	"strconv"
)

func (a *App) adminExportUserStats(w http.ResponseWriter, r *http.Request) error {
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
	dailyNew, err := a.newUserSeries(r.Context(), start, end, grain)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(dailyNew))
	for i := range dailyNew {
		rows = append(rows, []string{
			dailyNew[i]["date"].(string),
			itoa(dailyNew[i]["count"].(int)),
			itoa(dailyNew[i]["ios"].(int)),
			itoa(dailyNew[i]["android"].(int)),
			itoa(dailyNew[i]["unknown"].(int)),
		})
	}
	q := r.URL.Query()
	q.Set("format", "xlsx")
	r.URL.RawQuery = q.Encode()
	return writeTable(w, r, "user_stats.csv", []string{"周期", "新增", "iOS", "Android", "未知"}, rows)
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
