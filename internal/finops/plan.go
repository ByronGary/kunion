package finops

import (
	"time"
)

// State is what the Collector remembers about an account between refreshes
// (the store's DocState document).
type State struct {
	V int `json:"v"`
	// From is the first month read; Through the day after the last day read
	// at monthly granularity. Months in between were read.
	From    time.Time `json:"from,omitzero"`
	Through time.Time `json:"through,omitzero"`
	// DailyFrom is the first day read at daily granularity; DailyThrough the
	// day after the last.
	DailyFrom    time.Time `json:"dailyFrom,omitzero"`
	DailyThrough time.Time `json:"dailyThrough,omitzero"`
	// FinalThrough: months before it are final (read again after the 10th of
	// the month that followed them) and are not read again, except by the
	// monthly credit re-read.
	FinalThrough time.Time `json:"finalThrough,omitzero"`
	// HistoryMonths is how many months the provider served when it last
	// refused more (0: it never refused); HistoryCheckedAt is when.
	HistoryMonths    int       `json:"historyMonths,omitempty"`
	HistoryCheckedAt time.Time `json:"historyCheckedAt,omitzero"`
	// Recheck is the month ("2026-11") whose three-month credit re-read ran.
	Recheck string `json:"recheck,omitempty"`
	// CategoryVersion is the category table daily rows were folded with.
	CategoryVersion int `json:"categoryVersion,omitempty"`
	// The last refresh: when it started and finished, and its error.
	// Failures counts the refreshes that failed in a row: the retry backs
	// off with them, so a lasting problem does not keep paying for requests.
	LastAttempt time.Time `json:"lastAttempt,omitzero"`
	LastRefresh time.Time `json:"lastRefresh,omitzero"`
	LastError   string    `json:"lastError,omitempty"`
	Failures    int       `json:"failures,omitempty"`
	// Warnings are problems of the last refresh that left the cost data
	// whole: the budgets or the forecast could not be read (the previous
	// ones are kept). They do not trigger a retry.
	Warnings []string `json:"warnings,omitempty"`
	// Requests counts provider requests by UTC day ("2026-11-05"), for the
	// daily cap and the month's request cost; RequestDays days are kept.
	Requests map[string]int `json:"requests,omitempty"`
}

// Schedule constants.
const (
	// FinalDay: a month is read again until this day of the next month,
	// for late charges.
	FinalDay = 10
	// RecheckMonths are re-read once a month, after FinalDay, for credits
	// and refunds.
	RecheckMonths = 3
	// DailyMonths of daily rows are kept (the current month and twelve
	// before it).
	DailyMonths = 13
	// DefaultHistoryMonths is how far back the first read reaches: Cost
	// Explorer's longest monthly history. When the account serves less,
	// the read is retried with ProviderHistoryMonths.
	DefaultHistoryMonths = 38
	// ProviderHistoryMonths is what Cost Explorer serves without multi-year
	// data.
	ProviderHistoryMonths = 14
	// HistoryRecheck is how often a longer history is tried again after the
	// provider refused it (multi-year data may have been turned on).
	HistoryRecheck = 30 * 24 * time.Hour
	// RequestDays of request counts are kept.
	RequestDays = 62
	// RequestCost is what one Cost Explorer request costs, in USD.
	RequestCost = 0.01
)

// task is one query a refresh makes.
type task struct {
	group      Grouping
	g          Granularity
	cube       Cube // where its rows go
	from, to   time.Time
	replaceEnd time.Time // rows are replaced over [from, replaceEnd)
}

// refreshPlan is what one refresh reads.
type refreshPlan struct {
	monthly, daily []task
	monthlyFrom    time.Time
	dailyFrom      time.Time
	tomorrow       time.Time
	// finalThrough is the new State.FinalThrough once the window is read.
	finalThrough time.Time
	// recheck is set when this refresh runs the month's credit re-read.
	recheck string
	// history is how many months the monthly read reaches back.
	history int
	// forecastFrom and forecastTo bound the forecast (to: the next year's
	// first day).
	forecastFrom, forecastTo time.Time
	// pruneBefore drops daily rows older than this.
	pruneBefore time.Time
}

// planRefresh decides what a refresh at now reads, given the state and the
// longest history to try. It is pure.
func planRefresh(now time.Time, st State, maxHistory int) refreshPlan {
	today := DayStart(now)
	cur := MonthStart(now)
	prev := cur.AddDate(0, -1, 0)
	p := refreshPlan{tomorrow: today.AddDate(0, 0, 1)}
	p.pruneBefore = cur.AddDate(0, -(DailyMonths - 1), 0)

	// The open window: the current month, and the previous one until the
	// FinalDay (or until it was read after it once), and every month after
	// the last final one (a server that was off catches up), within the
	// daily retention.
	window, final := cur, cur
	if now.UTC().Day() <= FinalDay {
		window, final = prev, prev
	} else if st.FinalThrough.IsZero() || st.FinalThrough.Before(cur) {
		window = prev
	}
	if !st.From.IsZero() && !st.FinalThrough.IsZero() && st.FinalThrough.Before(window) {
		window = st.FinalThrough
	}
	if window.Before(p.pruneBefore) {
		window = p.pruneBefore
	}
	p.finalThrough = final

	// Monthly: the window, plus history not read yet (the first read, or a
	// longer history now served), plus the monthly credit re-read.
	if maxHistory <= 0 {
		maxHistory = DefaultHistoryMonths
	}
	history := maxHistory
	if st.HistoryMonths > 0 && st.HistoryMonths < maxHistory && now.Sub(st.HistoryCheckedAt) < HistoryRecheck {
		history = st.HistoryMonths
	}
	p.history = history
	monthlyFrom := window
	if target := cur.AddDate(0, -(history - 1), 0); st.From.IsZero() || target.Before(st.From) {
		if target.Before(monthlyFrom) {
			monthlyFrom = target
		}
	}
	if now.UTC().Day() > FinalDay && st.Recheck != cur.Format("2006-01") {
		p.recheck = cur.Format("2006-01")
		if r := cur.AddDate(0, -RecheckMonths, 0); r.Before(monthlyFrom) {
			monthlyFrom = r
		}
	}
	p.monthlyFrom = monthlyFrom
	monthEnd := cur.AddDate(0, 1, 0)
	for _, t := range []struct {
		group Grouping
		cube  Cube
	}{{ByRecordType, CubeRecordType}, {ByServiceUsage, CubeServiceUsage}, {ByServiceRegion, CubeServiceRegion}} {
		p.monthly = append(p.monthly, task{group: t.group, g: Month, cube: t.cube, from: monthlyFrom, to: p.tomorrow, replaceEnd: monthEnd})
	}

	// Daily: the window; the whole retention once the category table
	// changed (rows store their category).
	dailyFrom := window
	if st.CategoryVersion != CategoryVersion && !st.DailyFrom.IsZero() {
		dailyFrom = st.DailyFrom
		if dailyFrom.Before(p.pruneBefore) {
			dailyFrom = p.pruneBefore
		}
		if window.Before(dailyFrom) {
			dailyFrom = window
		}
	}
	p.dailyFrom = dailyFrom
	for _, t := range []struct {
		group Grouping
		cube  Cube
	}{{ByRecordType, CubeRecordType}, {ByServiceUsage, CubeServiceCategory}} {
		p.daily = append(p.daily, task{group: t.group, g: Day, cube: t.cube, from: dailyFrom, to: p.tomorrow, replaceEnd: p.tomorrow})
	}

	p.forecastFrom = today
	p.forecastTo = time.Date(today.Year()+1, 1, 1, 0, 0, 0, 0, time.UTC)
	return p
}

// requestsOn is the requests counted on day t.
func (st State) requestsOn(t time.Time) int { return st.Requests[DayStart(t).Format(time.DateOnly)] }

// RequestsThisMonth sums the requests counted in t's month.
func (st State) RequestsThisMonth(t time.Time) int {
	prefix := MonthStart(t).Format("2006-01")
	n := 0
	for day, c := range st.Requests {
		if len(day) >= 7 && day[:7] == prefix {
			n += c
		}
	}
	return n
}

// countRequests adds n requests on day t and forgets days older than
// RequestDays.
func (st *State) countRequests(t time.Time, n int) {
	if n <= 0 {
		return
	}
	if st.Requests == nil {
		st.Requests = map[string]int{}
	}
	st.Requests[DayStart(t).Format(time.DateOnly)] += n
	cutoff := DayStart(t).AddDate(0, 0, -RequestDays).Format(time.DateOnly)
	for day := range st.Requests {
		if day < cutoff {
			delete(st.Requests, day)
		}
	}
}
