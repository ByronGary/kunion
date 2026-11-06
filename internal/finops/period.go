package finops

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// PeriodKind is the length of a report period.
type PeriodKind string

const (
	KindMonth   PeriodKind = "month"
	KindQuarter PeriodKind = "quarter"
	KindYear    PeriodKind = "year"
)

// Comparisons a report makes.
const (
	ComparePrevious = "previous" // the period before
	CompareYear     = "year"     // the same period a year earlier
)

// Period is a calendar month, quarter or year: [Start, End) in UTC.
type Period struct {
	Kind  PeriodKind `json:"kind"`
	Start time.Time  `json:"start"`
	End   time.Time  `json:"end"`
}

// MonthStart is the first day of t's month, UTC midnight.
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// DayStart is UTC midnight of t's day.
func DayStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// PeriodOf returns the period of kind that holds t.
func PeriodOf(kind PeriodKind, t time.Time) Period {
	m := MonthStart(t)
	switch kind {
	case KindQuarter:
		q := (int(m.Month()) - 1) / 3
		start := time.Date(m.Year(), time.Month(q*3+1), 1, 0, 0, 0, 0, time.UTC)
		return Period{Kind: kind, Start: start, End: start.AddDate(0, 3, 0)}
	case KindYear:
		start := time.Date(m.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		return Period{Kind: kind, Start: start, End: start.AddDate(1, 0, 0)}
	default:
		return Period{Kind: KindMonth, Start: m, End: m.AddDate(0, 1, 0)}
	}
}

// ParsePeriod reads a period: kind month with at "2026-10", quarter with
// "2026-Q4", year with "2026". An empty at is the period holding now.
func ParsePeriod(kind, at string, now time.Time) (Period, error) {
	k := PeriodKind(kind)
	if kind == "" {
		k = KindMonth
	}
	if k != KindMonth && k != KindQuarter && k != KindYear {
		return Period{}, fmt.Errorf("period must be month, quarter or year, not %q", kind)
	}
	if at == "" {
		return PeriodOf(k, now), nil
	}
	bad := func() (Period, error) {
		ex := map[PeriodKind]string{KindMonth: "2026-10", KindQuarter: "2026-Q4", KindYear: "2026"}[k]
		return Period{}, fmt.Errorf("invalid %s %q: use the form %s", k, at, ex)
	}
	switch k {
	case KindMonth:
		t, err := time.Parse("2006-01", at)
		if err != nil {
			return bad()
		}
		return validYear(PeriodOf(KindMonth, t))
	case KindQuarter:
		y, q, ok := strings.Cut(strings.ToUpper(at), "-Q")
		yr, err1 := strconv.Atoi(y)
		qn, err2 := strconv.Atoi(q)
		if !ok || err1 != nil || err2 != nil || qn < 1 || qn > 4 || len(y) != 4 {
			return bad()
		}
		return validYear(PeriodOf(KindQuarter, time.Date(yr, time.Month((qn-1)*3+1), 1, 0, 0, 0, 0, time.UTC)))
	default:
		yr, err := strconv.Atoi(at)
		if err != nil || len(at) != 4 {
			return bad()
		}
		return validYear(PeriodOf(KindYear, time.Date(yr, 1, 1, 0, 0, 0, 0, time.UTC)))
	}
}

func validYear(p Period) (Period, error) {
	if y := p.Start.Year(); y < 2000 || y > 2200 {
		return Period{}, fmt.Errorf("year %d is out of range", y)
	}
	return p, nil
}

// At is the period's address: "2026-10", "2026-Q4" or "2026".
func (p Period) At() string {
	switch p.Kind {
	case KindQuarter:
		return fmt.Sprintf("%d-Q%d", p.Start.Year(), (int(p.Start.Month())-1)/3+1)
	case KindYear:
		return strconv.Itoa(p.Start.Year())
	default:
		return p.Start.Format("2006-01")
	}
}

// Label is how reports name it: "October 2026", "Q4 2026", "2026".
func (p Period) Label() string {
	switch p.Kind {
	case KindQuarter:
		return fmt.Sprintf("Q%d %d", (int(p.Start.Month())-1)/3+1, p.Start.Year())
	case KindYear:
		return strconv.Itoa(p.Start.Year())
	default:
		return p.Start.Format("January 2006")
	}
}

// Previous is the period of the same kind just before.
func (p Period) Previous() Period {
	switch p.Kind {
	case KindQuarter:
		return PeriodOf(KindQuarter, p.Start.AddDate(0, -3, 0))
	case KindYear:
		return PeriodOf(KindYear, p.Start.AddDate(-1, 0, 0))
	default:
		return PeriodOf(KindMonth, p.Start.AddDate(0, -1, 0))
	}
}

// Next is the period of the same kind just after.
func (p Period) Next() Period { return PeriodOf(p.Kind, p.End) }

// YearAgo is the same period a year earlier.
func (p Period) YearAgo() Period { return PeriodOf(p.Kind, p.Start.AddDate(-1, 0, 0)) }

// Compare returns the period p is compared with.
func (p Period) Compare(how string) Period {
	if how == CompareYear {
		return p.YearAgo()
	}
	return p.Previous()
}

// Months lists the first day of each month in the period.
func (p Period) Months() []time.Time {
	var out []time.Time
	for m := p.Start; m.Before(p.End); m = m.AddDate(0, 1, 0) {
		out = append(out, m)
	}
	return out
}

// Contains reports whether t falls in the period.
func (p Period) Contains(t time.Time) bool { return !t.Before(p.Start) && t.Before(p.End) }

// Current reports whether the period holds now (it is still running).
func (p Period) Current(now time.Time) bool { return p.Contains(now.UTC()) }

// Closed reports whether the period has ended by now.
func (p Period) Closed(now time.Time) bool { return !now.UTC().Before(p.End) }
