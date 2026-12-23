package readingflow

import _ "embed"

//go:embed prompts/common.md
var promptCommon string

//go:embed prompts/normal.md
var promptNormal string

//go:embed prompts/daily_today.md
var promptDailyToday string

//go:embed prompts/daily_tomorrow.md
var promptDailyTomorrow string

//go:embed prompts/explore.md
var promptExplore string

//go:embed prompts/yearly.md
var promptYearly string

//go:embed prompts/followup.md
var promptFollowup string

//go:embed prompts/monthly_quote.md
var promptMonthlyQuote string

//go:embed prompts/time_letter.md
var promptTimeLetter string
