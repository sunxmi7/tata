package tata

import (
	"testing"
	"time"
)

func TestClassifyMonthlyQuestion(t *testing.T) {
	cases := []struct {
		kind, question, theme, aspect string
		ok                            bool
	}{
		{"normal", "爸妈最近怎么样", "家庭生活", "", true},
		{"normal", "考研成绩什么时候出", "学业发展", "", true},
		{"normal", "这份工作要不要跳槽", "工作事业", "", true},
		{"normal", "这段关系走向怎么样", "情感关系", "发展", true},
		{"normal", "他会不会联系我", "其他", "沟通", true},
		{"normal", "朋友之间怎么相处", "人际沟通", "", true},
		{"normal", "要不要搬家", "生活决策", "", true},
		{"normal", "我最近很迷茫", "自我探索", "", true},
		{"normal", "今天适合出门吗", "其他", "", true},
		{"daily", "今日一牌", "", "", false},
		{"daily", "明日运势", "", "", false},
		{"normal", "", "", "", false},
	}
	for _, tc := range cases {
		theme, aspect, ok := classifyMonthlyQuestion(tc.kind, tc.question)
		if theme != tc.theme || aspect != tc.aspect || ok != tc.ok {
			t.Fatalf("%s/%s → %s %s %v, want %s %s %v", tc.kind, tc.question, theme, aspect, ok, tc.theme, tc.aspect, tc.ok)
		}
	}
}

func TestMonthlyFocusStates(t *testing.T) {
	none := buildMonthlyFocus(1, []monthlyTagged{{day: "2026-11-02", theme: "情感关系", aspect: "发展"}})
	if none.State != "none" {
		t.Fatalf("single exploration: %#v", none)
	}
	dailies := buildMonthlyFocus(2, nil)
	if dailies.State != "none" {
		t.Fatalf("two dailies: %#v", dailies)
	}
	sameDay := buildMonthlyFocus(2, []monthlyTagged{
		{day: "2026-11-02", theme: "情感关系", aspect: "沟通"},
		{day: "2026-11-02", theme: "情感关系", aspect: "沟通"},
	})
	if sameDay.State != "none" {
		t.Fatalf("same-day repeat is not sustained: %#v", sameDay)
	}
	scattered := buildMonthlyFocus(2, []monthlyTagged{
		{day: "2026-11-02", theme: "情感关系"},
		{day: "2026-11-03", theme: "工作事业"},
	})
	if scattered.State != "scattered" || scattered.Text != "探索涉及多个方面" {
		t.Fatalf("scattered: %#v", scattered)
	}
	focused := buildMonthlyFocus(3, []monthlyTagged{
		{day: "2026-11-02", theme: "情感关系", aspect: "沟通"},
		{day: "2026-11-09", theme: "情感关系", aspect: "沟通"},
		{day: "2026-11-18", theme: "工作事业"},
	})
	if focused.State != "focused" || focused.Text != "关系中的沟通" || focused.Count != 2 || focused.CountText != "本月共2次相关探索" {
		t.Fatalf("focused: %#v", focused)
	}
	if focused.Text == "这段关系走向怎么样" {
		t.Fatal("focus title must not be the private question")
	}
}

func TestAcceptMonthlyQuote(t *testing.T) {
	raw := "这段关系需要把话说清楚再往前走。"
	echo := "【演示解读】牌面由业务固定，这里只解读，不改牌。\n只根据下列本月已完成的记录写一句寄语。"
	if _, ok := acceptMonthlyQuote(echo, "关系的发展", []string{raw}, "zh-Hans"); ok {
		t.Fatal("demo echo must be rejected")
	}
	if _, ok := acceptMonthlyQuote(raw, "", []string{raw}, "zh-Hans"); ok {
		t.Fatal("copied interpretation must be rejected")
	}
	if _, ok := acceptMonthlyQuote("关系的发展需要再等等。", "关系的发展", []string{raw}, "zh-Hans"); ok {
		t.Fatal("quote must not repeat the focus title")
	}
	got, ok := acceptMonthlyQuote("「把期待说清楚，比反复猜测对方更有用。」", "关系的发展", []string{raw}, "zh-Hans")
	if !ok || got != "把期待说清楚，比反复猜测对方更有用。" {
		t.Fatalf("accepted quote: %q %v", got, ok)
	}
}

func TestMonthlyReportUsesFortuneDay(t *testing.T) {
	store, ts := newMergeServer(t)
	if _, err := store.Exec(t.Context(), `DELETE FROM bindings WHERE task='interpret'`); err != nil {
		t.Fatal(err)
	}
	token, uid := registerUser(t, ts, store, "monthday")
	now := time.Now().In(time.FixedZone("CST", 8*3600))
	past := time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, now.Location()).AddDate(0, -1, 0)
	month := past.Format("2006-01")
	dayA := past.Format("2006-01-02")
	dayB := past.AddDate(0, 0, 10).Format("2006-01-02")
	if past.AddDate(0, 0, 10).Month() != past.Month() {
		dayB = time.Date(past.Year(), past.Month(), 20, 0, 0, 0, 0, past.Location()).Format("2006-01-02")
	}
	if _, err := store.Exec(t.Context(), `INSERT INTO readings(user_id, type, question, status, interpretation, cards, target_date, created_at, updated_at)
		VALUES
		($1,'normal','这段关系走向怎么样','COMPLETED','这段关系需要把话说清楚再往前走。','[]',$2,$4,$4),
		($1,'normal','我们的关系还会继续吗','COMPLETED','先把话说开，再看要不要往前。','[]',$3,$4,$4),
		($1,'daily','今日一牌','COMPLETED','今天宜把一件小事做完。','[]',$2,$4,$4)`,
		uid, dayA, dayB, now); err != nil {
		t.Fatal(err)
	}
	view := listOne(t, ts, token, "/api/app/v1/monthly-reports?month="+month)
	if view["exploration_count"].(float64) != 3 || view["companion_days"].(float64) != 2 || view["theme_count"].(float64) != 1 {
		t.Fatalf("fortune month stats: %#v", view)
	}
	focus, _ := view["focus"].(map[string]any)
	if focus["state"] != "focused" || focus["text"] != "关系的发展" || focus["count"].(float64) != 2 {
		t.Fatalf("focus: %#v", focus)
	}
	if view["quote_status"] != "pending" || view["quote"] != "" {
		t.Fatalf("quote without a model stays pending: %#v", view["quote_status"])
	}
	current := listOne(t, ts, token, "/api/app/v1/monthly-reports?month="+now.Format("2006-01"))
	if current["exploration_count"].(float64) != 0 || current["status"] != "empty" {
		t.Fatalf("created_at month must not absorb fortune-day readings: %#v", current)
	}
}
