package demo

import (
	"context"
	"testing"
	"time"

	"github.com/ByronGary/kunion/internal/finops"
)

func TestDemoFinOps(t *testing.T) {
	now := time.Date(2026, 11, 5, 15, 0, 0, 0, time.UTC)
	c, err := NewFinOps(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	d := c.Dataset()
	if d == nil || d.Empty() {
		t.Fatal("no data")
	}
	cur := finops.MonthStart(now)
	if !d.From().Equal(cur.AddDate(0, -demoMonths, 0)) || !d.DailyFrom().Equal(cur.AddDate(0, -(finops.DailyMonths-1), 0)) || d.State.LastError != "" {
		t.Errorf("state %+v", d.State)
	}
	// Every demo service has a category: the table keeps up with the names.
	for _, m := range demoMeters {
		if got := finops.CategoryOf(m.service, m.usage); got == finops.CatOther {
			t.Errorf("demo service %q (%s) has no category", m.service, m.usage)
		}
	}
	prev, _ := finops.ParsePeriod("month", "2026-10", now)
	s := finops.Summarize(d, prev, finops.ComparePrevious, now)
	if s.Total < 4000 || s.Total > 9000 || s.CompareTotal == nil || len(s.Budgets) != 1 {
		t.Errorf("October: total %v compare %v budgets %+v", s.Total, s.CompareTotal, s.Budgets)
	}
	yoy := finops.Summarize(d, prev, finops.CompareYear, now)
	if yoy.ChangePct == nil || *yoy.ChangePct < 0.1 {
		t.Errorf("year over year %+v", yoy.ChangePct)
	}
	cur2 := finops.Summarize(d, finops.PeriodOf(finops.KindMonth, now), finops.ComparePrevious, now)
	if cur2.Forecast == nil || cur2.CompareToDate == nil {
		t.Errorf("current month: forecast %v, to date %v", cur2.Forecast, cur2.CompareToDate)
	}
	// The data-transfer spike two months back is September's top mover up.
	sep, _ := finops.ParsePeriod("month", "2026-09", now)
	b := finops.Breakdown(d, sep, finops.ComparePrevious, finops.GroupService, now)
	if len(b.Movers.Up) == 0 || b.Movers.Up[0].Key != finops.ServiceEC2Other {
		t.Errorf("September movers %+v", b.Movers.Up)
	}
	year, _ := finops.ParsePeriod("year", "2025", now)
	ys := finops.Summarize(d, year, finops.ComparePrevious, now)
	if ys.Period.NoData || ys.Lines.Credits >= 0 {
		t.Errorf("2025: %+v %+v", ys.Period, ys.Lines)
	}
	t.Logf("October %.2f (Sep %.2f, Oct 2025 %.2f); November to date %.2f, forecast %.2f; 2025 %.2f (credits %.2f)",
		s.Total, *s.CompareTotal, *yoy.CompareTotal, cur2.Total, cur2.Forecast.Total, ys.Total, ys.Lines.Credits)
	for _, r := range finops.Breakdown(d, prev, finops.ComparePrevious, finops.GroupCategory, now).Rows {
		t.Logf("  %-24s %9.2f  %5.1f%%", r.Label, r.Amount, r.Share*100)
	}
}
