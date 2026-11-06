package finops

import (
	"cmp"
	"slices"
	"time"
)

// Dataset is everything known about one account, as the Collector last
// loaded it. It is shared and must not be modified.
type Dataset struct {
	Identity Identity
	// Version is the store's version of the account when loaded.
	Version  int64
	LoadedAt time.Time
	State    State
	// Forecast is the provider's monthly forecast from AsOf on.
	Forecast   []ForecastMonth
	ForecastAt time.Time
	Budgets    []Budget
	BudgetsAt  time.Time
	// Currency is the billing currency most rows use; rows in another
	// currency are left out of the reports (Others names them).
	Currency string
	Others   []string

	rows map[cubeKey][]Row // by cube and granularity, sorted by Start
}

type cubeKey struct {
	cube Cube
	g    Granularity
}

// NewDataset indexes rows. The rows are copied.
func NewDataset(id Identity, rows []Row) *Dataset {
	d := &Dataset{Identity: id, rows: map[cubeKey][]Row{}}
	count := map[string]int{}
	for _, r := range rows {
		count[r.Currency]++
	}
	for c, n := range count {
		if d.Currency == "" || n > count[d.Currency] || (n == count[d.Currency] && c < d.Currency) {
			d.Currency = c
		}
	}
	for c := range count {
		if c != d.Currency {
			d.Others = append(d.Others, c)
		}
	}
	slices.Sort(d.Others)
	if d.Currency == "" {
		d.Currency = "USD"
	}
	for _, r := range rows {
		if r.Currency != d.Currency {
			continue
		}
		k := cubeKey{r.Cube, r.Granularity}
		d.rows[k] = append(d.rows[k], r)
	}
	for k := range d.rows {
		slices.SortStableFunc(d.rows[k], func(a, b Row) int { return a.Start.Compare(b.Start) })
	}
	return d
}

// Rows returns the rows of cube at g with Start in [from, to), sorted by
// Start. The slice is shared.
func (d *Dataset) Rows(cube Cube, g Granularity, from, to time.Time) []Row {
	if d == nil {
		return nil
	}
	rs := d.rows[cubeKey{cube, g}]
	i, _ := slices.BinarySearchFunc(rs, from, func(r Row, t time.Time) int { return r.Start.Compare(t) })
	j, _ := slices.BinarySearchFunc(rs, to, func(r Row, t time.Time) int { return r.Start.Compare(t) })
	if j < i {
		return nil
	}
	return rs[i:j]
}

// From is the first month read (zero: nothing yet). Months from From up
// to Through were read; a month there without rows cost nothing.
func (d *Dataset) From() time.Time {
	if d == nil {
		return time.Time{}
	}
	return d.State.From
}

// Through is the end of what was read: the day after the last day read.
func (d *Dataset) Through() time.Time {
	if d == nil {
		return time.Time{}
	}
	return d.State.Through
}

// DailyFrom is the first day with daily rows (zero: none).
func (d *Dataset) DailyFrom() time.Time {
	if d == nil {
		return time.Time{}
	}
	return d.State.DailyFrom
}

// Empty reports whether nothing has been read yet.
func (d *Dataset) Empty() bool {
	return d == nil || d.State.From.IsZero() || !d.State.Through.After(d.State.From)
}

// covered splits the months of p into those read and those not.
func (d *Dataset) covered(p Period) (have, missing []time.Time) {
	from, through := d.From(), d.Through()
	for _, m := range p.Months() {
		if from.IsZero() || m.Before(from) || !m.Before(through) {
			missing = append(missing, m)
		} else {
			have = append(have, m)
		}
	}
	return have, missing
}

// coveredDay reports whether day t was read at daily granularity.
func (d *Dataset) coveredDay(t time.Time) bool {
	from := d.DailyFrom()
	return !from.IsZero() && !t.Before(from) && t.Before(d.Through())
}

// sumBy sums the rows of cube (months of p) by key.
func (d *Dataset) sumBy(cube Cube, p Period, key func(Row) string) map[string]float64 {
	out := map[string]float64{}
	for _, r := range d.Rows(cube, Month, p.Start, p.End) {
		out[key(r)] += r.Amount
	}
	return out
}

// sortedKeys returns m's keys by amount, largest first, then by name.
func sortedKeys(m map[string]float64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if c := cmp.Compare(m[b], m[a]); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return keys
}
