package finops

import (
	"cmp"
	"slices"
	"time"
)

// Series is one stacked series of a chart: an amount per bucket.
type Series struct {
	Key    string    `json:"key"`
	Label  string    `json:"label"`
	Values []float64 `json:"values"`
	// Total is the series' sum over the range (it orders the stack).
	Total float64 `json:"total"`
}

// TrendReport is the Trend report: monthly totals stacked by category or
// service.
type TrendReport struct {
	Currency string      `json:"currency"`
	By       string      `json:"by"`
	Months   []time.Time `json:"months"`
	// Series are gross (credits and refunds left out), stacked in order:
	// categories in table order, services largest first with the rest
	// folded into "Other services".
	Series []Series `json:"series"`
	// Net is each month's net total (nil: the month was not read).
	Net []*float64 `json:"net"`
	// Credits is each month's credits and refunds (negative).
	Credits []float64 `json:"credits"`
	// Forecast is the forecast still to come per month (current and later
	// months; nil elsewhere).
	Forecast []*float64 `json:"forecast"`
	// Budget is the monthly cost budget's limit per month (nil: none known
	// for that month). BudgetName names it.
	Budget     []*float64 `json:"budget"`
	BudgetName string     `json:"budgetName,omitempty"`
	// Folded lists the services summed into "Other services".
	Folded []string `json:"folded,omitempty"`
}

// TrendServices is how many services a service trend keeps apart.
const TrendServices = 8

// OtherServices keys the folded series of a service trend.
const OtherServices = "__other_services"

// Trend builds the Trend report over the months [from, to].
func Trend(d *Dataset, from, to time.Time, by string, now time.Time) TrendReport {
	from, to = MonthStart(from), MonthStart(to)
	if to.Before(from) {
		from, to = to, from
	}
	var months []time.Time
	for m := from; !m.After(to); m = m.AddDate(0, 1, 0) {
		months = append(months, m)
	}
	idx := map[time.Time]int{}
	for i, m := range months {
		idx[m] = i
	}
	end := to.AddDate(0, 1, 0)
	r := TrendReport{Currency: d.Currency, By: by, Months: months, Net: make([]*float64, len(months)), Credits: make([]float64, len(months)),
		Forecast: make([]*float64, len(months)), Budget: make([]*float64, len(months)), Series: []Series{}}
	if by != GroupService {
		r.By = GroupCategory
	}

	// Gross series.
	vals := map[string][]float64{}
	for _, row := range d.Rows(CubeServiceUsage, Month, from, end) {
		k := row.Dim1
		if r.By == GroupCategory {
			k = CategoryOf(row.Dim1, row.Dim2)
		}
		v, ok := vals[k]
		if !ok {
			v = make([]float64, len(months))
			vals[k] = v
		}
		v[idx[row.Start]] += row.Amount
	}
	r.Series, r.Folded = stack(vals, r.By)

	// Net totals and credits, for the months read.
	net := make([]float64, len(months))
	for _, row := range d.Rows(CubeRecordType, Month, from, end) {
		i := idx[row.Start]
		net[i] += row.Amount
		if row.Dim1 == RecordCredit || row.Dim1 == RecordRefund {
			r.Credits[i] += row.Amount
		}
	}
	for i, m := range months {
		r.Credits[i] = round2(r.Credits[i])
		if p := PeriodOf(KindMonth, m); !periodInfo(d, p, now).NoData {
			v := round2(net[i])
			r.Net[i] = &v
		}
	}

	// Forecast still to come.
	if !d.ForecastAt.IsZero() {
		for _, f := range d.Forecast {
			if i, ok := idx[MonthStart(f.Start)]; ok && (f.Currency == "" || f.Currency == d.Currency) && !MonthStart(f.Start).Before(MonthStart(now)) {
				mean, _, _ := d.toCome(f)
				v := round2(mean)
				r.Forecast[i] = &v
			}
		}
	}

	// The monthly cost budget for the whole account: the one with history
	// covering the most months, ties by name.
	var budget *Budget
	for i := range d.Budgets {
		b := &d.Budgets[i]
		if b.Type != "COST" || b.TimeUnit != "MONTHLY" || b.Filtered {
			continue
		}
		if budget == nil || len(b.History) > len(budget.History) || len(b.History) == len(budget.History) && b.Name < budget.Name {
			budget = b
		}
	}
	if budget != nil {
		r.BudgetName = budget.Name
		for i, m := range months {
			lim, ok := 0.0, false
			if j := slices.IndexFunc(budget.History, func(h BudgetPeriod) bool { return h.Start.Equal(m) }); j >= 0 {
				lim, ok = budget.History[j].Budgeted, true
			} else if !m.Before(MonthStart(now)) {
				lim, ok = budget.Limit, true // this month and later: today's limit
			}
			if ok && lim > 0 {
				v := round2(lim)
				r.Budget[i] = &v
			}
		}
	}
	return r
}

// DailyReport is the Daily detail report: one month's days stacked by
// category or service.
type DailyReport struct {
	Currency string      `json:"currency"`
	Month    PeriodInfo  `json:"month"`
	By       string      `json:"by"`
	Days     []time.Time `json:"days"`
	Series   []Series    `json:"series"`
	// Net is each day's net total (nil: the day was not read daily).
	Net []*float64 `json:"net"`
	// DailyFrom is the first day kept at daily granularity: months before
	// it have monthly totals only.
	DailyFrom time.Time `json:"dailyFrom,omitzero"`
	Folded    []string  `json:"folded,omitempty"`
}

// Daily builds the Daily detail report for month m.
func Daily(d *Dataset, m Period, by string, now time.Time) DailyReport {
	m = PeriodOf(KindMonth, m.Start)
	r := DailyReport{Currency: d.Currency, Month: periodInfo(d, m, now), By: by, Series: []Series{}, DailyFrom: d.DailyFrom()}
	if by != GroupService {
		r.By = GroupCategory
	}
	end := m.End
	if t := d.Through(); t.Before(end) && t.After(m.Start) {
		end = t
	}
	for day := m.Start; day.Before(end); day = day.AddDate(0, 0, 1) {
		r.Days = append(r.Days, day)
	}
	idx := map[time.Time]int{}
	for i, day := range r.Days {
		idx[day] = i
	}
	vals := map[string][]float64{}
	for _, row := range d.Rows(CubeServiceCategory, Day, m.Start, end) {
		k := row.Dim2
		if r.By == GroupService {
			k = row.Dim1
		}
		v, ok := vals[k]
		if !ok {
			v = make([]float64, len(r.Days))
			vals[k] = v
		}
		v[idx[row.Start]] += row.Amount
	}
	r.Series, r.Folded = stack(vals, r.By)
	net := make([]float64, len(r.Days))
	for _, row := range d.Rows(CubeRecordType, Day, m.Start, end) {
		net[idx[row.Start]] += row.Amount
	}
	r.Net = make([]*float64, len(r.Days))
	for i, day := range r.Days {
		if d.coveredDay(day) {
			v := round2(net[i])
			r.Net[i] = &v
		}
	}
	return r
}

// BudgetsReport lists the account's budgets.
type BudgetsReport struct {
	Currency string        `json:"currency"`
	AsOf     time.Time     `json:"asOf,omitzero"`
	Budgets  []BudgetEntry `json:"budgets"`
}

// BudgetEntry is a budget with its current period's status and history.
type BudgetEntry struct {
	Budget
	State string  `json:"state"`
	Used  float64 `json:"used"`
	// Breaches counts the history's periods over budget.
	Breaches int `json:"breaches"`
}

// BudgetReport builds the Budgets report: every budget, cost budgets first.
func BudgetReport(d *Dataset) BudgetsReport {
	r := BudgetsReport{Currency: d.Currency, AsOf: d.BudgetsAt, Budgets: []BudgetEntry{}}
	for _, b := range d.Budgets {
		e := BudgetEntry{Budget: b}
		var f *float64
		if b.HasForecast {
			f = &b.Forecast
		}
		e.State = budgetState(b.Actual, f, b.Limit)
		if b.Limit > 0 {
			e.Used = round4(b.Actual / b.Limit)
		}
		for _, h := range b.History {
			if h.Budgeted > 0 && h.Actual > h.Budgeted {
				e.Breaches++
			}
		}
		e.History = slices.Clone(b.History)
		slices.SortFunc(e.History, func(a, b BudgetPeriod) int { return a.Start.Compare(b.Start) })
		r.Budgets = append(r.Budgets, e)
	}
	slices.SortFunc(r.Budgets, func(a, b BudgetEntry) int {
		if c := cmp.Compare(boolInt(a.Type != "COST"), boolInt(b.Type != "COST")); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return r
}

// stack orders series for a stacked chart: categories in table order, or
// services largest first with all but TrendServices folded into "Other
// services" (folded names them). Values are rounded; empty series dropped.
func stack(vals map[string][]float64, by string) (series []Series, folded []string) {
	totals := map[string]float64{}
	n := 0
	for k, v := range vals {
		n = len(v)
		for _, x := range v {
			totals[k] += x
		}
	}
	keys := sortedKeys(totals)
	if by == GroupCategory {
		slices.SortStableFunc(keys, categoryOrder)
	} else if len(keys) > TrendServices {
		other := make([]float64, n)
		for _, k := range keys[TrendServices:] {
			for i, x := range vals[k] {
				other[i] += x
			}
			totals[OtherServices] += totals[k]
			folded = append(folded, k)
		}
		vals[OtherServices] = other
		keys = append(keys[:TrendServices:TrendServices], OtherServices)
	}
	series = []Series{}
	for _, k := range keys {
		if round2(totals[k]) == 0 {
			continue
		}
		label := k
		switch {
		case by == GroupCategory:
			label = CategoryLabel(k)
		case k == OtherServices:
			label = "Other services"
		}
		v := make([]float64, len(vals[k]))
		for i, x := range vals[k] {
			v[i] = round2(x)
		}
		series = append(series, Series{Key: k, Label: label, Values: v, Total: round2(totals[k])})
	}
	return series, folded
}
