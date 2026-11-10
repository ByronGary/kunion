package finops

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"
)

func TestCategoryOf(t *testing.T) {
	cases := []struct{ service, usage, want string }{
		{ServiceEC2Compute, "BoxUsage:t3.large", CatCompute},
		{ServiceEC2Other, "EBS:VolumeUsage.gp3", CatStorage},
		{ServiceEC2Other, "USE1-EBS:SnapshotUsage", CatStorage},
		{ServiceEC2Other, "USE1-NatGateway-Hours", CatNetworking},
		{ServiceEC2Other, "NatGateway-Bytes", CatNetworking},
		{ServiceEC2Other, "USE1-USW2-AWS-Out-Bytes", CatNetworking},
		{ServiceEC2Other, "AWS-Out-Bytes", CatNetworking}, // us-east-1: no region prefix
		{ServiceEC2Other, "EU-DataTransfer-Regional-Bytes", CatNetworking},
		{ServiceEC2Other, "USE1-ElasticIP:IdleAddress", CatNetworking},
		{ServiceEC2Other, "VPN-Usage-Hours:ipsec.1", CatNetworking}, // "VPN-" is not a region
		{ServiceEC2Other, "USE1-CPUCredits:t3", CatCompute},
		{ServiceEC2Other, "Unheard-Of", CatCompute},
		{"Amazon Virtual Private Cloud", "USE1-PublicIPv4:InUseAddress", CatNetworking},
		{"Amazon Relational Database Service", "", CatDatabase},
		{"Amazon EC2 Container Registry (ECR)", "", CatContainers},
		{"Claude 3.5 Sonnet (Amazon Bedrock Edition)", "", CatAI},
		{"AmazonCloudWatch", "", CatManagement},
		{ServiceTax, "Tax", CatTax},
		{"Some New Service", "Thing", CatOther},
	}
	for _, c := range cases {
		if got := CategoryOf(c.service, c.usage); got != c.want {
			t.Errorf("CategoryOf(%q, %q) = %s, want %s", c.service, c.usage, got, c.want)
		}
	}
	// No service sits in two categories.
	seen := map[string]string{}
	for _, c := range Categories {
		for _, s := range c.Services {
			if prev, dup := seen[s]; dup {
				t.Errorf("%q is in %s and %s", s, prev, c.Key)
			}
			seen[s] = c.Key
		}
	}
	if !knownService("Llama 3 (Amazon Bedrock Edition)") || knownService("Some New Service") {
		t.Error("knownService")
	}
}

func TestParsePeriod(t *testing.T) {
	now := d("2026-11-05")
	cases := []struct {
		kind, at  string
		start     string
		label, ad string
	}{
		{"month", "2026-10", "2026-10-01", "October 2026", "2026-10"},
		{"month", "", "2026-11-01", "November 2026", "2026-11"},
		{"quarter", "2026-Q4", "2026-10-01", "Q4 2026", "2026-Q4"},
		{"quarter", "2026-q1", "2026-01-01", "Q1 2026", "2026-Q1"},
		{"quarter", "", "2026-10-01", "Q4 2026", "2026-Q4"},
		{"year", "2025", "2025-01-01", "2025", "2025"},
		{"", "", "2026-11-01", "November 2026", "2026-11"},
	}
	for _, c := range cases {
		p, err := ParsePeriod(c.kind, c.at, now)
		if err != nil {
			t.Fatalf("%s %s: %v", c.kind, c.at, err)
		}
		if !p.Start.Equal(d(c.start)) || p.Label() != c.label || p.At() != c.ad {
			t.Errorf("%s %s = %v %q %q", c.kind, c.at, p.Start, p.Label(), p.At())
		}
	}
	for _, bad := range [][2]string{{"week", ""}, {"month", "2026-13"}, {"quarter", "2026-Q5"}, {"quarter", "2026-4"}, {"year", "26"}, {"year", "1900"}} {
		if _, err := ParsePeriod(bad[0], bad[1], now); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
	q4, _ := ParsePeriod("quarter", "2026-Q4", now)
	if got := q4.Previous().At(); got != "2026-Q3" {
		t.Errorf("previous of Q4 = %s", got)
	}
	if got := q4.YearAgo().At(); got != "2025-Q4" {
		t.Errorf("year ago = %s", got)
	}
	jan, _ := ParsePeriod("month", "2026-01", now)
	if got := jan.Previous().At(); got != "2025-12" {
		t.Errorf("previous of January = %s", got)
	}
	if !q4.Current(now) || q4.Closed(now) || !jan.Closed(now) || len(q4.Months()) != 3 {
		t.Error("current/closed/months")
	}
}

func TestPlanRefresh(t *testing.T) {
	at := func(s string) time.Time { return d(s).Add(9 * time.Hour) }
	// First read on the 5th: history plus the window from the previous month.
	p := planRefresh(at("2026-11-05"), State{}, DefaultHistoryMonths)
	if !p.monthlyFrom.Equal(d("2023-10-01")) || !p.dailyFrom.Equal(d("2026-10-01")) || !p.finalThrough.Equal(d("2026-10-01")) {
		t.Errorf("first read on the 5th: monthly %v daily %v final %v", p.monthlyFrom, p.dailyFrom, p.finalThrough)
	}
	if len(p.monthly) != 3 || len(p.daily) != 2 || !p.tomorrow.Equal(d("2026-11-06")) || p.recheck != "" {
		t.Errorf("tasks: %d monthly, %d daily, tomorrow %v, recheck %q", len(p.monthly), len(p.daily), p.tomorrow, p.recheck)
	}
	if !p.forecastTo.Equal(d("2027-01-01")) || !p.pruneBefore.Equal(d("2025-11-01")) {
		t.Errorf("forecast to %v, prune before %v", p.forecastTo, p.pruneBefore)
	}
	// Limited history, checked recently: 14 months.
	st := State{From: d("2025-10-01"), Through: d("2026-11-06"), FinalThrough: d("2026-10-01"), HistoryMonths: 14, HistoryCheckedAt: at("2026-11-01"),
		DailyFrom: d("2026-10-01"), CategoryVersion: CategoryVersion}
	p = planRefresh(at("2026-11-08"), st, DefaultHistoryMonths)
	if !p.monthlyFrom.Equal(d("2026-10-01")) || p.history != 14 {
		t.Errorf("limited history: monthly from %v, history %d", p.monthlyFrom, p.history)
	}
	// After the 10th: the previous month once more (then it is final), and
	// the month's credit re-read.
	p = planRefresh(at("2026-11-12"), st, DefaultHistoryMonths)
	if !p.dailyFrom.Equal(d("2026-10-01")) || !p.finalThrough.Equal(d("2026-11-01")) || p.recheck != "2026-11" || !p.monthlyFrom.Equal(d("2026-08-01")) {
		t.Errorf("after the 10th: daily %v final %v recheck %q monthly %v", p.dailyFrom, p.finalThrough, p.recheck, p.monthlyFrom)
	}
	st.FinalThrough, st.Recheck = d("2026-11-01"), "2026-11"
	p = planRefresh(at("2026-11-13"), st, DefaultHistoryMonths)
	if !p.dailyFrom.Equal(d("2026-11-01")) || !p.monthlyFrom.Equal(d("2026-11-01")) {
		t.Errorf("settled: daily %v monthly %v", p.dailyFrom, p.monthlyFrom)
	}
	// A longer history is tried again after HistoryRecheck.
	p = planRefresh(at("2026-12-13"), st, DefaultHistoryMonths)
	if p.history != DefaultHistoryMonths || !p.monthlyFrom.Equal(d("2023-11-01")) {
		t.Errorf("history recheck: %d from %v", p.history, p.monthlyFrom)
	}
	// Off for two months: catch up from the last final month.
	st.HistoryCheckedAt = at("2027-01-20")
	p = planRefresh(at("2027-01-20"), st, DefaultHistoryMonths)
	if !p.dailyFrom.Equal(d("2026-11-01")) {
		t.Errorf("catch-up from %v", p.dailyFrom)
	}
	// A new category table re-reads the daily retention.
	st2 := st
	st2.CategoryVersion, st2.DailyFrom = CategoryVersion-1, d("2025-01-01")
	p = planRefresh(at("2026-11-13"), st2, DefaultHistoryMonths)
	if !p.dailyFrom.Equal(d("2025-11-01")) {
		t.Errorf("category re-read from %v", p.dailyFrom)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.006 }

func newTestCollector(src *fakeSource, now time.Time) (*Collector, *MemoryStore) {
	st := NewMemoryStore()
	return &Collector{Source: src, Store: st, Now: func() time.Time { return now }}, st
}

func TestCollectorEndToEnd(t *testing.T) {
	ctx := context.Background()
	now := d("2026-11-05").Add(15 * time.Hour)
	src := demoAccount()
	c, _ := newTestCollector(src, now)
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	ds := c.Dataset()
	if ds == nil || ds.Empty() {
		t.Fatal("no dataset")
	}
	// The 38-month read was refused; the 14-month one served.
	if ds.State.HistoryMonths != ProviderHistoryMonths || !ds.State.From.Equal(d("2025-10-01")) || !ds.State.Through.Equal(d("2026-11-06")) {
		t.Errorf("history: %+v", ds.State)
	}
	if !ds.State.DailyFrom.Equal(d("2026-10-01")) || ds.State.LastError != "" || ds.State.CategoryVersion != CategoryVersion {
		t.Errorf("daily: %+v", ds.State)
	}
	// 1 refused + 3 monthly + 2 daily + 1 forecast.
	if got := ds.State.requestsOn(now); got != 7 || src.requests != 7 {
		t.Errorf("requests %d (source %d), want 7", got, src.requests)
	}

	// October: the whole month, every line.
	oct, _ := ParsePeriod("month", "2026-10", now)
	s := Summarize(ds, oct, ComparePrevious, now)
	want := src.truth(d("2026-10-01"), d("2026-11-01"), nil)
	if !near(s.Total, want) || !s.Period.Covered || s.Period.Current {
		t.Errorf("October total %v, want %v (%+v)", s.Total, want, s.Period)
	}
	if !near(s.Lines.Credits, -5) || !near(s.Lines.Tax, 3) || !near(s.Lines.Total(), s.Total) {
		t.Errorf("lines %+v", s.Lines)
	}
	sep := src.truth(d("2026-09-01"), d("2026-10-01"), nil)
	if s.CompareTotal == nil || !near(*s.CompareTotal, sep) || s.Change == nil || !near(*s.Change, want-sep) {
		t.Errorf("compare %v change %v", s.CompareTotal, s.Change)
	}
	if len(s.Budgets) != 1 || s.Budgets[0].State != BudgetUnder || s.Budgets[0].Actual != 70 {
		t.Errorf("October budget %+v", s.Budgets)
	}
	sepSum := Summarize(ds, oct.Previous(), ComparePrevious, now)
	if len(sepSum.Budgets) != 1 || sepSum.Budgets[0].State != BudgetOver {
		t.Errorf("September budget %+v", sepSum.Budgets)
	}
	// Year-over-year: October 2025 was read (history starts there).
	yoy := Summarize(ds, oct, CompareYear, now)
	if yoy.CompareTotal == nil || !near(*yoy.CompareTotal, src.truth(d("2025-10-01"), d("2025-11-01"), nil)) {
		t.Errorf("year-over-year compare %v", yoy.CompareTotal)
	}
	// 2026 against 2025, read only from October: a total, no change.
	y26, _ := ParsePeriod("year", "2026", now)
	if s := Summarize(ds, y26, ComparePrevious, now); s.CompareTotal == nil || s.Change != nil || !s.Compare.Partial {
		t.Errorf("2026 vs 2025: %v %v %+v", s.CompareTotal, s.Change, s.Compare)
	}
	if b := Breakdown(ds, y26, ComparePrevious, GroupCategory, now); b.CompareTotal != nil || b.NoCompare == "" {
		t.Errorf("2026 vs 2025 breakdown: %q", b.NoCompare)
	}
	// September 2025 was never read: unknown, not zero.
	aug, _ := ParsePeriod("month", "2025-09", now)
	if a := Summarize(ds, aug, ComparePrevious, now); !a.Period.NoData || a.CompareTotal != nil {
		t.Errorf("September 2025: %+v", a.Period)
	}

	// November: running; to date, compared to date, forecast to the end.
	nov, _ := ParsePeriod("month", "", now)
	s = Summarize(ds, nov, ComparePrevious, now)
	mtd := src.truth(d("2026-11-01"), d("2026-11-06"), nil)
	if !s.Period.Current || !near(s.Total, mtd) || s.Days != 5 {
		t.Errorf("November to date %v, want %v (days %d)", s.Total, mtd, s.Days)
	}
	if s.CompareToDate == nil || !near(*s.CompareToDate, src.truth(d("2026-10-01"), d("2026-10-06"), nil)) {
		t.Errorf("compare to date %v", s.CompareToDate)
	}
	// Cost Explorer forecasts the current month as its total (spend to date
	// included): still to come is that less what was read, today included.
	rest := src.truth(d("2026-11-06"), d("2026-12-01"), nil)
	if s.Forecast == nil || !near(s.Forecast.Remaining, rest) || !near(s.Forecast.Total, src.truth(d("2026-11-01"), d("2026-12-01"), nil)) {
		t.Errorf("forecast %+v, want remaining %v", s.Forecast, rest)
	}
	if len(s.Budgets) != 1 || s.Budgets[0].Actual != 12 || s.Budgets[0].Forecast == nil {
		t.Errorf("November budget %+v", s.Budgets)
	}
	// Q4 and the year.
	q4, _ := ParsePeriod("quarter", "2026-Q4", now)
	if s := Summarize(ds, q4, ComparePrevious, now); !near(s.Total, src.truth(d("2026-10-01"), d("2026-11-06"), nil)) || s.Forecast == nil {
		t.Errorf("Q4 %v forecast %v", s.Total, s.Forecast)
	}
	y25, _ := ParsePeriod("year", "2025", now)
	if s := Summarize(ds, y25, ComparePrevious, now); !s.Period.Partial || !near(s.Total, src.truth(d("2025-10-01"), d("2026-01-01"), nil)) {
		t.Errorf("2025: %+v %v", s.Period, s.Total)
	}

	// Breakdown by category: EC2 - Other is split; rows and credits add up.
	b := Breakdown(ds, oct, ComparePrevious, GroupCategory, now)
	cats := map[string]Item{}
	var gross float64
	for _, it := range b.Rows {
		cats[it.Key] = it
		gross += it.Amount
	}
	if !near(cats[CatStorage].Amount, 0.30*31+0.05*31) || !near(cats[CatNetworking].Amount, 0.12*31) || !near(cats[CatCompute].Amount, 2.00*31) {
		t.Errorf("categories %+v", cats)
	}
	if _, ok := cats[CatOther]; !ok || cats[CatTax].Amount != 3 {
		t.Errorf("other and tax: %+v", cats)
	}
	if !near(gross, b.Gross) || !near(b.Gross+b.Credits+b.Refunds, b.Total) || !near(b.Total, want) {
		t.Errorf("gross %v + credits %v = total %v (want %v)", b.Gross, b.Credits, b.Total, want)
	}
	if order := keysOf(b.Rows); !slices.IsSortedFunc(order, categoryOrder) {
		t.Errorf("category order %v", order)
	}
	// Networking fell: the NAT gateway stopped at the end of August, so
	// September vs October has none; September vs August moves down.
	bs := Breakdown(ds, oct.Previous(), ComparePrevious, GroupCategory, now)
	if len(bs.Movers.Down) == 0 || bs.Movers.Down[0].Key != CatNetworking {
		t.Errorf("September movers %+v", bs.Movers)
	}
	// By service, the drill-down holds usage types with their categories.
	bsvc := Breakdown(ds, oct, ComparePrevious, GroupService, now)
	i := slices.IndexFunc(bsvc.Rows, func(it Item) bool { return it.Key == ServiceEC2Other })
	if i < 0 || bsvc.Rows[i].Category != "" || len(bsvc.Rows[i].Children) == 0 || bsvc.Rows[i].Children[0].Category != CatStorage {
		t.Errorf("EC2 - Other %+v", bsvc.Rows)
	}
	if last := bsvc.Rows[len(bsvc.Rows)-1]; last.Key != ServiceTax {
		t.Errorf("tax not last: %v", keysOf(bsvc.Rows))
	}
	breg := Breakdown(ds, oct, ComparePrevious, GroupRegion, now)
	if j := slices.IndexFunc(breg.Rows, func(it Item) bool { return it.Key == "eu-west-1" }); j < 0 || !near(breg.Rows[j].Amount, 0.05*31) {
		t.Errorf("regions %+v", breg.Rows)
	}

	// Trend: 13 months to November, with budget and forecast.
	tr := Trend(ds, d("2025-11-01"), d("2026-11-01"), GroupCategory, now)
	if len(tr.Months) != 13 || tr.Net[0] == nil || tr.BudgetName != "Overall" || tr.Budget[11] == nil || *tr.Budget[11] != 90 || tr.Forecast[12] == nil {
		t.Fatalf("trend %+v", tr)
	}
	if !near(*tr.Net[11], want) || !near(tr.Credits[11], -5) {
		t.Errorf("trend October net %v credits %v", *tr.Net[11], tr.Credits[11])
	}
	// Daily detail for October: 31 days; November so far: 5.
	dy := Daily(ds, oct, GroupCategory, now)
	if len(dy.Days) != 31 || dy.Net[0] == nil || !near(*dy.Net[0], src.truth(d("2026-10-01"), d("2026-10-02"), nil)) {
		t.Errorf("October daily: %d days, first %v", len(dy.Days), dy.Net[0])
	}
	if dn := Daily(ds, nov, GroupService, now); len(dn.Days) != 5 {
		t.Errorf("November daily: %d days", len(dn.Days))
	}
	// September 2026 has no daily rows: monthly only.
	if ds := Daily(ds, oct.Previous(), GroupCategory, now); ds.Net[0] != nil {
		t.Error("September should have no daily rows")
	}

	// A second refresh the same day reads only the window.
	src.requests = 0
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	if src.requests != 6 {
		t.Errorf("second refresh: %d requests, want 6", src.requests)
	}
	if !c.Dataset().State.From.Equal(d("2025-10-01")) {
		t.Error("history kept")
	}
}

func keysOf(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Key
	}
	return out
}

func TestRequestCap(t *testing.T) {
	ctx := context.Background()
	now := d("2026-11-05").Add(15 * time.Hour)
	src := demoAccount()
	src.historyStart = time.Time{}
	c, _ := newTestCollector(src, now)
	c.MaxRequestsPerDay = 2
	err := c.RefreshNow(ctx)
	if !errors.Is(err, ErrRequestCap) {
		t.Fatalf("err %v", err)
	}
	ds := c.Dataset()
	if ds.State.requestsOn(now) != 2 || ds.State.LastError == "" || ds.State.Through.IsZero() {
		t.Errorf("state %+v", ds.State)
	}
	// Totals were read before the cap: the summary works.
	oct, _ := ParsePeriod("month", "2026-10", now)
	if s := Summarize(ds, oct, ComparePrevious, now); s.Total == 0 {
		t.Error("no total")
	}
	// Tomorrow the cap is fresh.
	c.Now = func() time.Time { return now.Add(24 * time.Hour) }
	c.MaxRequestsPerDay = 20
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshErrorKeepsData(t *testing.T) {
	ctx := context.Background()
	now := d("2026-11-05").Add(15 * time.Hour)
	src := demoAccount()
	c, _ := newTestCollector(src, now)
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	before := c.Dataset()
	src.costsErr = errors.New("AccessDeniedException")
	c.Now = func() time.Time { return now.Add(9 * time.Hour) }
	if err := c.RefreshNow(ctx); err == nil {
		t.Fatal("want an error")
	}
	after := c.Dataset()
	if after.State.LastError == "" || !after.State.LastRefresh.Equal(before.State.LastRefresh) || after.Empty() {
		t.Errorf("after error: %+v", after.State)
	}
	if due := c.due(); !due.Equal(after.State.LastAttempt.Add(ErrorRetry)) {
		t.Errorf("retry at %v", due)
	}
	// No forecast yet is not an error.
	src.costsErr, src.forecastErr = nil, ErrNoForecast
	c.Now = func() time.Time { return now.Add(11 * time.Hour) }
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	if ds := c.Dataset(); ds.Forecast != nil {
		t.Errorf("forecast %v", ds.Forecast)
	}
}

func TestCollectorFollower(t *testing.T) {
	ctx := context.Background()
	now := d("2026-11-05").Add(15 * time.Hour)
	src := demoAccount()
	leader, store := newTestCollector(src, now)
	if err := leader.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	f := &Collector{Source: src, Store: store, Now: func() time.Time { return now }}
	f.init()
	if err := f.identify(ctx); err != nil {
		t.Fatal(err)
	}
	if f.Dataset() == nil || f.Dataset().Version != leader.Dataset().Version {
		t.Fatal("follower did not load")
	}
	v := f.Dataset().Version
	leader.Now = func() time.Time { return now.Add(9 * time.Hour) }
	if err := leader.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.reloadIfChanged(ctx); err != nil || f.Dataset().Version == v {
		t.Errorf("follower did not reload: %v", err)
	}
	if st := f.Status(); st.Leader || st.Identity == nil || st.RequestsToday == 0 || st.RequestCostMonth == 0 {
		t.Errorf("status %+v", st)
	}
}

func TestDatasetCurrency(t *testing.T) {
	rows := []Row{
		{Cube: CubeRecordType, Granularity: Month, Start: d("2026-10-01"), Dim1: "Usage", Amount: 10, Currency: "USD"},
		{Cube: CubeRecordType, Granularity: Month, Start: d("2026-10-01"), Dim1: "Usage", Amount: 7, Currency: "USD"},
		{Cube: CubeRecordType, Granularity: Month, Start: d("2026-10-01"), Dim1: "Usage", Amount: 5, Currency: "EUR"},
	}
	ds := NewDataset(Identity{Provider: "aws", Account: "1"}, rows)
	if ds.Currency != "USD" || !slices.Equal(ds.Others, []string{"EUR"}) || len(ds.Rows(CubeRecordType, Month, d("2026-01-01"), d("2027-01-01"))) != 2 {
		t.Errorf("currency %s others %v", ds.Currency, ds.Others)
	}
}

func TestMemoryStoreReplace(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryStore()
	row := func(day string, v float64) Row {
		return Row{Start: d(day), Dim1: "Usage", Amount: v, Currency: "USD"}
	}
	_ = m.Replace(ctx, "a", CubeRecordType, Day, d("2026-10-01"), d("2026-10-04"), []Row{row("2026-10-01", 1), row("2026-10-02", 2), row("2026-10-03", 3)})
	_ = m.Replace(ctx, "a", CubeRecordType, Day, d("2026-10-02"), d("2026-10-04"), []Row{row("2026-10-03", 30), row("2026-10-09", 9)}) // out of range: dropped
	rows, _ := m.Load(ctx, "a")
	var got []float64
	for _, r := range rows {
		got = append(got, r.Amount)
	}
	if !slices.Equal(got, []float64{1, 30}) {
		t.Errorf("rows %v", got)
	}
	_ = m.PruneDays(ctx, "a", d("2026-10-02"))
	if rows, _ := m.Load(ctx, "a"); len(rows) != 1 {
		t.Errorf("pruned %v", rows)
	}
	if v, _ := m.Version(ctx, "a"); v != 3 {
		t.Errorf("version %d", v)
	}
	if _, err := m.GetDoc(ctx, "a", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("doc %v", err)
	}
}

func TestBreakdownRunningPeriod(t *testing.T) {
	ctx := context.Background()
	now := d("2026-11-05").Add(15 * time.Hour)
	src := demoAccount()
	c, _ := newTestCollector(src, now)
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	ds := c.Dataset()
	nov, _ := ParsePeriod("month", "2026-11", now)
	b := Breakdown(ds, nov, ComparePrevious, GroupCategory, now)
	if !b.CompareToDate || b.Days != 5 || b.NoCompare != "" {
		t.Fatalf("November: to date %v, %d days, %q", b.CompareToDate, b.Days, b.NoCompare)
	}
	// The same five days of October, not the whole month.
	want := src.truth(d("2026-10-01"), d("2026-10-06"), nil)
	if b.CompareTotal == nil || !near(*b.CompareTotal, want) {
		t.Errorf("compare total %v, want %v", b.CompareTotal, want)
	}
	cat := b.Rows[slices.IndexFunc(b.Rows, func(it Item) bool { return it.Key == CatCompute })]
	if cat.Compare == nil || !near(*cat.Compare, 2.00*5) || cat.Change == nil || !near(*cat.Change, 0) {
		t.Errorf("compute %+v", cat)
	}
	// Services are compared; their usage types are not (daily rows stop there).
	if len(cat.Children) == 0 || cat.Children[0].Compare == nil || len(cat.Children[0].Children) == 0 || cat.Children[0].Children[0].Compare != nil {
		t.Errorf("compute children %+v", cat.Children)
	}
	if len(b.Movers.Up)+len(b.Movers.Down) > 2 {
		t.Errorf("a steady account has few movers to date: %+v", b.Movers)
	}
	// Regions have no daily rows: no comparison while the month runs.
	if r := Breakdown(ds, nov, ComparePrevious, GroupRegion, now); r.CompareTotal != nil || r.NoCompare == "" {
		t.Errorf("regions: %+v", r.NoCompare)
	}
	// The running quarter against Q3: July whole, August's first days by
	// day, which were never read daily here.
	q4, _ := ParsePeriod("quarter", "2026-Q4", now)
	if r := Breakdown(ds, q4, ComparePrevious, GroupService, now); r.CompareTotal != nil || r.NoCompare == "" || r.Days != 36 {
		t.Errorf("Q4: %+v %d", r.NoCompare, r.Days)
	}
	// The summary agrees.
	if s := Summarize(ds, nov, ComparePrevious, now); s.CompareToDate == nil || !near(*s.CompareToDate, want) {
		t.Errorf("summary to date %v", s.CompareToDate)
	}
}

func TestWarningsAndBackoff(t *testing.T) {
	ctx := context.Background()
	now := d("2026-11-05").Add(15 * time.Hour)
	src := demoAccount()
	c, _ := newTestCollector(src, now)
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatal(err)
	}
	// Budgets and the forecast failing leave the refresh good: warnings,
	// the previous budgets kept, the next refresh on the usual schedule.
	src.budgetsErr = errors.New("AccessDeniedException: budgets:ViewBudget")
	src.forecastErr = errors.New("ServiceUnavailable")
	c.Now = func() time.Time { return now.Add(9 * time.Hour) }
	if err := c.RefreshNow(ctx); err != nil {
		t.Fatalf("budgets and forecast failing must not fail the refresh: %v", err)
	}
	ds := c.Dataset()
	if ds.State.LastError != "" || len(ds.State.Warnings) != 2 || len(ds.Budgets) != 1 || len(ds.Forecast) == 0 {
		t.Errorf("state %+v, budgets %d, forecast %d", ds.State, len(ds.Budgets), len(ds.Forecast))
	}
	if due := c.due(); !due.Equal(ds.State.LastRefresh.Add(c.Refresh)) {
		t.Errorf("due %v", due)
	}
	// Cost data failing backs off: 1h, 2h, 4h, … up to the refresh interval.
	src.budgetsErr, src.forecastErr = nil, nil
	src.costsErr = errors.New("AccessDeniedException: ce:GetCostAndUsage")
	for i, want := range []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 8 * time.Hour} {
		at := now.Add(time.Duration(10+i) * time.Hour)
		c.Now = func() time.Time { return at }
		if err := c.RefreshNow(ctx); err == nil {
			t.Fatal("want an error")
		}
		if got := c.due().Sub(at); got != want {
			t.Errorf("failure %d: retry in %v, want %v", i+1, got, want)
		}
	}
	src.costsErr = nil
	if err := c.RefreshNow(ctx); err != nil || c.Dataset().State.Failures != 0 || len(c.Dataset().State.Warnings) != 0 {
		t.Errorf("recovered: %v %+v", err, c.Dataset().State)
	}
}
