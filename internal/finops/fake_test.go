package finops

import (
	"context"
	"math"
	"sort"
	"time"
)

// meter is one line of a synthetic bill: a daily amount over days.
type meter struct {
	service, usage, region, record string
	from, to                       time.Time // to zero: no end
	daily                          func(day time.Time) float64
}

// fakeSource serves a synthetic account the way Cost Explorer would: any
// query is the meters summed over its days, grouped as asked; history
// before historyStart is refused like an account without multi-year data.
type fakeSource struct {
	id           Identity
	meters       []meter
	historyStart time.Time // queries starting earlier get ErrHistoryLimit
	pageLines    int       // lines per request (page); default 500
	requests     int
	queries      []Query
	budgets      []Budget
	forecastErr  error
	costsErr     error
	budgetsErr   error
}

func (f *fakeSource) Identity(context.Context) (Identity, error) { return f.id, nil }

func (f *fakeSource) Costs(_ context.Context, q Query) (Result, error) {
	f.queries = append(f.queries, q)
	if f.costsErr != nil {
		return Result{Requests: 1}, f.costsErr
	}
	if !f.historyStart.IsZero() && q.Start.Before(f.historyStart) {
		f.requests++
		return Result{Requests: 1}, ErrHistoryLimit
	}
	type key struct {
		start      time.Time
		dim1, dim2 string
	}
	sum := map[key]float64{}
	for _, m := range f.meters {
		if q.ExcludeCredits && (m.record == RecordCredit || m.record == RecordRefund) {
			continue
		}
		for day := q.Start; day.Before(q.End); day = day.AddDate(0, 0, 1) {
			if day.Before(m.from) || (!m.to.IsZero() && !day.Before(m.to)) {
				continue
			}
			start := day
			if q.Granularity == Month {
				start = MonthStart(day)
			}
			var k key
			switch q.Group {
			case ByRecordType:
				k = key{start, m.record, ""}
			case ByServiceUsage:
				k = key{start, m.service, m.usage}
			case ByServiceRegion:
				k = key{start, m.service, m.region}
			}
			sum[k] += m.daily(day)
		}
	}
	var lines []Line
	for k, v := range sum {
		lines = append(lines, Line{Start: k.start, Dim1: k.dim1, Dim2: k.dim2, Amount: v, Currency: "USD"})
	}
	sort.Slice(lines, func(i, j int) bool {
		a, b := lines[i], lines[j]
		if !a.Start.Equal(b.Start) {
			return a.Start.Before(b.Start)
		}
		if a.Dim1 != b.Dim1 {
			return a.Dim1 < b.Dim1
		}
		return a.Dim2 < b.Dim2
	})
	per := f.pageLines
	if per <= 0 {
		per = 500
	}
	pages := max(1, int(math.Ceil(float64(len(lines))/float64(per))))
	if q.MaxRequests > 0 && pages > q.MaxRequests {
		f.requests += q.MaxRequests
		return Result{Requests: q.MaxRequests}, ErrRequestCap
	}
	f.requests += pages
	return Result{Lines: lines, Requests: pages}, nil
}

func (f *fakeSource) Forecast(_ context.Context, start, end time.Time) ([]ForecastMonth, int, error) {
	f.requests++
	if f.forecastErr != nil {
		return nil, 1, f.forecastErr
	}
	// Each month: the meters' amounts over its remaining days.
	var out []ForecastMonth
	for m := MonthStart(start); m.Before(end); m = m.AddDate(0, 1, 0) {
		from := m
		if start.After(from) {
			from = start
		}
		var v float64
		for _, mt := range f.meters {
			for day := from; day.Before(m.AddDate(0, 1, 0)); day = day.AddDate(0, 0, 1) {
				if !day.Before(mt.from) && (mt.to.IsZero() || day.Before(mt.to)) {
					v += mt.daily(day)
				}
			}
		}
		fm := ForecastMonth{Start: m, Mean: v, Low: v * 0.9, High: v * 1.1, Currency: "USD"}
		if start.After(m) {
			// Like Cost Explorer: the current month's forecast is its total.
			spent := f.truth(m, start, nil)
			fm.Mean, fm.Low, fm.High, fm.IncludesActual = v+spent, v*0.9+spent, v*1.1+spent, true
		}
		out = append(out, fm)
	}
	return out, 1, nil
}

func (f *fakeSource) Budgets(context.Context) ([]Budget, error) {
	if f.budgetsErr != nil {
		return nil, f.budgetsErr
	}
	return f.budgets, nil
}

// truth sums the meters over [from, to) as a report should: record types
// matching keep (nil keeps all).
func (f *fakeSource) truth(from, to time.Time, keep func(m meter) bool) float64 {
	var v float64
	for _, m := range f.meters {
		if keep != nil && !keep(m) {
			continue
		}
		for day := from; day.Before(to); day = day.AddDate(0, 0, 1) {
			if !day.Before(m.from) && (m.to.IsZero() || day.Before(m.to)) {
				v += m.daily(day)
			}
		}
	}
	return v
}

func d(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func flat(v float64) func(time.Time) float64 { return func(time.Time) float64 { return v } }

// firstOfMonth is v on each month's first day, else 0.
func firstOfMonth(v float64) func(time.Time) float64 {
	return func(t time.Time) float64 {
		if t.Day() == 1 {
			return v
		}
		return 0
	}
}

// demoAccount is a small account like the first test target: one
// always-on instance, its volume and IPv4, a NAT gateway that came and
// went, a database from June, monthly credits and tax.
func demoAccount() *fakeSource {
	return &fakeSource{
		id:           Identity{Provider: "aws", Account: "111122223333", ARN: "arn:aws:iam::111122223333:role/kunion"},
		historyStart: d("2025-10-01"), // 14 months, November 2026 included
		meters: []meter{
			{service: ServiceEC2Compute, usage: "BoxUsage:t3.large", region: "us-east-1", record: "Usage", from: d("2025-09-01"), daily: flat(2.00)},
			{service: ServiceEC2Other, usage: "EBS:VolumeUsage.gp3", region: "us-east-1", record: "Usage", from: d("2025-09-01"), daily: flat(0.30)},
			{service: ServiceEC2Other, usage: "NatGateway-Hours", region: "us-east-1", record: "Usage", from: d("2026-03-01"), to: d("2026-09-01"), daily: flat(1.08)},
			{service: "Amazon Virtual Private Cloud", usage: "USE1-PublicIPv4:InUseAddress", region: "us-east-1", record: "Usage", from: d("2025-09-01"), daily: flat(0.12)},
			{service: "Amazon Relational Database Service", usage: "USE1-InstanceUsage:db.t4g.micro", region: "us-east-1", record: "Usage", from: d("2026-06-01"), daily: flat(0.40)},
			{service: "Amazon Simple Storage Service", usage: "TimedStorage-ByteHrs", region: "eu-west-1", record: "Usage", from: d("2025-09-01"), daily: flat(0.05)},
			{service: "Some New Service", usage: "Thing", region: "us-east-1", record: "Usage", from: d("2026-10-01"), daily: flat(0.01)},
			{service: ServiceTax, usage: "Tax", region: "global", record: RecordTax, from: d("2025-09-01"), daily: firstOfMonth(3.00)},
			{service: ServiceEC2Compute, usage: "BoxUsage:t3.large", region: "us-east-1", record: RecordCredit, from: d("2026-01-01"), daily: firstOfMonth(-5.00)},
		},
		budgets: []Budget{{Name: "Overall", Type: "COST", TimeUnit: "MONTHLY", Limit: 90, Currency: "USD", Actual: 12, Forecast: 80, HasForecast: true,
			History: []BudgetPeriod{{Start: d("2026-09-01"), End: d("2026-10-01"), Budgeted: 90, Actual: 95}, {Start: d("2026-10-01"), End: d("2026-11-01"), Budgeted: 90, Actual: 70}}}},
	}
}
